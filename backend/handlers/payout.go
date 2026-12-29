package handlers

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/bot"
	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/logger"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/w9provider"
)

// PayoutService is the one way money leaves the faucet.
//
// Before this existed there were three independent send paths and a tax check
// on one of them, so a person could be paid past the reporting threshold by any
// of the other two without anything noticing. Everything now goes through Pay,
// which either sends or holds, and records what it did either way.
//
// payout_choke_point_test.go fails the build if a new direct send appears
// outside this file.
type PayoutService struct {
	appDb    *db.AppDB
	bot      bot.IBot
	provider w9provider.Provider
	logger   *logger.LogCloser
	chainID  int64

	// notify is set after construction; the notification path needs AppService,
	// which needs this service. Nil is tolerated so tests need not wire it.
	notify *AppService

	// work counts the payouts running now, so a shutdown can wait for them.
	work payoutWork
}

func NewPayoutService(appDb *db.AppDB, b bot.IBot, provider w9provider.Provider, appLogger *logger.LogCloser, chainID int64) *PayoutService {
	return &PayoutService{appDb: appDb, bot: b, provider: provider, logger: appLogger, chainID: chainID}
}

func (p *PayoutService) SetAppService(a *AppService) { p.notify = a }

// Enforcement modes.
//
// W9_ENFORCEMENT is a plain on/off switch: true withholds at the tiers, false
// computes the decision, records what it would have done, and pays anyway.
// "shadow" is that recorded-but-paid state — how the gate is proven against
// real traffic before it is allowed to hold anyone's money.
const (
	enforcementShadow  = "shadow"
	enforcementEnforce = "enforce"
)

// payoutEnforcementMode reads W9_ENFORCEMENT as a boolean. The canonical values
// are "true" (enforce) and "false" (do not withhold), but the older "enforce"
// and "shadow"/"off" strings are kept working so an existing environment does
// not silently flip when this parsing changed.
func payoutEnforcementMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("W9_ENFORCEMENT"))) {
	case "true", "enforce", "1", "yes", "on":
		return enforcementEnforce
	default:
		// Anything else — false, shadow, off, empty, or unreadable — computes
		// the decision but still pays. Defaulting to no-withholding means
		// deploying this code cannot, on its own, start holding anyone's money.
		return enforcementShadow
	}
}

// escrowWindow is how long a held payout releases automatically once the form
// is filed. After it, the money stops being reserved and becomes an
// admin-approved back payment instead.
func escrowWindow() time.Duration {
	if days, err := strconv.Atoi(strings.TrimSpace(os.Getenv("W9_ESCROW_WINDOW_DAYS"))); err == nil && days > 0 {
		return time.Duration(days) * 24 * time.Hour
	}
	return 7 * 24 * time.Hour
}

type PayoutRequest struct {
	// IdempotencyKey makes a retry safe. Same key, same payout, once.
	IdempotencyKey   string
	UserID           string
	RecipientAddress string
	AmountBase       *big.Int
	Source           string
	SourceRef        string
}

type PayoutResult struct {
	LedgerID int64
	State    string
	TxHash   string
	TaxYear  int
	Escrowed bool
	// Blocked means the payout was refused outright. Distinct from Escrowed:
	// escrowed money is the person's and waiting, refused money never moved and
	// the source — a redemption code — stays claimable.
	Blocked bool
	// Tier is the warning level this payout put the person at, if any. Drives
	// which modal they see.
	Tier       string
	AmountBase *big.Int
}

// What a payout decision can conclude.
const (
	payoutActionPay    = "pay"
	payoutActionEscrow = "escrow"
	payoutActionBlock  = "block"
)

// payoutDecision is the whole gate, extracted as a pure function so the rules
// can be tested exhaustively without a database, a chain, or a clock.
type payoutDecision struct {
	Action string
	// Tier names how close this person now is to the reporting threshold, and
	// drives which warning they see. Empty below the first tier.
	Tier   string
	Reason string
}

func (d payoutDecision) escrowed() bool { return d.Action == payoutActionEscrow }
func (d payoutDecision) blocked() bool  { return d.Action == payoutActionBlock }

// payoutThresholds are the three lines a person's annual total can cross.
type payoutThresholds struct {
	Notice  *big.Int // a polite heads-up; still paid
	Warning *big.Int // a firmer one; still paid
	Limit   *big.Int // the reporting threshold itself
}

// decidePayout answers: may we send this person this money right now, and what
// should they be told?
//
// The escalation matters more than any single rule. Someone earning steadily
// gets a friendly notice, then a firmer one, and only then does anything stop —
// so by the time money is withheld they have been warned twice while still
// being paid. Withholding is the third step, not the first.
//
//   - A cleared filing pays through, always.
//   - Someone already holding money is BLOCKED rather than held again. This is
//     what bounds escrow to a single payment: nothing accumulates, so there is
//     never a pile of held money to reconcile or an expiry to chase.
//   - Otherwise the annual total decides, counting this payment. The payment
//     that crosses the limit is held in full rather than split — one reward is
//     one thing, and half a reward cannot be explained to a volunteer.
func decidePayout(priorTotal *big.Int, amount *big.Int, thresholds payoutThresholds, hasOpenEscrow bool, filingStatus string) payoutDecision {
	if db.W9StatusClears(filingStatus) {
		return payoutDecision{Action: payoutActionPay, Reason: "w9 on file"}
	}

	// Already holding money and still no form. Paying now would put them past
	// the limit; holding again would grow an obligation nobody is tracking.
	if hasOpenEscrow {
		return payoutDecision{
			Action: payoutActionBlock,
			Tier:   db.W9TierBlocked,
			Reason: "already holding a payout for this person pending their w9",
		}
	}

	if priorTotal == nil {
		priorTotal = big.NewInt(0)
	}
	if amount == nil {
		amount = big.NewInt(0)
	}
	// An unset limit must fail open. Failing closed would stop every payout on
	// the platform the moment an env var went missing.
	if thresholds.Limit == nil || thresholds.Limit.Sign() <= 0 {
		return payoutDecision{Action: payoutActionPay, Reason: "no threshold configured"}
	}

	newTotal := new(big.Int).Add(priorTotal, amount)

	if newTotal.Cmp(thresholds.Limit) >= 0 {
		return payoutDecision{
			Action: payoutActionEscrow,
			Tier:   db.W9TierEscrowed,
			Reason: "annual total reaches the reporting threshold",
		}
	}
	if thresholds.Warning != nil && thresholds.Warning.Sign() > 0 && newTotal.Cmp(thresholds.Warning) >= 0 {
		return payoutDecision{
			Action: payoutActionPay,
			Tier:   db.W9TierWarning,
			Reason: "approaching the reporting threshold",
		}
	}
	if thresholds.Notice != nil && thresholds.Notice.Sign() > 0 && newTotal.Cmp(thresholds.Notice) >= 0 {
		return payoutDecision{
			Action: payoutActionPay,
			Tier:   db.W9TierNotice,
			Reason: "past the first warning threshold",
		}
	}
	return payoutDecision{Action: payoutActionPay, Reason: "below the reporting threshold"}
}

// ErrPayoutInFlight is Pay refusing to send a payout that another attempt is
// sending or abandoned mid-send. It is never a failure of the payout itself.
var ErrPayoutInFlight = errors.New("an attempt at this payout is already under way or was abandoned mid-send; it will not be sent again until the chain has been checked")

// Pay sends money, or holds it and says why.
//
// The sequence matters. The ledger row is written first so nothing can be paid
// without being recorded; the advisory lock is taken before the total is read
// so two concurrent payouts cannot both believe they are below the line; and
// the chain call happens after the transaction commits, because a transfer that
// takes two minutes must not hold a database lock for two minutes.
func (p *PayoutService) Pay(ctx context.Context, req PayoutRequest) (*PayoutResult, error) {
	ctx, end, ok := p.begin(ctx)
	if !ok {
		return nil, ErrPayoutsStopping
	}
	defer end()

	if req.AmountBase == nil || req.AmountBase.Sign() <= 0 {
		return nil, fmt.Errorf("payout amount must be positive")
	}
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		return nil, fmt.Errorf("payout requires an idempotency key")
	}

	recipient := strings.TrimSpace(req.RecipientAddress)
	userID := strings.TrimSpace(req.UserID)
	if userID == "" {
		// Redemption is unauthenticated, so an address may belong to nobody.
		// Resolve if we can; if not, the payout still goes through and is
		// attributed later, when a wallet is linked.
		if lookup, err := p.appDb.GetWalletAddressOwnerLookup(ctx, recipient); err == nil && lookup != nil {
			userID = lookup.UserID
		}
	}

	taxYear := time.Now().UTC().Year()
	row := &structs.PayoutLedgerRow{
		IdempotencyKey:        req.IdempotencyKey,
		UserID:                userID,
		RecipientAddress:      recipient,
		ChainID:               p.chainID,
		TaxYear:               taxYear,
		Source:                req.Source,
		SourceRef:             req.SourceRef,
		AmountBase:            req.AmountBase.String(),
		CountsTowardThreshold: true,
	}

	decision, created, err := p.recordAndDecide(ctx, row, req.AmountBase, userID, taxYear, false)
	if err != nil {
		return nil, err
	}
	rearmed := false

	retry := db.PayoutRetry{
		UserID: userID, RecipientAddress: recipient, AmountBase: req.AmountBase.String(), TaxYear: taxYear,
	}

	// A retry of a payout that was refused for want of a form. The refusal was
	// true when it was made, not forever: the form may be in now, or the held
	// payment that caused it gone out. So it is decided again, and paid, held or
	// refused on today's answer. Reporting the old refusal instead meant nobody
	// refused once was ever paid for that code or bounty.
	if !created && row.State == db.PayoutStateCancelled {
		ok, rearmErr := p.appDb.RearmRefusedPayout(ctx, row.ID, retry)
		if rearmErr != nil {
			return nil, rearmErr
		}
		if !ok {
			return nil, bot.Unconfirmed(fmt.Errorf("payout %d: %w", row.ID, ErrPayoutInFlight))
		}
		rearmed = true
		decision, created, err = p.recordAndDecide(ctx, row, req.AmountBase, userID, taxYear, true)
		if err != nil {
			return nil, err
		}
	}

	// A retry of a payout that failed. Reporting the failed row as settled —
	// which the branch below used to do — answered success with nothing sent,
	// and the caller marked the work paid. Instead: a failure recorded as "not
	// sent" is re-armed and goes through the whole decision again; any other
	// failed row predates that marker and may record a send whose outcome was
	// never known, so it is refused until an admin has checked the chain.
	if !created && row.State == db.PayoutStateFailed {
		ok, rearmErr := p.appDb.RearmFailedPayout(ctx, row.ID, retry)
		if rearmErr != nil {
			return nil, rearmErr
		}
		if !ok {
			// Unconfirmed, not a plain failure: the confirmation sweep settles
			// it from the chain, and a redemption behind it stays spent.
			return nil, bot.Unconfirmed(fmt.Errorf(
				"an earlier attempt at payout %d failed and may already have reached the chain; it will not be paid again until the chain has been checked (%s)",
				row.ID, row.LastError,
			))
		}
		rearmed = true
		decision, created, err = p.recordAndDecide(ctx, row, req.AmountBase, userID, taxYear, true)
		if err != nil {
			return nil, err
		}
	}

	// A retry of a payout that was submitted and never confirmed. It may well
	// have landed, so sending again risks paying twice; and it must not be
	// reported as paid either. Refused, as "may have been sent", so a
	// redemption behind it is not released.
	if !created && row.State == db.PayoutStatePending && strings.HasPrefix(row.LastError, db.PayoutUnconfirmedPrefix) {
		return nil, bot.Unconfirmed(fmt.Errorf(
			"payout %d was submitted earlier and never confirmed; it may already have been paid, so it will not be sent again until the chain has been checked",
			row.ID,
		))
	}

	// A payout another attempt is still sending, or abandoned mid-send. Sending
	// it again from here is how one payout went out twice: the first attempt's
	// operation may land as well. Whichever attempt is sending records the
	// outcome, and one that was abandoned is settled from the chain by the
	// sweep. Only a row this call has just re-armed — one whose last attempt
	// provably sent nothing — goes on to be sent.
	if !created && !rearmed && row.State == db.PayoutStatePending {
		return nil, bot.Unconfirmed(fmt.Errorf("payout %d: %w", row.ID, ErrPayoutInFlight))
	}

	// An existing row that already settled is the retry case: report what
	// happened the first time rather than paying again.
	//
	// Blocked must be carried through, not just Escrowed: a refused row reported
	// as a plain success tells a volunteer they have been paid when they have not.
	if !created && row.State != db.PayoutStatePending {
		return &PayoutResult{
			LedgerID: row.ID, State: row.State, TxHash: row.TxHash,
			TaxYear:    row.TaxYear,
			Escrowed:   row.State == db.PayoutStateEscrowed,
			Blocked:    row.State == db.PayoutStateCancelled,
			AmountBase: req.AmountBase,
		}, nil
	}

	// Refused. The ledger row is cancelled rather than left pending, so it stops
	// counting toward the annual total — a payment that never happened is not
	// income, and leaving it counted would push the person further past a line
	// they were already blocked at.
	if decision.blocked() {
		if err := p.appDb.MarkPayoutCancelled(ctx, row.ID, decision.Reason); err != nil && p.logger != nil {
			p.logger.Logf("w9: payout %d was refused but could not be cancelled: %s", row.ID, err)
		}
		p.onBlocked(ctx, userID, taxYear)
		return &PayoutResult{
			LedgerID: row.ID, State: db.PayoutStateCancelled, TaxYear: taxYear,
			Blocked: true, Tier: decision.Tier, AmountBase: req.AmountBase,
		}, nil
	}

	if decision.escrowed() {
		p.onEscrowed(ctx, userID, taxYear, req.AmountBase)
		return &PayoutResult{
			LedgerID: row.ID, State: db.PayoutStateEscrowed, TaxYear: taxYear,
			Escrowed: true, Tier: decision.Tier, AmountBase: req.AmountBase,
		}, nil
	}

	// A warning tier that still pays. Recorded before the transfer so the modal
	// is waiting by the time they look at the reward that triggered it.
	if decision.Tier != "" {
		p.onTierReached(ctx, userID, taxYear, decision.Tier)
	}
	p.onPayoutAfterTINMismatch(ctx, userID, taxYear)

	txHash, err := p.transfer(ctx, row.ID, recipient, req.AmountBase)

	// What happened to the money is written down whether or not the caller is
	// still waiting to hear it.
	ctx, cancel := bookkeepingContext(ctx)
	defer cancel()
	if err != nil {
		if !bot.ShouldRevertRedemption(err) {
			// Submitted, outcome unknown: the money may be out. The row stays
			// pending and counted, and a retry is refused rather than paying
			// twice. Marking it failed is what used to invite exactly that.
			if markErr := p.appDb.MarkPayoutUnconfirmed(ctx, row.ID, err.Error()); markErr != nil && p.logger != nil {
				p.logger.Logf("w9: payout %d is unconfirmed and could not be marked so: %s", row.ID, markErr)
			}
			if p.logger != nil {
				p.logger.Logf("payout %d to %s was submitted but not confirmed: %s", row.ID, recipient, err)
			}
			return nil, err
		}
		// The row counted toward the threshold from the moment it was inserted,
		// which is what stops a concurrent payout slipping past it. A send that
		// never happened must stop counting, or one failure would hold this
		// person's money for the rest of the year.
		if markErr := p.appDb.MarkPayoutFailed(ctx, row.ID, err.Error()); markErr != nil && p.logger != nil {
			p.logger.Logf("w9: payout %d failed and could not be marked failed: %s", row.ID, markErr)
		}
		return nil, err
	}
	if err := p.appDb.MarkPayoutPaid(ctx, row.ID, txHash, time.Now().UTC().Year()); err != nil {
		// The money is out. Only the sweep may conclude otherwise.
		return nil, bot.Unconfirmed(err)
	}

	return &PayoutResult{
		LedgerID: row.ID, State: db.PayoutStatePaid, TxHash: txHash,
		TaxYear: taxYear, AmountBase: req.AmountBase,
	}, nil
}

// bookkeepingContext is for recording what a send did. A send can outlast the
// request that asked for it, and giving up on the record because the caller
// gave up on the answer is how a payout ends up sent with nothing to say so.
func bookkeepingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
}

// recordAndDecide writes the ledger row and settles the escrow question inside
// one transaction, holding the per-person lock while it does.
//
// An existing row is decided again only when reuse is true, which Pay passes
// for a row it has just re-armed. Any other existing pending row belongs to an
// attempt already under way, and deciding it again could hold money that
// attempt is sending.
func (p *PayoutService) recordAndDecide(ctx context.Context, row *structs.PayoutLedgerRow, amount *big.Int, userID string, taxYear int, reuse bool) (payoutDecision, bool, error) {
	tx, err := p.appDb.BeginTx(ctx)
	if err != nil {
		return payoutDecision{}, false, fmt.Errorf("error starting payout transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	created, err := p.appDb.InsertPayoutIntent(ctx, tx, row)
	if err != nil {
		return payoutDecision{}, false, err
	}
	if !created && (row.State != db.PayoutStatePending || !reuse) {
		return payoutDecision{}, false, tx.Commit(ctx)
	}

	if err := db.LockUserTaxYear(ctx, tx, userID, taxYear); err != nil {
		return payoutDecision{}, created, err
	}

	priorTotal, err := p.appDb.SumCountedPayoutsForUserYear(ctx, tx, userID, taxYear)
	if err != nil {
		return payoutDecision{}, created, err
	}
	// This payout's own row is already counted by the sum once it exists, so
	// remove it to get the true prior total.
	priorTotal = new(big.Int).Sub(priorTotal, amount)
	if priorTotal.Sign() < 0 {
		priorTotal = big.NewInt(0)
	}

	hasOpen, err := p.appDb.HasOpenEscrow(ctx, tx, userID, taxYear)
	if err != nil {
		return payoutDecision{}, created, err
	}
	filingStatus, err := p.appDb.GetW9FilingStatusTx(ctx, tx, userID, taxYear)
	if err != nil {
		return payoutDecision{}, created, err
	}

	decision := decidePayout(priorTotal, amount, w9Thresholds(), hasOpen, filingStatus)

	// An unidentified recipient cannot be asked for a form, so there is nothing
	// to wait for and withholding would only strand the money. It is paid and
	// attributed later, when a wallet is linked.
	if userID == "" && decision.Action != payoutActionPay {
		decision = payoutDecision{Action: payoutActionPay, Reason: "recipient is not linked to an account"}
	}

	// Shadow mode proves the gate against real traffic without withholding from
	// anybody: the decision is computed and recorded, and the money still goes.
	mode := payoutEnforcementMode()
	if decision.Action != payoutActionPay && mode != enforcementEnforce {
		if err := p.appDb.MarkPayoutShadowDecision(ctx, tx, row.ID, "would_"+decision.Action+":"+decision.Reason); err != nil {
			return payoutDecision{}, created, err
		}
		if p.logger != nil {
			p.logger.Logf("w9 %s: would %s %s for user %s (%s)", mode, decision.Action, row.AmountBase, userID, decision.Reason)
		}
		decision.Action = payoutActionPay
		// The tier is what the person is shown, so it must describe what
		// actually happened. Paid anyway means nothing was held or refused;
		// the escrow and blocked prompts would tell them it was. Past the
		// line while not enforcing is the warning: true, and it still asks
		// for the form.
		if decision.Tier == db.W9TierEscrowed || decision.Tier == db.W9TierBlocked {
			decision.Tier = db.W9TierWarning
		}
	}

	if decision.escrowed() {
		if err := p.appDb.MarkPayoutEscrowed(ctx, tx, row.ID); err != nil {
			return payoutDecision{}, created, err
		}
		if err := p.appDb.EnsureW9FilingRequestedTx(ctx, tx, userID, taxYear); err != nil {
			return payoutDecision{}, created, err
		}
		row.State = db.PayoutStateEscrowed
	}

	if err := tx.Commit(ctx); err != nil {
		return payoutDecision{}, created, fmt.Errorf("error committing payout decision: %w", err)
	}
	return decision, created, nil
}

// w9Thresholds reads the three lines from the environment so they can be moved
// without a deploy.
//
// The two warning lines are courtesies and default off-limit-relative: 400 and
// 500 against a 600 limit. A warning above the limit would never fire, so both
// are clamped below it rather than trusted blindly.
func w9Thresholds() payoutThresholds {
	limit := w9ThresholdBase()
	thresholds := payoutThresholds{
		Limit:   limit,
		Notice:  w9TierThresholdBase("W9_TIER_NOTICE_SFLUV", 400),
		Warning: w9TierThresholdBase("W9_TIER_WARNING_SFLUV", 500),
	}
	if limit != nil && limit.Sign() > 0 {
		if thresholds.Warning != nil && thresholds.Warning.Cmp(limit) >= 0 {
			thresholds.Warning = nil
		}
		if thresholds.Notice != nil && thresholds.Notice.Cmp(limit) >= 0 {
			thresholds.Notice = nil
		}
	}
	return thresholds
}

func w9TierThresholdBase(envKey string, defaultSfluv int64) *big.Int {
	sfluv := defaultSfluv
	if raw := strings.TrimSpace(os.Getenv(envKey)); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			// A zero or unreadable value disables that tier rather than
			// defaulting it back on — turning a warning off should be possible.
			return nil
		}
		sfluv = parsed
	}
	multiplier, err := getTokenMultiplier()
	if err != nil || multiplier == nil || multiplier.Sign() <= 0 {
		multiplier = big.NewInt(1_000_000)
	}
	return new(big.Int).Mul(big.NewInt(sfluv), multiplier)
}

// transfer moves the money and waits for confirmation.
//
// The hash is recorded before the wait deliberately: a wait that times out must
// leave enough behind to reconcile against the chain, rather than losing track
// of a transfer that may well have succeeded.
func (p *PayoutService) transfer(ctx context.Context, ledgerID int64, recipient string, amount *big.Int) (string, error) {
	if p.bot == nil {
		return "", fmt.Errorf("no faucet is configured")
	}

	// Stamped before anything is handed over, so a row the process abandons
	// mid-send can be told from one still being sent. Nothing has gone out if
	// it fails.
	if err := p.appDb.MarkPayoutAttemptStarted(ctx, ledgerID); err != nil {
		return "", err
	}
	// The operation is written onto the row before it is sent, which is what
	// lets the confirmation sweep, and a rescan of the code behind it, ask the
	// chain what became of it rather than guess. Its own deadline: the caller's
	// may be nearly spent by the time the faucet queue reaches this payout.
	journal := func(op bot.SubmittedOperation) error {
		journalCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		nonce := ""
		if op.Nonce != nil {
			nonce = op.Nonce.String()
		}
		return p.appDb.RecordPayoutOperation(journalCtx, ledgerID, op.Hash, op.Sender, nonce, op.ValidUntil)
	}

	txHash, err := p.bot.SubmitTransferBaseUnitsJournaled(amount, recipient, journal)
	if err != nil {
		return "", fmt.Errorf("error sending payout: %w", err)
	}
	recordCtx, recordCancel := bookkeepingContext(ctx)
	err = p.appDb.RecordPayoutTxHash(recordCtx, ledgerID, txHash, p.chainID)
	recordCancel()
	if err != nil {
		// The transfer is out; only the bookkeeping failed. Never "not sent".
		return txHash, bot.Unconfirmed(fmt.Errorf("payout sent as %s but its hash could not be recorded: %w", txHash, err))
	}

	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for {
		result, err := p.bot.VerifyTransferBaseUnits(waitCtx, txHash, recipient, amount)
		if err == nil && result != nil && result.Found && result.Successful && !result.Pending {
			return txHash, nil
		}
		select {
		case <-waitCtx.Done():
			// Not an error the caller should retry through: the transfer may
			// have landed. The reconciler settles it from the recorded hash.
			return txHash, nil
		case <-time.After(2 * time.Second):
		}
	}
}

// w9ThresholdBase is the annual reporting threshold in token base units.
//
// Replaces the old W9_LIMIT_WEI / W9_LIMIT_SFLUV pair, whose names were both
// misleading — SFLUV has six decimals, not eighteen, and TOKEN_DECIMALS in this
// codebase is a multiplier rather than an exponent.
// W9ThresholdBase is the annual W-9 line in token base units, the same value the
// payout gate measures against, for reports outside this package that must not
// drift from it.
func W9ThresholdBase() *big.Int {
	return w9ThresholdBase()
}

func w9ThresholdBase() *big.Int {
	sfluv := int64(600)
	if raw := strings.TrimSpace(os.Getenv("W9_THRESHOLD_SFLUV")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			sfluv = parsed
		}
	}
	multiplier, err := getTokenMultiplier()
	if err != nil || multiplier == nil || multiplier.Sign() <= 0 {
		multiplier = big.NewInt(1_000_000)
	}
	return new(big.Int).Mul(big.NewInt(sfluv), multiplier)
}

func taxYearNow() int { return time.Now().UTC().Year() }
