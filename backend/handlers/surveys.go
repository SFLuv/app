package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The survey library (v1.1). Surveys are their own records; an event links to
// one, and one survey can sit on many events. Admins see and manage every
// survey; an affiliate sees and manages only its organization's, and attaches
// them only to its organization's events. See docs/features/event-surveys.md.

// surveyScope is who is asking: an admin (everything) or an organization.
type surveyScope struct {
	admin bool
	orgId *int64
	user  string
}

func sameOrg(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// canSee: admins see every survey; an organization sees its own, plus SFLuv's
// shared surveys (to attach to its events, and read its own responses).
func (sc surveyScope) canSee(s *structs.Survey) bool {
	return sc.canEdit(s) || (s.Shared && s.OrganizationId == nil)
}

// canEdit: a shared SFLuv survey is read-only for the organizations using it.
func (sc surveyScope) canEdit(s *structs.Survey) bool {
	return sc.admin || (sc.orgId != nil && sameOrg(s.OrganizationId, sc.orgId))
}

// eventFilter narrows events and responses to the caller's organization. Only
// admins see every event a survey is on, which matters for a shared survey.
func (sc surveyScope) eventFilter() *int64 {
	if sc.admin {
		return nil
	}
	return sc.orgId
}

// requireEdit answers 403 for a shared survey the caller can only read.
func requireEdit(w http.ResponseWriter, sc surveyScope, s *structs.Survey) bool {
	if sc.canEdit(s) {
		return true
	}
	w.WriteHeader(http.StatusForbidden)
	w.Write([]byte("this survey is shared by SFLuv, so only SFLuv can change it"))
	return false
}

// surveyScopeFor resolves the caller. Affiliate routes pass admin=false: the
// caller's organization scopes everything, even for an admin using them.
func (a *AppService) surveyScopeFor(w http.ResponseWriter, r *http.Request, admin bool) (surveyScope, bool) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return surveyScope{}, false
	}
	if a.bot == nil || a.bot.db == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return surveyScope{}, false
	}
	if admin {
		return surveyScope{admin: true, user: *userDid}, true
	}
	org, _, err := a.db.GetOrganizationByUser(r.Context(), *userDid)
	if err != nil || org == nil {
		w.WriteHeader(http.StatusForbidden)
		return surveyScope{}, false
	}
	id := org.Id
	return surveyScope{orgId: &id, user: *userDid}, true
}

// loadScopedSurvey loads {id} and checks the caller may see it. Writes the
// error response itself.
func (a *AppService) loadScopedSurvey(w http.ResponseWriter, r *http.Request, sc surveyScope) (*structs.Survey, bool) {
	survey, err := a.bot.db.GetSurvey(r.Context(), strings.TrimSpace(r.PathValue("id")))
	if err != nil {
		a.logger.Logf("error loading survey: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return nil, false
	}
	if survey == nil || !sc.canSee(survey) {
		w.WriteHeader(http.StatusNotFound)
		return nil, false
	}
	return survey, true
}

func (a *AppService) listSurveys(w http.ResponseWriter, r *http.Request, admin bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	surveys, err := a.bot.db.ListSurveys(r.Context(), sc.admin, sc.orgId, r.URL.Query().Get("archived") == "true")
	if err != nil {
		a.logger.Logf("error listing surveys: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !sc.admin && sc.orgId != nil {
		for _, s := range surveys {
			if s.OrganizationId == nil {
				if events, responses, err := a.bot.db.SurveyOrgCounts(r.Context(), s.Id, *sc.orgId); err == nil {
					s.EventCount, s.ResponseCount = events, responses
				}
			}
		}
	}
	if sc.admin {
		names := map[int64]string{}
		for _, s := range surveys {
			if s.OrganizationId == nil {
				continue
			}
			if _, done := names[*s.OrganizationId]; !done {
				if org, err := a.db.GetOrganizationById(r.Context(), *s.OrganizationId); err == nil && org != nil {
					names[*s.OrganizationId] = org.Name
				} else {
					names[*s.OrganizationId] = ""
				}
			}
			s.OrganizationName = names[*s.OrganizationId]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"surveys": surveys})
}

// readSurveyRequest reads and validates a create/edit body.
func readSurveyRequest(w http.ResponseWriter, r *http.Request) (*structs.SurveyRequest, *structs.EventSurvey, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSurveyRequestBytes))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return nil, nil, false
	}
	var req structs.SurveyRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("could not read the survey"))
		return nil, nil, false
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("give the survey a name"))
		return nil, nil, false
	}
	if len([]rune(req.Title)) > 120 {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("the name is too long"))
		return nil, nil, false
	}
	content, msg := validateSurveyRequest(&structs.EventSurveyRequest{
		Intro: req.Intro, Questions: req.Questions, BonusSfluv: req.BonusSfluv,
	})
	if msg != "" {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(msg))
		return nil, nil, false
	}
	return &req, content, true
}

func (a *AppService) createSurvey(w http.ResponseWriter, r *http.Request, admin bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	req, content, ok := readSurveyRequest(w, r)
	if !ok {
		return
	}
	survey := &structs.Survey{
		OrganizationId: sc.orgId,
		Owner:          sc.user,
		Title:          req.Title,
		Intro:          content.Intro,
		Questions:      content.Questions,
		BonusSfluv:     content.BonusSfluv,
	}
	if sc.admin {
		survey.OrganizationId = req.OrganizationId
		survey.Shared = req.Shared != nil && *req.Shared && req.OrganizationId == nil
	}
	id, err := a.bot.db.CreateSurvey(r.Context(), survey)
	if err != nil {
		a.logger.Logf("error creating survey: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	saved, _ := a.bot.db.GetSurvey(r.Context(), id)
	writeJSON(w, http.StatusCreated, map[string]any{"survey": saved})
}

func (a *AppService) getSurvey(w http.ResponseWriter, r *http.Request, admin bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	survey, ok := a.loadScopedSurvey(w, r, sc)
	if !ok {
		return
	}
	a.scopeCounts(r.Context(), sc, survey)
	events, err := a.bot.db.GetSurveyEvents(r.Context(), survey.Id, sc.eventFilter())
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"survey": survey, "events": events})
}

// updateSurvey edits a survey. Responses already given keep the questions as
// they were answered, so editing a survey that has answers is safe.
func (a *AppService) updateSurvey(w http.ResponseWriter, r *http.Request, admin bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	survey, ok := a.loadScopedSurvey(w, r, sc)
	if !ok {
		return
	}
	if !requireEdit(w, sc, survey) {
		return
	}
	req, content, ok := readSurveyRequest(w, r)
	if !ok {
		return
	}
	// Raising the bonus on a survey that approved affiliate events use raises
	// what is committed from the faucet, so it waits for an admin (decided
	// 2026-12-03). Everything else in the edit saves now; questions never need
	// approval. Lowering the bonus, or setting it back, clears a pending raise.
	bonusPending := false
	if !sc.admin && content.BonusSfluv > survey.BonusSfluv {
		outstanding, err := a.bot.db.SurveyOutstandingAffiliateCodes(r.Context(), survey.Id)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if outstanding > 0 {
			requested := content.BonusSfluv
			if err := a.bot.db.SetSurveyPendingBonus(r.Context(), survey.Id, &requested, sc.user); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			content.BonusSfluv = survey.BonusSfluv
			bonusPending = true
		}
	}
	if !bonusPending && survey.PendingBonusSfluv != nil {
		_ = a.bot.db.SetSurveyPendingBonus(r.Context(), survey.Id, nil, sc.user)
	}
	if sc.admin && req.Shared != nil {
		survey.Shared = *req.Shared && survey.OrganizationId == nil
	}
	survey.Title = req.Title
	survey.Intro = content.Intro
	survey.Questions = renewChangedQuestionIds(survey.Questions, content.Questions)
	survey.BonusSfluv = content.BonusSfluv
	if err := a.bot.db.UpdateSurvey(r.Context(), survey); err != nil {
		a.logger.Logf("error updating survey %s: %s", survey.Id, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	saved, _ := a.bot.db.GetSurvey(r.Context(), survey.Id)
	out := map[string]any{"survey": saved}
	if bonusPending {
		out["notice"] = "Saved. The higher bonus is waiting for an SFLuv admin to approve it, because approved events already use this survey; until then the current bonus applies."
		a.notify(r.Context(), Alert{
			Topic: structs.NotificationTopicEventFunding,
			Key:   "survey_bonus:" + survey.Id,
			Kind:  structs.InternalKindNotice,
			Title: "Survey bonus raise to approve: " + survey.Title,
			Body:  "An affiliate asked to raise this survey's bonus. Approve or reject it under Events → Surveys.",
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// archiveSurvey hides a survey from the attach list. Events it is already on
// keep it.
func (a *AppService) archiveSurvey(w http.ResponseWriter, r *http.Request, admin bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	survey, ok := a.loadScopedSurvey(w, r, sc)
	if !ok {
		return
	}
	if !requireEdit(w, sc, survey) {
		return
	}
	var req struct {
		Archived bool `json:"archived"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := a.bot.db.SetSurveyArchived(r.Context(), survey.Id, req.Archived); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AppService) surveyResponses(w http.ResponseWriter, r *http.Request, admin bool, csvOut bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	survey, ok := a.loadScopedSurvey(w, r, sc)
	if !ok {
		return
	}
	eventId := strings.TrimSpace(r.URL.Query().Get("event_id"))
	a.scopeCounts(r.Context(), sc, survey)
	rows, err := a.bot.db.GetSurveyResponses(r.Context(), survey.Id, eventId, sc.eventFilter())
	if err != nil {
		a.logger.Logf("error loading responses for survey %s: %s", survey.Id, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	responses := a.bot.decorateSurveyResponses(r.Context(), rows)
	if csvOut {
		name := survey.Title
		if eventId != "" {
			name += "-" + eventId
		}
		writeSurveyResponsesCSV(w, name, responses)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"survey": survey, "responses": responses})
}

// attachEventSurvey puts a library survey on an event (and later occurrences
// of its series, when asked), or takes it off with survey_id null.
func (a *AppService) attachEventSurvey(w http.ResponseWriter, r *http.Request, admin bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	eventId := strings.TrimSpace(r.PathValue("id"))
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var req structs.AttachSurveyRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	target, err := a.bot.db.GetEventSurveyTarget(r.Context(), eventId)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	eventOrg, reviewStatus, err := a.bot.db.GetEventOrganizationAndStatus(r.Context(), eventId)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !target.IsVolunteer || (!sc.admin && !sameOrg(eventOrg, sc.orgId)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	ids := []string{eventId}
	if req.ApplyToSeries {
		if series, err := a.bot.db.SeriesEventIdsFrom(r.Context(), eventId); err == nil && len(series) > 0 {
			ids = series
		}
	}

	if req.SurveyId == nil || strings.TrimSpace(*req.SurveyId) == "" {
		if err := a.bot.db.DeleteEventSurvey(r.Context(), ids); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"event_ids": ids})
		return
	}

	survey, err := a.bot.db.GetSurvey(r.Context(), strings.TrimSpace(*req.SurveyId))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if survey == nil || !sc.canSee(survey) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("survey not found"))
		return
	}
	if survey.Archived {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("this survey is archived"))
		return
	}
	// An organization's survey only goes on that organization's events. An
	// SFLuv survey can go on any event (admins only reach this with one).
	if survey.OrganizationId != nil && !sameOrg(survey.OrganizationId, eventOrg) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("this survey belongs to another organization"))
		return
	}
	// On an affiliate's approved event, a survey that pays more per person
	// than what it has now raises the committed cost, so it goes through the
	// edit-approval queue (the event form carries it). The same or a lower
	// bonus needs no approval. Before approval, the approval itself covers it.
	if !sc.admin && reviewStatus == structs.EventReviewApproved {
		currentBonus, err := a.bot.db.EventSurveyBonus(r.Context(), eventId)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if survey.BonusSfluv > currentBonus {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte("needs_approval: this survey pays a bigger bonus than the event has now, so an SFLuv admin has to approve it. Open Edit event, choose the survey there, and submit the change for approval"))
			return
		}
	}

	if err := a.bot.db.AttachSurvey(r.Context(), ids, survey.Id, sc.user); err != nil {
		a.logger.Logf("error attaching survey %s to event %s: %s", survey.Id, eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"event_ids": ids, "survey": survey})
}

// ── Route entry points ───────────────────────────────────────────────────────

func (a *AppService) AdminListSurveys(w http.ResponseWriter, r *http.Request) {
	a.listSurveys(w, r, true)
}
func (a *AppService) AdminCreateSurvey(w http.ResponseWriter, r *http.Request) {
	a.createSurvey(w, r, true)
}
func (a *AppService) AdminGetSurvey(w http.ResponseWriter, r *http.Request) { a.getSurvey(w, r, true) }
func (a *AppService) AdminUpdateSurvey(w http.ResponseWriter, r *http.Request) {
	a.updateSurvey(w, r, true)
}
func (a *AppService) AdminArchiveSurvey(w http.ResponseWriter, r *http.Request) {
	a.archiveSurvey(w, r, true)
}
func (a *AppService) AdminSurveyResponses(w http.ResponseWriter, r *http.Request) {
	a.surveyResponses(w, r, true, false)
}
func (a *AppService) AdminSurveyResponsesCSV(w http.ResponseWriter, r *http.Request) {
	a.surveyResponses(w, r, true, true)
}
func (a *AppService) AdminAttachEventSurvey(w http.ResponseWriter, r *http.Request) {
	a.attachEventSurvey(w, r, true)
}

func (a *AppService) AffiliateListSurveys(w http.ResponseWriter, r *http.Request) {
	a.listSurveys(w, r, false)
}
func (a *AppService) AffiliateCreateSurvey(w http.ResponseWriter, r *http.Request) {
	a.createSurvey(w, r, false)
}
func (a *AppService) AffiliateGetSurvey(w http.ResponseWriter, r *http.Request) {
	a.getSurvey(w, r, false)
}
func (a *AppService) AffiliateUpdateSurvey(w http.ResponseWriter, r *http.Request) {
	a.updateSurvey(w, r, false)
}
func (a *AppService) AffiliateArchiveSurvey(w http.ResponseWriter, r *http.Request) {
	a.archiveSurvey(w, r, false)
}
func (a *AppService) AffiliateSurveyResponses(w http.ResponseWriter, r *http.Request) {
	a.surveyResponses(w, r, false, false)
}
func (a *AppService) AffiliateSurveyResponsesCSV(w http.ResponseWriter, r *http.Request) {
	a.surveyResponses(w, r, false, true)
}
func (a *AppService) AffiliateAttachEventSurvey(w http.ResponseWriter, r *http.Request) {
	a.attachEventSurvey(w, r, false)
}

// getEventSurveyLink says which library survey an event carries, and how many
// have answered it there.
func (a *AppService) getEventSurveyLink(w http.ResponseWriter, r *http.Request, admin bool) {
	sc, ok := a.surveyScopeFor(w, r, admin)
	if !ok {
		return
	}
	eventId := strings.TrimSpace(r.PathValue("id"))
	eventOrg, _, err := a.bot.db.GetEventOrganizationAndStatus(r.Context(), eventId)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !sc.admin && !sameOrg(eventOrg, sc.orgId) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	linked, err := a.bot.db.GetEventSurvey(r.Context(), eventId)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	responses, err := a.bot.db.GetEventSurveyResponses(r.Context(), eventId)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	var survey *structs.Survey
	if linked != nil && linked.SurveyId != "" {
		survey, _ = a.bot.db.GetSurvey(r.Context(), linked.SurveyId)
	}
	writeJSON(w, http.StatusOK, map[string]any{"survey": survey, "response_count": len(responses)})
}

func (a *AppService) AdminGetEventSurveyLink(w http.ResponseWriter, r *http.Request) {
	a.getEventSurveyLink(w, r, true)
}
func (a *AppService) AffiliateGetEventSurveyLink(w http.ResponseWriter, r *http.Request) {
	a.getEventSurveyLink(w, r, false)
}

// AdminReviewSurveyBonus approves or rejects an affiliate's bonus raise. An
// approval needs the faucet to cover the increase for everyone who can still
// claim it on the survey's approved events.
func (a *AppService) AdminReviewSurveyBonus(w http.ResponseWriter, r *http.Request) {
	sc, ok := a.surveyScopeFor(w, r, true)
	if !ok {
		return
	}
	survey, ok := a.loadScopedSurvey(w, r, sc)
	if !ok {
		return
	}
	if survey.PendingBonusSfluv == nil {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte("no bonus raise is waiting on this survey"))
		return
	}
	var req struct {
		Approve bool `json:"approve"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !req.Approve {
		if err := a.bot.db.SetSurveyPendingBonus(r.Context(), survey.Id, nil, sc.user); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		a.resolveVolunteerEventAlert(r.Context(), "survey_bonus:"+survey.Id, "Bonus raise rejected")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	outstanding, err := a.bot.db.SurveyOutstandingAffiliateCodes(r.Context(), survey.Id)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if *survey.PendingBonusSfluv > survey.BonusSfluv {
		delta := int64(*survey.PendingBonusSfluv-survey.BonusSfluv) * outstanding
		if !a.volunteerFaucetCanCover(r.Context(), delta) {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(fmt.Sprintf("not enough unallocated faucet balance: this raise needs %d more SFLUV", delta)))
			return
		}
	}
	if _, err := a.bot.db.ApproveSurveyPendingBonus(r.Context(), survey.Id); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	a.resolveVolunteerEventAlert(r.Context(), "survey_bonus:"+survey.Id, "Bonus raise approved")
	w.WriteHeader(http.StatusNoContent)
}

// renewChangedQuestionIds gives a question a new id when its type changed.
//
// Responses keep the questions they answered, and the CSV and averages line
// answers up by question id. A question that kept its id across a type change
// (a 1-5 rating turned into a short answer) would put ratings and text in one
// column. As a new question it gets its own column; old answers stay with the
// old one. Rewording a question, or editing a choice's options, keeps its id.
//
// A rating whose scale changes (1-5 to 1-4) is a new question for the same
// reason: a 4 out of 5 and a 4 out of 4 do not average together.
func renewChangedQuestionIds(before, after []*structs.EventSurveyQuestion) []*structs.EventSurveyQuestion {
	shapes := map[string]string{}
	shape := func(q *structs.EventSurveyQuestion) string {
		if q.Kind == structs.SurveyQuestionRating {
			return fmt.Sprintf("%s:%d", q.Kind, q.RatingMax())
		}
		return q.Kind
	}
	for _, q := range before {
		shapes[q.Id] = shape(q)
	}
	used := map[string]bool{}
	for _, q := range after {
		if was, ok := shapes[q.Id]; ok && was != shape(q) {
			q.Id = uuid.NewString()[:8]
		}
		for used[q.Id] {
			q.Id = uuid.NewString()[:8]
		}
		used[q.Id] = true
	}
	return after
}

// scopeCounts shows an organization its own figures on a shared survey:
// how many of its events use it, and how many of its volunteers answered.
func (a *AppService) scopeCounts(ctx context.Context, sc surveyScope, survey *structs.Survey) {
	if sc.admin || sc.orgId == nil || survey.OrganizationId != nil {
		return
	}
	if events, responses, err := a.bot.db.SurveyOrgCounts(ctx, survey.Id, *sc.orgId); err == nil {
		survey.EventCount, survey.ResponseCount = events, responses
	}
}

// affiliateMaySurvey says whether an organization may put this survey on its
// events: its own, or one SFLuv shares, and not archived.
func (a *AppService) affiliateMaySurvey(ctx context.Context, orgId int64, surveyId string) (bool, error) {
	survey, err := a.bot.db.GetSurvey(ctx, surveyId)
	if err != nil || survey == nil {
		return false, err
	}
	sc := surveyScope{orgId: &orgId}
	return sc.canSee(survey) && !survey.Archived, nil
}
