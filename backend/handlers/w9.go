package handlers

import (
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
	"github.com/go-chi/chi/v5"
)

// GetW9Status is what the escrow panel reads: whether a form is owed, how much
// is waiting on it, and how long the automatic window has left.
func (a *AppService) GetW9Status(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	response, err := a.buildW9Status(r, *userDid)
	if err != nil {
		a.logger.Logf("error building w9 status for %s: %s", *userDid, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func (a *AppService) buildW9Status(r *http.Request, userID string) (*structs.W9StatusResponse, error) {
	ctx := r.Context()
	taxYear := time.Now().UTC().Year()

	filing, err := a.db.GetW9Filing(ctx, userID, taxYear)
	if err != nil {
		return nil, err
	}
	escrowed, escrowedCount, backPay, backPayCount, err := a.db.SumUserEscrowAndBackPay(ctx, userID, taxYear)
	if err != nil {
		return nil, err
	}
	earned, err := a.db.SumUserEarnedForYear(ctx, userID, taxYear)
	if err != nil {
		return nil, err
	}

	status := db.W9StatusNotStarted
	if filing != nil {
		status = filing.Status
	}

	response := &structs.W9StatusResponse{
		TaxYear:        taxYear,
		FilingStatus:   status,
		Cleared:        db.W9StatusClears(status),
		ThresholdSfluv: formatSfluvBase(w9ThresholdBase()),
		EarnedSfluv:    formatSfluvBase(earned),
		ThresholdBase:  w9ThresholdBase().String(),
		EarnedBase:     earned.String(),
		EscrowedSfluv:  formatSfluvBase(escrowed),
		EscrowedCount:  escrowedCount,
		BackPaySfluv:   formatSfluvBase(backPay),
		BackPayCount:   backPayCount,
		Items:          []structs.W9DayItem{},
	}
	// Required means "we are holding money on this", not merely "past the
	// threshold" — that is the thing a person can act on.
	response.Required = !response.Cleared && (escrowedCount > 0 || backPayCount > 0)

	// The outstanding tier drives the modal. A cleared filing has none by
	// definition — the notices are deleted when it clears — but the guard keeps
	// a stale row from resurrecting a warning somebody has already answered.
	if !response.Cleared {
		if outstanding, err := a.db.GetOutstandingW9Tier(ctx, userID, taxYear); err == nil && outstanding != nil {
			response.Tier = outstanding.Tier
			response.TierAcknowledged = outstanding.AcknowledgedAt != nil
			response.Blocked = outstanding.Tier == db.W9TierBlocked
		}
		if requested, err := a.db.HasW9AdminRequest(ctx, userID, taxYear); err == nil {
			response.AdminRequested = requested
		}
	}

	// A rejected filing's link is the form that failed, so it is never handed
	// out. After a first failure the fresh form is normally already there (see
	// onW9TINMismatch), and if not StartW9 makes it; after that it is support.
	// Correction stays flagged on the fresh form until it clears, so the app
	// keeps saying "corrected" rather than reverting to the plain prompt.
	if filing != nil && !response.Cleared {
		response.TINMismatchCount = filing.TINMismatchCount
		invalid := filing.Status == db.W9StatusInvalid
		response.SupportNeeded = invalid && filing.TINMismatchCount >= w9SelfServeMismatchLimit
		response.CorrectionNeeded = !response.SupportNeeded && filing.TINMismatchCount > 0
		if !invalid {
			response.FormURL = filing.FormURL
			response.FormURLExpiresAt = filing.FormURLExpiresAt
		}
	}

	rows, err := a.db.ListPayoutsForUserYear(ctx, userID, taxYear,
		[]string{db.PayoutStateEscrowed, db.PayoutStateExpired, db.PayoutStateBackPayRequested})
	if err != nil {
		return nil, err
	}
	window := escrowWindow()
	for _, row := range rows {
		amount, _ := new(big.Int).SetString(row.AmountBase, 10)
		item := structs.W9DayItem{
			Source:      row.Source,
			SourceLabel: payoutSourceLabel(row.Source),
			AmountSfluv: formatSfluvBase(amount),
			State:       row.State,
			EscrowedAt:  row.EscrowedAt,
		}
		if row.State == db.PayoutStateEscrowed && row.EscrowedAt != nil {
			expires := row.EscrowedAt.Add(window)
			item.ExpiresAt = &expires
			if response.EscrowExpiresAt == nil || expires.Before(*response.EscrowExpiresAt) {
				response.EscrowExpiresAt = &expires
			}
		}
		response.Items = append(response.Items, item)
	}

	return response, nil
}

// payoutSourceLabel turns an internal source into something worth reading on a
// phone.
func payoutSourceLabel(source string) string {
	switch source {
	case db.PayoutSourceRedemptionCode:
		return "Volunteer reward"
	case db.PayoutSourceWorkflowStep:
		return "Project bounty"
	case db.PayoutSourceWorkflowManager:
		return "Project management bounty"
	case db.PayoutSourceAdminManual:
		return "Payment from SFLuv"
	case db.PayoutSourceEventSurvey:
		return "Survey reward"
	default:
		return "Reward"
	}
}

// StartW9 hands back a link to the form, creating the vendor request if this is
// the first time. Called when someone taps "complete your tax form".
//
// After a failed TIN match the fresh form is normally made at once (see
// onW9TINMismatch); if that failed, this makes it. The rejected form is never
// reopened. Past w9SelfServeMismatchLimit failures it refuses and points them
// at support instead.
func (a *AppService) StartW9(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if a.payouts == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	taxYear := time.Now().UTC().Year()
	current, err := a.db.GetW9Filing(r.Context(), *userDid, taxYear)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if current != nil && current.Status == db.W9StatusInvalid && current.TINMismatchCount >= w9SelfServeMismatchLimit {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte("We couldn't verify your W-9 with the IRS. Please contact us at " + w9SupportPage + " and we'll help sort it out."))
		return
	}
	filing, err := a.payouts.ReissueInvalidW9Request(r.Context(), *userDid, taxYear)
	if err != nil {
		a.logger.Logf("error starting a w9 for %s: %s", *userDid, err)
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("The tax form service is unavailable right now. Please try again shortly."))
		return
	}
	if filing == nil || strings.TrimSpace(filing.FormURL) == "" {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("No tax form is available right now. Please try again shortly."))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"form_url":            filing.FormURL,
		"form_url_expires_at": filing.FormURLExpiresAt,
		"tax_year":            taxYear,
	})
}

// The webhook receiver that used to live here is gone.
//
// Track1099 publishes no webhook, callback or notification — verified against
// its docs and every changelog entry from 0.1.0 to 0.7.0 — so nothing would
// ever have called it. It also invented a signature header and an HMAC scheme
// to validate deliveries that cannot arrive.
//
// That is a fact about Track1099 and does not generalise. TaxBandits, which
// this is moving to, does send a Form W-9 Status Change callback, and signs it:
// base64(HMAC-SHA256(ClientId + "\n" + TimeStamp, ClientSecret)) in a
// `Signature` header. A receiver belongs here again once that provider is live
// — see TAXBANDITS-BUILD-PLAN.md §4.
//
// Until then completion is discovered by the sweeper polling GetW9Status; see
// PayoutService.pollProviderFilings.

// AttributeUnlinkedPayoutsForUser claims past payouts made to an address before
// it was linked to an account.
//
// Redemption is unauthenticated, so a QR can be scanned to an unknown address
// and the money goes out ungated — there is nobody to ask for a form. Without
// this, doing that and linking the wallet afterwards would be a permanent way
// around the threshold.
func (a *AppService) AttributeUnlinkedPayoutsForUser(r *http.Request, userID string) {
	wallets, err := a.db.GetWalletsByUser(r.Context(), userID)
	if err != nil || len(wallets) == 0 {
		return
	}
	addresses := make([]string, 0, len(wallets)*2)
	for _, wallet := range wallets {
		if wallet == nil {
			continue
		}
		if wallet.SmartAddress != nil {
			addresses = append(addresses, *wallet.SmartAddress)
		}
		addresses = append(addresses, wallet.EoaAddress)
	}
	if claimed, err := a.db.AttributeUnlinkedPayouts(r.Context(), userID, addresses); err == nil && claimed > 0 {
		a.logger.Logf("w9: attributed %d previously unlinked payouts to %s", claimed, userID)
	}
}

func w9AdminTaxYear(r *http.Request) int {
	if raw := strings.TrimSpace(r.URL.Query().Get("year")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 2000 {
			return parsed
		}
	}
	return time.Now().UTC().Year()
}

// chiParam reads a path parameter, decoded.
//
// chi matches routes against the raw, still-encoded path whenever a request has
// one, so chi.URLParam hands back `did%3Aprivy%3A…` for a Privy DID that a
// client encoded into the path. The admin panel's W-9 card does exactly that,
// so every lookup missed: the card read "Not started" and "Earned 0" for
// everyone, and its send button answered 404 because no user has that id.
// userIdParam (path_params.go) fixed the same thing for the chat routes; this
// fixes it for every handler that reads its parameters through here.
func chiParam(r *http.Request, name string) string {
	raw := chi.URLParam(r, name)
	if decoded, err := url.PathUnescape(raw); err == nil {
		raw = decoded
	}
	return strings.TrimSpace(raw)
}

// AcknowledgeW9Tier records that someone dismissed a tier's modal.
//
// For the first three tiers that is the end of it. The blocked modal is
// re-armed by the next refused payout, so dismissing it buys quiet rather than
// silence — being unable to receive money is not a state somebody should be
// able to put away and forget.
func (a *AppService) AcknowledgeW9Tier(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	tier := chiParam(r, "tier")
	if db.W9TierSeverity(tier) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("unknown tier"))
		return
	}

	if err := a.db.AcknowledgeW9Tier(r.Context(), *userDid, time.Now().UTC().Year(), tier); err != nil {
		a.logger.Logf("error acknowledging w9 tier %s for %s: %s", tier, *userDid, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
