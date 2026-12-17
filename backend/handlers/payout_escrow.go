package handlers

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/bot"
	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/w9provider"
)

// onTierReached records a warning tier and, the first time, tells the person.
//
// Deliberately outside the payout transaction, and deliberately unable to fail
// the payout: a push that does not send is a worse notification, not a worse
// payment. The recording is what matters — the modal is driven by stored state,
// so someone who never receives the push still sees it when they next open the
// app.
func (p *PayoutService) onTierReached(ctx context.Context, userID string, taxYear int, tier string) {
	if strings.TrimSpace(userID) == "" || tier == "" {
		return
	}

	fresh, err := p.appDb.RecordW9TierReached(ctx, userID, taxYear, tier)
	if err != nil {
		if p.logger != nil {
			p.logger.Logf("w9: could not record tier %s for %s: %s", tier, userID, err)
		}
		return
	}

	// A tier is news once. Crossing it again on the next reward is not.
	if !fresh || p.notify == nil {
		return
	}

	// The form has to exist before we point anyone at it.
	if _, err := p.EnsureW9Request(ctx, userID, taxYear); err != nil && p.logger != nil {
		p.logger.Logf("w9: could not prepare a form for %s at tier %s: %s", userID, tier, err)
	}
	p.notify.pushW9Tier(ctx, userID, taxYear, tier)
	p.notify.emailW9TierAsync(userID, taxYear, tier)
}

// onBlocked runs after a payout was refused.
//
// Re-arms the blocked modal every time, unlike the warning tiers which are shown
// once. Being refused is not a state somebody should be able to dismiss and
// forget: it is costing them money each time it happens, and the explanation
// belongs with the failure.
func (p *PayoutService) onBlocked(ctx context.Context, userID string, taxYear int) {
	if strings.TrimSpace(userID) == "" {
		return
	}

	// Recorded before the re-arm only to learn whether this is the first
	// refusal of the year. The modal and push come back on every refusal; the
	// email goes once, because an inbox is not a place for a message per QR
	// scan.
	firstRefusal, err := p.appDb.RecordW9TierReached(ctx, userID, taxYear, db.W9TierBlocked)
	if err != nil && p.logger != nil {
		p.logger.Logf("w9: could not record the blocked tier for %s: %s", userID, err)
	}
	if err := p.appDb.RearmW9BlockedTier(ctx, userID, taxYear); err != nil && p.logger != nil {
		p.logger.Logf("w9: could not re-arm the blocked notice for %s: %s", userID, err)
	}
	if _, err := p.EnsureW9Request(ctx, userID, taxYear); err != nil && p.logger != nil {
		p.logger.Logf("w9: could not prepare a form for blocked user %s: %s", userID, err)
	}
	if p.notify != nil {
		p.notify.pushW9Tier(ctx, userID, taxYear, db.W9TierBlocked)
		if firstRefusal {
			p.notify.emailW9TierAsync(userID, taxYear, db.W9TierBlocked)
		}
	}
}

// onPayoutAfterTINMismatch brings the corrected-W-9 prompt back, once, for
// somebody being paid after a failed TIN match who has put the prompt away.
//
// A tier prompt is news once, so earning more never brought it back, and a
// rejection from before onW9TINMismatch existed never armed it at all. Being
// paid is when they are looking at the app. Once, because a volunteer can be
// paid many times a week and the bell entry stays either way.
//
// No form and no email: StartW9 makes the fresh form if they tap through. Past
// the self-serve limit the answer is support, which has its own message. Nothing
// here may affect the payout, so failures are only logged.
func (p *PayoutService) onPayoutAfterTINMismatch(ctx context.Context, userID string, taxYear int) {
	if strings.TrimSpace(userID) == "" || p.notify == nil {
		return
	}
	logErr := func(err error) {
		if p.logger != nil {
			p.logger.Logf("w9: correction prompt for %s: %s", userID, err)
		}
	}

	filing, err := p.appDb.GetW9Filing(ctx, userID, taxYear)
	if err != nil {
		logErr(err)
		return
	}
	if filing == nil || db.W9StatusClears(filing.Status) ||
		filing.TINMismatchCount < 1 || filing.TINMismatchCount >= w9SelfServeMismatchLimit {
		return
	}

	// Still waiting to be seen, so there is nothing to bring back, and the one
	// showing is not spent.
	outstanding, err := p.appDb.GetOutstandingW9Tier(ctx, userID, taxYear)
	if err != nil {
		logErr(err)
		return
	}
	if outstanding != nil && outstanding.AcknowledgedAt == nil {
		return
	}

	shown, err := p.appDb.HasW9CorrectionPrompt(ctx, userID, taxYear)
	if err != nil {
		logErr(err)
		return
	}
	if shown {
		return
	}

	// Armed before it is marked: failing between the two shows it again on the
	// next payout, where the other order would never show it at all.
	if _, err := p.notify.armW9Prompt(ctx, userID, taxYear); err != nil {
		logErr(err)
		return
	}
	if _, err := p.appDb.RecordW9TierReached(ctx, userID, taxYear, db.W9TierCorrectionPrompt); err != nil {
		logErr(err)
	}
}

// onEscrowed runs after money has been held.
//
// Deliberately outside the payout transaction: asking a vendor for a form and
// pushing to a phone are both slow and both allowed to fail. Neither may hold a
// database lock, and neither may undo the hold — the money is already correctly
// withheld whether or not the person is successfully told about it.
func (p *PayoutService) onEscrowed(ctx context.Context, userID string, taxYear int, amount *big.Int) {
	if strings.TrimSpace(userID) == "" {
		return
	}

	// The crossing is a tier like the two warnings before it, and the modal
	// explaining it reads stored state. Without this row GetOutstandingW9Tier
	// keeps answering with the warning tier, so somebody whose money is
	// actually being held is shown "you are approaching the limit" — the one
	// tier whose whole point is that the money has already stopped.
	firstHold, err := p.appDb.RecordW9TierReached(ctx, userID, taxYear, db.W9TierEscrowed)
	if err != nil && p.logger != nil {
		p.logger.Logf("w9: could not record the escrow tier for %s: %s", userID, err)
	}

	if _, err := p.EnsureW9Request(ctx, userID, taxYear); err != nil && p.logger != nil {
		// Not fatal. The person can still start the form from the app, and the
		// sweeper retries.
		p.logger.Logf("w9: could not prepare a form for %s: %s", userID, err)
	}

	if p.notify != nil {
		p.notify.pushW9EscrowHeld(ctx, userID, taxYear)
		if firstHold {
			p.notify.emailW9TierAsync(userID, taxYear, db.W9TierEscrowed)
		}
	}
}

// ensureTaxPayee returns the person's vendor payee id, creating it the first
// time, along with the contact email the form request carries.
func (p *PayoutService) ensureTaxPayee(ctx context.Context, userID string) (string, string, error) {
	email, _ := p.appDb.GetUserContactEmail(ctx, userID)
	contactEmail := ""
	if email != nil {
		contactEmail = *email
	}

	payeeID, err := p.appDb.GetTaxPayeeID(ctx, userID)
	if err != nil {
		return "", "", err
	}
	if payeeID == "" {
		payee, err := p.provider.EnsurePayee(ctx, w9provider.PayeeInput{UserID: userID, Email: contactEmail})
		if err != nil {
			return "", "", err
		}
		payeeID = payee.ProviderPayeeID
		if err := p.appDb.UpsertTaxPayee(ctx, userID, p.provider.Name(), payeeID); err != nil {
			return "", "", err
		}
	}
	return payeeID, contactEmail, nil
}

// ReissueInvalidW9Request gives somebody whose W-9 failed the TIN match a new,
// blank form to file a corrected one.
//
// EnsureW9Request deliberately reuses a filing's existing link, which is right
// for a form still in progress and wrong for one that was rejected: it would
// send the person back to the form they already submitted, which cannot be
// submitted again. This makes a new request instead.
//
// A new request is a new TaxBandits credit, so it is made in three places
// only: once automatically on a first failed TIN match (onW9TINMismatch), when
// the person taps to fill in their W-9 (StartW9), and when an admin sends or
// re-sends the request. The payout path and the admin send pre-check keep
// calling EnsureW9Request, so a payout never mints a form. For any filing that
// is not invalid this is exactly EnsureW9Request.
func (p *PayoutService) ReissueInvalidW9Request(ctx context.Context, userID string, taxYear int) (*structs.W9Filing, error) {
	if p.provider == nil {
		return nil, w9provider.ErrProviderDisabled
	}
	filing, err := p.appDb.GetW9Filing(ctx, userID, taxYear)
	if err != nil {
		return nil, err
	}
	if filing == nil || filing.Status != db.W9StatusInvalid {
		return p.EnsureW9Request(ctx, userID, taxYear)
	}

	payeeID, contactEmail, err := p.ensureTaxPayee(ctx, userID)
	if err != nil {
		return nil, err
	}
	created, err := p.provider.CreateW9Request(ctx, w9provider.W9RequestInput{
		UserID:          userID,
		ProviderPayeeID: payeeID,
		TaxYear:         taxYear,
		Email:           contactEmail,
		ReturnURL:       w9ReturnURL(),
	})
	if err != nil {
		return nil, err
	}
	changed, err := p.appDb.ReissueW9ProviderRequest(ctx, userID, taxYear, p.provider.Name(),
		created.ProviderRequestID, created.FormURL, timePtr(created.FormURLExpiresAt))
	if err != nil {
		return nil, err
	}
	if !changed && p.logger != nil {
		// The filing stopped being invalid between the read and the write:
		// another tap or an admin got there first. The form just made is
		// orphaned, which costs one credit; the filing keeps the other one.
		p.logger.Logf("w9: reissued form %s for %s was not needed; the filing had already moved on", created.ProviderRequestID, userID)
	}
	if p.logger != nil && changed {
		p.logger.Logf("w9: issued a fresh form to %s after a failed TIN match", userID)
	}
	return p.appDb.GetW9Filing(ctx, userID, taxYear)
}

// EnsureW9Request makes sure this person has somewhere to go and fill the form
// in, creating the vendor payee and request the first time.
func (p *PayoutService) EnsureW9Request(ctx context.Context, userID string, taxYear int) (*structs.W9Filing, error) {
	if p.provider == nil {
		return nil, w9provider.ErrProviderDisabled
	}

	filing, err := p.appDb.GetW9Filing(ctx, userID, taxYear)
	if err != nil {
		return nil, err
	}
	if filing != nil && db.W9StatusClears(filing.Status) {
		return filing, nil
	}

	payeeID, contactEmail, err := p.ensureTaxPayee(ctx, userID)
	if err != nil {
		return nil, err
	}

	// A stored link may have expired, so an existing request is re-linked rather
	// than replayed. Somebody tapping "complete your tax form" three days later
	// must not land on a dead page.
	if filing != nil && filing.ProviderRequestID != "" {
		refreshed, err := p.provider.HostedFormURL(ctx, filing.ProviderRequestID, w9provider.W9RequestInput{
			UserID:          userID,
			ProviderPayeeID: payeeID,
			TaxYear:         taxYear,
			Email:           contactEmail,
			ReturnURL:       w9ReturnURL(),
			ExistingFormURL: filing.FormURL,
		})
		if err != nil {
			return filing, err
		}
		if err := p.appDb.SaveW9ProviderRequest(ctx, userID, taxYear, p.provider.Name(),
			refreshed.ProviderRequestID, refreshed.FormURL, timePtr(refreshed.FormURLExpiresAt)); err != nil {
			return nil, err
		}
		return p.appDb.GetW9Filing(ctx, userID, taxYear)
	}

	created, err := p.provider.CreateW9Request(ctx, w9provider.W9RequestInput{
		UserID:          userID,
		ProviderPayeeID: payeeID,
		TaxYear:         taxYear,
		Email:           contactEmail,
		ReturnURL:       w9ReturnURL(),
	})
	if err != nil {
		return nil, err
	}
	if err := p.appDb.SaveW9ProviderRequest(ctx, userID, taxYear, p.provider.Name(),
		created.ProviderRequestID, created.FormURL, timePtr(created.FormURLExpiresAt)); err != nil {
		return nil, err
	}
	return p.appDb.GetW9Filing(ctx, userID, taxYear)
}

// w9ReturnURL is where the vendor sends someone once they submit.
//
// Deliberately a web page and NOT the app's URL scheme, which is what this used
// to be. A scheme here does not return somebody to the app so much as ambush
// it: iOS switches over to handle sfluv://, which dismisses the browser as a
// side effect — so it looks like it worked — and the app receives a navigation
// intent in the middle of the filing flow, before the status it is waiting on
// has arrived. That is what stopped the confirmation appearing, and the real
// vendor would have reproduced it on day one.
//
// The app closes the sheet itself, when the backend confirms the filing
// actually cleared. So this only has to be somewhere harmless to land for the
// second or two in between.
func w9ReturnURL() string {
	if raw := strings.TrimSpace(envString("W9_RETURN_URL", "")); raw != "" {
		return raw
	}
	base := strings.TrimSpace(envString("PUBLIC_BACKEND_URL", ""))
	if base == "" {
		base = strings.TrimSpace(envString("NEXT_PUBLIC_BACKEND_URL", ""))
	}
	if base == "" {
		// Nowhere safe to send them. Empty means the vendor shows its own
		// confirmation, which is a worse page but not a broken flow — and far
		// better than a scheme that disrupts the app.
		return ""
	}
	return strings.TrimSuffix(base, "/") + "/w9/complete"
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// ReleaseEscrowForUserYear pays out everything being held for a person, for the
// year and any before it, and puts the bounties refused in the meantime back in
// line.
//
// Reached from four directions — a vendor webhook, the poller, an admin
// override, and boot-time repair — so it must be safe to call repeatedly. It is:
// claiming rows is a state transition, and a second caller finds nothing left
// to claim.
func (p *PayoutService) ReleaseEscrowForUserYear(ctx context.Context, userID string, taxYear int) (released int, backPayRequested int64, err error) {
	ctx, end, ok := p.begin(ctx)
	if !ok {
		// Still held, and the process taking over releases it.
		return 0, 0, ErrPayoutsStopping
	}
	defer end()

	claimed, err := p.appDb.ClaimEscrowedPayoutsForRelease(ctx, userID, taxYear,
		[]string{db.PayoutStateEscrowed})
	if err != nil {
		return 0, 0, err
	}

	var releasedTotal = big.NewInt(0)
	for _, row := range claimed {
		if amount, ok := p.releaseClaimedPayout(ctx, row); ok {
			releasedTotal.Add(releasedTotal, amount)
			released++
		}
	}

	// The warnings existed to get the form filed. It is filed, so they go —
	// leaving them would mean a modal asking for something already done.
	if err := p.appDb.ClearW9TierNotices(ctx, userID, taxYear); err != nil && p.logger != nil {
		p.logger.Logf("w9: released escrow for %s but could not clear their tier notices: %s", userID, err)
	}

	if p.notify != nil && released > 0 {
		p.notify.pushW9EscrowReleased(ctx, userID, taxYear, releasedTotal, 0)
	}
	p.requeueRefusedBounties(ctx, userID)
	return released, 0, nil
}

// releaseClaimedPayout sends one held payout. ok is false when it did not
// certainly go out, whatever the reason.
func (p *PayoutService) releaseClaimedPayout(ctx context.Context, row *structs.PayoutLedgerRow) (amount *big.Int, ok bool) {
	logf := func(format string, args ...any) {
		if p.logger != nil {
			p.logger.Logf(format, args...)
		}
	}

	amount, readable := new(big.Int).SetString(row.AmountBase, 10)
	txHash, transferErr := "", error(nil)
	if !readable || amount.Sign() <= 0 {
		transferErr = fmt.Errorf("unreadable amount %q", row.AmountBase)
	} else {
		txHash, transferErr = p.transfer(ctx, row.ID, row.RecipientAddress, amount)
	}

	ctx, cancel := bookkeepingContext(ctx)
	defer cancel()

	if transferErr != nil && !bot.ShouldRevertRedemption(transferErr) {
		// Submitted, outcome unknown. Back in escrow the next pass would send it
		// again, and the first may still land. The confirmation sweep asks the
		// chain, then marks it paid or returns it to escrow.
		if err := p.appDb.MarkReleaseUnconfirmed(ctx, row.ID, transferErr.Error()); err != nil {
			logf("w9: the release of payout %d is unconfirmed and could not be marked so: %s", row.ID, err)
		}
		logf("w9: payout %d for %s was released but not confirmed: %s", row.ID, row.UserID, transferErr)
		return nil, false
	}
	if transferErr != nil {
		// Nothing went out. Insufficient faucet balance is the expected failure
		// here. The row goes back to escrow and the next sweep retries it; the
		// money is never lost, only delayed.
		if err := p.appDb.ReturnPayoutToEscrow(ctx, row.ID, transferErr.Error()); err != nil {
			logf("w9: payout %d could not be returned to escrow: %s", row.ID, err)
		}
		logf("w9: could not release payout %d for %s: %s", row.ID, row.UserID, transferErr)
		return nil, false
	}

	if err := p.appDb.MarkPayoutPaid(ctx, row.ID, txHash, time.Now().UTC().Year()); err != nil {
		// Out, and not recorded as out. It stays 'releasing' with its operation
		// written down, which is what the confirmation sweep settles it from.
		logf("w9: payout %d was released as %s but could not be marked paid: %s", row.ID, txHash, err)
		return nil, false
	}
	p.settleSource(ctx, row)
	return amount, true
}

// requeueRefusedBounties puts the bounties refused while a form was owed back in
// line to be paid.
//
// A refused redemption code is presented again by the person holding it. A
// bounty has nobody to do that, and its payout loop leaves it alone once it has
// failed, so without this it waited for the improver to find the retry button.
func (p *PayoutService) requeueRefusedBounties(ctx context.Context, userID string) {
	if p.notify == nil {
		return
	}
	refused, err := p.appDb.ListRefusedWorkflowPayouts(ctx, userID)
	if err != nil {
		if p.logger != nil {
			p.logger.Logf("w9: could not look for refused bounties: %s", err)
		}
		return
	}
	for _, row := range refused {
		if err := p.notify.requeueWorkflowPayout(ctx, row); err != nil && p.logger != nil {
			p.logger.Logf("w9: could not put refused payout %d back in line: %s", row.ID, err)
		}
	}
}

// settleSource closes the record the payout came from, now that the money has
// actually moved. A workflow step is only paid out once its transfer lands, not
// when it was first attempted.
func (p *PayoutService) settleSource(ctx context.Context, row *structs.PayoutLedgerRow) {
	if p.notify == nil {
		return
	}
	switch row.Source {
	case db.PayoutSourceWorkflowStep, db.PayoutSourceWorkflowManager:
		if err := p.notify.settleWorkflowPayoutFromLedger(ctx, row); err != nil && p.logger != nil {
			p.logger.Logf("w9: released payout %d but could not settle its workflow: %s", row.ID, err)
		}
	}
	// Redemption codes were consumed at scan time, so there is nothing further
	// to settle for them.
}

// RunW9Maintenance is the periodic pass: ask the vendor about outstanding
// filings, release anything that has been completed, expire stale holds, and
// nudge people who still owe a form.
//
// Polling rather than trusting webhooks alone is deliberate. A single dropped
// delivery would otherwise hold someone's money indefinitely.
func (p *PayoutService) RunW9Maintenance(ctx context.Context) {
	p.pollProviderFilings(ctx)
	p.repairCompletedFilings(ctx)
	p.sendEscrowReminders(ctx)
}

func (p *PayoutService) pollProviderFilings(ctx context.Context) {
	if p.provider == nil {
		return
	}
	filings, err := p.appDb.ListW9FilingsAwaitingProvider(ctx, 100, p.pollCutoff())
	if err != nil {
		if p.logger != nil {
			p.logger.Logf("w9: could not list filings awaiting the provider: %s", err)
		}
		return
	}

	for _, filing := range filings {
		if err := p.SyncFilingFromProvider(ctx, filing); err != nil && p.logger != nil {
			p.logger.Logf("w9: could not sync filing %s: %s", filing.ProviderRequestID, err)
		}
		// Stamped whether or not the read succeeded. A provider that is down
		// should not have every filing pile onto the next sweep the moment it
		// recovers; they will come round again on the normal cadence.
		if err := p.appDb.MarkW9FilingPolled(ctx, filing.ID); err != nil && p.logger != nil {
			p.logger.Logf("w9: could not stamp filing %d as polled: %s", filing.ID, err)
		}
	}
}

// webhookBackoff is how long a filing rests between sweeps once callbacks are
// carrying the news.
const webhookBackoff = time.Hour

// pollCutoff decides how stale a filing must be before the sweep asks again.
//
// Nil — meaning ask about everything, every pass — when the provider does not
// sign callbacks, because then polling is not a backstop, it is the only way we
// will ever hear. Track1099 publishes no callbacks at all, and a provider with
// no credentials configured cannot verify one, so both keep the old behaviour.
//
// Where callbacks do arrive, an outstanding filing is re-read hourly rather
// than every five minutes. That is the difference between ~288 vendor calls a
// day per unfilled form and ~24, and it costs nothing in latency: the callback
// already released the money, and this only exists for a delivery lost past all
// nine of their retries.
func (p *PayoutService) pollCutoff() *time.Time {
	if _, ok := p.provider.(w9provider.WebhookVerifier); !ok {
		return nil
	}
	cutoff := time.Now().Add(-webhookBackoff)
	return &cutoff
}

// SyncFilingFromProvider reads one filing's authoritative status and applies it.
//
// The single place a provider status turns into money moving, shared by the
// sweeper and the webhook receiver. The webhook could act on its own payload —
// it is signed, so it is not a spoofing risk — but re-reading keeps exactly one
// path that interprets a vendor status, rather than a second one that only runs
// on callbacks and is therefore the one nobody tests.
//
// Idempotent, which is what makes it safe to call from a delivery that will be
// retried up to nine times: MarkW9FilingCompleted and RecordTINMatch each
// report whether they changed anything, and the work behind them only runs when
// they did. A duplicate callback costs one API read.
func (p *PayoutService) SyncFilingFromProvider(ctx context.Context, filing *structs.W9Filing) error {
	if p.provider == nil || filing == nil {
		return nil
	}

	status, err := p.provider.GetW9Status(ctx, filing.ProviderRequestID)
	if err != nil {
		return err
	}

	{
		// Completion is the signature, and nothing else. The TIN match resolves
		// separately and can take a day; waiting on it would hold somebody's
		// money long after they had done everything asked of them.
		if status.Status == w9provider.StatusCompleted {
			changed, err := p.appDb.MarkW9FilingCompleted(ctx, filing.UserID, filing.TaxYear, status.TINType, status.Status)
			if err == nil && changed {
				if _, _, relErr := p.ReleaseEscrowForUserYear(ctx, filing.UserID, filing.TaxYear); relErr != nil && p.logger != nil {
					p.logger.Logf("w9: could not release escrow for %s after polling: %s", filing.UserID, relErr)
				}
			}
		}

		// Recorded whenever it lands, including long after release — which is
		// why completed filings stay in the poll set until it resolves. A
		// rejection marks the filing invalid so it stops clearing the NEXT
		// payout; it never reaches back for money already sent.
		if status.TINMatch != "" && status.TINMatch != w9provider.TINMatchPending {
			recorded, err := p.appDb.RecordTINMatch(ctx, filing.UserID, filing.TaxYear, status.TINMatch)
			if err != nil && p.logger != nil {
				p.logger.Logf("w9: could not record the tin match for %s: %s", filing.UserID, err)
			}
			if recorded && status.TINMatch == w9provider.TINMatchRejected && p.notify != nil {
				// They need to file again, and they need to know before the next
				// reward is held rather than after. What they are told depends on
				// whether this is the first failure; see onW9TINMismatch.
				p.notify.onW9TINMismatch(ctx, filing.UserID, filing.TaxYear)
			}
		}
	}
	return nil
}

// repairCompletedFilings catches the case where a filing completed but its
// escrow did not release — a crash mid-release, or a webhook that arrived while
// the transfer was failing.
func (p *PayoutService) repairCompletedFilings(ctx context.Context) {
	stuck, err := p.appDb.ListUsersWithHeldMoneyAndClearedFilings(ctx)
	if err != nil {
		if p.logger != nil {
			p.logger.Logf("w9: could not look for unreleased escrow: %s", err)
		}
		return
	}
	for _, entry := range stuck {
		if _, _, err := p.ReleaseEscrowForUserYear(ctx, entry.UserID, entry.TaxYear); err != nil && p.logger != nil {
			p.logger.Logf("w9: repair pass could not release escrow for %s: %s", entry.UserID, err)
		}
	}
}

// sendEscrowReminders nudges people who still owe a form, including one warning
// before the automatic window closes. The warning matters more than the
// reminders: crossing that line turns a self-service release into a manual one.
func (p *PayoutService) sendEscrowReminders(ctx context.Context) {
	if p.notify == nil {
		return
	}
	holders, err := p.appDb.ListUsersWithOpenEscrow(ctx)
	if err != nil {
		if p.logger != nil {
			p.logger.Logf("w9: could not list people with held money: %s", err)
		}
		return
	}

	window := escrowWindow()
	for _, holder := range holders {
		if holder.OldestEscrowedAt == nil {
			continue
		}
		age := time.Since(*holder.OldestEscrowedAt)
		seq := escrowReminderSequence(age, window)
		if seq == 0 {
			continue
		}
		ok, err := p.appDb.ShouldSendEscrowReminder(ctx, holder.UserID, holder.TaxYear, seq)
		if err != nil || !ok {
			continue
		}
		p.notify.pushW9Reminder(ctx, holder.UserID, holder.TaxYear, seq, window-age)
	}
}

// escrowReminderSequence maps how long money has been held to which nudge is
// due. Sequence 1 is the pre-expiry warning; later ones are periodic.
func escrowReminderSequence(age time.Duration, window time.Duration) int {
	switch {
	case age >= window:
		// Past the window: remind about once a fortnight, forever, because the
		// money is still owed.
		return 100 + int(age/(14*24*time.Hour))
	case age >= window-48*time.Hour:
		return 1
	default:
		return 0
	}
}

// settleWorkflowPayoutFromLedger closes a workflow step or manager bounty once
// its money has actually landed.
//
// Escrow separates "earned" from "paid" for the first time in this codebase. A
// step whose bounty is being held must not be marked paid_out — it would read
// as settled to the improver and to the sweeper, which would then stop
// retrying. So settlement waits here, for the transfer.
//
// source_ref carries the identifiers: "<workflowId>:<stepId>" for a step,
// "<workflowId>" for a manager bounty.
func (a *AppService) settleWorkflowPayoutFromLedger(ctx context.Context, row *structs.PayoutLedgerRow) error {
	parts := strings.Split(row.SourceRef, ":")
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		return fmt.Errorf("workflow payout %d has no workflow reference", row.ID)
	}
	workflowID := parts[0]

	switch row.Source {
	case db.PayoutSourceWorkflowStep:
		if len(parts) < 2 {
			return fmt.Errorf("workflow step payout %d has no step reference", row.ID)
		}
		if _, err := a.db.MarkWorkflowStepPaidOut(ctx, workflowID, parts[1]); err != nil {
			return err
		}
	case db.PayoutSourceWorkflowManager:
		if _, err := a.db.MarkWorkflowManagerPaidOut(ctx, workflowID); err != nil {
			return err
		}
	default:
		return nil
	}

	if _, err := a.db.FinalizeWorkflowPaidOutIfSettled(ctx, workflowID); err != nil {
		return err
	}
	return nil
}
