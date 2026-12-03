package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Event surveys live in the bot database beside events and redemptions. See
// docs/features/event-surveys.md.

// GetEventSurvey returns the event's survey, or nil when it has none.
func (s *BotDB) GetEventSurvey(ctx context.Context, eventId string) (*structs.EventSurvey, error) {
	var survey structs.EventSurvey
	var questions []byte
	var updatedAt time.Time
	// A library survey when linked (v1.1), else the v1 per-event copy.
	err := s.db.QueryRow(ctx, `
		SELECT es.event_id,
			COALESCE(sv.intro, es.intro),
			COALESCE(sv.questions, es.questions),
			COALESCE(sv.bonus_sfluv, es.bonus_sfluv),
			es.updated_by,
			COALESCE(sv.updated_at, es.updated_at),
			COALESCE(es.survey_id, ''),
			COALESCE(sv.title, '')
		FROM event_surveys es
		LEFT JOIN surveys sv ON sv.id = es.survey_id
		WHERE es.event_id = $1;
	`, eventId).Scan(&survey.EventId, &survey.Intro, &questions, &survey.BonusSfluv, &survey.UpdatedBy, &updatedAt, &survey.SurveyId, &survey.Title)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("error loading event survey: %w", err)
	}
	if err := json.Unmarshal(questions, &survey.Questions); err != nil {
		return nil, fmt.Errorf("error reading event survey questions: %w", err)
	}
	survey.UpdatedAt = updatedAt.Unix()
	return &survey, nil
}

// HasEventSurveys reports which of the given events have a survey.
func (s *BotDB) HasEventSurveys(ctx context.Context, eventIds []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(eventIds) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT event_id FROM event_surveys WHERE event_id = ANY($1);`, eventIds)
	if err != nil {
		return nil, fmt.Errorf("error loading event surveys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetEventSurvey writes the same survey onto each of the given events.
func (s *BotDB) SetEventSurvey(ctx context.Context, eventIds []string, survey *structs.EventSurvey, updatedBy string) error {
	questions, err := json.Marshal(survey.Questions)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	for _, id := range eventIds {
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_surveys (event_id, intro, questions, bonus_sfluv, updated_by)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (event_id) DO UPDATE SET
				intro = EXCLUDED.intro,
				questions = EXCLUDED.questions,
				bonus_sfluv = EXCLUDED.bonus_sfluv,
				updated_by = EXCLUDED.updated_by,
				updated_at = NOW();
		`, id, survey.Intro, questions, survey.BonusSfluv, updatedBy); err != nil {
			return fmt.Errorf("error saving event survey: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// DeleteEventSurvey removes the survey from each of the given events. Responses
// already given stay.
func (s *BotDB) DeleteEventSurvey(ctx context.Context, eventIds []string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM event_surveys WHERE event_id = ANY($1);`, eventIds)
	if err != nil {
		return fmt.Errorf("error removing event survey: %w", err)
	}
	return nil
}

// EventSurveyTarget is the event facts a survey needs.
type EventSurveyTarget struct {
	EventId     string
	Title       string
	StartAt     int64
	ClosesAt    int64 // the event's QR expiry; 0 means never
	IsVolunteer bool
	Cancelled   bool
}

func (s *BotDB) GetEventSurveyTarget(ctx context.Context, eventId string) (*EventSurveyTarget, error) {
	t := &EventSurveyTarget{}
	err := s.db.QueryRow(ctx, `
		SELECT id, COALESCE(title, ''), start_at,
			COALESCE(qr_expires_at, expiration, 0),
			COALESCE(is_volunteer, FALSE),
			cancelled_at IS NOT NULL
		FROM events WHERE id = $1;
	`, eventId).Scan(&t.EventId, &t.Title, &t.StartAt, &t.ClosesAt, &t.IsVolunteer, &t.Cancelled)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// GetCodeEventId returns the event a QR code belongs to.
func (s *BotDB) GetCodeEventId(ctx context.Context, code string) (string, error) {
	var eventId string
	err := s.db.QueryRow(ctx, `SELECT COALESCE(event, '') FROM codes WHERE id = $1;`, code).Scan(&eventId)
	return eventId, err
}

// EventRedemptionAddress returns which of the given addresses redeemed a code
// for the event, or "" when none did. Addresses are compared lowercased.
func (s *BotDB) EventRedemptionAddress(ctx context.Context, eventId string, addresses []string) (string, error) {
	if len(addresses) == 0 {
		return "", nil
	}
	lowered := make([]string, 0, len(addresses))
	for _, a := range addresses {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			lowered = append(lowered, a)
		}
	}
	var address string
	err := s.db.QueryRow(ctx, `
		SELECT r.address
		FROM redemptions r
		JOIN codes c ON c.id = r.code
		WHERE c.event = $1 AND LOWER(r.address) = ANY($2)
		ORDER BY r.id ASC
		LIMIT 1;
	`, eventId, lowered).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return address, err
}

// EventSurveyResponseRow is a stored response with its payout bookkeeping.
type EventSurveyResponseRow struct {
	structs.EventSurveyResponse
	PayoutAttempt int
}

func scanSurveyResponse(row pgx.Row) (*EventSurveyResponseRow, error) {
	out := &EventSurveyResponseRow{}
	var questions, answers []byte
	var submittedAt time.Time
	if err := row.Scan(&out.Id, &out.EventId, &out.UserId, &out.Address, &questions, &answers,
		&out.BonusSfluv, &out.PayoutState, &out.PayoutAttempt, &submittedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(questions, &out.Questions); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(answers, &out.Answers); err != nil {
		return nil, err
	}
	out.SubmittedAt = submittedAt.Unix()
	return out, nil
}

const surveyResponseColumns = `id, event_id, user_id, address, questions, answers, bonus_sfluv, payout_state, payout_attempt, submitted_at`

// GetEventSurveyResponse returns this person's response to the event's survey,
// or nil when they have not answered.
func (s *BotDB) GetEventSurveyResponse(ctx context.Context, eventId string, userId string) (*EventSurveyResponseRow, error) {
	row, err := scanSurveyResponse(s.db.QueryRow(ctx, `
		SELECT `+surveyResponseColumns+` FROM event_survey_responses
		WHERE event_id = $1 AND user_id = $2;
	`, eventId, userId))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return row, err
}

// InsertEventSurveyResponse stores a response. Created is false when this person
// had already answered; the stored row is returned either way.
func (s *BotDB) InsertEventSurveyResponse(ctx context.Context, r *structs.EventSurveyResponse) (*EventSurveyResponseRow, bool, error) {
	questions, err := json.Marshal(r.Questions)
	if err != nil {
		return nil, false, err
	}
	answers, err := json.Marshal(r.Answers)
	if err != nil {
		return nil, false, err
	}
	row, err := scanSurveyResponse(s.db.QueryRow(ctx, `
		INSERT INTO event_survey_responses (event_id, user_id, address, questions, answers, bonus_sfluv, payout_state, survey_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, (SELECT survey_id FROM event_surveys WHERE event_id = $1))
		ON CONFLICT (event_id, user_id) DO NOTHING
		RETURNING `+surveyResponseColumns+`;
	`, r.EventId, r.UserId, r.Address, questions, answers, r.BonusSfluv, r.PayoutState))
	if errors.Is(err, pgx.ErrNoRows) {
		existing, err := s.GetEventSurveyResponse(ctx, r.EventId, r.UserId)
		return existing, false, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("error saving survey response: %w", err)
	}
	return row, true, nil
}

// ClaimEventSurveyPayoutAttempt moves a response's bonus to a new attempt and
// returns its number. Only a response whose bonus is not paid, held or in
// flight can be claimed, so two submits can never both send.
func (s *BotDB) ClaimEventSurveyPayoutAttempt(ctx context.Context, id int64) (int, bool, error) {
	var attempt int
	err := s.db.QueryRow(ctx, `
		UPDATE event_survey_responses
		SET payout_attempt = payout_attempt + 1, payout_state = 'sending', updated_at = NOW()
		WHERE id = $1 AND payout_state IN ('pending', 'blocked', 'failed')
		RETURNING payout_attempt;
	`, id).Scan(&attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return attempt, true, nil
}

func (s *BotDB) SetEventSurveyPayout(ctx context.Context, id int64, state string, ledgerId *int64) error {
	_, err := s.db.Exec(ctx, `
		UPDATE event_survey_responses
		SET payout_state = $2, payout_ledger_id = COALESCE($3, payout_ledger_id), updated_at = NOW()
		WHERE id = $1;
	`, id, state, ledgerId)
	return err
}

// GetEventSurveyResponses lists every response to an event's survey, oldest first.
func (s *BotDB) GetEventSurveyResponses(ctx context.Context, eventId string) ([]*EventSurveyResponseRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+surveyResponseColumns+` FROM event_survey_responses
		WHERE event_id = $1 ORDER BY submitted_at ASC, id ASC;
	`, eventId)
	if err != nil {
		return nil, fmt.Errorf("error loading survey responses: %w", err)
	}
	defer rows.Close()
	out := []*EventSurveyResponseRow{}
	for rows.Next() {
		r, err := scanSurveyResponse(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
