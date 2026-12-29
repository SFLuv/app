package handlers

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/protocol"
	"github.com/SFLuv/app/backend/structs"
	"github.com/ethereum/go-ethereum/common"
)

// Key rotation.
//
// One sponsored operation per account: the Safe calls swapOwner on itself,
// replacing the signer in a single transaction. Not addOwnerWithThreshold
// followed by removeOwner, which is the shape the request described — those are
// two operations, and between them the Safe trusts both keys, including the one
// being rotated away from. When the reason for rotating is that the old key may
// be in someone else's hands, a window where it still signs is the one thing
// worth engineering away.
//
// The Safe's address does not change. That is the entire point of having moved
// to Safes: a rotation is invisible to every address check, every balance read
// and every past payout, because the identity that holds the money is not the
// key that signs for it.
//
// A rotation can be interrupted. The swap is accepted and lands later than we
// waited, or the process stops between the swap landing and the database hearing
// of it. Either way the Safe answers to a key the database does not call live,
// and nothing can be signed for it. Three things stop that from being permanent:
// a key is written down before it is used and never thrown away once a swap to
// it may have been sent; a rotation that is tried again reuses that key rather
// than minting another; and SettleRotations makes a key live as soon as the Safe
// says it is an owner.

const (
	rotationConfirmTimeout = 90 * time.Second
	// rotationTimeout bounds the whole of one account's rotation.
	rotationTimeout = 5 * time.Minute
	// rotationSettleWindow is how long after a key was minted its swap may still
	// land: the paymaster's window, and then some.
	rotationSettleWindow = 2 * (faucetSponsorshipWindow + faucetSponsorshipMargin)
)

// Rotate replaces one account's signing key.
func (p *ProtocolService) Rotate(ctx context.Context, accountKey, actor string) (*structs.ProtocolRotateResponse, error) {
	if err := p.Available(); err != nil {
		return nil, err
	}

	// One rotation at a time across the process. Two concurrent rotations of
	// the same account would each read the same owner set and build a swap from
	// the same predecessor, and the second would revert against a Safe that had
	// already moved on.
	p.mu.Lock()
	defer p.mu.Unlock()

	// Not the request's context. Closing the panel half way through must not
	// stop us recording which key the Safe now answers to.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rotationTimeout)
	defer cancel()

	account, err := p.db.GetProtocolAccount(ctx, accountKey)
	if err != nil {
		return nil, err
	}
	if account == nil {
		return nil, fmt.Errorf("protocol account %s is not registered", accountKey)
	}
	if !common.IsHexAddress(account.SafeAddress) || account.DeployedAt == nil {
		return nil, fmt.Errorf("protocol account %s has no deployed Safe to rotate", accountKey)
	}
	if account.Signer == nil {
		return nil, fmt.Errorf("protocol account %s has no active signer to rotate away from", accountKey)
	}

	// An earlier rotation that landed after we stopped watching is finished
	// first, so this one swaps away from the key the Safe really has.
	owners, adopted, err := p.settleRotation(ctx, *account)
	if err != nil {
		return nil, err
	}
	if adopted {
		if account, err = p.db.GetProtocolAccount(ctx, accountKey); err != nil {
			return nil, err
		}
		if account == nil || account.Signer == nil {
			return nil, fmt.Errorf("protocol account %s has no active signer to rotate away from", accountKey)
		}
	}

	safe := common.HexToAddress(account.SafeAddress)
	oldEOA := common.HexToAddress(account.Signer.EOAAddress)

	newID, newEOA, err := p.rotationKey(ctx, accountKey, actor)
	if err != nil {
		return nil, err
	}

	swapData, err := protocol.SwapOwnerCallData(owners, oldEOA, newEOA)
	if err != nil {
		return nil, err
	}

	// to is the Safe itself: swapOwner is a self-call, so the module executes it
	// with the Safe as msg.sender.
	//
	// The new key is kept whatever this answers. An error here can be a lost
	// reply to an operation that was accepted, and if that one lands the key is
	// the only one that can sign for this Safe. The next call reuses it.
	opHash, err := p.Execute(ctx, accountKey, safe, big.NewInt(0), swapData)
	if err != nil {
		return nil, fmt.Errorf("error submitting the rotation for %s: %w", accountKey, err)
	}

	if err := p.awaitOwnerChange(ctx, safe, oldEOA, newEOA); err != nil {
		// The operation was accepted and may still land. The key stays pending,
		// and SettleRotations makes it live if the Safe moves to it.
		return nil, fmt.Errorf(
			"rotation %s for %s was submitted but the Safe's owners have not changed yet; if it lands it is picked up within a few minutes: %w",
			opHash, accountKey, err,
		)
	}

	if err := p.db.PromoteProtocolSigner(ctx, accountKey, newID, opHash, "rotated"); err != nil {
		return nil, fmt.Errorf(
			"the Safe %s now answers to %s but the database could not be updated: %w",
			safe.Hex(), newEOA.Hex(), err,
		)
	}

	p.logf("protocol rotation %s: Safe %s moved from signer %s to %s (%s)",
		accountKey, safe.Hex(), oldEOA.Hex(), newEOA.Hex(), opHash)

	return &structs.ProtocolRotateResponse{
		AccountKey:    accountKey,
		SafeAddress:   safe.Hex(),
		PreviousEOA:   oldEOA.Hex(),
		NewEOA:        newEOA.Hex(),
		OperationHash: opHash,
		Message:       "The Safe's address is unchanged. The previous key is no longer an owner.",
	}, nil
}

// rotationKey is the key to rotate to: the one a previous rotation minted and
// never saw take, or a new one.
//
// Reusing it matters. If the earlier swap is still on its way, a second key
// would leave two swaps racing, and whichever lost would name a key we had
// moved on from.
func (p *ProtocolService) rotationKey(ctx context.Context, accountKey, actor string) (int64, common.Address, error) {
	pending, err := p.pendingSigner(ctx, accountKey)
	if err != nil {
		return 0, common.Address{}, err
	}
	if pending != nil {
		// Opened before it is trusted: a key this deployment cannot decrypt must
		// never be given a Safe.
		if _, _, err := p.openSignerRow(ctx, accountKey, pending); err != nil {
			return 0, common.Address{}, fmt.Errorf("the key waiting from an earlier rotation of %s cannot be opened: %w", accountKey, err)
		}
		return pending.ID, common.HexToAddress(pending.EOAAddress), nil
	}

	key, eoa, err := protocol.GenerateSigner()
	if err != nil {
		return 0, common.Address{}, err
	}
	sealed, err := protocol.SealSigner(p.master, accountKey, key)
	if err != nil {
		return 0, common.Address{}, err
	}
	// Recorded before it is used. A key that signs for a Safe and is not in the
	// database is a key nobody can ever decrypt again — the account would be
	// live, owned, and unspendable.
	id, err := p.db.InsertProtocolSigner(ctx, accountKey, strings.ToLower(eoa.Hex()), sealed, actor)
	if err != nil {
		return 0, common.Address{}, err
	}
	return id, eoa, nil
}

// SettleRotations finishes rotations that landed on chain after we stopped
// waiting for them. Runs on the maintenance timer, and asks the chain only about
// accounts with a recent key that never went live.
func (p *ProtocolService) SettleRotations(ctx context.Context) {
	if p == nil || p.Available() != nil {
		return
	}
	// A rotation in progress settles itself.
	if !p.mu.TryLock() {
		return
	}
	defer p.mu.Unlock()

	accounts, err := p.Accounts(ctx)
	if err != nil {
		p.logf("protocol rotation: could not list accounts to settle: %s", err)
		return
	}
	for _, account := range accounts {
		if account.DeployedAt == nil || account.Signer == nil || !common.IsHexAddress(account.SafeAddress) {
			continue
		}
		waiting, err := p.unactivatedSigners(ctx, account.Key, time.Now().Add(-rotationSettleWindow))
		if err == nil && len(waiting) > 0 {
			_, _, err = p.settleRotation(ctx, account)
		}
		if err != nil {
			p.logf("protocol rotation %s: could not settle: %s", account.Key, err)
		}
	}
}

// settleRotation checks that the Safe still answers to the key the database
// calls live. If it answers to another of ours instead, that key is made live.
// Returns the Safe's owners, and whether the live key changed.
func (p *ProtocolService) settleRotation(ctx context.Context, account structs.ProtocolAccount) ([]common.Address, bool, error) {
	owners, err := p.client.Owners(ctx, common.HexToAddress(account.SafeAddress))
	if err != nil {
		return nil, false, err
	}
	owns := func(address string) bool {
		for _, owner := range owners {
			if owner == common.HexToAddress(address) {
				return true
			}
		}
		return false
	}
	if owns(account.Signer.EOAAddress) {
		return owners, false, nil
	}

	// Every key that never went live, however old and including ones written
	// off: what the Safe says outranks what we concluded.
	candidates, err := p.unactivatedSigners(ctx, account.Key, time.Time{})
	if err != nil {
		return nil, false, err
	}
	for _, candidate := range candidates {
		if !owns(candidate.EOAAddress) {
			continue
		}
		if err := p.db.AdoptProtocolSigner(ctx, account.Key, candidate.ID, "rotated"); err != nil {
			return nil, false, err
		}
		p.logf("protocol rotation %s: Safe %s had already moved to signer %s; the database now says so",
			account.Key, account.SafeAddress, candidate.EOAAddress)
		return owners, true, nil
	}
	return nil, false, fmt.Errorf("the Safe %s is owned by none of the keys recorded for %s", account.SafeAddress, account.Key)
}

// unactivatedSigners is the keys minted for an account since a given moment that
// never went live.
func (p *ProtocolService) unactivatedSigners(ctx context.Context, accountKey string, since time.Time) ([]structs.ProtocolSigner, error) {
	signers, err := p.db.ListProtocolSigners(ctx, accountKey)
	if err != nil {
		return nil, err
	}
	out := []structs.ProtocolSigner{}
	for _, signer := range signers {
		if signer.ActivatedAt == nil && time.Unix(signer.CreatedAt, 0).After(since) {
			out = append(out, signer)
		}
	}
	return out, nil
}

// awaitOwnerChange waits until the Safe itself confirms the swap.
//
// Both halves are checked. A rotation that added the new owner without removing
// the old one would leave the compromised key signing, which reads as success
// from the operation's point of view and is the failure that matters here.
func (p *ProtocolService) awaitOwnerChange(ctx context.Context, safe, oldEOA, newEOA common.Address) error {
	deadline := time.Now().Add(rotationConfirmTimeout)
	for {
		owners, err := p.client.Owners(ctx, safe)
		if err == nil {
			hasNew, hasOld := false, false
			for _, owner := range owners {
				if owner == newEOA {
					hasNew = true
				}
				if owner == oldEOA {
					hasOld = true
				}
			}
			if hasNew && !hasOld {
				return nil
			}
			if hasNew && hasOld {
				return fmt.Errorf("the new key was added but %s is still an owner", oldEOA.Hex())
			}
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("the Safe's owners were unchanged after %s", rotationConfirmTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// RotateAll rotates every account that can be rotated, and reports each one.
//
// Sequential, and it does not stop at the first failure. The accounts are
// independent, and when the reason for rotating is a suspected leak, rotating
// three of four is better than rotating none — so each result is reported
// separately and the caller is told exactly which keys are new.
func (p *ProtocolService) RotateAll(ctx context.Context, actor string) *structs.ProtocolRotateAllResponse {
	response := &structs.ProtocolRotateAllResponse{
		Rotated: []structs.ProtocolRotateResponse{},
		Failed:  []structs.ProtocolRotateFailure{},
	}
	if err := p.Available(); err != nil {
		response.Failed = append(response.Failed, structs.ProtocolRotateFailure{AccountKey: "", Error: err.Error()})
		return response
	}

	accounts, err := p.Accounts(ctx)
	if err != nil {
		response.Failed = append(response.Failed, structs.ProtocolRotateFailure{AccountKey: "", Error: err.Error()})
		return response
	}

	for _, account := range accounts {
		if account.DeployedAt == nil || account.Signer == nil {
			response.Failed = append(response.Failed, structs.ProtocolRotateFailure{
				AccountKey: account.Key,
				Error:      "no deployed Safe with an active signer",
			})
			continue
		}
		rotated, err := p.Rotate(ctx, account.Key, actor)
		if err != nil {
			response.Failed = append(response.Failed, structs.ProtocolRotateFailure{
				AccountKey: account.Key,
				Error:      err.Error(),
			})
			continue
		}
		response.Rotated = append(response.Rotated, *rotated)
	}
	return response
}
