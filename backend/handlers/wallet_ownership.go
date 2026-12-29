package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/ethereum/go-ethereum/common"
)

// Whose wallet is it.
//
// An address on file decides where rewards go and which account a payment
// belongs to, so it is recorded from what can be checked rather than from what
// the request says. The signing key has to be one the sign-in provider has
// linked to this account, and a smart account's address is worked out here from
// that key and its index.

// errWalletRefused is a wallet that will not be recorded, with the reason to
// give the person.
type errWalletRefused struct{ reason string }

func (e *errWalletRefused) Error() string { return e.reason }

func refuseWallet(reason string) error { return &errWalletRefused{reason: reason} }

func walletRefusal(err error) (string, bool) {
	var refused *errWalletRefused
	if errors.As(err, &refused) {
		return refused.reason, true
	}
	return "", false
}

// maxSmartWalletIndex bounds the index a client may ask for. Far past any real
// account, and it keeps the number inside every type it is stored in.
const maxSmartWalletIndex = 1_000_000

// recordWallet checks a wallet against the account adding it and records it.
// Returns the existing id when the account already has it, which is the common
// case: both apps post on sign-in.
func (a *AppService) recordWallet(ctx context.Context, wallet *structs.Wallet) (int, error) {
	if !common.IsHexAddress(strings.TrimSpace(wallet.EoaAddress)) {
		return 0, refuseWallet("That is not a wallet address.")
	}
	wallet.EoaAddress = common.HexToAddress(strings.TrimSpace(wallet.EoaAddress)).Hex()

	if wallet.IsEoa {
		// A signing key is its own address. Anything else sent with it would be
		// stored as an address of theirs that nobody had checked.
		wallet.SmartAddress, wallet.SmartIndex = nil, nil
	} else if wallet.SmartIndex == nil || *wallet.SmartIndex < 0 || *wallet.SmartIndex > maxSmartWalletIndex {
		return 0, refuseWallet("A smart wallet needs its index.")
	}

	if id, found, err := a.db.FindActiveWallet(ctx, wallet); err != nil || found {
		return id, err
	}

	verified, err := a.ownsSigningKey(ctx, wallet.Owner, wallet.EoaAddress)
	if err != nil {
		return 0, err
	}

	addresses := []string{wallet.EoaAddress}
	if !wallet.IsEoa {
		derived, err := a.deriveSmartAccountAddress(ctx, wallet.EoaAddress, *wallet.SmartIndex)
		if err != nil {
			return 0, err
		}
		if wallet.SmartAddress != nil && strings.TrimSpace(*wallet.SmartAddress) != "" &&
			!strings.EqualFold(strings.TrimSpace(*wallet.SmartAddress), derived) {
			return 0, refuseWallet("That address does not belong to this wallet.")
		}
		wallet.SmartAddress = &derived
		addresses = append(addresses, derived)
	}

	// Somebody else's account already holds one of these addresses. When the key
	// is confirmed to be this person's, theirs is the claim that stands: the
	// provider links a key to one account at a time. When it could not be
	// confirmed, the account that has it keeps it.
	if verified {
		removed, err := a.db.ReleaseWalletAddresses(ctx, wallet.Owner, addresses)
		if err != nil {
			return 0, err
		}
		for _, row := range removed {
			a.logger.Logf("wallet %d of %s held an address whose key belongs to %s; it has been retired", row.ID, row.Owner, wallet.Owner)
		}
	} else {
		taken, err := a.db.WalletAddressesHeldByOthers(ctx, wallet.Owner, addresses)
		if err != nil {
			return 0, err
		}
		if taken {
			return 0, refuseWallet("That wallet is already on another account.")
		}
	}

	return a.db.AddWallet(ctx, wallet)
}

// ownsSigningKey asks the sign-in provider whether a key is linked to this
// account.
//
// False with no error means it could not be asked, because this deployment has
// no management credentials, as on a development machine. A key the provider
// says is not linked is refused outright.
func (a *AppService) ownsSigningKey(ctx context.Context, userDid string, eoa string) (bool, error) {
	appId, appSecret, ok := a.privyManagementCredentials()
	if !ok {
		a.logger.Logf("WARNING: recording wallet %s for %s without checking its key: PRIVY_APP_SECRET is not set", eoa, userDid)
		return false, nil
	}

	// Asked twice, because a wallet is posted the moment it is created and the
	// provider's record can be a beat behind.
	for attempt := 0; ; attempt++ {
		record, err := a.fetchPrivyUser(ctx, userDid, appId, appSecret)
		if err != nil {
			return false, fmt.Errorf("could not check who holds wallet %s: %w", eoa, err)
		}
		if privyWalletLinked(record, eoa) {
			return true, nil
		}
		if attempt == 1 {
			a.logger.Logf("refused wallet %s for %s: its key is not linked to that account", eoa, userDid)
			return false, refuseWallet("That wallet is not linked to this account.")
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

// privyWalletLinked reports whether an address is among the wallets linked to a
// provider account.
func privyWalletLinked(record *privyUserRecord, address string) bool {
	if record == nil {
		return false
	}
	for _, account := range record.LinkedAccounts {
		if kind, _ := account["type"].(string); !strings.EqualFold(strings.TrimSpace(kind), "wallet") {
			continue
		}
		if linked, _ := account["address"].(string); strings.EqualFold(strings.TrimSpace(linked), address) {
			return true
		}
	}
	return false
}

// reportUnlinkedWallets logs the wallets on file whose key is not linked to the
// account holding them. Rows from before keys were checked are the reason to
// look. Nothing is changed: a key can also have been unlinked since.
func (a *AppService) reportUnlinkedWallets(ctx context.Context, userDid string, record *privyUserRecord) {
	wallets, err := a.db.GetWalletsByUser(ctx, userDid)
	if err != nil {
		return
	}
	for _, wallet := range wallets {
		if wallet == nil || wallet.Id == nil || !common.IsHexAddress(wallet.EoaAddress) {
			continue
		}
		if !privyWalletLinked(record, wallet.EoaAddress) {
			a.logger.Logf("wallet check: wallet %d of %s has a key that is not linked to that account", *wallet.Id, userDid)
		}
	}
}
