package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The survey library (v1.1): surveys as their own records, linked to events
// through event_surveys.survey_id. See docs/features/event-surveys.md.

const surveyColumns = `
	s.id, s.organization_id, s.owner, s.title, s.intro, s.questions, s.bonus_sfluv,
	s.archived_at IS NOT NULL, s.shared, s.pending_bonus_sfluv, s.created_at, s.updated_at,
	(SELECT COUNT(*) FROM event_surveys es WHERE es.survey_id = s.id),
	(SELECT COUNT(*) FROM event_survey_responses r WHERE r.survey_id = s.id)
`

func scanSurvey(row pgx.Row) (*structs.Survey, error) {
	out := &structs.Survey{}
	var questions []byte
	var created, updated time.Time
	if err := row.Scan(&out.Id, &out.OrganizationId, &out.Owner, &out.Title, &out.Intro, &questions,
		&out.BonusSfluv, &out.Archived, &out.Shared, &out.PendingBonusSfluv, &created, &updated, &out.EventCount, &out.ResponseCount); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(questions, &out.Questions); err != nil {
		return nil, err
	}
	out.CreatedAt = created.Unix()
	out.UpdatedAt = updated.Unix()
	return out, nil
}

// GetSurvey returns a library survey, or nil.
func (s *BotDB) GetSurvey(ctx context.Context, id string) (*structs.Survey, error) {
	out, err := scanSurvey(s.db.QueryRow(ctx, `SELECT `+surveyColumns+` FROM surveys s WHERE s.id = $1;`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return out, err
}

// ListSurveys lists library surveys, newest first. allOrgs lists every
// survey (admins); otherwise orgId's own, plus SFLuv's shared surveys that are
// not archived.
func (s *BotDB) ListSurveys(ctx context.Context, allOrgs bool, orgId *int64, includeArchived bool) ([]*structs.Survey, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+surveyColumns+` FROM surveys s
		WHERE ($1 OR s.organization_id IS NOT DISTINCT FROM $2
				OR (s.shared AND s.organization_id IS NULL AND s.archived_at IS NULL))
			AND ($3 OR s.archived_at IS NULL)
		ORDER BY s.archived_at IS NOT NULL, s.updated_at DESC;
	`, allOrgs, orgId, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("error listing surveys: %w", err)
	}
	defer rows.Close()
	out := []*structs.Survey{}
	for rows.Next() {
		survey, err := scanSurvey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, survey)
	}
	return out, rows.Err()
}

func (s *BotDB) CreateSurvey(ctx context.Context, survey *structs.Survey) (string, error) {
	questions, err := json.Marshal(survey.Questions)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	if _, err := s.db.Exec(ctx, `
		INSERT INTO surveys (id, organization_id, owner, title, intro, questions, bonus_sfluv, shared)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8);
	`, id, survey.OrganizationId, survey.Owner, survey.Title, survey.Intro, questions, survey.BonusSfluv,
		survey.Shared && survey.OrganizationId == nil); err != nil {
		return "", fmt.Errorf("error creating survey: %w", err)
	}
	return id, nil
}

// UpdateSurvey edits a survey's content. Its organization never changes here.
func (s *BotDB) UpdateSurvey(ctx context.Context, survey *structs.Survey) error {
	questions, err := json.Marshal(survey.Questions)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE surveys
		SET title = $2, intro = $3, questions = $4, bonus_sfluv = $5,
			shared = $6 AND organization_id IS NULL, updated_at = NOW()
		WHERE id = $1;
	`, survey.Id, survey.Title, survey.Intro, questions, survey.BonusSfluv, survey.Shared)
	return err
}

func (s *BotDB) SetSurveyArchived(ctx context.Context, id string, archived bool) error {
	_, err := s.db.Exec(ctx, `
		UPDATE surveys SET archived_at = CASE WHEN $2 THEN COALESCE(archived_at, NOW()) ELSE NULL END, updated_at = NOW()
		WHERE id = $1;
	`, id, archived)
	return err
}

// AttachSurvey links a library survey to each of the given events (replacing
// whatever they had).
func (s *BotDB) AttachSurvey(ctx context.Context, eventIds []string, surveyId string, by string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	for _, id := range eventIds {
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_surveys (event_id, survey_id, intro, questions, bonus_sfluv, updated_by)
			VALUES ($1, $2, '', NULL, 0, $3)
			ON CONFLICT (event_id) DO UPDATE SET
				survey_id = EXCLUDED.survey_id,
				updated_by = EXCLUDED.updated_by,
				updated_at = NOW();
		`, id, surveyId, by); err != nil {
			return fmt.Errorf("error attaching survey: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// GetSurveyEvents lists the events a survey is attached to, with response
// counts. orgId narrows it to one organization's events (an affiliate looking
// at a shared survey); nil lists them all.
func (s *BotDB) GetSurveyEvents(ctx context.Context, surveyId string, orgId *int64) ([]structs.SurveyEventUse, error) {
	rows, err := s.db.Query(ctx, `
		SELECT e.id, COALESCE(e.title, ''), e.start_at,
			(SELECT COUNT(*) FROM event_survey_responses r WHERE r.event_id = e.id)
		FROM event_surveys es
		JOIN events e ON e.id = es.event_id
		WHERE es.survey_id = $1
			AND ($2::BIGINT IS NULL OR NULLIF(e.organization_id, 0) = $2)
		ORDER BY e.start_at DESC;
	`, surveyId, orgId)
	if err != nil {
		return nil, fmt.Errorf("error loading survey events: %w", err)
	}
	defer rows.Close()
	out := []structs.SurveyEventUse{}
	for rows.Next() {
		var u structs.SurveyEventUse
		if err := rows.Scan(&u.EventId, &u.Title, &u.StartAt, &u.ResponseCount); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetSurveyResponses lists a survey's responses across its events, or for one
// event when eventId is set. orgId narrows them to one organization's events.
func (s *BotDB) GetSurveyResponses(ctx context.Context, surveyId string, eventId string, orgId *int64) ([]*EventSurveyResponseRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+surveyResponseColumns+` FROM event_survey_responses
		WHERE survey_id = $1 AND ($2 = '' OR event_id = $2)
			AND ($3::BIGINT IS NULL OR event_id IN (
				SELECT id FROM events WHERE NULLIF(organization_id, 0) = $3))
		ORDER BY submitted_at ASC, id ASC;
	`, surveyId, eventId, orgId)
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

// GetEventOrganizationId returns an event's organization (nil = SFLuv-hosted)
// and review status.
func (s *BotDB) GetEventOrganizationAndStatus(ctx context.Context, eventId string) (*int64, string, error) {
	var orgId *int64
	var status string
	err := s.db.QueryRow(ctx, `
		SELECT NULLIF(organization_id, 0), COALESCE(review_status, '') FROM events WHERE id = $1;
	`, eventId).Scan(&orgId, &status)
	return orgId, status, err
}

// EventSurveyBonus is the bonus per person on an event's survey, 0 when it
// has none.
func (s *BotDB) EventSurveyBonus(ctx context.Context, eventId string) (uint64, error) {
	var bonus uint64
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(sv.bonus_sfluv, es.bonus_sfluv, 0)
		FROM event_surveys es
		LEFT JOIN surveys sv ON sv.id = es.survey_id
		WHERE es.event_id = $1;
	`, eventId).Scan(&bonus)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return bonus, err
}

// SurveyOutstandingAffiliateCodes counts, across the approved affiliate events
// a survey is on that have not ended, the people who could still claim its
// bonus: codes minus bonuses already paid or held. A bonus raise needs that
// many times the increase.
func (s *BotDB) SurveyOutstandingAffiliateCodes(ctx context.Context, surveyId string) (int64, error) {
	var n int64
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(GREATEST(
			(SELECT COUNT(*) FROM codes c WHERE c.event = e.id)
			- (SELECT COUNT(*) FROM event_survey_responses r
			   WHERE r.event_id = e.id AND r.payout_state IN ('paid', 'escrowed', 'unconfirmed', 'sending')),
			0)), 0)
		FROM event_surveys es
		JOIN events e ON e.id = es.event_id
		WHERE es.survey_id = $1
			AND NULLIF(e.organization_id, 0) IS NOT NULL
			AND e.review_status = 'approved'
			AND e.cancelled_at IS NULL
			AND (COALESCE(e.qr_expires_at, e.expiration, 0) = 0
				OR COALESCE(e.qr_expires_at, e.expiration) > EXTRACT(EPOCH FROM NOW()));
	`, surveyId).Scan(&n)
	return n, err
}

func (s *BotDB) SetSurveyPendingBonus(ctx context.Context, id string, bonus *uint64, by string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE surveys
		SET pending_bonus_sfluv = $2,
			pending_bonus_by = CASE WHEN $2::INTEGER IS NULL THEN NULL ELSE $3 END,
			pending_bonus_at = CASE WHEN $2::INTEGER IS NULL THEN NULL ELSE NOW() END,
			updated_at = NOW()
		WHERE id = $1;
	`, id, bonus, by)
	return err
}

// ApproveSurveyPendingBonus makes the requested bonus the survey's bonus.
func (s *BotDB) ApproveSurveyPendingBonus(ctx context.Context, id string) (bool, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE surveys
		SET bonus_sfluv = pending_bonus_sfluv,
			pending_bonus_sfluv = NULL, pending_bonus_by = NULL, pending_bonus_at = NULL,
			updated_at = NOW()
		WHERE id = $1 AND pending_bonus_sfluv IS NOT NULL;
	`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// SurveyOrgCounts counts one organization's events that use a survey, and the
// responses from them: what an affiliate is shown for a shared survey.
func (s *BotDB) SurveyOrgCounts(ctx context.Context, surveyId string, orgId int64) (int, int, error) {
	var events, responses int
	err := s.db.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM event_surveys es JOIN events e ON e.id = es.event_id
			 WHERE es.survey_id = $1 AND NULLIF(e.organization_id, 0) = $2),
			(SELECT COUNT(*) FROM event_survey_responses r JOIN events e ON e.id = r.event_id
			 WHERE r.survey_id = $1 AND NULLIF(e.organization_id, 0) = $2);
	`, surveyId, orgId).Scan(&events, &responses)
	return events, responses, err
}
