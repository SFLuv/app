package handlers

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SFLuv/app/backend/bot"
	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Event surveys. An admin attaches a short feedback survey to a volunteer
// event, with a bonus. Someone who redeemed one of the event's QR codes scans
// it again (the "third scan") and gets the survey instead of "already
// redeemed"; answering pays the bonus once per person per event, through the
// same PayoutService gate as every other reward. See
// docs/features/event-surveys.md.
//
// /redeem is untouched: it is unauthenticated and older apps read its
// plain-text answers. Everything here is signed in, and a survey is matched to
// the person by their own wallets, never by an address the client sends.

const (
	maxSurveyQuestions     = 12
	maxSurveyOptions       = 8
	maxSurveyPromptChars   = 300
	maxSurveyOptionChars   = 120
	maxSurveyIntroChars    = 1000
	maxSurveyTextAnswer    = 1000
	maxSurveyBonusSfluv    = 100
	maxSurveyRequestBytes  = 64 << 10
	surveyPayoutTimeout    = 3 * time.Minute
	surveyLookupTimeoutSec = 10
)

// validateSurveyRequest cleans an admin's survey and returns a message for the
// first problem, if any.
func validateSurveyRequest(req *structs.EventSurveyRequest) (*structs.EventSurvey, string) {
	survey := &structs.EventSurvey{
		Intro:      strings.TrimSpace(req.Intro),
		BonusSfluv: req.BonusSfluv,
		Questions:  []*structs.EventSurveyQuestion{},
	}
	if utf8.RuneCountInString(survey.Intro) > maxSurveyIntroChars {
		return nil, "the introduction is too long"
	}
	if survey.BonusSfluv > maxSurveyBonusSfluv {
		return nil, fmt.Sprintf("the bonus can be at most %d SFLUV", maxSurveyBonusSfluv)
	}
	if len(req.Questions) == 0 {
		return nil, "add at least one question"
	}
	if len(req.Questions) > maxSurveyQuestions {
		return nil, fmt.Sprintf("a survey can have at most %d questions", maxSurveyQuestions)
	}
	seen := map[string]bool{}
	for i, q := range req.Questions {
		if q == nil {
			return nil, "a question is empty"
		}
		n := i + 1
		clean := &structs.EventSurveyQuestion{
			Id:       strings.TrimSpace(q.Id),
			Kind:     strings.TrimSpace(q.Kind),
			Prompt:   strings.TrimSpace(q.Prompt),
			Required: q.Required,
		}
		if clean.Id == "" {
			clean.Id = uuid.NewString()[:8]
		}
		if seen[clean.Id] {
			clean.Id = uuid.NewString()[:8]
		}
		seen[clean.Id] = true
		if clean.Prompt == "" {
			return nil, fmt.Sprintf("question %d needs a question", n)
		}
		if utf8.RuneCountInString(clean.Prompt) > maxSurveyPromptChars {
			return nil, fmt.Sprintf("question %d is too long", n)
		}
		switch clean.Kind {
		case structs.SurveyQuestionRating, structs.SurveyQuestionText:
		case structs.SurveyQuestionChoice:
			for _, o := range q.Options {
				o = strings.TrimSpace(o)
				if o == "" {
					continue
				}
				if utf8.RuneCountInString(o) > maxSurveyOptionChars {
					return nil, fmt.Sprintf("an answer in question %d is too long", n)
				}
				clean.Options = append(clean.Options, o)
			}
			if len(clean.Options) < 2 {
				return nil, fmt.Sprintf("question %d needs at least two answers to choose from", n)
			}
			if len(clean.Options) > maxSurveyOptions {
				return nil, fmt.Sprintf("question %d can have at most %d answers", n, maxSurveyOptions)
			}
		default:
			return nil, fmt.Sprintf("question %d has an unknown type", n)
		}
		survey.Questions = append(survey.Questions, clean)
	}
	return survey, ""
}

// validateSurveyAnswers checks answers against the questions and returns them
// in question order, dropping anything that answers no question.
func validateSurveyAnswers(questions []*structs.EventSurveyQuestion, answers []*structs.EventSurveyAnswer) ([]*structs.EventSurveyAnswer, string) {
	byId := map[string]*structs.EventSurveyAnswer{}
	for _, a := range answers {
		if a != nil {
			byId[strings.TrimSpace(a.QuestionId)] = a
		}
	}
	out := []*structs.EventSurveyAnswer{}
	for i, q := range questions {
		n := i + 1
		a := byId[q.Id]
		clean := &structs.EventSurveyAnswer{QuestionId: q.Id}
		answered := false
		if a != nil {
			switch q.Kind {
			case structs.SurveyQuestionRating:
				if a.Rating != nil {
					if *a.Rating < 1 || *a.Rating > 5 {
						return nil, fmt.Sprintf("question %d needs a rating from 1 to 5", n)
					}
					r := *a.Rating
					clean.Rating = &r
					answered = true
				}
			case structs.SurveyQuestionChoice:
				choice := strings.TrimSpace(a.Choice)
				if choice != "" {
					valid := false
					for _, o := range q.Options {
						if o == choice {
							valid = true
							break
						}
					}
					if !valid {
						return nil, fmt.Sprintf("question %d: pick one of the answers", n)
					}
					clean.Choice = choice
					answered = true
				}
			case structs.SurveyQuestionText:
				text := strings.TrimSpace(a.Text)
				if utf8.RuneCountInString(text) > maxSurveyTextAnswer {
					return nil, fmt.Sprintf("the answer to question %d is too long", n)
				}
				if text != "" {
					clean.Text = text
					answered = true
				}
			}
		}
		if !answered {
			if q.Required {
				return nil, fmt.Sprintf("question %d needs an answer", n)
			}
			continue
		}
		out = append(out, clean)
	}
	return out, ""
}

// userAddresses returns every address that belongs to the user: their wallets'
// EOA and smart addresses and their primary wallet.
func (s *BotService) userAddresses(ctx context.Context, userId string) ([]string, error) {
	out := []string{}
	if user, err := s.appDb.GetUserById(ctx, userId); err == nil && user != nil && user.PrimaryWalletAddress != "" {
		out = append(out, user.PrimaryWalletAddress)
	}
	wallets, err := s.appDb.GetWalletsByUser(ctx, userId)
	if err != nil {
		return nil, err
	}
	for _, w := range wallets {
		if w.EoaAddress != "" {
			out = append(out, w.EoaAddress)
		}
		if w.SmartAddress != nil && *w.SmartAddress != "" {
			out = append(out, *w.SmartAddress)
		}
		out = append(out, w.MergedWallets...)
	}
	return out, nil
}

// surveyFor works out what a signed-in person sees for an event's survey.
// A nil view with a nil error means there is nothing for them: no survey, or
// they never redeemed for this event. redeemedBy is the address they redeemed
// with, which the bonus goes to.
func (s *BotService) surveyFor(ctx context.Context, eventId string, userId string) (view *structs.EventSurveyView, survey *structs.EventSurvey, redeemedBy string, err error) {
	survey, err = s.db.GetEventSurvey(ctx, eventId)
	if err != nil || survey == nil {
		return nil, nil, "", err
	}
	target, err := s.db.GetEventSurveyTarget(ctx, eventId)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, "", nil
		}
		return nil, nil, "", err
	}
	addresses, err := s.userAddresses(ctx, userId)
	if err != nil {
		return nil, nil, "", err
	}
	redeemedBy, err = s.db.EventRedemptionAddress(ctx, eventId, addresses)
	if err != nil {
		return nil, nil, "", err
	}
	if redeemedBy == "" {
		return nil, nil, "", nil
	}

	view = &structs.EventSurveyView{
		EventId:    eventId,
		EventTitle: target.Title,
		StartAt:    target.StartAt,
		Intro:      survey.Intro,
		Questions:  survey.Questions,
		BonusSfluv: survey.BonusSfluv,
		ClosesAt:   target.ClosesAt,
		Status:     "open",
	}
	response, err := s.db.GetEventSurveyResponse(ctx, eventId, userId)
	if err != nil {
		return nil, nil, "", err
	}
	if response != nil {
		view.Status = "answered"
		view.PayoutState = publicSurveyPayoutState(response.PayoutState)
		view.BonusSfluv = response.BonusSfluv
		// Stays reachable after answering: a bonus refused for want of a W-9,
		// or one that failed to send, is claimed by submitting again.
		return view, survey, redeemedBy, nil
	}
	if target.Cancelled || (target.ClosesAt != 0 && target.ClosesAt < time.Now().Unix()) {
		view.Status = "closed"
	}
	return view, survey, redeemedBy, nil
}

// publicSurveyPayoutState folds the internal states a client never needs to
// tell apart.
func publicSurveyPayoutState(state string) string {
	switch state {
	case "sending", "unconfirmed":
		return structs.SurveyPayoutPending
	}
	return state
}

// GetEventSurveyByCode answers the third scan: given a QR code, is there a
// survey this signed-in person can take (or has taken) for its event? 404 when
// not — the client then shows the redeem answer it already had.
func (s *BotService) GetEventSurveyByCode(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	code := normalizeRedeemCode(r.PathValue("code"))
	if code == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), surveyLookupTimeoutSec*time.Second)
	defer cancel()

	eventId, err := s.db.GetCodeEventId(ctx, code)
	if err != nil || eventId == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	view, _, _, err := s.surveyFor(ctx, eventId, *userDid)
	if err != nil {
		fmt.Printf("error loading survey for code %s: %s\n", code, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if view == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// GetEventSurvey returns an event's survey for a signed-in person who redeemed
// for it.
func (s *BotService) GetEventSurvey(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	eventId := strings.TrimSpace(r.PathValue("event_id"))
	view, _, _, err := s.surveyFor(r.Context(), eventId, *userDid)
	if err != nil {
		fmt.Printf("error loading survey for event %s: %s\n", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if view == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// SubmitEventSurvey saves a person's answers and pays the bonus. Submitting
// again after answering does not change the answers; it only retries a bonus
// that was refused for want of a W-9 or that failed to send.
func (s *BotService) SubmitEventSurvey(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	eventId := strings.TrimSpace(r.PathValue("event_id"))

	body, err := io.ReadAll(io.LimitReader(r.Body, maxSurveyRequestBytes))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var req structs.EventSurveyResponseRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("could not read your answers"))
		return
	}

	view, survey, redeemedBy, err := s.surveyFor(r.Context(), eventId, *userDid)
	if err != nil {
		fmt.Printf("error loading survey for event %s: %s\n", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if view == nil {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("there is no survey for you on this event"))
		return
	}

	var response *db.EventSurveyResponseRow
	if view.Status == "answered" {
		response, err = s.db.GetEventSurveyResponse(r.Context(), eventId, *userDid)
		if err != nil || response == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	} else {
		if view.Status == "closed" {
			w.WriteHeader(http.StatusGone)
			w.Write([]byte("this survey has closed"))
			return
		}
		answers, msg := validateSurveyAnswers(survey.Questions, req.Answers)
		if msg != "" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(msg))
			return
		}
		state := structs.SurveyPayoutPending
		if survey.BonusSfluv == 0 {
			state = structs.SurveyPayoutNone
		}
		response, _, err = s.db.InsertEventSurveyResponse(r.Context(), &structs.EventSurveyResponse{
			EventId:     eventId,
			UserId:      *userDid,
			Address:     strings.ToLower(redeemedBy),
			Questions:   survey.Questions,
			Answers:     answers,
			BonusSfluv:  survey.BonusSfluv,
			PayoutState: state,
		})
		if err != nil || response == nil {
			fmt.Printf("error saving survey response for event %s user %s: %v\n", eventId, *userDid, err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}

	writeJSON(w, http.StatusOK, s.payEventSurveyBonus(response))
}

// payEventSurveyBonus sends a response's bonus if it is owed and not already
// paid, held or on its way, and says what happened.
func (s *BotService) payEventSurveyBonus(response *db.EventSurveyResponseRow) structs.EventSurveySubmitResponse {
	out := structs.EventSurveySubmitResponse{
		PayoutState: publicSurveyPayoutState(response.PayoutState),
		BonusSfluv:  response.BonusSfluv,
	}
	if response.BonusSfluv == 0 || response.PayoutState == structs.SurveyPayoutNone {
		out.PayoutState = structs.SurveyPayoutNone
		out.Message = "Thanks for your feedback!"
		return out
	}

	ctx, cancel := context.WithTimeout(context.Background(), surveyPayoutTimeout)
	defer cancel()

	attempt, claimed, err := s.db.ClaimEventSurveyPayoutAttempt(ctx, response.Id)
	if err != nil {
		fmt.Printf("error claiming survey payout %d: %s\n", response.Id, err)
		out.PayoutState = structs.SurveyPayoutPending
		out.Message = surveyPayoutMessage(out.PayoutState, response.BonusSfluv)
		return out
	}
	if !claimed {
		// Paid, held or already being sent: nothing to do but say so.
		out.Message = surveyPayoutMessage(out.PayoutState, response.BonusSfluv)
		return out
	}

	setState := func(state string, ledgerId *int64) {
		if err := s.db.SetEventSurveyPayout(context.Background(), response.Id, state, ledgerId); err != nil {
			fmt.Printf("error recording survey payout %d as %s: %s\n", response.Id, state, err)
		}
	}

	multiplier, err := getTokenMultiplier()
	if err != nil || s.payouts == nil {
		setState(structs.SurveyPayoutFailed, nil)
		out.PayoutState = structs.SurveyPayoutFailed
		out.Message = surveyPayoutMessage(out.PayoutState, response.BonusSfluv)
		return out
	}
	amountBase := new(big.Int).Mul(multiplier, new(big.Int).SetUint64(response.BonusSfluv))

	// A new key per attempt: a refused payout's ledger row is cancelled and a
	// retry under the same key would only report that refusal again.
	key := fmt.Sprintf("survey:%s:%s:%d", response.EventId, response.UserId, attempt)
	result, payErr := s.payouts.Pay(ctx, PayoutRequest{
		IdempotencyKey:   key,
		UserID:           response.UserId,
		RecipientAddress: response.Address,
		AmountBase:       amountBase,
		Source:           db.PayoutSourceEventSurvey,
		SourceRef:        strconv.FormatInt(response.Id, 10),
	})
	switch {
	case payErr != nil && bot.ShouldRevertRedemption(payErr):
		fmt.Printf("survey bonus %d was not sent: %s\n", response.Id, payErr)
		setState(structs.SurveyPayoutFailed, nil)
		out.PayoutState = structs.SurveyPayoutFailed
	case payErr != nil:
		// Submitted, outcome unknown. The ledger's confirmation sweep settles
		// it; this response is not retried from here.
		fmt.Printf("survey bonus %d is unconfirmed: %s\n", response.Id, payErr)
		setState("unconfirmed", nil)
		out.PayoutState = structs.SurveyPayoutPending
	case result != nil && result.Blocked:
		setState(structs.SurveyPayoutBlocked, &result.LedgerID)
		out.PayoutState = structs.SurveyPayoutBlocked
		out.TaxYear = result.TaxYear
	case result != nil && result.Escrowed:
		setState(structs.SurveyPayoutEscrowed, &result.LedgerID)
		out.PayoutState = structs.SurveyPayoutEscrowed
		out.TaxYear = result.TaxYear
	default:
		var ledgerId *int64
		if result != nil {
			ledgerId = &result.LedgerID
		}
		setState(structs.SurveyPayoutPaid, ledgerId)
		out.PayoutState = structs.SurveyPayoutPaid
	}
	out.Message = surveyPayoutMessage(out.PayoutState, response.BonusSfluv)
	return out
}

func surveyPayoutMessage(state string, bonus uint64) string {
	switch state {
	case structs.SurveyPayoutPaid:
		return fmt.Sprintf("Thanks for your feedback! +%d SFLUV is on its way to your wallet.", bonus)
	case structs.SurveyPayoutEscrowed:
		return fmt.Sprintf("Thanks for your feedback! Your %d SFLUV is saved: complete your W-9 in the SFLuv app and we'll send it over.", bonus)
	case structs.SurveyPayoutBlocked:
		return fmt.Sprintf("Thanks, your answers are in. We couldn't send the %d SFLUV yet: complete your W-9 in the SFLuv app, then scan your code again to claim it.", bonus)
	case structs.SurveyPayoutFailed:
		return fmt.Sprintf("Thanks, your answers are in. Sending the %d SFLUV didn't work just now: scan your code again in a few minutes to claim it.", bonus)
	case structs.SurveyPayoutNone:
		return "Thanks for your feedback!"
	}
	return fmt.Sprintf("Thanks for your feedback! Your %d SFLUV is still confirming. Check your wallet in a few minutes.", bonus)
}

// ── Admin ────────────────────────────────────────────────────────────────────

// AdminGetEventSurvey returns an event's survey and how many have answered.
func (s *BotService) AdminGetEventSurvey(w http.ResponseWriter, r *http.Request) {
	eventId := strings.TrimSpace(r.PathValue("id"))
	survey, err := s.db.GetEventSurvey(r.Context(), eventId)
	if err != nil {
		fmt.Printf("error loading survey for event %s: %s\n", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	responses, err := s.db.GetEventSurveyResponses(r.Context(), eventId)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"survey":         survey,
		"response_count": len(responses),
	})
}

// AdminSetEventSurvey attaches or replaces an event's survey, and by default
// every later occurrence of its series.
func (s *BotService) AdminSetEventSurvey(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	eventId := strings.TrimSpace(r.PathValue("id"))
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSurveyRequestBytes))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var req structs.EventSurveyRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("could not read the survey"))
		return
	}
	target, err := s.db.GetEventSurveyTarget(r.Context(), eventId)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !target.IsVolunteer {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("surveys can only go on volunteer events"))
		return
	}
	survey, msg := validateSurveyRequest(&req)
	if msg != "" {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(msg))
		return
	}
	ids := []string{eventId}
	if req.ApplyToSeries {
		if series, err := s.db.SeriesEventIdsFrom(r.Context(), eventId); err == nil && len(series) > 0 {
			ids = series
		}
	}
	if err := s.db.SetEventSurvey(r.Context(), ids, survey, *userDid); err != nil {
		fmt.Printf("error saving survey for event %s: %s\n", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	saved, _ := s.db.GetEventSurvey(r.Context(), eventId)
	writeJSON(w, http.StatusOK, map[string]any{"survey": saved, "event_ids": ids})
}

// AdminDeleteEventSurvey removes the survey (from later occurrences too when
// ?series=true). Responses already given are kept.
func (s *BotService) AdminDeleteEventSurvey(w http.ResponseWriter, r *http.Request) {
	eventId := strings.TrimSpace(r.PathValue("id"))
	ids := []string{eventId}
	if r.URL.Query().Get("series") == "true" {
		if series, err := s.db.SeriesEventIdsFrom(r.Context(), eventId); err == nil && len(series) > 0 {
			ids = series
		}
	}
	if err := s.db.DeleteEventSurvey(r.Context(), ids); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// adminSurveyResponses loads an event's responses with each person's name and
// email from the app database.
func (s *BotService) adminSurveyResponses(ctx context.Context, eventId string) ([]*structs.EventSurveyResponse, error) {
	rows, err := s.db.GetEventSurveyResponses(ctx, eventId)
	if err != nil {
		return nil, err
	}
	out := make([]*structs.EventSurveyResponse, 0, len(rows))
	users := map[string]*structs.User{}
	for _, row := range rows {
		resp := row.EventSurveyResponse
		resp.PayoutState = publicSurveyPayoutState(resp.PayoutState)
		user, ok := users[resp.UserId]
		if !ok {
			user, _ = s.appDb.GetUserByIdIncludingInactive(ctx, resp.UserId)
			users[resp.UserId] = user
		}
		if user != nil {
			if user.Name != nil {
				resp.Name = *user.Name
			}
			if user.Email != nil {
				resp.Email = *user.Email
			}
		}
		out = append(out, &resp)
	}
	return out, nil
}

// AdminGetEventSurveyResponses lists an event's survey responses.
func (s *BotService) AdminGetEventSurveyResponses(w http.ResponseWriter, r *http.Request) {
	eventId := strings.TrimSpace(r.PathValue("id"))
	responses, err := s.adminSurveyResponses(r.Context(), eventId)
	if err != nil {
		fmt.Printf("error loading survey responses for event %s: %s\n", eventId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	survey, _ := s.db.GetEventSurvey(r.Context(), eventId)
	writeJSON(w, http.StatusOK, map[string]any{"survey": survey, "responses": responses})
}

// AdminDownloadEventSurveyResponses is the same as a CSV, one column per
// question. Questions are taken from the responses themselves, so a survey
// edited part way through still lines every answer up with what was asked.
func (s *BotService) AdminDownloadEventSurveyResponses(w http.ResponseWriter, r *http.Request) {
	eventId := strings.TrimSpace(r.PathValue("id"))
	responses, err := s.adminSurveyResponses(r.Context(), eventId)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	type column struct{ id, prompt string }
	columns := []column{}
	seen := map[string]bool{}
	for _, resp := range responses {
		for _, q := range resp.Questions {
			if !seen[q.Id] {
				seen[q.Id] = true
				columns = append(columns, column{q.Id, q.Prompt})
			}
		}
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"survey-%s.csv\"", eventId))
	cw := csv.NewWriter(w)
	header := []string{"submitted_at", "name", "email", "wallet", "bonus_sfluv", "bonus_status"}
	for _, c := range columns {
		header = append(header, c.prompt)
	}
	_ = cw.Write(header)
	for _, resp := range responses {
		answers := map[string]string{}
		for _, a := range resp.Answers {
			switch {
			case a.Rating != nil:
				answers[a.QuestionId] = strconv.Itoa(*a.Rating)
			case a.Choice != "":
				answers[a.QuestionId] = a.Choice
			default:
				answers[a.QuestionId] = a.Text
			}
		}
		line := []string{
			time.Unix(resp.SubmittedAt, 0).UTC().Format(time.RFC3339),
			resp.Name, resp.Email, resp.Address,
			strconv.FormatUint(resp.BonusSfluv, 10), resp.PayoutState,
		}
		for _, c := range columns {
			line = append(line, answers[c.id])
		}
		_ = cw.Write(line)
	}
	cw.Flush()
}
