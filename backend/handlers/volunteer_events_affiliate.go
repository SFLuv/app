package handlers

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
	"github.com/jackc/pgx/v5"
)

// AffiliateRequestVolunteerEvent submits an event for admin approval.
//
// Affiliates no longer create events directly (PJ's Q2 ruling): the request is
// stored as 'pending' with NO codes minted and NO faucet allocation reserved,
// because approval is what commits faucet funds. Until then the event is
// invisible to the public portal.
func (a *AppService) AffiliateRequestVolunteerEvent(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	// Every failure below answers with a reason, not a bare status. The client
	// renders whatever body it gets under the submit button, so a silent status
	// leaves the affiliate looking at a form that refused them without saying
	// why — and pressing submit again.
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("the events service is unavailable right now, please try again shortly"))
		return
	}

	org, _, err := a.db.GetOrganizationByUser(r.Context(), *userDid)
	if err != nil || org == nil {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("you must belong to an organization to request an event"))
		return
	}

	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		a.logger.Logf("error reading affiliate volunteer event request body: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("could not read the request, please try again"))
		return
	}

	var req structs.VolunteerEventCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("could not read event"))
		return
	}

	startAt, endAt, until, qrWindow, errMsg := validateVolunteerEventRequest(&req, false)
	if errMsg == "" {
		errMsg = a.validateVolunteerLocation(r.Context(), req.LocationId)
	}
	if errMsg != "" {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(errMsg))
		return
	}

	photoIds, errMsg := validateStagedPhotoIds(req.PhotoIds)
	if errMsg != "" {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(errMsg))
		return
	}

	params := &db.CreateVolunteerEventParams{
		Title:               req.Title,
		Description:         req.Description,
		Slug:                slugifyTitle(req.Title),
		Timezone:            req.Timezone,
		StartAt:             startAt,
		EndAt:               endAt,
		QRWindow:            qrWindow,
		MaxParticipants:     req.MaxParticipants,
		RewardAmount:        req.RewardAmountSfluv,
		SignupMode:          req.SignupMode,
		Visibility:          req.Visibility,
		SignupURL:           req.SignupURL,
		LocationId:          req.LocationId,
		Owner:               *userDid,
		OrganizationId:      &org.Id,
		ReviewStatus:        structs.EventReviewPending,
		MintCodes:           false,
		RecurrenceFrequency: structs.RecurrenceNone,
		StagedPhotoIds:      photoIds,
	}

	if req.Recurrence != nil {
		params.RecurrenceFrequency = req.Recurrence.Frequency
		params.RecurrenceMonthlyMode = req.Recurrence.MonthlyMode
		params.RecurrenceDayOfMonth = req.Recurrence.DayOfMonth
		params.RecurrenceWeekOfMonth = req.Recurrence.WeekOfMonth
		params.RecurrenceUntil = until

		location, err := time.LoadLocation(req.Timezone)
		if err != nil {
			location = time.UTC
		}
		weekday := int(time.Unix(startAt, 0).In(location).Weekday())
		params.RecurrenceWeekday = &weekday
	}

	id, err := a.bot.db.CreateVolunteerEvent(r.Context(), params)
	if err != nil {
		a.logger.Logf("error creating affiliate volunteer event request: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("could not save the request, please try again"))
		return
	}
	if strings.TrimSpace(id) == "" {
		// Belt and braces: a created event with no id cannot be photographed,
		// reviewed or linked to, so reporting it as a success would hand the
		// client a reference it can do nothing with.
		a.logger.Logf("affiliate volunteer event created with an empty id for org %d", org.Id)
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("the request was saved but could not be identified, please check your events list before retrying"))
		return
	}

	// Deliberately after the request is saved: it has succeeded whether or not
	// the notification does, and a failed notification must not turn a saved
	// request into an error.
	a.notifyVolunteerEventRequest(r.Context(), id, org.Name, req.Title, int64(req.RewardAmountSfluv)*int64(req.MaxParticipants), false)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"id": id, "review_status": structs.EventReviewPending})
}

// AffiliateListVolunteerEvents lists the caller's organization's events across
// every review state, so an affiliate can see their own pending requests —
// which the public list deliberately never shows.
func (a *AppService) AffiliateListVolunteerEvents(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	org, _, err := a.db.GetOrganizationByUser(r.Context(), *userDid)
	if err != nil || org == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	filter := parseVolunteerEventsFilter(r)
	rows, total, err := a.bot.db.GetOrganizationVolunteerEvents(r.Context(), org.Id, filter)
	if err != nil {
		a.logger.Logf("error listing organization volunteer events: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	eventCtx := a.bot.buildVolunteerEventContext(r, rows)
	creators := a.resolveEventCreators(r.Context(), rows)
	events := make([]*structs.VolunteerEvent, 0, len(rows))
	for _, row := range rows {
		event := a.bot.mapVolunteerEvent(row, eventCtx)
		decorateManagementFields(event, row)
		event.Creator = creators[row.Id]
		events = append(events, event)
	}
	a.decoratePendingEdits(r.Context(), events, rows)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(structs.VolunteerEventsResponse{
		Events: events, Page: filter.Page, Count: filter.Count, Total: total,
		HasMore: (filter.Page+1)*filter.Count < total,
	})
}

type volunteerEventReviewRequest struct {
	Reason string `json:"reason"`
}

// AdminApproveVolunteerEvent approves a pending affiliate request.
//
// This is the point faucet funds are committed, so it is also where the balance
// is checked: approving an event the faucet cannot cover would mint codes that
// fail at redemption, in front of volunteers standing at the event.
func (a *AppService) AdminApproveVolunteerEvent(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	eventId := strings.TrimSpace(r.PathValue("id"))
	if eventId == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	row, err := a.bot.db.GetVolunteerEventForManagement(r.Context(), eventId)
	if err != nil {
		if err == pgx.ErrNoRows {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		a.logger.Logf("error loading event %s for approval: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	required := a.volunteerEventCost(r.Context(), row)
	funded := a.volunteerFaucetCanCover(r.Context(), required)
	if !funded {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(fmt.Sprintf(
			"not enough unallocated faucet balance to approve: this event needs %d SFLUV", required,
		)))
		return
	}

	if err := a.bot.db.ApproveVolunteerEvent(r.Context(), eventId, *userDid, funded); err != nil {
		if err == db.ErrEventNotFound {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if strings.Contains(err.Error(), "not pending") {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte("event is not pending approval"))
			return
		}
		a.logger.Logf("error approving volunteer event %s: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	go a.sendVolunteerEventDecisionEmail(row.Owner, row.Title, true, "")
	a.resolveVolunteerEventAlert(r.Context(), "event_request:"+eventId, "Approved in the admin panel")

	w.WriteHeader(http.StatusNoContent)
}

// AdminReopenVolunteerEvent undoes a rejection: the event goes back to pending
// and its request alert is raised again, so it waits in the queue like any new
// request. Meant for misclicks (Dec 2026: an affiliate's wanted shift was
// rejected alongside its duplicate, and the only way back was asking the
// affiliate to propose it again).
//
// The organizer is emailed that the event is back under review, since they
// already had the "not approved" email. The admin panel's "reopen and approve"
// sends {"notify": false} and then approves, so the organizer gets only the
// approval email rather than two in a row.
func (a *AppService) AdminReopenVolunteerEvent(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	eventId := strings.TrimSpace(r.PathValue("id"))
	if eventId == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	defer r.Body.Close()
	body, _ := io.ReadAll(r.Body)
	req := struct {
		Notify *bool `json:"notify"`
	}{}
	if len(body) > 0 {
		_ = json.Unmarshal(body, &req)
	}
	notify := req.Notify == nil || *req.Notify

	if err := a.bot.db.ReopenVolunteerEvent(r.Context(), eventId); err != nil {
		if err == db.ErrEventNotFound {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte("only a rejected event can be reopened"))
			return
		}
		a.logger.Logf("error reopening volunteer event %s: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	row, err := a.bot.db.GetVolunteerEventForManagement(r.Context(), eventId)
	if err != nil || row == nil {
		a.logger.Logf("error loading reopened event %s: %v", eventId, err)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	orgName := "SFLuv"
	if row.OrganizationId != nil {
		if org, err := a.db.GetOrganizationById(r.Context(), *row.OrganizationId); err == nil && org != nil {
			orgName = org.Name
		}
	}
	a.notifyVolunteerEventRequest(r.Context(), eventId, orgName, row.Title, a.volunteerEventCost(r.Context(), row), false)

	if notify {
		go a.sendVolunteerEventReopenedEmail(row.Owner, row.Title)
	}

	w.WriteHeader(http.StatusNoContent)
}

// sendVolunteerEventReopenedEmail tells the organizer a rejected event is back
// under review.
func (a *AppService) sendVolunteerEventReopenedEmail(ownerId string, title string) {
	sender := utils.NewEmailSender()
	if sender == nil {
		return
	}

	ctx, cancel := workflowMaintenanceContext()
	defer cancel()

	user, err := a.db.GetUserById(ctx, ownerId)
	if err != nil || user == nil || user.Email == nil || strings.TrimSpace(*user.Email) == "" {
		return
	}

	subject := "Volunteer event back under review"
	heading := "Your volunteer event is back under review"
	body := fmt.Sprintf(`
<p style="font-size:14px; color:#111827;">
  <strong>%s</strong> was marked as not approved by mistake. It is back in the review queue, and you
  don't need to submit it again. You'll get another email once it's decided.
</p>`, utils.EscapeEmailHTML(title))

	html := utils.BuildStyledEmail(heading, subject, body)
	if err := sender.SendEmail(*user.Email, "Organizer", subject, html, utils.NotificationFromEmail(), "SFLuv Volunteering"); err != nil {
		a.logger.Logf("error sending volunteer event reopened email: %s", err)
	}
}

func (a *AppService) AdminRejectVolunteerEvent(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	eventId := strings.TrimSpace(r.PathValue("id"))
	if eventId == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	defer r.Body.Close()
	body, _ := io.ReadAll(r.Body)
	var req volunteerEventReviewRequest
	if len(body) > 0 {
		_ = json.Unmarshal(body, &req)
	}

	row, err := a.bot.db.GetVolunteerEventForManagement(r.Context(), eventId)
	if err != nil && err != pgx.ErrNoRows {
		a.logger.Logf("error loading event %s for rejection: %s", eventId, err)
	}

	if err := a.bot.db.RejectVolunteerEvent(r.Context(), eventId, *userDid, req.Reason); err != nil {
		if err == db.ErrEventNotFound {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		a.logger.Logf("error rejecting volunteer event %s: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	if row != nil {
		go a.sendVolunteerEventDecisionEmail(row.Owner, row.Title, false, req.Reason)
	}
	a.resolveVolunteerEventAlert(r.Context(), "event_request:"+eventId, "Rejected in the admin panel")

	w.WriteHeader(http.StatusNoContent)
}

// AdminDownloadVolunteerEventCodes serves the event's QR codes as CSV.
//
// Downloadable as soon as the codes exist, which is deliberately earlier than
// they are spendable — organizers need to print them ahead of the event, and
// the 24h redemption gate is what stops early use.
// AdminDownloadVolunteerEventCodes serves any event's QR codes as CSV.
func (a *AppService) AdminDownloadVolunteerEventCodes(w http.ResponseWriter, r *http.Request) {
	a.writeVolunteerEventCodesCSV(w, r, nil)
}

// AffiliateDownloadVolunteerEventCodes serves an affiliate's own event codes.
//
// Organizers need to print their codes ahead of the event just as admins do, so
// losing self-serve event CREATION does not mean losing access to the codes for
// an event that was approved. Scoped to the caller's organization: these codes
// are bearer tokens for faucet funds, so an affiliate must never be able to
// download another organization's — or an SFLuv-run event's — codes by id.
func (a *AppService) AffiliateDownloadVolunteerEventCodes(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	org, _, err := a.db.GetOrganizationByUser(r.Context(), *userDid)
	if err != nil || org == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	a.writeVolunteerEventCodesCSV(w, r, &org.Id)
}

// writeVolunteerEventCodesCSV emits the QR codes for an event.
//
// Downloadable as soon as the codes exist, which is deliberately earlier than
// they are spendable — organizers print ahead of the event, and the 24h
// redemption gate is what prevents early use. When requiredOrgId is non-nil the
// event must belong to that organization.
// loadVolunteerEventCodes resolves an event and its codes for a download,
// enforcing organization scope. It writes the failure response itself and
// returns ok=false when the caller should stop.
//
// Shared by the CSV and JSON downloads so the authorization can never drift
// between the two: these codes are bearer tokens for faucet funds.
func (a *AppService) loadVolunteerEventCodes(
	w http.ResponseWriter,
	r *http.Request,
	requiredOrgId *int64,
) (*db.VolunteerEventRow, []db.NumberedCode, bool) {
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return nil, nil, false
	}

	eventId := strings.TrimSpace(r.PathValue("id"))
	if eventId == "" {
		w.WriteHeader(http.StatusBadRequest)
		return nil, nil, false
	}

	row, err := a.bot.db.GetVolunteerEventForManagement(r.Context(), eventId)
	if err != nil {
		if err == pgx.ErrNoRows {
			w.WriteHeader(http.StatusNotFound)
			return nil, nil, false
		}
		a.logger.Logf("error loading event %s for code download: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return nil, nil, false
	}

	if requiredOrgId != nil {
		// 404 rather than 403: a wrong-org id should not confirm the event exists.
		if row.OrganizationId == nil || *row.OrganizationId != *requiredOrgId {
			w.WriteHeader(http.StatusNotFound)
			return nil, nil, false
		}
	}

	codes, err := a.bot.db.GetVolunteerEventCodesWithNumbers(r.Context(), eventId)
	if err != nil {
		a.logger.Logf("error loading codes for event %s: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return nil, nil, false
	}

	return row, codes, true
}

// AdminGetVolunteerEventCodes / AffiliateGetVolunteerEventCodes serve the same
// codes as JSON, for the client that renders them onto printable cards.
//
// The printed sheet is a PDF built in the browser from the card components, so
// it cannot be produced from a CSV — it needs the ids and their numbers as
// data. Same shape as the legacy /events/{id} codes endpoint the original card
// export already consumed.
func (a *AppService) AdminGetVolunteerEventCodes(w http.ResponseWriter, r *http.Request) {
	a.writeVolunteerEventCodesJSON(w, r, nil)
}

func (a *AppService) AffiliateGetVolunteerEventCodes(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	org, _, err := a.db.GetOrganizationByUser(r.Context(), *userDid)
	if err != nil || org == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	a.writeVolunteerEventCodesJSON(w, r, &org.Id)
}

func (a *AppService) writeVolunteerEventCodesJSON(w http.ResponseWriter, r *http.Request, requiredOrgId *int64) {
	_, codes, ok := a.loadVolunteerEventCodes(w, r, requiredOrgId)
	if !ok {
		return
	}

	type codeEntry struct {
		Id     string `json:"id"`
		Number int    `json:"number"`
	}
	entries := make([]codeEntry, 0, len(codes))
	for _, code := range codes {
		entries = append(entries, codeEntry{Id: code.Id, Number: code.Number})
	}

	writeJSON(w, http.StatusOK, entries)
}

func (a *AppService) writeVolunteerEventCodesCSV(w http.ResponseWriter, r *http.Request, requiredOrgId *int64) {
	row, codes, ok := a.loadVolunteerEventCodes(w, r, requiredOrgId)
	if !ok {
		return
	}

	appBase := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/")

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-qr-codes.csv"`, slugifyTitle(row.Title)))
	w.WriteHeader(http.StatusOK)

	writer := csv.NewWriter(w)
	defer writer.Flush()

	_ = writer.Write([]string{"label", "code", "redeem_url", "event", "amount_sfluv", "live_at"})

	liveAt := ""
	if row.QRLiveAt != nil {
		liveAt = rfc3339(*row.QRLiveAt)
	}
	for _, code := range codes {
		// Same redeem link format the mobile scanner and deep links already
		// parse — no second redemption path.
		redeemURL := fmt.Sprintf("%s/faucet/redeem?code=%s", appBase, code.Id)
		// Matches the label printed on the QR sheet — number first — so a
		// returned or damaged card can be traced back to its row here.
		label := fmt.Sprintf("#%d %s", code.Number, row.Title)
		_ = writer.Write([]string{label, code.Id, redeemURL, row.Title, fmt.Sprintf("%d", row.Amount), liveAt})
	}
}

// notifyVolunteerEventRequest puts an affiliate's event request, or a change
// to one, in the hub. Keyed by the event, so a second edit while the first is
// waiting refreshes it rather than asking twice; deciding it in the admin panel
// retires it.
func (a *AppService) notifyVolunteerEventRequest(ctx context.Context, eventId string, orgName string, title string, required int64, isEdit bool) {
	key := "event_request:" + eventId
	heading := "Volunteer event request: " + title
	body := fmt.Sprintf("%s has requested a volunteer event. Approving it reserves %d SFLUV from the faucet and generates its QR codes.", orgName, required)
	if isEdit {
		key = "event_edit:" + eventId
		heading = "Volunteer event change: " + title
		body = fmt.Sprintf("%s has asked to change a volunteer event. It needs %d SFLUV from the faucet as changed.", orgName, required)
	}
	payload := map[string]string{"event_id": eventId}
	if base := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/"); base != "" {
		payload["url"] = base + "/admin"
	}
	a.notify(ctx, Alert{
		Topic:    structs.NotificationTopicEventRequest,
		Key:      key,
		Kind:     structs.InternalKindNotice,
		Title:    heading,
		Subtitle: orgName + " · " + title,
		Body:     body,
		Fields: []structs.NotificationField{
			{Label: "Organization", Value: orgName},
			{Label: "Event", Value: title},
			{Label: "Reserves", Value: fmt.Sprintf("%d SFLUV", required)},
		},
		Payload: payload,
	})
}

// resolveVolunteerEventAlert retires an event request's alert once an admin has
// decided it.
func (a *AppService) resolveVolunteerEventAlert(ctx context.Context, key string, outcome string) {
	if a.notifications == nil {
		return
	}
	if err := a.notifications.Resolve(ctx, key, outcome); err != nil {
		a.logger.Logf("notifications: could not retire %s: %s", key, err)
	}
}

func (a *AppService) sendVolunteerEventDecisionEmail(ownerId string, title string, approved bool, reason string) {
	sender := utils.NewEmailSender()
	if sender == nil {
		return
	}

	ctx, cancel := workflowMaintenanceContext()
	defer cancel()

	user, err := a.db.GetUserById(ctx, ownerId)
	if err != nil || user == nil || user.Email == nil || strings.TrimSpace(*user.Email) == "" {
		return
	}

	subject := "Volunteer event approved"
	heading := "Your volunteer event was approved"
	body := fmt.Sprintf(`
<p style="font-size:14px; color:#111827;">
  <strong>%s</strong> has been approved and is now live on the volunteer portal. Its QR codes are ready to
  download and become redeemable 24 hours before the event starts.
</p>`, utils.EscapeEmailHTML(title))

	if !approved {
		subject = "Volunteer event not approved"
		heading = "Your volunteer event was not approved"
		body = fmt.Sprintf(`
<p style="font-size:14px; color:#111827;">
  <strong>%s</strong> was not approved.
</p>`, utils.EscapeEmailHTML(title))
		if strings.TrimSpace(reason) != "" {
			body += fmt.Sprintf(`<p style="font-size:14px; color:#111827;">Reason: %s</p>`, utils.EscapeEmailHTML(reason))
		}
	}

	html := utils.BuildStyledEmail(heading, subject, body)
	if err := sender.SendEmail(*user.Email, "Organizer", subject, html, utils.NotificationFromEmail(), "SFLuv Volunteering"); err != nil {
		a.logger.Logf("error sending volunteer event decision email: %s", err)
	}
}

// AffiliateUpdateVolunteerEvent edits one of the caller's organization's events.
//
// A request that has not been approved yet is still theirs to change, so it
// applies directly. Once an event is live the edit is parked for admin review
// instead: the change may raise the reward cost, and committing faucet funds is
// an admin decision — the same rule that governs creation.
func (a *AppService) AffiliateUpdateVolunteerEvent(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil || a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	org, _, err := a.db.GetOrganizationByUser(r.Context(), *userDid)
	if err != nil || org == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	eventId := strings.TrimSpace(r.PathValue("id"))
	if eventId == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	row, err := a.bot.db.GetVolunteerEventForManagement(r.Context(), eventId)
	if err != nil {
		if err == pgx.ErrNoRows {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		a.logger.Logf("error loading event %s for affiliate edit: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	// 404 rather than 403 so an id cannot be used to probe other organizations.
	if row.OrganizationId == nil || *row.OrganizationId != org.Id {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	var req structs.VolunteerEventCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("could not read event"))
		return
	}

	// A survey in the edit must be the organization's own or one SFLuv shares.
	if req.SurveyId != nil && strings.TrimSpace(*req.SurveyId) != "" {
		allowed, err := a.affiliateMaySurvey(r.Context(), org.Id, strings.TrimSpace(*req.SurveyId))
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if !allowed {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte("that survey isn't available to your organization"))
			return
		}
	}

	if row.ReviewStatus == structs.EventReviewPending {
		if status, message := a.applyVolunteerEventEdit(r.Context(), eventId, &req); status != http.StatusOK {
			w.WriteHeader(status)
			w.Write([]byte(message))
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Validate before parking it, so an admin is never asked to approve
	// something that cannot be applied.
	_, _, _, _, errMsg := validateVolunteerEventRequest(&req, true)
	if errMsg == "" && row.CodesGenerated && req.MaxParticipants < row.MaxParticipants && req.MaxParticipants < row.RedeemedCount {
		errMsg = (&db.ErrCapBelowRedeemed{Redeemed: row.RedeemedCount}).Error()
	}
	if errMsg == "" {
		errMsg = a.validateVolunteerLocation(r.Context(), req.LocationId)
	}
	if errMsg != "" {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(errMsg))
		return
	}

	normalized, err := json.Marshal(req)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	if _, err := a.bot.db.CreateEventEditRequest(r.Context(), eventId, *userDid, string(normalized)); err != nil {
		a.logger.Logf("error recording edit request for %s: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	a.notifyVolunteerEventRequest(r.Context(), eventId, org.Name, row.Title, int64(req.RewardAmountSfluv)*int64(req.MaxParticipants), true)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "pending_approval",
		"message": "Your changes were submitted for admin approval. The published event is unchanged until then.",
	})
}
