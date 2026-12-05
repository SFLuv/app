package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// CRM permissions.
//
// The CRM exists only inside the house organization. A person's CRM set comes
// from their role there and the grants stored under role_type "crm"; nothing
// is inherited (structs.ResolveCRMPermissions has the rules). Platform admins
// pass through the handler layer's admin bypass, as for every other
// capability, and never reach this.

// CRMMemberAccess is one person's CRM standing.
type CRMMemberAccess struct {
	// OrganizationId is the house organization's id when InHouse is true.
	OrganizationId int64
	MemberRole     string
	InHouse        bool
	Permissions    structs.CRMPermissions
}

// GetCRMMemberAccess resolves a person's CRM permissions in one round trip.
// Someone outside the house organization, inactive, or in no organization at
// all comes back with InHouse false and nothing held.
func (a *AppDB) GetCRMMemberAccess(ctx context.Context, userId string) (CRMMemberAccess, error) {
	var access CRMMemberAccess
	var grants []string
	err := a.db.QueryRow(ctx, `
		SELECT om.organization_id, om.role, o.is_house,
			COALESCE(ARRAY_AGG(p.capability ORDER BY p.capability)
				FILTER (WHERE p.capability IS NOT NULL), '{}')
		FROM organization_members om
		JOIN users u ON u.id = om.user_id AND u.active = TRUE
		JOIN organizations o ON o.id = om.organization_id
		LEFT JOIN organization_member_permissions p
			ON p.organization_id = om.organization_id
			AND p.user_id = om.user_id
			AND p.role_type = $2
		WHERE om.user_id = $1
		GROUP BY om.organization_id, om.role, o.is_house;
	`, userId, structs.OrgRoleTypeCRM).Scan(&access.OrganizationId, &access.MemberRole, &access.InHouse, &grants)
	if err == pgx.ErrNoRows {
		return CRMMemberAccess{}, nil
	}
	if err != nil {
		return CRMMemberAccess{}, fmt.Errorf("error resolving CRM access: %w", err)
	}
	if !access.InHouse {
		return CRMMemberAccess{}, nil
	}
	access.Permissions = structs.ResolveCRMPermissions(access.MemberRole, grants)
	return access, nil
}

// CRMAuditEntry is one row of crm_audit.
type CRMAuditEntry struct {
	OrganizationId int64
	// ActorId is the person who did it, always the real person.
	ActorId string
	// ActingAsId is set when the actor was working as someone else (warp).
	ActingAsId string
	// Via is app, warp or agent.
	Via         string
	Action      string
	SubjectKind string
	SubjectId   string
	Detail      any
}

// crmExecer is what an audit row is written through: the pool, or a
// transaction so the row commits with the change it records.
type crmExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// InsertCRMAudit records one CRM action outside any other transaction.
func (a *AppDB) InsertCRMAudit(ctx context.Context, entry CRMAuditEntry) error {
	return insertCRMAudit(ctx, a.db, entry)
}

func insertCRMAudit(ctx context.Context, exec crmExecer, entry CRMAuditEntry) error {
	via := entry.Via
	if via == "" {
		via = "app"
	}
	detail := []byte("{}")
	if entry.Detail != nil {
		encoded, err := json.Marshal(entry.Detail)
		if err != nil {
			return fmt.Errorf("error encoding CRM audit detail: %w", err)
		}
		detail = encoded
	}
	_, err := exec.Exec(ctx, `
		INSERT INTO crm_audit (organization_id, actor_id, acting_as_id, via, action, subject_kind, subject_id, detail)
		VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), $4, $5, NULLIF($6, ''), NULLIF($7, ''), $8::jsonb);
	`, entry.OrganizationId, entry.ActorId, entry.ActingAsId, via, entry.Action, entry.SubjectKind, entry.SubjectId, detail)
	if err != nil {
		return fmt.Errorf("error writing CRM audit: %w", err)
	}
	return nil
}

// ErrCRMAdminChange is a change to someone's CRM admin by a person who may
// not make it.
var ErrCRMAdminChange = errors.New("only the superadmin can grant or remove CRM admin")

// SetMemberCRMPermissions replaces a member's stored CRM grants and records the
// change in crm_audit, in one transaction, so the audit trail can never
// disagree with what was saved. It returns the grants that were there before.
//
// The caller decides who may write which keys, except CRM admin: unless
// canChangeAdmin, the call is refused when it would add or remove it, judged
// against the row locked in this transaction, so two saves at once can't
// slip a change past the rule.
func (a *AppDB) SetMemberCRMPermissions(ctx context.Context, orgId int64, userId string, granted []string, actor string, canChangeAdmin ...bool) ([]string, error) {
	mayChangeAdmin := len(canChangeAdmin) == 0 || canChangeAdmin[0]
	for _, capability := range granted {
		if roleType, known := structs.CapabilityRoleType(capability); !known || roleType != structs.OrgRoleTypeCRM {
			return nil, fmt.Errorf("not a CRM capability: %q", capability)
		}
	}

	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var member string
	if err := tx.QueryRow(ctx, `
		SELECT user_id FROM organization_members WHERE organization_id = $1 AND user_id = $2 FOR UPDATE;
	`, orgId, userId).Scan(&member); err != nil {
		if err == pgx.ErrNoRows {
			return nil, fmt.Errorf("user %s is not a member of organization %d", userId, orgId)
		}
		return nil, err
	}

	before := []string{}
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(ARRAY_AGG(capability ORDER BY capability), '{}')
		FROM organization_member_permissions
		WHERE organization_id = $1 AND user_id = $2 AND role_type = $3;
	`, orgId, userId, structs.OrgRoleTypeCRM).Scan(&before); err != nil {
		return nil, err
	}

	if !mayChangeAdmin && slices.Contains(before, structs.CapCRMAdmin) != slices.Contains(granted, structs.CapCRMAdmin) {
		return nil, ErrCRMAdminChange
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM organization_member_permissions
		WHERE organization_id = $1 AND user_id = $2 AND role_type = $3;
	`, orgId, userId, structs.OrgRoleTypeCRM); err != nil {
		return nil, err
	}
	after := []string{}
	for _, capability := range granted {
		if slices.Contains(after, capability) {
			continue
		}
		after = append(after, capability)
		if _, err := tx.Exec(ctx, `
			INSERT INTO organization_member_permissions (organization_id, user_id, role_type, capability, granted_by)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (organization_id, user_id, capability) DO NOTHING;
		`, orgId, userId, structs.OrgRoleTypeCRM, capability, actor); err != nil {
			return nil, err
		}
	}
	slices.Sort(after)

	if !slices.Equal(before, after) {
		if err := insertCRMAudit(ctx, tx, CRMAuditEntry{
			OrganizationId: orgId,
			ActorId:        actor,
			Action:         "permissions.set",
			SubjectKind:    "user",
			SubjectId:      userId,
			Detail:         map[string][]string{"before": before, "after": after},
		}); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return before, nil
}
