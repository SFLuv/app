package bootstrap

import (
	"context"
	"fmt"
)

// migrateEventWaivers is the 1.89 migration body: waivers attached to volunteer
// events, so a volunteer signs them as part of signing up. See
// docs/features/event-waivers.md.
//
// Events live in the bot database and forms in the app database, so nothing
// here can be a foreign key across the two. event_waivers.form_id and the new
// signature columns that point at events and signups are soft references.
func migrateEventWaivers(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.Bot.Exec(ctx, `
		-- Which waivers an event requires. Every attached waiver is required.
		CREATE TABLE IF NOT EXISTS event_waivers(
			event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
			form_id  TEXT NOT NULL,
			position INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (event_id, form_id)
		);
		CREATE INDEX IF NOT EXISTS event_waivers_form_idx ON event_waivers(form_id);

		-- The link in a "please sign the waiver" reminder. Made when the first
		-- reminder goes out, so most signups never get one.
		ALTER TABLE event_signups
			ADD COLUMN IF NOT EXISTS waiver_token TEXT NOT NULL DEFAULT '';
		CREATE UNIQUE INDEX IF NOT EXISTS event_signups_waiver_token_idx
			ON event_signups(waiver_token) WHERE waiver_token <> '';
	`); err != nil {
		return fmt.Errorf("error adding event waivers: %w", err)
	}

	if _, err := pools.App.Exec(ctx, `
		-- Who signed, in a form a later signup can be matched against.
		ALTER TABLE site_form_signatures
			ADD COLUMN IF NOT EXISTS user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			ADD COLUMN IF NOT EXISTS signer_email TEXT,
			ADD COLUMN IF NOT EXISTS event_id TEXT,
			ADD COLUMN IF NOT EXISTS signup_id TEXT;

		CREATE INDEX IF NOT EXISTS site_form_signatures_form_user_idx
			ON site_form_signatures(form_id, user_id)
			WHERE withdrawn_at IS NULL AND user_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS site_form_signatures_form_email_idx
			ON site_form_signatures(form_id, signer_email)
			WHERE withdrawn_at IS NULL AND signer_email IS NOT NULL;
		CREATE INDEX IF NOT EXISTS site_form_signatures_signup_idx
			ON site_form_signatures(signup_id)
			WHERE signup_id IS NOT NULL;

		-- Signatures from the public Forms page, where the contact was an email.
		UPDATE site_form_signatures
		SET signer_email = LOWER(TRIM(contact))
		WHERE signer_email IS NULL
			AND contact ~* '^[^@\s]+@[^@\s]+\.[^@\s]+$';

		-- An edit the editor marked as a material change: everyone who signed an
		-- earlier version has to sign again before their next event signup.
		ALTER TABLE site_form_versions
			ADD COLUMN IF NOT EXISTS requires_resign BOOLEAN NOT NULL DEFAULT FALSE;

		-- A to-do in the notification bell: it stays there, seen or not, until
		-- the thing it asks for is done (here, signing an event's waivers). One
		-- live to-do per user and key, so repeated reminders don't pile up.
		ALTER TABLE user_notifications
			ADD COLUMN IF NOT EXISTS task_key TEXT,
			ADD COLUMN IF NOT EXISTS task_resolved_at TIMESTAMPTZ;
		CREATE UNIQUE INDEX IF NOT EXISTS user_notifications_live_task_idx
			ON user_notifications(user_id, task_key)
			WHERE task_key IS NOT NULL AND task_resolved_at IS NULL;
	`); err != nil {
		return fmt.Errorf("error adding signature matching columns: %w", err)
	}
	return nil
}
