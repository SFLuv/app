package bootstrap

import (
	"context"
	"fmt"
)

// migrateEventSurveys is the 1.90 migration body: a short feedback survey on a
// volunteer event, opened by scanning the event's QR code again after
// redeeming it, and paid for with a bonus. See docs/features/event-surveys.md.
//
// Both tables are in the bot database beside events and redemptions. The user
// on a response is a soft reference into the app database's users.
func migrateEventSurveys(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.Bot.Exec(ctx, `
		-- One survey per event. Questions are JSON: [{id, kind, prompt,
		-- options, required}], kind is rating | choice | text.
		CREATE TABLE IF NOT EXISTS event_surveys(
			event_id    TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
			intro       TEXT NOT NULL DEFAULT '',
			questions   JSONB NOT NULL,
			bonus_sfluv INTEGER NOT NULL DEFAULT 0,
			updated_by  TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		-- One response per person per event. The questions are copied in, so a
		-- later edit to the survey never changes what an answer meant.
		CREATE TABLE IF NOT EXISTS event_survey_responses(
			id               BIGSERIAL PRIMARY KEY,
			event_id         TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
			user_id          TEXT NOT NULL,
			address          TEXT NOT NULL,
			questions        JSONB NOT NULL,
			answers          JSONB NOT NULL,
			bonus_sfluv      INTEGER NOT NULL DEFAULT 0,
			-- none | pending | paid | escrowed | blocked | failed
			payout_state     TEXT NOT NULL DEFAULT 'pending',
			payout_attempt   INTEGER NOT NULL DEFAULT 0,
			payout_ledger_id BIGINT,
			submitted_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (event_id, user_id)
		);
		CREATE INDEX IF NOT EXISTS event_survey_responses_event_idx
			ON event_survey_responses(event_id, submitted_at);
	`); err != nil {
		return fmt.Errorf("error adding event surveys: %w", err)
	}
	return nil
}
