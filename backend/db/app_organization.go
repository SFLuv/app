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

var (
	ErrOrgNameTaken          = errors.New("organization name is already taken")
	ErrOrgNotFound           = errors.New("organization not found")
	ErrOrgAlreadyMember      = errors.New("user already belongs to an organization")
	ErrOrgNotMember          = errors.New("user is not a member of this organization")
	ErrOrgSuperadminRequired = errors.New("organization must retain a superadmin")
	ErrOrgInviteInvalid      = errors.New("invite is invalid or expired")
	ErrOrgInviteEmail        = errors.New("invite was issued for a different email")
	ErrOrgInsufficientFunds  = errors.New("insufficient organization balance")
)

func NormalizeOrgName(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(name)), " "))
}

// syncMemberRoleFlagsTx recomputes users.is_affiliate / is_proposer /
// is_supervisor for every member of the org (and, for removed users, clears
// them) based on the org's approved roles. Keeping the user flags in sync lets
// the existing frontend role UI keep working unchanged.
func syncMemberRoleFlagsTx(ctx context.Context, tx pgx.Tx, orgId int64, extraUsers ...string) error {
	_, err := tx.Exec(ctx, `
		WITH org_roles AS (
			SELECT role_type
			FROM organization_roles
			WHERE organization_id = $1 AND status = 'approved'
		),
		affected AS (
			SELECT user_id FROM organization_members WHERE organization_id = $1
			UNION
			SELECT UNNEST($2::TEXT[])
		)
		UPDATE users u
		SET
			is_affiliate = CASE
				WHEN om.user_id IS NOT NULL THEN EXISTS (SELECT 1 FROM org_roles WHERE role_type = 'affiliate')
				ELSE FALSE
			END,
			is_proposer = CASE
				WHEN om.user_id IS NOT NULL THEN EXISTS (SELECT 1 FROM org_roles WHERE role_type = 'proposer')
				ELSE FALSE
			END,
			is_supervisor = CASE
				WHEN om.user_id IS NOT NULL THEN EXISTS (SELECT 1 FROM org_roles WHERE role_type = 'supervisor')
				ELSE FALSE
			END,
			is_issuer = CASE
				WHEN om.user_id IS NOT NULL THEN EXISTS (SELECT 1 FROM org_roles WHERE role_type = 'issuer')
				ELSE FALSE
			END
		FROM affected a
		LEFT JOIN organization_members om
			ON om.user_id = a.user_id AND om.organization_id = $1
		WHERE u.id = a.user_id;
	`, orgId, extraUsers)
	if err != nil {
		return err
	}
	return syncMemberIssuerScopesTx(ctx, tx, orgId, extraUsers...)
}

// syncMemberIssuerScopesTx makes org-derived per-user issuer scope rows
// (organization_id set) mirror the org's issuance settings for its current
// members, but only while the org's issuer role is approved. Personally
// granted rows (organization_id NULL) are never touched, so a user keeps
// individually granted scopes even if the org's change. Runs from
// syncMemberRoleFlagsTx so every membership/role transition keeps scopes true.
func syncMemberIssuerScopesTx(ctx context.Context, tx pgx.Tx, orgId int64, extraUsers ...string) error {
	if _, err := tx.Exec(ctx, `
		WITH affected AS (
			SELECT user_id FROM organization_members WHERE organization_id = $1
			UNION
			SELECT UNNEST($2::TEXT[])
		),
		entitled AS (
			SELECT om.user_id, ois.credential_type
			FROM organization_members om
			JOIN organization_issuer_scopes ois ON ois.organization_id = om.organization_id
			JOIN organization_roles orr
				ON orr.organization_id = om.organization_id
				AND orr.role_type = 'issuer' AND orr.status = 'approved'
			WHERE om.organization_id = $1
		)
		DELETE FROM issuer_credential_scopes ics
		WHERE ics.organization_id = $1
		AND ics.issuer_id IN (SELECT user_id FROM affected)
		AND NOT EXISTS (
			SELECT 1 FROM entitled e
			WHERE e.user_id = ics.issuer_id AND e.credential_type = ics.credential_type
		);
	`, orgId, extraUsers); err != nil {
		return fmt.Errorf("error pruning org-derived issuer scopes: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO issuer_credential_scopes(issuer_id, credential_type, organization_id)
		SELECT om.user_id, ois.credential_type, $1
		FROM organization_members om
		JOIN organization_issuer_scopes ois ON ois.organization_id = om.organization_id
		JOIN organization_roles orr
			ON orr.organization_id = om.organization_id
			AND orr.role_type = 'issuer' AND orr.status = 'approved'
		WHERE om.organization_id = $1
		ON CONFLICT (issuer_id, credential_type) DO NOTHING;
	`, orgId); err != nil {
		return fmt.Errorf("error granting org-derived issuer scopes: %w", err)
	}
	return nil
}

// GetOrganizationByUser returns the caller's organization and membership role,
// or (nil, "", nil) when the user has no organization.
func (a *AppDB) GetOrganizationByUser(ctx context.Context, userId string) (*structs.Organization, string, error) {
	org := &structs.Organization{}
	var role string
	var fiscalMonth, fiscalDay *int
	err := a.db.QueryRow(ctx, `
		SELECT o.id, o.name, o.logo, o.is_house, o.created_at, o.updated_at, om.role, `+orgFiscalYearEndSQL+`
		FROM organization_members om
		JOIN organizations o ON o.id = om.organization_id
		WHERE om.user_id = $1;
	`, userId).Scan(&org.Id, &org.Name, &org.Logo, &org.IsHouse, &org.CreatedAt, &org.UpdatedAt, &role, &fiscalMonth, &fiscalDay)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("error getting organization for user: %w", err)
	}
	org.FiscalYearEnd = fiscalYearEnd(fiscalMonth, fiscalDay)
	return org, role, nil
}

// UserOrgHasApprovedRole reports whether the user's organization holds an
// approved grant of roleType. This is the authoritative org-scoped auth check.
func (a *AppDB) UserOrgHasApprovedRole(ctx context.Context, userId string, roleType string) (bool, int64, error) {
	var orgId int64
	err := a.db.QueryRow(ctx, `
		SELECT om.organization_id
		FROM organization_members om
		JOIN organization_roles r
			ON r.organization_id = om.organization_id
			AND r.role_type = $2
			AND r.status = 'approved'
		WHERE om.user_id = $1;
	`, userId, roleType).Scan(&orgId)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	return true, orgId, nil
}

// GetOrganizationById loads one organization, for the house-org tooling that
// acts on an organization it does not belong to. Returns nil when there is no
// such organization rather than an error, so a bad id reads as 404.
func (a *AppDB) GetOrganizationById(ctx context.Context, orgId int64) (*structs.Organization, error) {
	var org structs.Organization
	var fiscalMonth, fiscalDay *int
	err := a.db.QueryRow(ctx, `
		SELECT o.id, o.name, o.logo, o.is_house, o.created_at, o.updated_at, `+orgFiscalYearEndSQL+`
		FROM organizations o WHERE o.id = $1;
	`, orgId).Scan(&org.Id, &org.Name, &org.Logo, &org.IsHouse, &org.CreatedAt, &org.UpdatedAt, &fiscalMonth, &fiscalDay)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("error loading organization %d: %w", orgId, err)
	}
	org.FiscalYearEnd = fiscalYearEnd(fiscalMonth, fiscalDay)
	return &org, nil
}

func (a *AppDB) GetOrganizationMemberIDs(ctx context.Context, orgId int64) ([]string, error) {
	rows, err := a.db.Query(ctx, `SELECT user_id FROM organization_members WHERE organization_id = $1;`, orgId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetOrganizationView loads the full member-facing settings payload.
func (a *AppDB) GetOrganizationView(ctx context.Context, userId string) (*structs.OrganizationView, error) {
	org, myRole, err := a.GetOrganizationByUser(ctx, userId)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, nil
	}

	view := &structs.OrganizationView{Organization: *org, MyRole: myRole}

	rows, err := a.db.Query(ctx, `
		SELECT om.organization_id, om.user_id, om.role, om.permissions_mode,
			COALESCE(u.contact_email, ''), COALESCE(u.contact_name, ''), om.created_at
		FROM organization_members om
		LEFT JOIN users u ON u.id = om.user_id
		WHERE om.organization_id = $1
		ORDER BY
			CASE om.role WHEN 'superadmin' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END,
			om.created_at ASC;
	`, org.Id)
	if err != nil {
		return nil, fmt.Errorf("error listing organization members: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var m structs.OrganizationMember
		if err := rows.Scan(&m.OrganizationId, &m.UserId, &m.Role, &m.PermissionsMode, &m.ContactEmail, &m.ContactName, &m.CreatedAt); err != nil {
			return nil, err
		}
		view.Members = append(view.Members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	roleRows, err := a.db.Query(ctx, `
		SELECT organization_id, role_type, status, COALESCE(email, ''),
			COALESCE(primary_rewards_account, ''), COALESCE(requested_by, ''), created_at, approved_at
		FROM organization_roles
		WHERE organization_id = $1
		ORDER BY role_type ASC;
	`, org.Id)
	if err != nil {
		return nil, fmt.Errorf("error listing organization roles: %w", err)
	}
	defer roleRows.Close()
	for roleRows.Next() {
		var r structs.OrganizationRole
		if err := roleRows.Scan(&r.OrganizationId, &r.RoleType, &r.Status, &r.Email, &r.PrimaryRewardsAccount, &r.RequestedBy, &r.CreatedAt, &r.ApprovedAt); err != nil {
			return nil, err
		}
		view.Roles = append(view.Roles, r)
	}
	if err := roleRows.Err(); err != nil {
		return nil, err
	}

	scopes, err := a.ListOrganizationIssuerScopes(ctx, org.Id)
	if err != nil {
		return nil, err
	}
	view.IssuerScopes = scopes

	if myRole == structs.OrgRoleAdmin || myRole == structs.OrgRoleSuperadmin {
		inviteRows, err := a.db.Query(ctx, `
			SELECT id, organization_id, email, role, COALESCE(invited_by, ''), expires_at, accepted_at, created_at
			FROM organization_invites
			WHERE organization_id = $1 AND accepted_at IS NULL AND expires_at > NOW()
			ORDER BY created_at DESC;
		`, org.Id)
		if err != nil {
			return nil, fmt.Errorf("error listing organization invites: %w", err)
		}
		defer inviteRows.Close()
		for inviteRows.Next() {
			var inv structs.OrganizationInvite
			if err := inviteRows.Scan(&inv.Id, &inv.OrganizationId, &inv.Email, &inv.Role, &inv.InvitedBy, &inv.ExpiresAt, &inv.AcceptedAt, &inv.CreatedAt); err != nil {
				return nil, err
			}
			view.Invites = append(view.Invites, inv)
		}
		if err := inviteRows.Err(); err != nil {
			return nil, err
		}
	}

	return view, nil
}

// CreateOrganizationWithSuperadmin creates a new org with the user as its
// superadmin. Fails if the (normalized) name is taken or the user already
// belongs to an organization.
func (a *AppDB) CreateOrganizationWithSuperadmin(ctx context.Context, name string, userId string) (*structs.Organization, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, fmt.Errorf("organization name is required")
	}
	normalized := NormalizeOrgName(trimmed)

	var org *structs.Organization
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		var existing int64
		err := tx.QueryRow(ctx, `SELECT organization_id FROM organization_members WHERE user_id = $1;`, userId).Scan(&existing)
		if err == nil {
			return ErrOrgAlreadyMember
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		org = &structs.Organization{}
		err = tx.QueryRow(ctx, `
			INSERT INTO organizations(name, name_normalized)
			VALUES ($1, $2)
			ON CONFLICT (name_normalized) DO NOTHING
			RETURNING id, name, logo, created_at, updated_at;
		`, trimmed, normalized).Scan(&org.Id, &org.Name, &org.Logo, &org.CreatedAt, &org.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOrgNameTaken
		}
		if err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO organization_members(organization_id, user_id, role)
			VALUES ($1, $2, 'superadmin');
		`, org.Id, userId); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return org, nil
}

func (a *AppDB) UpdateOrganizationName(ctx context.Context, orgId int64, name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return fmt.Errorf("organization name is required")
	}
	tag, err := a.db.Exec(ctx, `
		UPDATE organizations
		SET name = $2, name_normalized = $3, updated_at = NOW()
		WHERE id = $1
		AND NOT EXISTS (
			SELECT 1 FROM organizations WHERE name_normalized = $3 AND id <> $1
		);
	`, orgId, trimmed, NormalizeOrgName(trimmed))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOrgNameTaken
	}
	return nil
}

// orgFiscalYearEndSQL is an organization's fiscal year end as a month and a
// day, the house organization's default standing in when it has none set. It
// reads the organization as o.
const orgFiscalYearEndSQL = `COALESCE(o.fiscal_year_end_month::int, CASE WHEN o.is_house THEN 6 END),
	COALESCE(o.fiscal_year_end_day::int, CASE WHEN o.is_house THEN 30 END)`

func fiscalYearEnd(month, day *int) *structs.FiscalYearEnd {
	if month == nil || day == nil {
		return nil
	}
	return &structs.FiscalYearEnd{Month: *month, Day: *day}
}

// SetOrganizationFiscalYearEnd sets, or with nil clears, an organization's
// fiscal year end.
func (a *AppDB) SetOrganizationFiscalYearEnd(ctx context.Context, orgId int64, end *structs.FiscalYearEnd) error {
	var month, day *int
	if end != nil {
		month, day = &end.Month, &end.Day
	}
	_, err := a.db.Exec(ctx, `
		UPDATE organizations
		SET fiscal_year_end_month = $2, fiscal_year_end_day = $3, updated_at = NOW()
		WHERE id = $1;
	`, orgId, month, day)
	if err != nil {
		return fmt.Errorf("error saving the fiscal year end of organization %d: %w", orgId, err)
	}
	return nil
}

func (a *AppDB) UpdateOrganizationLogo(ctx context.Context, orgId int64, logo string) error {
	_, err := a.db.Exec(ctx, `UPDATE organizations SET logo = $2, updated_at = NOW() WHERE id = $1;`, orgId, logo)
	return err
}

// AddOrganizationMember adds a user as a plain member and syncs role flags.
func (a *AppDB) AddOrganizationMember(ctx context.Context, orgId int64, userId string) error {
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		var existing int64
		err := tx.QueryRow(ctx, `SELECT organization_id FROM organization_members WHERE user_id = $1;`, userId).Scan(&existing)
		if err == nil {
			return ErrOrgAlreadyMember
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO organization_members(organization_id, user_id, role)
			VALUES ($1, $2, 'member');
		`, orgId, userId); err != nil {
			return err
		}
		return syncMemberRoleFlagsTx(ctx, tx, orgId)
	})
}

// RemoveOrganizationMember removes a member (never the superadmin) and clears
// their role flags.
func (a *AppDB) RemoveOrganizationMember(ctx context.Context, orgId int64, userId string) error {
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		var role string
		err := tx.QueryRow(ctx, `
			SELECT role FROM organization_members WHERE organization_id = $1 AND user_id = $2;
		`, orgId, userId).Scan(&role)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOrgNotMember
		}
		if err != nil {
			return err
		}
		if role == structs.OrgRoleSuperadmin {
			return ErrOrgSuperadminRequired
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM organization_members WHERE organization_id = $1 AND user_id = $2;
		`, orgId, userId); err != nil {
			return err
		}
		// Whatever only they were given on a notification team goes to its lead.
		if err := reassignTeamsOfMemberTx(ctx, tx, orgId, userId); err != nil {
			return err
		}
		return syncMemberRoleFlagsTx(ctx, tx, orgId, userId)
	})
}

// SetOrganizationMemberRole toggles a member between member and admin.
// Superadmin assignment goes through TransferOrganizationSuperadmin only.
func (a *AppDB) SetOrganizationMemberRole(ctx context.Context, orgId int64, userId string, role string) error {
	if role != structs.OrgRoleMember && role != structs.OrgRoleAdmin {
		return fmt.Errorf("invalid member role %q", role)
	}
	tag, err := a.db.Exec(ctx, `
		UPDATE organization_members
		SET role = $3
		WHERE organization_id = $1 AND user_id = $2 AND role <> 'superadmin';
	`, orgId, userId, role)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOrgNotMember
	}
	return nil
}

// TransferOrganizationSuperadmin atomically demotes the current superadmin to
// admin and promotes the target member.
func (a *AppDB) TransferOrganizationSuperadmin(ctx context.Context, orgId int64, fromUserId string, toUserId string) error {
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE organization_members SET role = 'admin'
			WHERE organization_id = $1 AND user_id = $2 AND role = 'superadmin';
		`, orgId, fromUserId)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrOrgSuperadminRequired
		}
		tag, err = tx.Exec(ctx, `
			UPDATE organization_members SET role = 'superadmin'
			WHERE organization_id = $1 AND user_id = $2;
		`, orgId, toUserId)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrOrgNotMember
		}
		return nil
	})
}

// LeaveOrganization removes the caller. A superadmin must transfer first unless
// they are the only member, in which case the organization is deleted.
func (a *AppDB) LeaveOrganization(ctx context.Context, userId string) error {
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		var orgId int64
		var role string
		err := tx.QueryRow(ctx, `
			SELECT organization_id, role FROM organization_members WHERE user_id = $1;
		`, userId).Scan(&orgId, &role)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOrgNotMember
		}
		if err != nil {
			return err
		}

		if role == structs.OrgRoleSuperadmin {
			var others int
			if err := tx.QueryRow(ctx, `
				SELECT COUNT(*) FROM organization_members
				WHERE organization_id = $1 AND user_id <> $2;
			`, orgId, userId).Scan(&others); err != nil {
				return err
			}
			if others > 0 {
				return ErrOrgSuperadminRequired
			}
			// Sole member: dissolve the organization entirely.
			if _, err := tx.Exec(ctx, `DELETE FROM organization_members WHERE organization_id = $1;`, orgId); err != nil {
				return err
			}
			if err := syncMemberRoleFlagsTx(ctx, tx, orgId, userId); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `DELETE FROM organizations WHERE id = $1;`, orgId)
			return err
		}

		if _, err := tx.Exec(ctx, `
			DELETE FROM organization_members WHERE organization_id = $1 AND user_id = $2;
		`, orgId, userId); err != nil {
			return err
		}
		// Whatever only they were given on a notification team goes to its lead.
		if err := reassignTeamsOfMemberTx(ctx, tx, orgId, userId); err != nil {
			return err
		}
		return syncMemberRoleFlagsTx(ctx, tx, orgId, userId)
	})
}

// --- Invites -----------------------------------------------------------------

// OrganizationInviteGrant is what an invitee becomes when they accept.
//
// Decided when the invitation is written rather than after it is taken up,
// because the alternative is a window in which somebody holds everything: the
// only way to narrow a new member used to be to let them in with every
// capability and then remove them one at a time.
type OrganizationInviteGrant struct {
	// Role is "member" or "admin". An admin holds every capability of every
	// role the organization has, so Capabilities is not read for one.
	Role string
	// Mode is "inherit" or "custom". Inherit is the old behaviour — everything
	// the organization holds — and custom means exactly Capabilities and
	// nothing else, including none at all.
	Mode string
	// Capabilities are capability keys, read only when Mode is "custom".
	Capabilities []string
}

func (a *AppDB) CreateOrganizationInvite(ctx context.Context, orgId int64, email string, tokenHash string, invitedBy string, ttl time.Duration, grant OrganizationInviteGrant) error {
	role := strings.TrimSpace(grant.Role)
	if role != structs.OrgRoleAdmin {
		// Only member and admin are invitable: a superadmin is transferred, not
		// invited, so anything unrecognised lands on the lesser of the two.
		role = structs.OrgRoleMember
	}
	mode := structs.OrgPermissionsCustom
	if strings.TrimSpace(grant.Mode) == structs.OrgPermissionsInherit {
		mode = structs.OrgPermissionsInherit
	}

	// Validated now rather than at accept time: a key not in the catalog today
	// will not be in it in seven days either, and storing one would leave a
	// grant nobody can explain.
	keys := make([]string, 0, len(grant.Capabilities))
	seen := map[string]struct{}{}
	for _, key := range grant.Capabilities {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		roleType, known := structs.CapabilityRoleType(key)
		// Administrative and CRM capabilities are SFLuv-only and granted on a
		// live member, never carried in on an invite.
		if !known || structs.IsHouseOnlyRoleType(roleType) {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}

	encoded, err := json.Marshal(keys)
	if err != nil {
		return fmt.Errorf("error encoding invite capabilities: %w", err)
	}

	_, err = a.db.Exec(ctx, `
		INSERT INTO organization_invites(organization_id, email, token_hash, invited_by, expires_at, role, permissions_mode, capabilities)
		VALUES ($1, LOWER(TRIM($2)), $3, $4, $5, $6, $7, $8::jsonb);
	`, orgId, email, tokenHash, invitedBy, time.Now().UTC().Add(ttl), role, mode, string(encoded))
	return err
}

// AcceptOrganizationInvite consumes an invite token: the accepting user must not
// already be in an org, and their contact email or a verified email must match
// the invited address. Adds them as a member and syncs flags.
func (a *AppDB) AcceptOrganizationInvite(ctx context.Context, tokenHash string, userId string) (int64, error) {
	var orgId int64
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		var email string
		var inviteRole, inviteMode string
		var inviteCapabilities []byte
		err := tx.QueryRow(ctx, `
			UPDATE organization_invites
			SET accepted_at = NOW()
			WHERE token_hash = $1 AND accepted_at IS NULL AND expires_at > NOW()
			RETURNING organization_id, email, role, permissions_mode, capabilities;
		`, tokenHash).Scan(&orgId, &email, &inviteRole, &inviteMode, &inviteCapabilities)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOrgInviteInvalid
		}
		if err != nil {
			return err
		}

		var emailMatches bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM users
				WHERE id = $1 AND LOWER(TRIM(COALESCE(contact_email, ''))) = $2
			) OR EXISTS (
				SELECT 1 FROM user_verified_emails
				WHERE user_id = $1 AND active = TRUE AND verified_at IS NOT NULL AND email_normalized = $2
			);
		`, userId, strings.ToLower(strings.TrimSpace(email))).Scan(&emailMatches); err != nil {
			return err
		}
		if !emailMatches {
			return ErrOrgInviteEmail
		}

		var existing int64
		err = tx.QueryRow(ctx, `SELECT organization_id FROM organization_members WHERE user_id = $1;`, userId).Scan(&existing)
		if err == nil {
			return ErrOrgAlreadyMember
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		// The role and permissions the invitation promised, rather than a fixed
		// "member with everything".
		if inviteRole != structs.OrgRoleAdmin {
			inviteRole = structs.OrgRoleMember
		}
		if inviteMode != structs.OrgPermissionsInherit {
			inviteMode = structs.OrgPermissionsCustom
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO organization_members(organization_id, user_id, role, permissions_mode)
			VALUES ($1, $2, $3, $4);
		`, orgId, userId, inviteRole, inviteMode); err != nil {
			return err
		}

		// Only for a custom member. An admin is not limited by grants and an
		// inherit member already holds everything, so writing rows for either
		// would record a restriction that is not in force.
		if inviteMode == structs.OrgPermissionsCustom && inviteRole == structs.OrgRoleMember && len(inviteCapabilities) > 0 {
			keys := []string{}
			if err := json.Unmarshal(inviteCapabilities, &keys); err != nil {
				return fmt.Errorf("error reading invite capabilities: %w", err)
			}
			for _, key := range keys {
				roleType, known := structs.CapabilityRoleType(key)
				if !known || structs.IsHouseOnlyRoleType(roleType) {
					continue
				}
				if _, err := tx.Exec(ctx, `
					INSERT INTO organization_member_permissions(organization_id, user_id, role_type, capability, granted_by)
					VALUES ($1, $2, $3, $4, NULL)
					ON CONFLICT (organization_id, user_id, capability) DO NOTHING;
				`, orgId, userId, roleType, key); err != nil {
					return err
				}
			}
		}

		return syncMemberRoleFlagsTx(ctx, tx, orgId)
	})
	return orgId, err
}

// --- Org roles ---------------------------------------------------------------

// UpsertOrganizationRoleRequest records a pending role request for the org.
// Approved roles are never downgraded by a re-request.
func (a *AppDB) UpsertOrganizationRoleRequest(ctx context.Context, orgId int64, req *structs.OrganizationRoleRequest, requestedBy string) error {
	switch req.RoleType {
	case structs.OrgRoleTypeAffiliate, structs.OrgRoleTypeProposer, structs.OrgRoleTypeSupervisor, structs.OrgRoleTypeIssuer:
	default:
		return fmt.Errorf("invalid role type %q", req.RoleType)
	}
	_, err := a.db.Exec(ctx, `
		INSERT INTO organization_roles(organization_id, role_type, status, email, primary_rewards_account, requested_by)
		VALUES ($1, $2, 'pending', $3, $4, $5)
		ON CONFLICT (organization_id, role_type) DO UPDATE SET
			email = CASE WHEN EXCLUDED.email <> '' THEN EXCLUDED.email ELSE organization_roles.email END,
			primary_rewards_account = CASE WHEN EXCLUDED.primary_rewards_account <> '' THEN EXCLUDED.primary_rewards_account ELSE organization_roles.primary_rewards_account END,
			requested_by = EXCLUDED.requested_by,
			status = CASE WHEN organization_roles.status = 'approved' THEN 'approved' ELSE 'pending' END;
	`, orgId, req.RoleType, req.Email, req.PrimaryRewardsAccount, requestedBy)
	return err
}

// SetOrganizationRoleStatus is the admin approval path; it also re-syncs every
// member's user flags.
func (a *AppDB) SetOrganizationRoleStatus(ctx context.Context, orgId int64, roleType string, status string) error {
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE organization_roles
			SET status = $3, approved_at = CASE WHEN $3 = 'approved' THEN NOW() ELSE approved_at END
			WHERE organization_id = $1 AND role_type = $2;
		`, orgId, roleType, status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrOrgNotFound
		}
		return syncMemberRoleFlagsTx(ctx, tx, orgId)
	})
}

// --- Admin -------------------------------------------------------------------

func (a *AppDB) ListOrganizations(ctx context.Context) ([]*structs.OrganizationView, error) {
	rows, err := a.db.Query(ctx, `
		SELECT o.id, o.name, o.logo, o.is_house, o.created_at, o.updated_at, `+orgFiscalYearEndSQL+`
		FROM organizations o
		ORDER BY o.name ASC;
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := []*structs.OrganizationView{}
	for rows.Next() {
		var org structs.Organization
		var fiscalMonth, fiscalDay *int
		if err := rows.Scan(&org.Id, &org.Name, &org.Logo, &org.IsHouse, &org.CreatedAt, &org.UpdatedAt, &fiscalMonth, &fiscalDay); err != nil {
			return nil, err
		}
		org.FiscalYearEnd = fiscalYearEnd(fiscalMonth, fiscalDay)
		views = append(views, &structs.OrganizationView{Organization: org})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, view := range views {
		memberRows, err := a.db.Query(ctx, `
			SELECT om.organization_id, om.user_id, om.role,
				COALESCE(u.contact_email, ''), COALESCE(u.contact_name, ''), om.created_at
			FROM organization_members om
			LEFT JOIN users u ON u.id = om.user_id
			WHERE om.organization_id = $1
			ORDER BY CASE om.role WHEN 'superadmin' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END, om.created_at ASC;
		`, view.Organization.Id)
		if err != nil {
			return nil, err
		}
		for memberRows.Next() {
			var m structs.OrganizationMember
			if err := memberRows.Scan(&m.OrganizationId, &m.UserId, &m.Role, &m.ContactEmail, &m.ContactName, &m.CreatedAt); err != nil {
				memberRows.Close()
				return nil, err
			}
			view.Members = append(view.Members, m)
		}
		memberRows.Close()
		if err := memberRows.Err(); err != nil {
			return nil, err
		}

		roleRows, err := a.db.Query(ctx, `
			SELECT organization_id, role_type, status, COALESCE(email, ''), COALESCE(primary_rewards_account, ''), COALESCE(requested_by, ''), created_at, approved_at
			FROM organization_roles WHERE organization_id = $1 ORDER BY role_type ASC;
		`, view.Organization.Id)
		if err != nil {
			return nil, err
		}
		for roleRows.Next() {
			var role structs.OrganizationRole
			if err := roleRows.Scan(&role.OrganizationId, &role.RoleType, &role.Status, &role.Email, &role.PrimaryRewardsAccount, &role.RequestedBy, &role.CreatedAt, &role.ApprovedAt); err != nil {
				roleRows.Close()
				return nil, err
			}
			view.Roles = append(view.Roles, role)
		}
		roleRows.Close()
		if err := roleRows.Err(); err != nil {
			return nil, err
		}

		scopes, err := a.ListOrganizationIssuerScopes(ctx, view.Organization.Id)
		if err != nil {
			return nil, err
		}
		view.IssuerScopes = scopes
	}
	return views, nil
}

// ListOrganizationIssuerScopes returns the credential types the organization's
// members may issue (effective only while the org's issuer role is approved).
func (a *AppDB) ListOrganizationIssuerScopes(ctx context.Context, orgId int64) ([]string, error) {
	rows, err := a.db.Query(ctx, `
		SELECT credential_type FROM organization_issuer_scopes
		WHERE organization_id = $1 ORDER BY credential_type ASC;
	`, orgId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scopes := []string{}
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return nil, err
		}
		scopes = append(scopes, scope)
	}
	return scopes, rows.Err()
}

// SetOrganizationIssuerScopes replaces the organization's issuance settings and
// re-syncs the org-derived per-user scope rows for every member, so the change
// takes effect immediately across all issuer runtime checks.
func (a *AppDB) SetOrganizationIssuerScopes(ctx context.Context, orgId int64, credentialTypes []string, adminId string) error {
	normalized := make([]string, 0, len(credentialTypes))
	seen := map[string]struct{}{}
	for _, credential := range credentialTypes {
		credential = strings.ToLower(strings.TrimSpace(credential))
		if credential == "" {
			continue
		}
		valid, err := a.IsGlobalCredentialType(ctx, credential)
		if err != nil {
			return fmt.Errorf("error validating credential type: %w", err)
		}
		if !valid {
			return fmt.Errorf("invalid credential type: %s", credential)
		}
		if _, exists := seen[credential]; exists {
			continue
		}
		seen[credential] = struct{}{}
		normalized = append(normalized, credential)
	}

	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			DELETE FROM organization_issuer_scopes
			WHERE organization_id = $1 AND credential_type != ALL($2::text[]);
		`, orgId, normalized); err != nil {
			return fmt.Errorf("error removing unlisted issuer scopes: %w", err)
		}
		for _, credential := range normalized {
			if _, err := tx.Exec(ctx, `
				INSERT INTO organization_issuer_scopes(organization_id, credential_type, created_by)
				VALUES ($1, $2, $3)
				ON CONFLICT (organization_id, credential_type) DO NOTHING;
			`, orgId, credential, adminId); err != nil {
				return fmt.Errorf("error adding issuer scope %s: %w", credential, err)
			}
		}
		return syncMemberIssuerScopesTx(ctx, tx, orgId)
	})
}

// AdminSetOrganizationSuperadminByEmail lets a platform admin reassign the
// superadmin (e.g. the previous one left the company). The target is matched by
// contact or verified email; they must already be an org member.
func (a *AppDB) AdminSetOrganizationSuperadminByEmail(ctx context.Context, orgId int64, email string) error {
	normalized := strings.ToLower(strings.TrimSpace(email))
	if normalized == "" {
		return fmt.Errorf("email is required")
	}
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		var targetUserId string
		err := tx.QueryRow(ctx, `
			SELECT om.user_id
			FROM organization_members om
			JOIN users u ON u.id = om.user_id
			WHERE om.organization_id = $1
			AND (
				LOWER(TRIM(COALESCE(u.contact_email, ''))) = $2
				OR EXISTS (
					SELECT 1 FROM user_verified_emails uve
					WHERE uve.user_id = u.id AND uve.active = TRUE
					AND uve.verified_at IS NOT NULL AND uve.email_normalized = $2
				)
			)
			LIMIT 1;
		`, orgId, normalized).Scan(&targetUserId)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOrgNotMember
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE organization_members SET role = 'admin'
			WHERE organization_id = $1 AND role = 'superadmin';
		`, orgId); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE organization_members SET role = 'superadmin'
			WHERE organization_id = $1 AND user_id = $2;
		`, orgId, targetUserId)
		return err
	})
}

// GetOrganizationsByIds batch-loads organizations for cross-database stitching
// (bot-database events carry an organization_id but cannot join to it).
func (a *AppDB) GetOrganizationsByIds(ctx context.Context, ids []int64) (map[int64]*structs.Organization, error) {
	result := map[int64]*structs.Organization{}
	if len(ids) == 0 {
		return result, nil
	}

	rows, err := a.db.Query(ctx, `
		SELECT o.id, o.name, o.logo, o.is_house, o.created_at, o.updated_at, `+orgFiscalYearEndSQL+`
		FROM organizations o
		WHERE o.id = ANY($1);
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		org := &structs.Organization{}
		var fiscalMonth, fiscalDay *int
		if err := rows.Scan(&org.Id, &org.Name, &org.Logo, &org.IsHouse, &org.CreatedAt, &org.UpdatedAt, &fiscalMonth, &fiscalDay); err != nil {
			return nil, err
		}
		org.FiscalYearEnd = fiscalYearEnd(fiscalMonth, fiscalDay)
		result[org.Id] = org
	}

	return result, rows.Err()
}

// GetOrganizationLogo returns just an organization's stored logo, used by the
// public logo endpoint so clients consume a URL instead of an inline data URI.
//
// Callers on the public path must pass the set of organizations that actually
// have published events (see GetPublicOrganizationLogo); this raw accessor is
// for management surfaces.
func (a *AppDB) GetOrganizationLogo(ctx context.Context, orgId int64) (string, error) {
	var logo *string
	err := a.db.QueryRow(ctx, `SELECT logo FROM organizations WHERE id = $1;`, orgId).Scan(&logo)
	if err != nil {
		return "", err
	}
	if logo == nil {
		return "", nil
	}
	return *logo, nil
}

// OrganizationMemberIdentity is the minimum needed to render "who made this"
// and to decide whether that rendering is ambiguous.
type OrganizationMemberIdentity struct {
	OrganizationId int64
	UserId         string
	Name           string
	Email          string
}

// GetOrganizationMemberIdentities loads every member of the given organizations.
//
// Deliberately ALL members, not just the ones who created something: whether
// "Ada L." is ambiguous depends on the org's roster, not on who happens to have
// made an event. A second Ada L. who has never created one still makes the
// short form ambiguous.
func (a *AppDB) GetOrganizationMemberIdentities(ctx context.Context, orgIds []int64) ([]OrganizationMemberIdentity, error) {
	if len(orgIds) == 0 {
		return nil, nil
	}

	rows, err := a.db.Query(ctx, `
		SELECT om.organization_id, u.id, COALESCE(u.contact_name, ''), COALESCE(u.contact_email, '')
		FROM organization_members om
		JOIN users u ON u.id = om.user_id
		WHERE om.organization_id = ANY($1);
	`, orgIds)
	if err != nil {
		return nil, fmt.Errorf("error loading organization member identities: %s", err)
	}
	defer rows.Close()

	identities := []OrganizationMemberIdentity{}
	for rows.Next() {
		identity := OrganizationMemberIdentity{}
		if err := rows.Scan(&identity.OrganizationId, &identity.UserId, &identity.Name, &identity.Email); err != nil {
			return nil, err
		}
		identities = append(identities, identity)
	}
	return identities, rows.Err()
}

// GetUserIdentities resolves creators who belong to no organization (SFLuv-run
// events), where there is no roster to disambiguate against.
func (a *AppDB) GetUserIdentities(ctx context.Context, userIds []string) (map[string]OrganizationMemberIdentity, error) {
	result := map[string]OrganizationMemberIdentity{}
	if len(userIds) == 0 {
		return result, nil
	}

	rows, err := a.db.Query(ctx, `
		SELECT id, COALESCE(contact_name, ''), COALESCE(contact_email, '')
		FROM users WHERE id = ANY($1);
	`, userIds)
	if err != nil {
		return nil, fmt.Errorf("error loading user identities: %s", err)
	}
	defer rows.Close()

	for rows.Next() {
		identity := OrganizationMemberIdentity{}
		if err := rows.Scan(&identity.UserId, &identity.Name, &identity.Email); err != nil {
			return nil, err
		}
		result[identity.UserId] = identity
	}
	return result, rows.Err()
}

// legacyRoleTables maps an organization role to the per-user table the old
// request endpoints still write (POST /affiliates/request and friends).
var legacyRoleTables = map[string]string{
	"affiliate":  "affiliates",
	"proposer":   "proposers",
	"supervisor": "supervisors",
	"issuer":     "issuers",
}

// SyncLegacyRoleRequests carries an organization role decision onto the old
// per-user request rows.
//
// The old request endpoints record two things: an organization role request
// and a per-user row in affiliates/proposers/supervisors/issuers. Admins now
// decide on the organization, so without this the per-user row stays
// "pending" forever and the admin panel's per-role tabs keep listing it.
// Only pending rows are touched, and only for the organization's members and
// whoever requested the role. Returns those user ids, so the caller can retire
// any per-user alerts for them.
func (a *AppDB) SyncLegacyRoleRequests(ctx context.Context, orgId int64, roleType string, status string) ([]string, error) {
	table, ok := legacyRoleTables[strings.TrimSpace(roleType)]
	if !ok {
		return nil, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT user_id FROM organization_members WHERE organization_id = $1
		UNION
		SELECT requested_by FROM organization_roles
		WHERE organization_id = $1 AND role_type = $2 AND COALESCE(requested_by, '') <> '';
	`, orgId, roleType)
	if err != nil {
		return nil, fmt.Errorf("error loading users for organization %d: %w", orgId, err)
	}
	userIds := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		userIds = append(userIds, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(userIds) == 0 || (status != "approved" && status != "rejected") {
		return userIds, nil
	}
	// table comes from the fixed map above, never from input.
	if _, err := a.db.Exec(ctx, `
		UPDATE `+table+`
		SET status = $2, updated_at = NOW()
		WHERE user_id = ANY($1::TEXT[]) AND status = 'pending';
	`, userIds, status); err != nil {
		return nil, fmt.Errorf("error syncing %s requests for organization %d: %w", table, orgId, err)
	}
	return userIds, nil
}

// OrganizationRoleDecisionForUser returns the organization a user belongs to
// and that organization's status for a role, for settling per-user alerts.
// found is false when the user has no organization or it has no such role.
func (a *AppDB) OrganizationRoleDecisionForUser(ctx context.Context, userId string, roleType string) (orgId int64, status string, found bool, err error) {
	err = a.db.QueryRow(ctx, `
		SELECT r.organization_id, r.status
		FROM organization_members om
		JOIN organization_roles r ON r.organization_id = om.organization_id AND r.role_type = $2
		WHERE om.user_id = $1
		LIMIT 1;
	`, userId, roleType).Scan(&orgId, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return orgId, status, true, nil
}
