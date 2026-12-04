package bootstrap

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// migrateSurveyLibrary is the 1.98 migration body: surveys become their own
// records (a library), and an event links to one. One survey can sit on many
// events. See docs/features/event-surveys.md.
//
// v1 (1.97) stored the questions on each event. Each group of v1 events that
// share a series (or a lone event) and carry identical questions, intro and
// bonus becomes one library survey. Question ids are kept, so responses
// already given still line up with their questions. The per-event columns stay
// as a read fallback and are dropped in a later release.
func migrateSurveyLibrary(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.Bot.Exec(ctx, `
		-- organization_id NULL = SFLuv's own survey, as on events.
		CREATE TABLE IF NOT EXISTS surveys(
			id              TEXT PRIMARY KEY,
			organization_id BIGINT,
			owner           TEXT NOT NULL DEFAULT '',
			title           TEXT NOT NULL,
			intro           TEXT NOT NULL DEFAULT '',
			questions       JSONB NOT NULL,
			bonus_sfluv     INTEGER NOT NULL DEFAULT 0,
			archived_at     TIMESTAMPTZ,
			created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS surveys_organization_idx ON surveys(organization_id);

		-- An affiliate raising the bonus on a survey that approved events use:
		-- the new figure waits here until an admin approves it.
		ALTER TABLE surveys
			ADD COLUMN IF NOT EXISTS pending_bonus_sfluv INTEGER,
			ADD COLUMN IF NOT EXISTS pending_bonus_by TEXT,
			ADD COLUMN IF NOT EXISTS pending_bonus_at TIMESTAMPTZ;

		-- An SFLuv survey every affiliate can attach to its own events (read
		-- only for them; each sees only its own events' responses).
		ALTER TABLE surveys
			ADD COLUMN IF NOT EXISTS shared BOOLEAN NOT NULL DEFAULT FALSE;

		ALTER TABLE event_surveys
			ADD COLUMN IF NOT EXISTS survey_id TEXT REFERENCES surveys(id);
		ALTER TABLE event_surveys ALTER COLUMN questions DROP NOT NULL;
		CREATE INDEX IF NOT EXISTS event_surveys_survey_idx ON event_surveys(survey_id);

		ALTER TABLE event_survey_responses
			ADD COLUMN IF NOT EXISTS survey_id TEXT;
		CREATE INDEX IF NOT EXISTS event_survey_responses_survey_idx
			ON event_survey_responses(survey_id, submitted_at);
	`); err != nil {
		return fmt.Errorf("error adding the survey library: %w", err)
	}

	rows, err := pools.Bot.Query(ctx, `
		SELECT
			COALESCE(e.series_id, e.id) AS group_id,
			MD5(es.intro || '|' || es.questions::text || '|' || es.bonus_sfluv::text) AS content_key,
			MIN(COALESCE(e.title, '')) AS title,
			MIN(NULLIF(e.organization_id, 0)) AS organization_id,
			MIN(es.updated_by) AS owner,
			ARRAY_AGG(es.event_id) AS event_ids
		FROM event_surveys es
		JOIN events e ON e.id = es.event_id
		WHERE es.survey_id IS NULL AND es.questions IS NOT NULL
		GROUP BY 1, 2;
	`)
	if err != nil {
		return fmt.Errorf("error reading v1 event surveys: %w", err)
	}
	type group struct {
		title    string
		orgId    *int64
		owner    string
		eventIds []string
	}
	groups := []group{}
	for rows.Next() {
		var g group
		var groupId, contentKey string
		if err := rows.Scan(&groupId, &contentKey, &g.title, &g.orgId, &g.owner, &g.eventIds); err != nil {
			rows.Close()
			return fmt.Errorf("error reading v1 event survey group: %w", err)
		}
		groups = append(groups, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, g := range groups {
		id := uuid.NewString()
		title := g.title
		if title == "" {
			title = "Event survey"
		}
		tx, err := pools.Bot.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO surveys (id, organization_id, owner, title, intro, questions, bonus_sfluv)
			SELECT $1, $2, $3, $4, intro, questions, bonus_sfluv
			FROM event_surveys WHERE event_id = $5;
		`, id, g.orgId, g.owner, title+" feedback", g.eventIds[0]); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("error creating library survey: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE event_surveys SET survey_id = $1 WHERE event_id = ANY($2);`, id, g.eventIds); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("error linking events to library survey: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE event_survey_responses SET survey_id = $1 WHERE event_id = ANY($2) AND survey_id IS NULL;`, id, g.eventIds); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("error linking responses to library survey: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}
