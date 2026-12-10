package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/realtime"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
	"github.com/jackc/pgx/v5"
)

// Event waivers. An admin attaches waivers from Forms & waivers to an
// SFLuv-hosted event with internal signup, and a volunteer signs every one they
// have not already signed as part of signing up. See
// docs/features/event-waivers.md for the decisions behind each rule here.
//
// Events and signups are in the bot database; forms and signatures in the app
// database. Nothing joins the two in SQL, and nothing is one transaction across
// them, so every flow below is ordered so that a failure part way leaves
// nothing half done.

// maxSignupBodyBytes bounds a signup carrying waiver signatures: a few drawn
// signatures (each capped by maxSiteSignatureBytes) plus their fields.
const maxSignupBodyBytes = 8 << 20

// eventWaiversFor returns the waivers an event requires right now. Attached
// waivers count only while the event takes internal signups and the waiver is
// open on the public Forms page: closing a waiver drops the requirement.
func (s *BotService) eventWaiversFor(ctx context.Context, row *db.VolunteerEventRow) ([]*structs.EventWaiver, error) {
	if row == nil || row.SignupMode != structs.SignupModeInternal || s.appDb == nil {
		return []*structs.EventWaiver{}, nil
	}
	ids, err := s.db.GetEventWaiverFormIds(ctx, []string{row.Id})
	if err != nil {
		return nil, err
	}
	return s.appDb.GetEventWaiverForms(ctx, ids[row.Id])
}

// loadEventWaiverRefs fills the event context with each event's required
// waivers and, for a signed-in viewer, which of them they have already signed.
// Failures cost the waiver list on a listing, never the listing.
func (s *BotService) loadEventWaiverRefs(r *http.Request, ctx *volunteerEventContext, eventIds []string) {
	if s.appDb == nil || len(eventIds) == 0 {
		return
	}
	attached, err := s.db.GetEventWaiverFormIds(r.Context(), eventIds)
	if err != nil {
		fmt.Printf("error loading event waivers: %s\n", err)
		return
	}
	if len(attached) == 0 {
		return
	}

	seen := map[string]bool{}
	allIds := []string{}
	for _, ids := range attached {
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				allIds = append(allIds, id)
			}
		}
	}
	forms, err := s.appDb.GetEventWaiverForms(r.Context(), allIds)
	if err != nil {
		fmt.Printf("error loading event waiver forms: %s\n", err)
		return
	}
	byId := map[string]*structs.EventWaiver{}
	for _, f := range forms {
		byId[f.FormId] = f
	}
	for eventId, ids := range attached {
		for _, id := range ids {
			if f, ok := byId[id]; ok {
				ctx.waivers[eventId] = append(ctx.waivers[eventId], structs.VolunteerEventWaiverRef{
					FormId: f.FormId, Slug: f.Slug, Title: f.Title,
				})
			}
		}
	}

	if userDid := utils.GetDid(r); userDid != nil && len(forms) > 0 {
		if signed, err := s.appDb.GetUserSignedWaivers(r.Context(), *userDid, allIds); err == nil {
			ctx.signedWaivers = signed
		} else {
			fmt.Printf("error loading viewer signed waivers: %s\n", err)
		}
	}
}

// GetVolunteerEventWaivers returns the full text of the waivers an event
// requires, for the signup flow. Auth is optional: a signed-in caller also
// learns which they have already signed and can skip.
func (s *BotService) GetVolunteerEventWaivers(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	row, err := s.db.GetPublicVolunteerEvent(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Printf("error loading event %s for waivers: %s\n", id, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	waivers, err := s.eventWaiversFor(r.Context(), row)
	if err != nil {
		fmt.Printf("error loading waivers for event %s: %s\n", id, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	authenticated := false
	if userDid := utils.GetDid(r); userDid != nil {
		authenticated = true
		ids := make([]string, 0, len(waivers))
		for _, wv := range waivers {
			ids = append(ids, wv.FormId)
		}
		signed, err := s.appDb.GetUserSignedWaivers(r.Context(), *userDid, ids)
		if err != nil {
			fmt.Printf("error loading signed waivers: %s\n", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		for _, wv := range waivers {
			wv.AlreadySigned = signed[wv.FormId]
		}
	}

	setVolunteerCacheHeaders(w, authenticated)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(structs.EventWaiversResponse{Waivers: waivers})
}

// ── Signing waivers inside a signup ──────────────────────────────────────────

// signedWaiver is a validated signature ready to store, and what the emails
// need to show a copy of it.
type signedWaiver struct {
	insert  *db.SiteSignatureInsert
	version *structs.SiteFormVersion
	choice  string
	event   string
}

// waiverProblem is a refusal the signup clients act on. Missing lists the
// waivers not yet signed, so a client can show exactly those.
type waiverProblem struct {
	status  int
	reason  string
	message string
	missing []string
}

func writeWaiverProblem(w http.ResponseWriter, p *waiverProblem) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(p.status)
	body := map[string]any{"reason": p.reason, "message": p.message}
	if len(p.missing) > 0 {
		body["missing_waivers"] = p.missing
	}
	_ = json.NewEncoder(w).Encode(body)
}

// signerIdentity is who is signing: the signup's identity, which the
// signatures are matched on later.
type signerIdentity struct {
	userId *string
	email  string
	ip     string
	ua     string
}

// prepareWaiverSignatures checks the signatures a signup brought against the
// waivers it still owes, and validates each exactly as the public Forms page
// would. Nothing is stored here.
func (s *BotService) prepareWaiverSignatures(
	ctx context.Context,
	row *db.VolunteerEventRow,
	required []*structs.EventWaiver,
	submitted []structs.EventWaiverSignature,
	who signerIdentity,
	oldClient bool,
) ([]signedWaiver, *waiverProblem) {
	bySubmitted := map[string]*structs.EventWaiverSignature{}
	for i := range submitted {
		bySubmitted[strings.TrimSpace(submitted[i].FormId)] = &submitted[i]
	}

	missing := []string{}
	for _, wv := range required {
		if bySubmitted[wv.FormId] == nil {
			missing = append(missing, wv.FormId)
		}
	}
	if len(missing) > 0 {
		message := "Please sign the event's waiver before signing up."
		if len(missing) > 1 {
			message = "Please sign the event's waivers before signing up."
		}
		// A client from before waivers sends none at all. Tell the person how
		// to get past it rather than show a form they cannot see. Usually the
		// newer app is already downloaded as an over-the-air update and only
		// needs a fresh launch; the App Store has nothing new to offer, so
		// "update the app" alone sent people looking in the wrong place
		// (Dec 6: two iPhones retried 13 times before reopening the app).
		if oldClient {
			message = "This event has a waiver to sign first. Close the SFLuv app completely and open it again to load the waiver, then sign up. If you still don't see it, update SFLuv from the App Store or Google Play, or sign up at sfluv.org."
		}
		return nil, &waiverProblem{http.StatusBadRequest, "waivers_required", message, missing}
	}

	out := make([]signedWaiver, 0, len(required))
	for _, wv := range required {
		sig := bySubmitted[wv.FormId]
		if sig.Version != wv.Version {
			return nil, &waiverProblem{http.StatusConflict, "waiver_updated",
				"“" + wv.Title + "” was just updated. Please review it and sign again.", []string{wv.FormId}}
		}
		version, err := s.appDb.GetSiteFormVersion(ctx, wv.FormId, wv.Version)
		if err != nil {
			fmt.Printf("error loading waiver %s v%d: %s\n", wv.FormId, wv.Version, err)
			return nil, &waiverProblem{http.StatusInternalServerError, "server_error", "Could not load the waiver. Please try again.", nil}
		}

		req := sig.SiteSignRequest
		// The signup already knows who this is; the waiver records that, not
		// whatever the form's own contact box would have collected.
		if version.Config.Contact != "off" && strings.TrimSpace(req.Contact) == "" {
			req.Contact = who.email
		}
		insert, answers, problem := buildSiteSignature(wv.FormId, version, &req, who.ip, who.ua)
		if problem != "" {
			return nil, &waiverProblem{http.StatusBadRequest, "waiver_invalid", wv.Title + ": " + problem, []string{wv.FormId}}
		}
		// Signed for this event, so the event is the answer whatever the form
		// would otherwise ask.
		if version.Config.Event != "off" && row != nil {
			answers["event"] = row.Title
			if version.Config.Event == "ask" {
				answers["event_date"] = time.Unix(row.StartAt, 0).In(eventLocation(row.Timezone)).Format("2006-01-02")
			}
		}
		encoded, _ := json.Marshal(answers)
		insert.Answers = encoded
		insert.UserId = who.userId
		insert.SignerEmail = who.email
		if row != nil {
			insert.EventId = row.Id
		}
		out = append(out, signedWaiver{insert: insert, version: version, choice: req.Choice, event: answers["event"]})
	}
	return out, nil
}

func eventLocation(timezone string) *time.Location {
	if loc, err := time.LoadLocation(timezone); err == nil {
		return loc
	}
	return sfluvTimeZone
}

// storeWaiverSignatures writes prepared signatures for a signup. On any
// failure the caller undoes the signup, so a person is never signed up without
// the waivers they were shown.
func (s *BotService) storeWaiverSignatures(ctx context.Context, signupId string, signed []signedWaiver) error {
	for i := range signed {
		signed[i].insert.SignupId = signupId
		if _, _, err := s.appDb.CreateSiteFormSignature(ctx, signed[i].insert); err != nil {
			return err
		}
	}
	return nil
}

// outstandingFor narrows the required waivers to the ones this person still
// owes. Signed-in people skip what they signed before; an anonymous signup
// always signs, because a typed email proves nothing about who is typing.
func (s *BotService) outstandingFor(ctx context.Context, required []*structs.EventWaiver, userId *string) ([]*structs.EventWaiver, error) {
	if userId == nil || len(required) == 0 {
		return required, nil
	}
	ids := make([]string, 0, len(required))
	for _, wv := range required {
		ids = append(ids, wv.FormId)
	}
	signed, err := s.appDb.GetUserSignedWaivers(ctx, *userId, ids)
	if err != nil {
		return nil, err
	}
	out := []*structs.EventWaiver{}
	for _, wv := range required {
		if !signed[wv.FormId] {
			out = append(out, wv)
		}
	}
	return out, nil
}

// ── Email copies ─────────────────────────────────────────────────────────────

// renderSignedWaiverCopies is the part of a signup email that carries a copy
// of each waiver signed, exactly as agreed to. Replaces the separate "your
// signed copy" email the public Forms page sends, so a signup sends one email.
func renderSignedWaiverCopies(signed []signedWaiver, signedAt int64) string {
	if len(signed) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(`<hr style="border:none; border-top:1px solid #e5e7eb; margin:24px 0;">`)
	out.WriteString(`<p style="margin:0 0 4px; font-size:13px; color:#6b7280;">Keep this email for your records. This is the exact text of what you signed.</p>`)
	when := time.Unix(signedAt, 0).In(sfluvTimeZone).Format("January 2, 2006 at 3:04 PM MST")
	for _, sw := range signed {
		out.WriteString(fmt.Sprintf(`<h2 style="margin:20px 0 4px; font-size:16px; color:#111827;">%s</h2>`, utils.EscapeEmailHTML(sw.version.Title)))
		out.WriteString(fmt.Sprintf(`<p style="margin:0 0 8px; font-size:12px; color:#6b7280;">Signed by %s on %s</p>`,
			utils.EscapeEmailHTML(sw.insert.SignerName), utils.EscapeEmailHTML(when)))
		out.WriteString(renderSiteFormEmailBody(sw.version.Body, sw.version.Config.Choices, sw.choice))
		if len(sw.version.Config.Choices) > 0 && !strings.Contains(sw.version.Body, "{{choices}}") {
			out.WriteString(renderSiteFormEmailBody("{{choices}}", sw.version.Config.Choices, sw.choice))
		}
	}
	return out.String()
}

func signedWaiverTitles(signed []signedWaiver) string {
	titles := make([]string, 0, len(signed))
	for _, sw := range signed {
		titles = append(titles, sw.version.Title)
	}
	return strings.Join(titles, ", ")
}

// sendSignedWaiversEmail is the one email a signed-in signup, or a reminder
// link, sends when waivers were signed: what happened, and the copies.
func (a *AppService) sendSignedWaiversEmail(email string, firstName string, eventTitle string, startAt int64, signed []signedWaiver, signupConfirmed bool) {
	sender := utils.NewEmailSender()
	if sender == nil || strings.TrimSpace(email) == "" || len(signed) == 0 {
		return
	}
	lead := "Thanks for signing the waivers for"
	if len(signed) == 1 {
		lead = "Thanks for signing the waiver for"
	}
	if signupConfirmed {
		lead = "You're signed up for"
	}
	details := fmt.Sprintf(`
<p style="font-size:14px; color:#111827; line-height:1.6;">%s <strong>%s</strong> on %s.</p>`,
		lead, utils.EscapeEmailHTML(eventTitle), utils.EscapeEmailHTML(time.Unix(startAt, 0).In(sfluvTimeZone).Format("Mon 2 Jan 2006")))
	details += renderSignedWaiverCopies(signed, time.Now().Unix())

	subject := "Your signed waiver"
	if len(signed) > 1 {
		subject = "Your signed waivers"
	}
	html := utils.BuildStyledEmail(subject, eventTitle, details)
	if err := sender.SendEmail(email, firstNameOrFallback(firstName), subject+": "+eventTitle, html, utils.NotificationFromEmail(), "SFLuv Volunteering"); err != nil {
		a.logger.Logf("error sending signed waivers email: %s", err)
	}
}

// ── Reminder links ───────────────────────────────────────────────────────────

// portalBaseURL is where volunteer-facing links point (sfluv.org).
func portalBaseURL() string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("VOLUNTEER_PORTAL_BASE_URL")), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/")
	}
	return base
}

// rosterFor works out, for each live signup, which required waivers it has
// signed. A signature counts for a signup when it was made for that signup
// (at signup or from a reminder link) or, for a signed-in signup, by the same
// account at any time.
func (s *BotService) rosterFor(ctx context.Context, eventId string, required []*structs.EventWaiver) ([]*db.RosterSignup, map[string]map[string]db.WaiverSignatureMatch, error) {
	roster, err := s.db.GetEventRoster(ctx, eventId)
	if err != nil {
		return nil, nil, err
	}
	signed := map[string]map[string]db.WaiverSignatureMatch{}
	if len(required) == 0 || len(roster) == 0 {
		return roster, signed, nil
	}

	formIds := make([]string, 0, len(required))
	for _, wv := range required {
		formIds = append(formIds, wv.FormId)
	}
	signupIds := make([]string, 0, len(roster))
	userIds := []string{}
	for _, su := range roster {
		signupIds = append(signupIds, su.Id)
		if su.UserId != nil {
			userIds = append(userIds, *su.UserId)
		}
	}
	matches, err := s.appDb.GetWaiverSignaturesFor(ctx, formIds, signupIds, userIds)
	if err != nil {
		return nil, nil, err
	}

	for _, su := range roster {
		signed[su.Id] = map[string]db.WaiverSignatureMatch{}
	}
	for _, m := range matches {
		for _, su := range roster {
			bySignup := m.SignupId != nil && *m.SignupId == su.Id
			byUser := su.UserId != nil && m.UserId != nil && *m.UserId == *su.UserId
			if !bySignup && !byUser {
				continue
			}
			if _, done := signed[su.Id][m.FormId]; !done {
				signed[su.Id][m.FormId] = m
			}
		}
	}
	return roster, signed, nil
}

// signupOutstanding is what one signup still owes.
func signupOutstanding(required []*structs.EventWaiver, signed map[string]db.WaiverSignatureMatch) []*structs.EventWaiver {
	out := []*structs.EventWaiver{}
	for _, wv := range required {
		if _, ok := signed[wv.FormId]; !ok {
			out = append(out, wv)
		}
	}
	return out
}

func (a *AppService) loadSignupForWaivers(ctx context.Context, token string) (*db.RosterSignup, *db.VolunteerEventRow, []*structs.EventWaiver, error) {
	signup, err := a.bot.db.GetSignupByWaiverToken(ctx, token)
	if err != nil {
		return nil, nil, nil, err
	}
	row, err := a.bot.db.GetPublicVolunteerEvent(ctx, signup.EventId)
	if err != nil {
		return nil, nil, nil, err
	}
	required, err := a.bot.eventWaiversFor(ctx, row)
	if err != nil {
		return nil, nil, nil, err
	}
	_, signed, err := a.bot.rosterForSignup(ctx, signup, required)
	if err != nil {
		return nil, nil, nil, err
	}
	return signup, row, signupOutstanding(required, signed), nil
}

// rosterForSignup is rosterFor narrowed to one signup.
func (s *BotService) rosterForSignup(ctx context.Context, signup *db.RosterSignup, required []*structs.EventWaiver) (*db.RosterSignup, map[string]db.WaiverSignatureMatch, error) {
	signed := map[string]db.WaiverSignatureMatch{}
	if len(required) == 0 {
		return signup, signed, nil
	}
	formIds := make([]string, 0, len(required))
	for _, wv := range required {
		formIds = append(formIds, wv.FormId)
	}
	userIds := []string{}
	if signup.UserId != nil {
		userIds = append(userIds, *signup.UserId)
	}
	matches, err := s.appDb.GetWaiverSignaturesFor(ctx, formIds, []string{signup.Id}, userIds)
	if err != nil {
		return nil, nil, err
	}
	for _, m := range matches {
		if _, done := signed[m.FormId]; !done {
			signed[m.FormId] = m
		}
	}
	return signup, signed, nil
}

// GetSignupWaiversState is the read half of a reminder link: the event and the
// waivers this signup still owes. Read-only, so a mail scanner opening the
// link changes nothing.
func (a *AppService) GetSignupWaiversState(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	signup, row, outstanding, err := a.loadSignupForWaivers(r.Context(), r.URL.Query().Get("token"))
	if err != nil {
		if errors.Is(err, db.ErrWaiverTokenNotFound) || errors.Is(err, pgx.ErrNoRows) {
			writeSignupError(w, http.StatusNotFound, "not_found", "This link is no longer valid. If you're still signed up, contact support@sfluv.org.")
			return
		}
		a.logger.Logf("error loading signup waivers: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeSiteJSON(w, http.StatusOK, structs.SignupWaiversState{
		EventId: row.Id, EventTitle: row.Title, StartAt: row.StartAt,
		FirstName: signup.FirstName, LastName: signup.LastName, Waivers: outstanding,
	})
}

// PostSignupWaivers signs the waivers a reminder link asked for.
func (a *AppService) PostSignupWaivers(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSignupBodyBytes)
	var req structs.SignupWaiversRequest
	if !decodeSiteBodyLimited(w, r, &req) {
		return
	}

	ip := clientIPForRateLimit(r)
	if !siteSignAttemptLimiter.allow(ip, time.Now()) {
		writeSignupError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts just now. Please wait a few minutes and try again.")
		return
	}

	signup, row, outstanding, err := a.loadSignupForWaivers(r.Context(), req.Token)
	if err != nil {
		if errors.Is(err, db.ErrWaiverTokenNotFound) || errors.Is(err, pgx.ErrNoRows) {
			writeSignupError(w, http.StatusNotFound, "not_found", "This link is no longer valid. If you're still signed up, contact support@sfluv.org.")
			return
		}
		a.logger.Logf("error loading signup waivers: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if len(outstanding) == 0 {
		writeSiteJSON(w, http.StatusOK, map[string]any{"signed": 0})
		return
	}

	who := signerIdentity{userId: signup.UserId, email: signup.Email, ip: ip, ua: r.UserAgent()}
	signed, problem := a.bot.prepareWaiverSignatures(r.Context(), row, outstanding, req.WaiverSignatures, who, false)
	if problem != nil {
		writeWaiverProblem(w, problem)
		return
	}
	if err := a.bot.storeWaiverSignatures(r.Context(), signup.Id, signed); err != nil {
		a.logger.Logf("error storing reminder waiver signatures: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	go a.sendSignedWaiversEmail(signup.Email, signup.FirstName, row.Title, row.StartAt, signed, false)
	a.syncUserWaiverTasksInBackground(signup.UserId, row.Id)
	writeSiteJSON(w, http.StatusCreated, map[string]any{"signed": len(signed)})
}

// ── Admin: roster and reminders ──────────────────────────────────────────────

func (a *AppService) loadAdminRoster(ctx context.Context, eventId string) (*db.VolunteerEventRow, []*structs.EventWaiver, []*db.RosterSignup, map[string]map[string]db.WaiverSignatureMatch, error) {
	row, err := a.bot.db.GetVolunteerEventForManagement(ctx, eventId)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	required, err := a.bot.eventWaiversFor(ctx, row)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	roster, signed, err := a.bot.rosterFor(ctx, eventId, required)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return row, required, roster, signed, nil
}

// AdminGetVolunteerEventRoster lists who is signed up and which required
// waivers each has signed.
func (a *AppService) AdminGetVolunteerEventRoster(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	eventId := strings.TrimSpace(r.PathValue("id"))
	_, required, roster, signed, err := a.loadAdminRoster(r.Context(), eventId)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		a.logger.Logf("error loading roster for %s: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp := structs.EventRosterResponse{Waivers: []structs.VolunteerEventWaiverRef{}, Signups: []structs.EventRosterSignup{}}
	for _, wv := range required {
		resp.Waivers = append(resp.Waivers, structs.VolunteerEventWaiverRef{FormId: wv.FormId, Slug: wv.Slug, Title: wv.Title})
	}
	for _, su := range roster {
		entry := structs.EventRosterSignup{
			SignupId: su.Id, FirstName: su.FirstName, LastName: su.LastName, Email: su.Email,
			Source: su.Source, SignedUp: su.CreatedAt, Confirmed: su.ConfirmedAt != nil,
			Waivers: []structs.EventRosterWaiver{}, Complete: true,
		}
		for _, wv := range required {
			state := structs.EventRosterWaiver{FormId: wv.FormId}
			if m, ok := signed[su.Id][wv.FormId]; ok {
				id, at := m.Id, m.SignedAt
				state.Signed, state.SignatureId, state.SignedAt = true, &id, &at
			} else {
				entry.Complete = false
			}
			entry.Waivers = append(entry.Waivers, state)
		}
		if !entry.Complete {
			resp.MissingCount++
		}
		resp.Signups = append(resp.Signups, entry)
	}
	writeSiteJSON(w, http.StatusOK, resp)
}

// AdminRemindVolunteerWaivers emails everyone signed up who still owes a
// waiver, with a link to sign just those. Waivers can be attached after people
// have signed up; this is how they catch up.
func (a *AppService) AdminRemindVolunteerWaivers(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	eventId := strings.TrimSpace(r.PathValue("id"))
	row, required, roster, signed, err := a.loadAdminRoster(r.Context(), eventId)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		a.logger.Logf("error loading roster for reminder %s: %s", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if row.Expiration != 0 && row.Expiration < time.Now().Unix() {
		writeSiteError(w, http.StatusConflict, "This event has already ended.")
		return
	}
	sender := utils.NewEmailSender()
	if sender == nil {
		writeSiteError(w, http.StatusServiceUnavailable, "Email is not configured on this server.")
		return
	}

	emailed, failed := 0, 0
	for _, su := range roster {
		owed := signupOutstanding(required, signed[su.Id])
		if len(owed) == 0 || strings.TrimSpace(su.Email) == "" {
			continue
		}
		token, err := a.bot.db.EnsureSignupWaiverToken(r.Context(), su.Id)
		if err != nil {
			a.logger.Logf("error making waiver token for signup %s: %s", su.Id, err)
			failed++
			continue
		}
		if err := a.sendWaiverReminderEmail(sender, su, row, owed, token); err != nil {
			a.logger.Logf("error sending waiver reminder to signup %s: %s", su.Id, err)
			failed++
			continue
		}
		emailed++
	}

	if userDid := utils.GetDid(r); userDid != nil {
		_ = a.bot.db.RecordEventBlast(r.Context(), eventId, *userDid, "Waiver reminder", "Reminder to sign the event's waivers", 0, emailed)
	}
	// App users also get (or keep) the to-do in their notification bell.
	a.syncWaiverTasksInBackground(eventId)
	writeSiteJSON(w, http.StatusOK, map[string]int{"emailed": emailed, "failed": failed})
}

func (a *AppService) sendWaiverReminderEmail(sender *utils.EmailSender, su *db.RosterSignup, row *db.VolunteerEventRow, owed []*structs.EventWaiver, token string) error {
	link := fmt.Sprintf("%s/volunteer-signup/waivers?token=%s", portalBaseURL(), token)
	titles := make([]string, 0, len(owed))
	for _, wv := range owed {
		titles = append(titles, "<li>"+utils.EscapeEmailHTML(wv.Title)+"</li>")
	}
	noun := "a waiver"
	if len(owed) > 1 {
		noun = "some waivers"
	}
	when := time.Unix(row.StartAt, 0).In(eventLocation(row.Timezone)).Format("Mon 2 Jan 2006")
	details := fmt.Sprintf(`
<p style="font-size:14px; color:#111827; line-height:1.6;">
  You're signed up for <strong>%s</strong> on %s. Before the event, please sign %s:
</p>
<ul style="font-size:14px; color:#111827; line-height:1.6;">%s</ul>
<p style="margin:24px 0;">
  <a href="%s" style="background:#eb6c6c; color:#ffffff; text-decoration:none; padding:12px 22px; border-radius:999px; font-size:14px; font-weight:600; display:inline-block;">
    Review and sign
  </a>
</p>
<p style="font-size:13px; color:#6b7280; line-height:1.6;">It takes a minute. If you can no longer make it, you can ignore this email.</p>`,
		utils.EscapeEmailHTML(row.Title), utils.EscapeEmailHTML(when), noun, strings.Join(titles, ""), utils.EscapeEmailHTML(link))

	html := utils.BuildStyledEmail("Please sign before your event", row.Title, details)
	return sender.SendEmail(su.Email, firstNameOrFallback(su.FirstName), "Please sign before "+row.Title, html, utils.NotificationFromEmail(), "SFLuv Volunteering")
}

// ── Attaching waivers to an event (admin) ────────────────────────────────────

// isSFLuvHostedEvent is the organizer rule: no organization, or the house
// organization. Affiliates run their own signups and paperwork.
func (a *AppService) isSFLuvHostedEvent(ctx context.Context, organizationId *int64) bool {
	if organizationId == nil {
		return true
	}
	orgs, err := a.db.GetOrganizationsByIds(ctx, []int64{*organizationId})
	if err != nil {
		return false
	}
	return isHouseOrganization(orgs[*organizationId])
}

// validateEventWaiverIds checks a requested waiver list. It returns the cleaned
// list, or a message for the admin.
func (a *AppService) validateEventWaiverIds(ctx context.Context, ids []string, signupMode string, organizationId *int64) ([]string, string) {
	clean := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	if len(clean) == 0 {
		return clean, ""
	}
	if signupMode != structs.SignupModeInternal {
		return nil, "waivers can only be attached when signups are managed in SFLuv"
	}
	if !a.isSFLuvHostedEvent(ctx, organizationId) {
		return nil, "waivers can only be attached to events SFLuv hosts"
	}
	if len(clean) > 10 {
		return nil, "attach at most 10 waivers"
	}
	attachable, err := a.db.GetAttachableWaiverIds(ctx, clean)
	if err != nil {
		a.logger.Logf("error checking attachable waivers: %s", err)
		return nil, "could not check the waivers"
	}
	for _, id := range clean {
		if !attachable[id] {
			return nil, "only waivers that are open on the public Forms & waivers page can be attached"
		}
	}
	return clean, ""
}

// applyEventWaivers sets the waivers on an event and the rest of its series.
func (a *AppService) applyEventWaivers(ctx context.Context, eventId string, ids []string) error {
	eventIds, err := a.bot.db.SeriesEventIdsFrom(ctx, eventId)
	if err != nil {
		return err
	}
	if len(eventIds) == 0 {
		eventIds = []string{eventId}
	}
	if err := a.bot.db.SetEventWaivers(ctx, eventIds, ids); err != nil {
		return err
	}
	// People already signed up now owe (or no longer owe) waivers: their bell.
	a.syncWaiverTasksInBackground(eventIds...)
	return nil
}

// currentEventWaiverIds is what an event has attached now, open or not.
func (a *AppService) currentEventWaiverIds(ctx context.Context, eventId string) []string {
	ids, err := a.bot.db.GetEventWaiverFormIds(ctx, []string{eventId})
	if err != nil {
		return nil
	}
	return ids[eventId]
}

// ── The bell: a to-do until the waivers are signed ───────────────────────────

const eventWaiverTaskPrefix = "event_waivers:"

func eventWaiverTaskKey(eventId string) string { return eventWaiverTaskPrefix + eventId }

// syncEventWaiverTasks brings every signed-in volunteer's bell in line with an
// event's waivers: a to-do for anyone signed up who still owes one, gone for
// anyone who doesn't (signed, waiver closed or removed, event over or
// cancelled). Safe to call any number of times; a live to-do is never
// duplicated or re-announced.
func (a *AppService) syncEventWaiverTasks(ctx context.Context, eventId string) {
	if a.bot == nil || a.bot.db == nil {
		return
	}
	row, err := a.bot.db.GetVolunteerEventForManagement(ctx, eventId)
	if err != nil {
		a.logger.Logf("waiver to-dos: error loading event %s: %s", eventId, err)
		return
	}
	over := row.CancelledAt != nil || (row.Expiration != 0 && row.Expiration < time.Now().Unix())
	required, err := a.bot.eventWaiversFor(ctx, row)
	if err != nil {
		a.logger.Logf("waiver to-dos: error loading waivers for %s: %s", eventId, err)
		return
	}
	roster, signed, err := a.bot.rosterFor(ctx, eventId, required)
	if err != nil {
		a.logger.Logf("waiver to-dos: error loading roster for %s: %s", eventId, err)
		return
	}

	key := eventWaiverTaskKey(eventId)
	for _, su := range roster {
		if su.UserId == nil {
			continue
		}
		owed := signupOutstanding(required, signed[su.Id])
		if over || len(owed) == 0 {
			a.resolveWaiverTask(ctx, *su.UserId, eventId)
			continue
		}

		titles := make([]string, 0, len(owed))
		for _, wv := range owed {
			titles = append(titles, wv.Title)
		}
		title := "Sign the waiver for " + row.Title
		if len(owed) > 1 {
			title = "Sign the waivers for " + row.Title
		}
		body := fmt.Sprintf("You're signed up for %s, which now asks volunteers to sign: %s. Tap to sign.",
			row.Title, strings.Join(titles, ", "))
		data := map[string]string{"type": "volunteer_event_waivers", "event_id": eventId}

		id, created, err := a.db.RecordUserTask(ctx, *su.UserId, key, "volunteer_event_waivers", title, body, data)
		if err != nil {
			a.logger.Logf("waiver to-dos: %s", err)
			continue
		}
		if !created {
			continue
		}
		announced := map[string]string{"notification_id": fmt.Sprint(id)}
		for k, v := range data {
			announced[k] = v
		}
		a.AnnounceNotification([]string{*su.UserId}, title, body, announced)
		a.PushToUser(ctx, *su.UserId, title, body, announced)
	}
}

// resolveWaiverTask clears a user's to-do for an event and, if there was one,
// tells their open app (which refreshes its bell) and corrects the icon badge.
func (a *AppService) resolveWaiverTask(ctx context.Context, userId string, eventId string) {
	resolved, err := a.db.ResolveUserTask(ctx, userId, eventWaiverTaskKey(eventId))
	if err != nil {
		a.logger.Logf("waiver to-dos: %s", err)
		return
	}
	if !resolved {
		return
	}
	if a.realtime != nil {
		a.realtime.Publish([]string{userId}, realtime.Event{
			Kind: realtime.EventNotificationResolved,
			Data: map[string]any{"task_key": eventWaiverTaskKey(eventId)},
		})
	}
	a.syncBadgeDismissing(userId, map[string]string{})
}

// syncWaiverTasksInBackground runs the sync off the request, so an admin's
// save or a volunteer's signature never waits on it.
func (a *AppService) syncWaiverTasksInBackground(eventIds ...string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		for _, id := range eventIds {
			a.syncEventWaiverTasks(ctx, id)
		}
	}()
}

// syncUserWaiverTasksInBackground re-checks every event this person has a
// waiver to-do for, plus extra event ids. A waiver signed for one event covers
// it everywhere, so one signature can clear to-dos for several events.
func (a *AppService) syncUserWaiverTasksInBackground(userId *string, eventIds ...string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		ids := append([]string{}, eventIds...)
		if userId != nil {
			live, err := a.db.GetUserLiveTaskKeysWithPrefix(ctx, *userId, eventWaiverTaskPrefix)
			if err != nil {
				a.logger.Logf("waiver to-dos: %s", err)
			}
			ids = append(ids, live...)
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				a.syncEventWaiverTasks(ctx, id)
			}
		}
	}()
}

// syncWaiverTasksForForm re-syncs every upcoming event that uses a form, after
// the form was closed or given a version people must sign again.
func (a *AppService) syncWaiverTasksForForm(formId string) {
	if a.bot == nil || a.bot.db == nil {
		return
	}
	events, err := a.bot.db.GetUpcomingEventsUsingForm(context.Background(), formId)
	if err != nil {
		a.logger.Logf("waiver to-dos: error loading events using form %s: %s", formId, err)
		return
	}
	ids := make([]string, 0, len(events))
	for _, e := range events {
		ids = append(ids, e.Id)
	}
	a.syncWaiverTasksInBackground(ids...)
}

// resolveFinishedEventWaiverTasks clears to-dos for events that have ended,
// so nobody is asked to sign for something that is over. Run periodically.
func (a *AppService) resolveFinishedEventWaiverTasks(ctx context.Context) {
	eventIds, err := a.db.GetLiveTaskKeysWithPrefix(ctx, eventWaiverTaskPrefix)
	if err != nil {
		a.logger.Logf("waiver to-dos: %s", err)
		return
	}
	for _, id := range eventIds {
		a.syncEventWaiverTasks(ctx, id)
	}
}

// SignVolunteerEventWaivers lets someone already signed up (in the app) sign
// waivers the event asks for since. Same checks as signing at signup.
func (s *BotService) SignVolunteerEventWaivers(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	eventId := strings.TrimSpace(r.PathValue("id"))
	r.Body = http.MaxBytesReader(w, r.Body, maxSignupBodyBytes)
	var req struct {
		WaiverSignatures []structs.EventWaiverSignature `json:"waiver_signatures"`
	}
	if !decodeSiteBodyLimited(w, r, &req) {
		return
	}

	row, err := s.db.GetPublicVolunteerEvent(r.Context(), eventId)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeSignupError(w, http.StatusNotFound, "not_found", "This event is no longer available.")
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	signups, err := s.db.GetViewerSignups(r.Context(), *userDid, []string{eventId})
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	signup, ok := signups[eventId]
	if !ok {
		writeSignupError(w, http.StatusConflict, "not_signed_up", "You're not signed up for this event.")
		return
	}

	required, err := s.eventWaiversFor(r.Context(), row)
	if err == nil {
		required, err = s.outstandingFor(r.Context(), required, userDid)
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if len(required) == 0 {
		if s.app != nil {
			s.app.syncWaiverTasksInBackground(eventId)
		}
		writeSiteJSON(w, http.StatusOK, map[string]any{"signed": 0})
		return
	}

	profile, err := s.appDb.GetUserById(r.Context(), *userDid)
	if err != nil || profile == nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	email := ""
	if profile.Email != nil {
		email = strings.TrimSpace(*profile.Email)
	}
	who := signerIdentity{userId: userDid, email: email, ip: clientIPForRateLimit(r), ua: r.UserAgent()}
	signed, problem := s.prepareWaiverSignatures(r.Context(), row, required, req.WaiverSignatures, who, false)
	if problem != nil {
		writeWaiverProblem(w, problem)
		return
	}
	if err := s.storeWaiverSignatures(r.Context(), signup.SignupId, signed); err != nil {
		fmt.Printf("error storing in-app waiver signatures for %s: %s\n", signup.SignupId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if s.app != nil {
		go s.app.sendSignedWaiversEmail(email, "", row.Title, row.StartAt, signed, false)
		s.app.syncUserWaiverTasksInBackground(userDid, eventId)
	}
	writeSiteJSON(w, http.StatusCreated, map[string]any{"signed": len(signed)})
}
