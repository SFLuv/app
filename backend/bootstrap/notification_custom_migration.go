package bootstrap

import (
	"context"
	"fmt"
)

// migrateTeamCustomNotifications is the 1.101 migration body.
//
// An organization's fiscal year end, as a month and a day, which its admins
// set. The house organization's is June 30, a year starting July 1, until they
// set another; a house organization made after this reads the same default in
// code.
//
// And custom notifications: reminders a notification team sets for itself,
// with a label and a schedule. Each posts under its own topic, "custom.<id>",
// which is routed to its team by an ordinary notification_routes row written
// beside it, so the team's rules decide who on the team is told. next_run_at
// is when it next goes out, worked out by the backend from the schedule; the
// scheduler takes whatever is due.
func migrateTeamCustomNotifications(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		ALTER TABLE organizations
			ADD COLUMN IF NOT EXISTS fiscal_year_end_month SMALLINT,
			ADD COLUMN IF NOT EXISTS fiscal_year_end_day SMALLINT;

		DO $$
		BEGIN
			IF NOT EXISTS (
				SELECT 1 FROM pg_constraint WHERE conname = 'organizations_fiscal_year_end_valid'
			) THEN
				ALTER TABLE organizations ADD CONSTRAINT organizations_fiscal_year_end_valid CHECK (
					(fiscal_year_end_month IS NULL AND fiscal_year_end_day IS NULL)
					OR (fiscal_year_end_month BETWEEN 1 AND 12 AND fiscal_year_end_day BETWEEN 1 AND 31)
				);
			END IF;
		END
		$$;

		UPDATE organizations
		SET fiscal_year_end_month = 6, fiscal_year_end_day = 30
		WHERE is_house AND fiscal_year_end_month IS NULL;

		CREATE TABLE IF NOT EXISTS notification_team_custom(
			id BIGSERIAL PRIMARY KEY,
			team_id BIGINT NOT NULL REFERENCES notification_teams(id) ON DELETE CASCADE,
			label TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			schedule JSONB NOT NULL,
			paused BOOLEAN NOT NULL DEFAULT FALSE,
			next_run_at TIMESTAMPTZ,
			last_run_at TIMESTAMPTZ,
			created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS notification_team_custom_team_idx
			ON notification_team_custom(team_id);
		CREATE INDEX IF NOT EXISTS notification_team_custom_due_idx
			ON notification_team_custom(next_run_at) WHERE NOT paused;
	`); err != nil {
		return fmt.Errorf("error adding fiscal year ends and custom notifications: %w", err)
	}
	return nil
}
