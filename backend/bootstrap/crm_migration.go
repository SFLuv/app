package bootstrap

import (
	"context"
	"fmt"
)

// migrateCRMBase creates what the CRM needs before it holds any records: the
// audit trail.
//
// crm_audit records the actions that matter to someone other than the person
// who took them: CRM permissions changed, an admin working in somebody's CRM
// as them, an AI agent reading it. The actor is always the real person;
// acting_as_id is who they were working as, when that was someone else.
//
// Records, sharing and mail arrive with their own migrations in later phases.
// The rows are keyed by organization so the CRM stays bound to the house
// organization even though only one organization has it today.
func migrateCRMBase(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS crm_audit(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			actor_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			acting_as_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			via TEXT NOT NULL DEFAULT 'app' CHECK (via IN ('app', 'warp', 'agent')),
			action TEXT NOT NULL,
			subject_kind TEXT,
			subject_id TEXT,
			detail JSONB NOT NULL DEFAULT '{}'::jsonb,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE INDEX IF NOT EXISTS crm_audit_org_time_idx
			ON crm_audit(organization_id, created_at DESC);
		CREATE INDEX IF NOT EXISTS crm_audit_actor_idx
			ON crm_audit(actor_id, created_at DESC);
		CREATE INDEX IF NOT EXISTS crm_audit_acting_as_idx
			ON crm_audit(acting_as_id, created_at DESC)
			WHERE acting_as_id IS NOT NULL;
	`); err != nil {
		return fmt.Errorf("error creating the CRM audit table: %w", err)
	}
	return nil
}

// migrateCRMRecords creates the CRM itself: records, the links between them,
// deal pipelines, sharing, and the timeline.
//
// Records are personal. Each has an owner, who holds it at the top level
// (manage); anyone else sees a record only through a share: to a person, to a
// notification team, or to everyone in the CRM, at view < comment < edit <
// manage (1–4). crm_level() is the single answer to "what level does this
// person hold on this record", and every list, count and check is built on
// it, so no total can include a record the person cannot open.
//
// A record with no owner, or whose owner can no longer open the CRM, is held
// by CRM admins until someone takes it over; the caller says whether the
// person is one, since that is a permission rather than a row.
func migrateCRMRecords(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS crm_companies(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			owner_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			name TEXT NOT NULL,
			domain TEXT NOT NULL DEFAULT '',
			website TEXT NOT NULL DEFAULT '',
			email TEXT NOT NULL DEFAULT '',
			phone TEXT NOT NULL DEFAULT '',
			industry TEXT NOT NULL DEFAULT '',
			address TEXT NOT NULL DEFAULT '',
			city TEXT NOT NULL DEFAULT '',
			region TEXT NOT NULL DEFAULT '',
			postal_code TEXT NOT NULL DEFAULT '',
			country TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			lifecycle_stage TEXT NOT NULL DEFAULT '',
			tags TEXT[] NOT NULL DEFAULT '{}',
			props JSONB NOT NULL DEFAULT '{}'::jsonb,
			created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE INDEX IF NOT EXISTS crm_companies_owner_idx ON crm_companies(organization_id, owner_id) WHERE deleted_at IS NULL;
		CREATE INDEX IF NOT EXISTS crm_companies_name_idx ON crm_companies(organization_id, LOWER(name)) WHERE deleted_at IS NULL;
		CREATE INDEX IF NOT EXISTS crm_companies_domain_idx ON crm_companies(organization_id, LOWER(domain)) WHERE deleted_at IS NULL AND domain <> '';

		CREATE TABLE IF NOT EXISTS crm_contacts(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			owner_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			first_name TEXT NOT NULL DEFAULT '',
			last_name TEXT NOT NULL DEFAULT '',
			-- Lowercased on write, so matching mail to a contact is an
			-- equality test.
			emails TEXT[] NOT NULL DEFAULT '{}',
			phones TEXT[] NOT NULL DEFAULT '{}',
			job_title TEXT NOT NULL DEFAULT '',
			city TEXT NOT NULL DEFAULT '',
			region TEXT NOT NULL DEFAULT '',
			country TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			lifecycle_stage TEXT NOT NULL DEFAULT '',
			lead_status TEXT NOT NULL DEFAULT '',
			tags TEXT[] NOT NULL DEFAULT '{}',
			props JSONB NOT NULL DEFAULT '{}'::jsonb,
			created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE INDEX IF NOT EXISTS crm_contacts_owner_idx ON crm_contacts(organization_id, owner_id) WHERE deleted_at IS NULL;
		CREATE INDEX IF NOT EXISTS crm_contacts_emails_idx ON crm_contacts USING GIN (emails);
		CREATE INDEX IF NOT EXISTS crm_contacts_name_idx ON crm_contacts(organization_id, LOWER(first_name || ' ' || last_name)) WHERE deleted_at IS NULL;

		CREATE TABLE IF NOT EXISTS crm_contact_companies(
			contact_id BIGINT NOT NULL REFERENCES crm_contacts(id) ON DELETE CASCADE,
			company_id BIGINT NOT NULL REFERENCES crm_companies(id) ON DELETE CASCADE,
			is_primary BOOLEAN NOT NULL DEFAULT FALSE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (contact_id, company_id)
		);
		CREATE INDEX IF NOT EXISTS crm_contact_companies_company_idx ON crm_contact_companies(company_id);

		CREATE TABLE IF NOT EXISTS crm_pipelines(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			position INT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE TABLE IF NOT EXISTS crm_stages(
			id BIGSERIAL PRIMARY KEY,
			pipeline_id BIGINT NOT NULL REFERENCES crm_pipelines(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			position INT NOT NULL DEFAULT 0,
			probability SMALLINT NOT NULL DEFAULT 0 CHECK (probability BETWEEN 0 AND 100),
			outcome TEXT NOT NULL DEFAULT 'open' CHECK (outcome IN ('open', 'won', 'lost')),
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS crm_stages_pipeline_idx ON crm_stages(pipeline_id, position);

		CREATE TABLE IF NOT EXISTS crm_deals(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			owner_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			name TEXT NOT NULL,
			-- Integer cents, never floats.
			amount_cents BIGINT,
			currency TEXT NOT NULL DEFAULT 'USD',
			pipeline_id BIGINT NOT NULL REFERENCES crm_pipelines(id),
			stage_id BIGINT NOT NULL REFERENCES crm_stages(id),
			stage_entered_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			close_date DATE,
			closed_at TIMESTAMPTZ,
			description TEXT NOT NULL DEFAULT '',
			tags TEXT[] NOT NULL DEFAULT '{}',
			props JSONB NOT NULL DEFAULT '{}'::jsonb,
			created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE INDEX IF NOT EXISTS crm_deals_owner_idx ON crm_deals(organization_id, owner_id) WHERE deleted_at IS NULL;
		CREATE INDEX IF NOT EXISTS crm_deals_stage_idx ON crm_deals(stage_id) WHERE deleted_at IS NULL;

		CREATE TABLE IF NOT EXISTS crm_deal_contacts(
			deal_id BIGINT NOT NULL REFERENCES crm_deals(id) ON DELETE CASCADE,
			contact_id BIGINT NOT NULL REFERENCES crm_contacts(id) ON DELETE CASCADE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (deal_id, contact_id)
		);
		CREATE INDEX IF NOT EXISTS crm_deal_contacts_contact_idx ON crm_deal_contacts(contact_id);
		CREATE TABLE IF NOT EXISTS crm_deal_companies(
			deal_id BIGINT NOT NULL REFERENCES crm_deals(id) ON DELETE CASCADE,
			company_id BIGINT NOT NULL REFERENCES crm_companies(id) ON DELETE CASCADE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (deal_id, company_id)
		);
		CREATE INDEX IF NOT EXISTS crm_deal_companies_company_idx ON crm_deal_companies(company_id);

		CREATE TABLE IF NOT EXISTS crm_deal_stage_history(
			id BIGSERIAL PRIMARY KEY,
			deal_id BIGINT NOT NULL REFERENCES crm_deals(id) ON DELETE CASCADE,
			from_stage_id BIGINT REFERENCES crm_stages(id) ON DELETE SET NULL,
			to_stage_id BIGINT REFERENCES crm_stages(id) ON DELETE SET NULL,
			actor_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			acting_as_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			moved_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS crm_deal_stage_history_deal_idx ON crm_deal_stage_history(deal_id, moved_at);

		-- Sharing. record_kind is company, contact or deal. A share to
		-- everyone stops at edit: managing (resharing, deleting) is never
		-- handed to the whole CRM at once.
		CREATE TABLE IF NOT EXISTS crm_shares(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			record_kind TEXT NOT NULL CHECK (record_kind IN ('company', 'contact', 'deal')),
			record_id BIGINT NOT NULL,
			subject_kind TEXT NOT NULL CHECK (subject_kind IN ('user', 'team', 'everyone')),
			subject_user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
			subject_team_id BIGINT REFERENCES notification_teams(id) ON DELETE CASCADE,
			level SMALLINT NOT NULL CHECK (level BETWEEN 1 AND 4),
			shared_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CHECK (
				(subject_kind = 'user' AND subject_user_id IS NOT NULL AND subject_team_id IS NULL) OR
				(subject_kind = 'team' AND subject_team_id IS NOT NULL AND subject_user_id IS NULL) OR
				(subject_kind = 'everyone' AND subject_user_id IS NULL AND subject_team_id IS NULL AND level <= 3)
			)
		);
		CREATE UNIQUE INDEX IF NOT EXISTS crm_shares_subject_idx
			ON crm_shares(record_kind, record_id, subject_kind, COALESCE(subject_user_id, ''), COALESCE(subject_team_id, 0));
		CREATE INDEX IF NOT EXISTS crm_shares_user_idx ON crm_shares(subject_user_id) WHERE subject_user_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS crm_shares_team_idx ON crm_shares(subject_team_id) WHERE subject_team_id IS NOT NULL;

		CREATE OR REPLACE FUNCTION crm_level(p_kind TEXT, p_id BIGINT, p_owner TEXT, p_user TEXT, p_crm_admin BOOLEAN)
		RETURNS INT LANGUAGE sql STABLE AS $fn$
			SELECT GREATEST(
				CASE
					WHEN p_owner = p_user THEN 4
					-- Held by CRM admins: nobody owns it, or its owner can no
					-- longer open the CRM (left the house organization, lost
					-- every CRM grant, or was deactivated).
					WHEN p_crm_admin AND (p_owner IS NULL OR NOT EXISTS (
						SELECT 1 FROM users u
						WHERE u.id = p_owner AND u.active AND (
							u.is_admin OR EXISTS (
								SELECT 1 FROM organization_members om
								JOIN organizations o ON o.id = om.organization_id AND o.is_house
								WHERE om.user_id = u.id AND (
									om.role IN ('admin', 'superadmin') OR EXISTS (
										SELECT 1 FROM organization_member_permissions mp
										WHERE mp.organization_id = om.organization_id AND mp.user_id = u.id AND mp.role_type = 'crm'
									)
								)
							)
						)
					)) THEN 4
					ELSE 0
				END,
				COALESCE((
					SELECT MAX(s.level) FROM crm_shares s
					WHERE s.record_kind = p_kind AND s.record_id = p_id AND (
						s.subject_kind = 'everyone'
						OR (s.subject_kind = 'user' AND s.subject_user_id = p_user)
						OR (s.subject_kind = 'team' AND EXISTS (
							SELECT 1 FROM notification_team_members m
							WHERE m.team_id = s.subject_team_id AND m.user_id = p_user
						))
					)
				), 0)
			)
		$fn$;

		-- The timeline: what people logged (activities) and what happened to
		-- the record (events). An activity can sit on several records.
		CREATE TABLE IF NOT EXISTS crm_activities(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK (kind IN ('note', 'call', 'meeting', 'task')),
			author_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			-- Set when the author was working as someone else (warp), or an
			-- agent; author_id is always the real person.
			acting_as_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			via TEXT NOT NULL DEFAULT 'app' CHECK (via IN ('app', 'warp', 'agent')),
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			-- call
			direction TEXT NOT NULL DEFAULT '' CHECK (direction IN ('', 'inbound', 'outbound')),
			duration_minutes INT,
			outcome TEXT NOT NULL DEFAULT '',
			-- meeting
			ends_at TIMESTAMPTZ,
			location TEXT NOT NULL DEFAULT '',
			-- task
			assignee_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			due_at TIMESTAMPTZ,
			priority TEXT NOT NULL DEFAULT '' CHECK (priority IN ('', 'low', 'medium', 'high')),
			reminder_at TIMESTAMPTZ,
			reminded_at TIMESTAMPTZ,
			done_at TIMESTAMPTZ,
			-- Everyone @mentioned in the body, for notifications.
			mentions TEXT[] NOT NULL DEFAULT '{}',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE INDEX IF NOT EXISTS crm_activities_tasks_idx
			ON crm_activities(assignee_id, due_at) WHERE kind = 'task' AND deleted_at IS NULL AND done_at IS NULL;
		CREATE INDEX IF NOT EXISTS crm_activities_reminders_idx
			ON crm_activities(reminder_at) WHERE kind = 'task' AND deleted_at IS NULL AND done_at IS NULL AND reminded_at IS NULL;

		CREATE TABLE IF NOT EXISTS crm_activity_records(
			activity_id BIGINT NOT NULL REFERENCES crm_activities(id) ON DELETE CASCADE,
			record_kind TEXT NOT NULL CHECK (record_kind IN ('company', 'contact', 'deal')),
			record_id BIGINT NOT NULL,
			PRIMARY KEY (activity_id, record_kind, record_id)
		);
		CREATE INDEX IF NOT EXISTS crm_activity_records_record_idx ON crm_activity_records(record_kind, record_id);

		CREATE TABLE IF NOT EXISTS crm_events(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			record_kind TEXT NOT NULL CHECK (record_kind IN ('company', 'contact', 'deal')),
			record_id BIGINT NOT NULL,
			actor_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			acting_as_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			via TEXT NOT NULL DEFAULT 'app' CHECK (via IN ('app', 'warp', 'agent')),
			kind TEXT NOT NULL,
			detail JSONB NOT NULL DEFAULT '{}'::jsonb,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS crm_events_record_idx ON crm_events(record_kind, record_id, created_at DESC);
		CREATE INDEX IF NOT EXISTS crm_events_org_idx ON crm_events(organization_id, created_at DESC);

		-- What everyone in the CRM shares: custom fields, tags.
		CREATE TABLE IF NOT EXISTS crm_properties(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			object_kind TEXT NOT NULL CHECK (object_kind IN ('company', 'contact', 'deal')),
			key TEXT NOT NULL,
			label TEXT NOT NULL,
			field_type TEXT NOT NULL CHECK (field_type IN ('text', 'textarea', 'number', 'date', 'select', 'checkbox', 'url', 'email', 'phone')),
			options JSONB NOT NULL DEFAULT '[]'::jsonb,
			position INT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (organization_id, object_kind, key)
		);
		CREATE TABLE IF NOT EXISTS crm_tags(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			color TEXT NOT NULL DEFAULT 'gray',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE UNIQUE INDEX IF NOT EXISTS crm_tags_name_idx ON crm_tags(organization_id, LOWER(name));

		-- Saved views are personal.
		CREATE TABLE IF NOT EXISTS crm_views(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			object_kind TEXT NOT NULL CHECK (object_kind IN ('company', 'contact', 'deal')),
			name TEXT NOT NULL,
			config JSONB NOT NULL DEFAULT '{}'::jsonb,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS crm_views_owner_idx ON crm_views(owner_id, object_kind);
	`); err != nil {
		return fmt.Errorf("error creating the CRM record tables: %w", err)
	}
	return nil
}

// migrateCRMWarp creates warp sessions: a CRM admin working in somebody else's
// CRM, as them. A session is the admin's own (admin_id), lasts at most an hour,
// and is never extended; the person it was about sees it the next time they
// open the CRM (seen_at records that they did).
func migrateCRMWarp(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS crm_warp_sessions(
			id TEXT PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			admin_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			target_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			reason TEXT NOT NULL DEFAULT '',
			started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			expires_at TIMESTAMPTZ NOT NULL,
			ended_at TIMESTAMPTZ,
			seen_at TIMESTAMPTZ
		);
		CREATE INDEX IF NOT EXISTS crm_warp_sessions_target_idx ON crm_warp_sessions(target_id, started_at DESC);
		CREATE INDEX IF NOT EXISTS crm_warp_sessions_admin_idx ON crm_warp_sessions(admin_id, started_at DESC);
	`); err != nil {
		return fmt.Errorf("error creating CRM warp sessions: %w", err)
	}
	return nil
}

// migrateCRMMail creates what the CRM keeps of mail, which is as little as it
// can: the accounts people connected (tokens sealed with
// CONNECTORS_ENCRYPTION_KEY, never stored in the clear), sign-ins in
// progress, and the threads someone chose to link to a record. Everything
// else is read from Gmail live and never stored.
func migrateCRMMail(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS crm_mail_accounts(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			email TEXT NOT NULL,
			google_sub TEXT NOT NULL,
			refresh_token_sealed TEXT NOT NULL,
			access_token_sealed TEXT NOT NULL DEFAULT '',
			access_expires_at TIMESTAMPTZ,
			scopes TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'needs_auth')),
			last_error TEXT NOT NULL DEFAULT '',
			last_synced_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (user_id, google_sub)
		);

		-- A sign-in in progress, looked up by the hash of its state. Single
		-- use, ten minutes.
		CREATE TABLE IF NOT EXISTS crm_mail_oauth_states(
			state_hash TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			verifier_sealed TEXT NOT NULL,
			return_to TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			expires_at TIMESTAMPTZ NOT NULL
		);

		CREATE TABLE IF NOT EXISTS crm_mail_threads(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			-- Kept when the account is disconnected: a linked thread is CRM
			-- data now, though it stops following new replies.
			account_id BIGINT REFERENCES crm_mail_accounts(id) ON DELETE SET NULL,
			owner_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			gmail_thread_id TEXT NOT NULL,
			subject TEXT NOT NULL DEFAULT '',
			participants TEXT[] NOT NULL DEFAULT '{}',
			last_message_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			message_count INT NOT NULL DEFAULT 0,
			linked_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE UNIQUE INDEX IF NOT EXISTS crm_mail_threads_gmail_idx
			ON crm_mail_threads(account_id, gmail_thread_id) WHERE account_id IS NOT NULL;

		CREATE TABLE IF NOT EXISTS crm_mail_thread_links(
			thread_id BIGINT NOT NULL REFERENCES crm_mail_threads(id) ON DELETE CASCADE,
			record_kind TEXT NOT NULL CHECK (record_kind IN ('company', 'contact', 'deal')),
			record_id BIGINT NOT NULL,
			linked_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			acting_as_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			linked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (thread_id, record_kind, record_id)
		);
		CREATE INDEX IF NOT EXISTS crm_mail_thread_links_record_idx ON crm_mail_thread_links(record_kind, record_id);

		CREATE TABLE IF NOT EXISTS crm_mail_messages(
			id BIGSERIAL PRIMARY KEY,
			thread_id BIGINT NOT NULL REFERENCES crm_mail_threads(id) ON DELETE CASCADE,
			gmail_message_id TEXT NOT NULL,
			from_addr TEXT NOT NULL DEFAULT '',
			to_addrs TEXT[] NOT NULL DEFAULT '{}',
			cc_addrs TEXT[] NOT NULL DEFAULT '{}',
			subject TEXT NOT NULL DEFAULT '',
			snippet TEXT NOT NULL DEFAULT '',
			body_text TEXT NOT NULL DEFAULT '',
			body_html TEXT NOT NULL DEFAULT '',
			sent_at TIMESTAMPTZ NOT NULL,
			direction TEXT NOT NULL DEFAULT 'in' CHECK (direction IN ('in', 'out')),
			attachments JSONB NOT NULL DEFAULT '[]'::jsonb,
			UNIQUE (thread_id, gmail_message_id)
		);
		CREATE INDEX IF NOT EXISTS crm_mail_messages_thread_idx ON crm_mail_messages(thread_id, sent_at);

		CREATE TABLE IF NOT EXISTS crm_mail_templates(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			owner_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			shared BOOLEAN NOT NULL DEFAULT FALSE,
			name TEXT NOT NULL,
			subject TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		-- A thread someone unlinked from a record: automatic linking leaves
		-- that pair alone afterwards.
		CREATE TABLE IF NOT EXISTS crm_mail_link_dismissals(
			account_id BIGINT NOT NULL REFERENCES crm_mail_accounts(id) ON DELETE CASCADE,
			gmail_thread_id TEXT NOT NULL,
			record_kind TEXT NOT NULL,
			record_id BIGINT NOT NULL,
			dismissed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (account_id, gmail_thread_id, record_kind, record_id)
		);

		-- One person's CRM preferences.
		CREATE TABLE IF NOT EXISTS crm_user_settings(
			user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			-- Link mail with known contacts automatically. Off: suggestions only.
			auto_link_mail BOOLEAN NOT NULL DEFAULT FALSE,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`); err != nil {
		return fmt.Errorf("error creating the CRM mail tables: %w", err)
	}
	return nil
}

// migrateCRMItemLinks creates the links from CRM records to SFLUV items: a
// user account, partner organization, merchant location, wallet,
// transaction, workflow, volunteer event, support request or form
// submission. Only the item's type and id are stored, with the label it had
// when linked; the item itself is read live.
func migrateCRMItemLinks(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS crm_item_links(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			record_kind TEXT NOT NULL CHECK (record_kind IN ('company', 'contact', 'deal')),
			record_id BIGINT NOT NULL,
			item_type TEXT NOT NULL,
			item_ref TEXT NOT NULL,
			label TEXT NOT NULL DEFAULT '',
			linked_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			acting_as_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			linked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (record_kind, record_id, item_type, item_ref)
		);
		CREATE INDEX IF NOT EXISTS crm_item_links_item_idx ON crm_item_links(item_type, item_ref);
	`); err != nil {
		return fmt.Errorf("error creating CRM item links: %w", err)
	}
	return nil
}

// migrateCRMEmail adds email groups and mass email.
//
// An email group is a list of addresses kept for sending to. It belongs to the
// CRM as a whole. Three groups fill themselves from elsewhere in the app (the
// accounts that agreed to email, the SFLuv organization's members, the
// confirmed volunteer list); their rows here carry a system_key and their
// members are read live, never copied. The rest hold their members in
// crm_email_group_members.
//
// A mass email is written as blocks, sent through Mailgun to every address in
// its groups when its scheduled time comes, and keeps one row per recipient:
// what happened to them, and the unsubscribe token in their copy. Anyone who
// unsubscribes lands in crm_email_suppressions and is never sent mass email
// again, whichever group they are in.
func migrateCRMEmail(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS crm_email_groups(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			system_key TEXT CHECK (system_key IN ('approved_email', 'sfluv_team', 'volunteer_list')),
			created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE UNIQUE INDEX IF NOT EXISTS crm_email_groups_system_idx
			ON crm_email_groups(organization_id, system_key) WHERE system_key IS NOT NULL;
		CREATE UNIQUE INDEX IF NOT EXISTS crm_email_groups_name_idx
			ON crm_email_groups(organization_id, LOWER(name)) WHERE deleted_at IS NULL AND system_key IS NULL;

		CREATE TABLE IF NOT EXISTS crm_email_group_members(
			group_id BIGINT NOT NULL REFERENCES crm_email_groups(id) ON DELETE CASCADE,
			-- Lowercased on write, so membership is an equality test.
			email TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'import')),
			added_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			added_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (group_id, email)
		);
		CREATE INDEX IF NOT EXISTS crm_email_group_members_email_idx ON crm_email_group_members(email);

		CREATE TABLE IF NOT EXISTS crm_email_suppressions(
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			email TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT 'unsubscribed',
			mass_email_id BIGINT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (organization_id, email)
		);

		CREATE TABLE IF NOT EXISTS crm_mass_emails(
			id BIGSERIAL PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			subject TEXT NOT NULL DEFAULT '',
			preheader TEXT NOT NULL DEFAULT '',
			headline TEXT NOT NULL DEFAULT '',
			blocks JSONB NOT NULL DEFAULT '[]'::jsonb,
			group_ids BIGINT[] NOT NULL DEFAULT '{}',
			exclude_group_ids BIGINT[] NOT NULL DEFAULT '{}',
			reply_to TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'draft'
				CHECK (status IN ('draft', 'scheduled', 'sending', 'sent', 'failed', 'cancelled')),
			scheduled_at TIMESTAMPTZ,
			started_at TIMESTAMPTZ,
			finished_at TIMESTAMPTZ,
			last_error TEXT NOT NULL DEFAULT '',
			created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			updated_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE INDEX IF NOT EXISTS crm_mass_emails_due_idx
			ON crm_mass_emails(status, scheduled_at) WHERE deleted_at IS NULL;

		CREATE TABLE IF NOT EXISTS crm_mass_email_recipients(
			mass_email_id BIGINT NOT NULL REFERENCES crm_mass_emails(id) ON DELETE CASCADE,
			email TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'queued'
				CHECK (status IN ('queued', 'sent', 'skipped_declined', 'skipped_unsubscribed', 'skipped_invalid', 'failed')),
			-- Random, and only in this person's copy: following it unsubscribes
			-- exactly this address.
			unsubscribe_token TEXT NOT NULL,
			provider_id TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			attempts INT NOT NULL DEFAULT 0,
			sent_at TIMESTAMPTZ,
			PRIMARY KEY (mass_email_id, email)
		);
		CREATE UNIQUE INDEX IF NOT EXISTS crm_mass_email_recipients_token_idx ON crm_mass_email_recipients(unsubscribe_token);
		CREATE INDEX IF NOT EXISTS crm_mass_email_recipients_status_idx ON crm_mass_email_recipients(mass_email_id, status);

		-- Images put in mass email. Served publicly, as an email client can't
		-- sign in; ids are random and unguessable.
		CREATE TABLE IF NOT EXISTS crm_email_images(
			id TEXT PRIMARY KEY,
			organization_id BIGINT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			content_type TEXT NOT NULL,
			data BYTEA NOT NULL,
			size_bytes INT NOT NULL,
			uploaded_by TEXT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`); err != nil {
		return fmt.Errorf("error creating CRM email tables: %w", err)
	}
	return nil
}

// migrateCRMDonorPipeline renames the first pipeline the CRM seeds from a
// sales pipeline to a donor pipeline, wherever it still has its seeded name and
// stage names (a pipeline or stage someone renamed is left alone), and puts any
// deal quoted in SFLUV into dollars: deals are gifts, counted in dollars.
func migrateCRMDonorPipeline(ctx context.Context, pools *MigrationPools) error {
	_, err := pools.App.Exec(ctx, `
		UPDATE crm_stages s
		SET name = v.new_name,
			probability = CASE WHEN s.probability = v.old_probability THEN v.new_probability ELSE s.probability END
		FROM crm_pipelines p,
			(VALUES
				('Lead', 'Identified', 10, 10),
				('Qualified', 'Cultivating', 25, 25),
				('Proposal sent', 'Ask made', 50, 50),
				('Negotiation', 'Pledged', 75, 90),
				('Won', 'Received', 100, 100),
				('Lost', 'Declined', 0, 0)
			) AS v(old_name, new_name, old_probability, new_probability)
		WHERE s.pipeline_id = p.id AND p.name = 'Sales pipeline' AND s.name = v.old_name;

		UPDATE crm_pipelines SET name = 'Donor pipeline' WHERE name = 'Sales pipeline';

		UPDATE crm_deals SET currency = 'USD' WHERE currency <> 'USD';
	`)
	return err
}

// migrateCRMCalendarContacts brings Google Calendar and Google Contacts into
// the CRM beside Gmail, on the same connection.
//
//   - Calls and meetings become one kind: a meeting. Every logged call is
//     moved over as a meeting that ended when the call did, keeping its
//     direction, outcome and length, which still show on it. 'call' stays
//     allowed in the column so an old client's write can't fail, but the API
//     records it as a meeting.
//   - A meeting has guests (teammates, contacts and other addresses, with
//     their replies), an agenda the guests see (the notes stay in the CRM),
//     and, when it was put on a calendar, which connection's calendar, the
//     event, its links and whether the two still agree.
//   - Contacts sync: per connection, whether the person's Google Contacts are
//     copied into their CRM, Google's sync token for the next pass, and which
//     Google contact each CRM contact came from or was saved to.
func migrateCRMCalendarContacts(ctx context.Context, pools *MigrationPools) error {
	if _, err := pools.App.Exec(ctx, `
		ALTER TABLE crm_activities
			ADD COLUMN IF NOT EXISTS agenda TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS attendees JSONB NOT NULL DEFAULT '[]'::jsonb,
			ADD COLUMN IF NOT EXISTS calendar_account_id BIGINT REFERENCES crm_mail_accounts(id) ON DELETE SET NULL,
			ADD COLUMN IF NOT EXISTS calendar_event_id TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS calendar_link TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS meet_link TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS calendar_status TEXT NOT NULL DEFAULT ''
				CHECK (calendar_status IN ('', 'synced', 'error', 'cancelled')),
			ADD COLUMN IF NOT EXISTS calendar_error TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS calendar_synced_at TIMESTAMPTZ;
		CREATE INDEX IF NOT EXISTS crm_activities_calendar_idx
			ON crm_activities(calendar_synced_at NULLS FIRST)
			WHERE calendar_event_id <> '' AND deleted_at IS NULL;

		UPDATE crm_activities SET
			kind = 'meeting',
			title = CASE WHEN title <> '' THEN title
				WHEN direction = 'inbound' THEN 'Incoming call'
				WHEN direction = 'outbound' THEN 'Call'
				ELSE 'Call' END,
			ends_at = COALESCE(ends_at, CASE WHEN duration_minutes > 0
				THEN occurred_at + make_interval(mins => duration_minutes) END),
			updated_at = NOW()
		WHERE kind = 'call';

		CREATE TABLE IF NOT EXISTS crm_google_contact_sync(
			account_id BIGINT PRIMARY KEY REFERENCES crm_mail_accounts(id) ON DELETE CASCADE,
			enabled BOOLEAN NOT NULL DEFAULT FALSE,
			sync_token TEXT NOT NULL DEFAULT '',
			last_synced_at TIMESTAMPTZ,
			last_error TEXT NOT NULL DEFAULT '',
			added INT NOT NULL DEFAULT 0,
			linked INT NOT NULL DEFAULT 0,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE TABLE IF NOT EXISTS crm_google_contact_links(
			account_id BIGINT NOT NULL REFERENCES crm_mail_accounts(id) ON DELETE CASCADE,
			resource_name TEXT NOT NULL,
			contact_id BIGINT NOT NULL REFERENCES crm_contacts(id) ON DELETE CASCADE,
			etag TEXT NOT NULL DEFAULT '',
			synced_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (account_id, resource_name)
		);
		CREATE INDEX IF NOT EXISTS crm_google_contact_links_contact_idx ON crm_google_contact_links(contact_id);
	`); err != nil {
		return fmt.Errorf("error adding CRM calendar and contacts: %w", err)
	}
	return nil
}
