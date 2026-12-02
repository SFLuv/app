package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Warp: a CRM admin working in somebody else's CRM, as them.
//
// A session belongs to the admin who opened it and lasts at most an hour.
// Everything done in it is stamped with both people (actor and acting_as) on
// the timeline and in crm_audit, and the person it was about is shown the
// session the next time they open the CRM.

// CRMWarpDuration is how long a warp lasts. It is never extended; a new one
// can be opened.
const CRMWarpDuration = time.Hour

// CRMWarpSession is one session as the screens show it.
type CRMWarpSession struct {
	Id        string             `json:"id"`
	Admin     *structs.CRMPerson `json:"admin,omitempty"`
	Target    structs.CRMPerson  `json:"target"`
	Reason    string             `json:"reason"`
	StartedAt time.Time          `json:"started_at"`
	ExpiresAt time.Time          `json:"expires_at"`
	EndedAt   *time.Time         `json:"ended_at,omitempty"`
	SeenAt    *time.Time         `json:"seen_at,omitempty"`
	// Changes are the events and activities the admin made in it, newest
	// first, filled in where a screen lists them.
	Changes []*structs.CRMEvent `json:"changes,omitempty"`
	// ChangeCount counts every change, including ones the reader can't see.
	ChangeCount int `json:"change_count"`
}

// CRMStartWarp opens a session for adminId working as targetId.
func (a *AppDB) CRMStartWarp(ctx context.Context, orgId int64, adminId, targetId, reason string) (*CRMWarpSession, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(raw)
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// One open session per admin: starting another ends the last.
	if _, err := tx.Exec(ctx, `
		UPDATE crm_warp_sessions SET ended_at = NOW()
		WHERE admin_id = $1 AND ended_at IS NULL AND expires_at > NOW();
	`, adminId); err != nil {
		return nil, err
	}
	expires := time.Now().Add(CRMWarpDuration)
	if _, err := tx.Exec(ctx, `
		INSERT INTO crm_warp_sessions (id, organization_id, admin_id, target_id, reason, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6);
	`, id, orgId, adminId, targetId, reason, expires); err != nil {
		return nil, err
	}
	if err := insertCRMAudit(ctx, tx, CRMAuditEntry{
		OrganizationId: orgId, ActorId: adminId, ActingAsId: targetId, Via: "warp",
		Action: "warp.started", SubjectKind: "warp", SubjectId: id, Detail: map[string]string{"reason": reason},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	target, _ := a.CRMPerson(ctx, targetId)
	return &CRMWarpSession{Id: id, Target: target, Reason: reason, StartedAt: time.Now(), ExpiresAt: expires}, nil
}

// CRMActiveWarp returns the admin's open session by id, or nil when it has
// ended, expired, or isn't theirs.
func (a *AppDB) CRMActiveWarp(ctx context.Context, id, adminId string) (*CRMWarpSession, error) {
	var s CRMWarpSession
	var orgId int64
	err := a.db.QueryRow(ctx, `
		SELECT id, organization_id, target_id, reason, started_at, expires_at
		FROM crm_warp_sessions
		WHERE id = $1 AND admin_id = $2 AND ended_at IS NULL AND expires_at > NOW();
	`, id, adminId).Scan(&s.Id, &orgId, &s.Target.Id, &s.Reason, &s.StartedAt, &s.ExpiresAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	target, err := a.CRMPerson(ctx, s.Target.Id)
	if err == nil {
		s.Target = target
	}
	return &s, nil
}

// CRMEndWarp closes one of the admin's sessions.
func (a *AppDB) CRMEndWarp(ctx context.Context, orgId int64, id, adminId string) error {
	var target string
	err := a.db.QueryRow(ctx, `
		UPDATE crm_warp_sessions SET ended_at = NOW()
		WHERE id = $1 AND admin_id = $2 AND ended_at IS NULL
		RETURNING target_id;
	`, id, adminId).Scan(&target)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return a.InsertCRMAudit(ctx, CRMAuditEntry{
		OrganizationId: orgId, ActorId: adminId, ActingAsId: target, Via: "warp",
		Action: "warp.ended", SubjectKind: "warp", SubjectId: id,
	})
}

// CRMWarpLogRequest records one write made during a warp, whatever it was, so
// the audit trail is complete even for writes that leave no timeline event.
func (a *AppDB) CRMWarpLogRequest(ctx context.Context, orgId int64, adminId, targetId, warpId, method, path string, status int) error {
	return a.InsertCRMAudit(ctx, CRMAuditEntry{
		OrganizationId: orgId, ActorId: adminId, ActingAsId: targetId, Via: "warp",
		Action: "warp.request", SubjectKind: "warp", SubjectId: warpId,
		Detail: map[string]any{"method": method, "path": path, "status": status},
	})
}

const crmWarpSelect = `
	SELECT w.id, w.reason, w.started_at, w.expires_at, w.ended_at, w.seen_at,
		au.id, COALESCE(NULLIF(au.contact_name, ''), au.contact_email, au.id), COALESCE(au.contact_email, ''),
		t.id, COALESCE(NULLIF(t.contact_name, ''), t.contact_email, t.id), COALESCE(t.contact_email, ''),
		(SELECT COUNT(*) FROM crm_events e
			WHERE e.actor_id = w.admin_id AND e.acting_as_id = w.target_id
				AND e.created_at BETWEEN w.started_at AND COALESCE(w.ended_at, w.expires_at))
		+ (SELECT COUNT(*) FROM crm_activities ac
			WHERE ac.author_id = w.admin_id AND ac.acting_as_id = w.target_id
				AND ac.created_at BETWEEN w.started_at AND COALESCE(w.ended_at, w.expires_at))
	FROM crm_warp_sessions w
	LEFT JOIN users au ON au.id = w.admin_id
	JOIN users t ON t.id = w.target_id`

func (a *AppDB) crmWarpSessions(ctx context.Context, where string, args ...any) ([]*CRMWarpSession, error) {
	rows, err := a.db.Query(ctx, crmWarpSelect+" WHERE "+where+" ORDER BY w.started_at DESC LIMIT 100;", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*CRMWarpSession{}
	for rows.Next() {
		var s CRMWarpSession
		var adminId, adminName, adminEmail *string
		if err := rows.Scan(&s.Id, &s.Reason, &s.StartedAt, &s.ExpiresAt, &s.EndedAt, &s.SeenAt,
			&adminId, &adminName, &adminEmail, &s.Target.Id, &s.Target.Name, &s.Target.Email, &s.ChangeCount); err != nil {
			return nil, err
		}
		s.Admin = crmPersonOf(adminId, adminName, adminEmail)
		out = append(out, &s)
	}
	return out, rows.Err()
}

// CRMWarpsOfTarget lists the sessions run as one person: all of them, or
// only the ones they haven't been shown yet. Unseen sessions carry their
// changes, for the notice.
func (a *AppDB) CRMWarpsOfTarget(ctx context.Context, v CRMViewer, unseenOnly bool) ([]*CRMWarpSession, error) {
	where := "w.organization_id = $1 AND w.target_id = $2"
	if unseenOnly {
		where += " AND w.seen_at IS NULL"
	}
	sessions, err := a.crmWarpSessions(ctx, where, v.OrgId, v.UserId)
	if err != nil {
		return nil, err
	}
	if !unseenOnly {
		return sessions, nil
	}
	for _, s := range sessions {
		if s.Admin == nil {
			continue
		}
		end := s.ExpiresAt
		if s.EndedAt != nil {
			end = *s.EndedAt
		}
		// What the admin changed, limited to records the person can see
		// now — which, since the admin worked as them, is all of them unless
		// something was since unshared.
		events, err := a.crmEvents(ctx, `e.organization_id = $1 AND e.actor_id = $2 AND e.acting_as_id = $3
			AND e.created_at BETWEEN $4 AND $5 AND (
				(e.record_kind = 'company' AND EXISTS (SELECT 1 FROM crm_companies r WHERE r.id = e.record_id AND crm_level('company', r.id, r.owner_id, $3, $6) > 0)) OR
				(e.record_kind = 'contact' AND EXISTS (SELECT 1 FROM crm_contacts r WHERE r.id = e.record_id AND crm_level('contact', r.id, r.owner_id, $3, $6) > 0)) OR
				(e.record_kind = 'deal' AND EXISTS (SELECT 1 FROM crm_deals r WHERE r.id = e.record_id AND crm_level('deal', r.id, r.owner_id, $3, $6) > 0))
			)`, []any{v.OrgId, s.Admin.Id, v.UserId, s.StartedAt, end, v.CRMAdmin}, 30)
		if err != nil {
			return nil, err
		}
		refs := map[string][]int64{}
		for _, e := range events {
			refs[e.Record.Kind] = append(refs[e.Record.Kind], e.Record.Id)
		}
		titles := map[string]string{}
		for kind, ids := range refs {
			resolved, err := a.CRMRecordRefs(ctx, v, kind, ids)
			if err != nil {
				return nil, err
			}
			for _, r := range resolved {
				titles[fmt.Sprintf("%s:%d", kind, r.Id)] = r.Title
			}
		}
		for _, e := range events {
			e.Record.Title = titles[fmt.Sprintf("%s:%d", e.Record.Kind, e.Record.Id)]
		}
		if err := a.CRMNameLinkedRecords(ctx, v, events); err != nil {
			return nil, err
		}
		s.Changes = events
	}
	return sessions, nil
}

// CRMMarkWarpsSeen records that the person has been shown the sessions run
// as them.
func (a *AppDB) CRMMarkWarpsSeen(ctx context.Context, v CRMViewer) error {
	_, err := a.db.Exec(ctx, `
		UPDATE crm_warp_sessions SET seen_at = NOW()
		WHERE organization_id = $1 AND target_id = $2 AND seen_at IS NULL
			AND (ended_at IS NOT NULL OR expires_at <= NOW());
	`, v.OrgId, v.UserId)
	return err
}

// CRMWarpLog lists recent sessions across the CRM, for CRM admins.
func (a *AppDB) CRMWarpLog(ctx context.Context, orgId int64) ([]*CRMWarpSession, error) {
	return a.crmWarpSessions(ctx, "w.organization_id = $1", orgId)
}
