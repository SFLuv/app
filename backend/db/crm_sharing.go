package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Sharing a record with people, teams, or everyone in the CRM.
//
// Only someone who manages a record (its owner, or someone given manage) may
// change who else can open it. Sharing never hands out more than the sharer
// holds, and a share to everyone stops at edit.

// CRMShareInput is one share as the Share dialog sends it.
type CRMShareInput struct {
	SubjectKind string `json:"subject_kind"`
	UserId      string `json:"user_id,omitempty"`
	TeamId      int64  `json:"team_id,omitempty"`
	Level       string `json:"level"`
}

func (s CRMShareInput) key() string {
	switch s.SubjectKind {
	case "user":
		return "user:" + s.UserId
	case "team":
		return fmt.Sprintf("team:%d", s.TeamId)
	}
	return "everyone"
}

// CRMShareResult is what a save changed, so the caller can tell the people
// newly given access.
type CRMShareResult struct {
	AddedUsers []string
	AddedTeams []int64
	// Cascaded counts linked records that were shared along with a deal.
	Cascaded int
}

// CRMListShares returns a record's shares; anyone who can see the record may
// see who else can.
func (a *AppDB) CRMListShares(ctx context.Context, v CRMViewer, kind string, id int64) ([]structs.CRMShare, error) {
	if err := a.CRMRequireLevel(ctx, v, kind, id, structs.CRMLevelView); err != nil {
		return nil, err
	}
	rows, err := a.db.Query(ctx, `
		SELECT s.id, s.subject_kind, s.level, s.created_at,
			u.id, COALESCE(NULLIF(u.contact_name, ''), u.contact_email, u.id), COALESCE(u.contact_email, ''),
			t.id, t.name,
			b.id, COALESCE(NULLIF(b.contact_name, ''), b.contact_email, b.id), COALESCE(b.contact_email, '')
		FROM crm_shares s
		LEFT JOIN users u ON u.id = s.subject_user_id
		LEFT JOIN notification_teams t ON t.id = s.subject_team_id
		LEFT JOIN users b ON b.id = s.shared_by
		WHERE s.record_kind = $1 AND s.record_id = $2
		ORDER BY CASE s.subject_kind WHEN 'everyone' THEN 0 WHEN 'team' THEN 1 ELSE 2 END, s.created_at;
	`, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shares := []structs.CRMShare{}
	for rows.Next() {
		var s structs.CRMShare
		var level int
		var uid, uname, uemail, tname, bid, bname, bemail *string
		var tid *int64
		if err := rows.Scan(&s.Id, &s.SubjectKind, &level, &s.CreatedAt, &uid, &uname, &uemail, &tid, &tname, &bid, &bname, &bemail); err != nil {
			return nil, err
		}
		s.Level = structs.CRMLevelName(level)
		if uid != nil {
			s.User = &structs.CRMPerson{Id: *uid, Name: *uname, Email: *uemail}
		}
		if tid != nil {
			s.Team = &structs.CRMTeam{Id: *tid, Name: *tname}
		}
		if bid != nil {
			s.SharedBy = &structs.CRMPerson{Id: *bid, Name: *bname, Email: *bemail}
		}
		shares = append(shares, s)
	}
	return shares, rows.Err()
}

// crmSubjectName names a share's subject for the timeline.
func crmSubjectName(ctx context.Context, tx pgx.Tx, s CRMShareInput) string {
	var name string
	switch s.SubjectKind {
	case "user":
		_ = tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(contact_name, ''), contact_email, id) FROM users WHERE id = $1;`, s.UserId).Scan(&name)
	case "team":
		_ = tx.QueryRow(ctx, `SELECT name FROM notification_teams WHERE id = $1;`, s.TeamId).Scan(&name)
	default:
		name = "Everyone in the CRM"
	}
	return name
}

// CRMSetShares replaces a record's shares with `want`. `isCRMUser` checks a
// person can open the CRM at all, which is a permission question the handler
// layer answers. With cascade on a deal, the people and teams added also get
// the deal's contacts and organizations, at the same level, wherever the
// caller manages those.
func (a *AppDB) CRMSetShares(
	ctx context.Context, v CRMViewer, kind string, id int64, want []CRMShareInput, cascade bool,
	isCRMUser func(userId string) bool,
) (*CRMShareResult, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	level, err := crmRecordLevel(ctx, tx, v, kind, id, true)
	if err != nil {
		return nil, err
	}
	if err := crmCheckLevel(level, structs.CRMLevelManage); err != nil {
		return nil, err
	}
	var owner *string
	if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT owner_id FROM %s WHERE id = $1;`, structs.CRMTableFor(kind)), id).Scan(&owner); err != nil {
		return nil, err
	}

	// Validate and dedupe what was asked for.
	wanted := map[string]CRMShareInput{}
	order := []string{}
	for _, s := range want {
		s.Level = strings.ToLower(strings.TrimSpace(s.Level))
		n := structs.CRMLevelFromName(s.Level)
		if n == structs.CRMLevelNone {
			return nil, crmInvalid("level", "pick view, comment, edit or manage")
		}
		switch s.SubjectKind {
		case "user":
			s.UserId = strings.TrimSpace(s.UserId)
			if s.UserId == "" {
				return nil, crmInvalid("user_id", "pick a person")
			}
			if owner != nil && *owner == s.UserId {
				continue // the owner already holds everything
			}
			if !isCRMUser(s.UserId) {
				return nil, crmInvalid("user_id", "that person can't open the CRM")
			}
		case "team":
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM notification_teams WHERE id = $1 AND organization_id = $2);`, s.TeamId, v.OrgId).Scan(&ok); err != nil {
				return nil, err
			}
			if !ok {
				return nil, crmInvalid("team_id", "that team isn't one of SFLuv's teams")
			}
		case "everyone":
			if n > structs.CRMLevelEdit {
				return nil, crmInvalid("level", "everyone in the CRM can get at most edit")
			}
		default:
			return nil, crmInvalid("subject_kind", "share with a person, a team or everyone")
		}
		if _, dup := wanted[s.key()]; !dup {
			order = append(order, s.key())
		}
		wanted[s.key()] = s
	}

	current := map[string]CRMShareInput{}
	rows, err := tx.Query(ctx, `
		SELECT subject_kind, COALESCE(subject_user_id, ''), COALESCE(subject_team_id, 0), level
		FROM crm_shares WHERE record_kind = $1 AND record_id = $2;
	`, kind, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s CRMShareInput
		var n int
		if err := rows.Scan(&s.SubjectKind, &s.UserId, &s.TeamId, &n); err != nil {
			rows.Close()
			return nil, err
		}
		s.Level = structs.CRMLevelName(n)
		current[s.key()] = s
	}
	rows.Close()

	result := &CRMShareResult{}
	for key, s := range current {
		if _, keep := wanted[key]; keep {
			continue
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM crm_shares WHERE record_kind = $1 AND record_id = $2 AND subject_kind = $3
				AND COALESCE(subject_user_id, '') = $4 AND COALESCE(subject_team_id, 0) = $5;
		`, kind, id, s.SubjectKind, s.UserId, s.TeamId); err != nil {
			return nil, err
		}
		if err := crmEvent(ctx, tx, v, kind, id, "unshared", map[string]any{"subject_kind": s.SubjectKind, "subject": crmSubjectName(ctx, tx, s)}); err != nil {
			return nil, err
		}
	}
	added := []CRMShareInput{}
	for _, key := range order {
		s := wanted[key]
		before, had := current[key]
		if had && before.Level == s.Level {
			continue
		}
		if err := crmUpsertShare(ctx, tx, v, kind, id, s, false); err != nil {
			return nil, err
		}
		eventKind := "shared"
		if had {
			eventKind = "share_changed"
		}
		if err := crmEvent(ctx, tx, v, kind, id, eventKind, map[string]any{
			"subject_kind": s.SubjectKind, "subject": crmSubjectName(ctx, tx, s), "level": s.Level,
		}); err != nil {
			return nil, err
		}
		if !had {
			added = append(added, s)
			switch s.SubjectKind {
			case "user":
				result.AddedUsers = append(result.AddedUsers, s.UserId)
			case "team":
				result.AddedTeams = append(result.AddedTeams, s.TeamId)
			}
		}
	}

	if cascade && kind == structs.CRMKindDeal && len(added) > 0 {
		linked := []struct {
			kind string
			sql  string
		}{
			{structs.CRMKindContact, `SELECT contact_id FROM crm_deal_contacts WHERE deal_id = $1`},
			{structs.CRMKindCompany, `SELECT company_id FROM crm_deal_companies WHERE deal_id = $1`},
		}
		for _, l := range linked {
			ids := []int64{}
			rows, err := tx.Query(ctx, l.sql, id)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var rid int64
				if err := rows.Scan(&rid); err != nil {
					rows.Close()
					return nil, err
				}
				ids = append(ids, rid)
			}
			rows.Close()
			for _, rid := range ids {
				lvl, err := crmRecordLevel(ctx, tx, v, l.kind, rid, false)
				if err != nil {
					return nil, err
				}
				if lvl < structs.CRMLevelManage {
					continue
				}
				for _, s := range added {
					if err := crmUpsertShare(ctx, tx, v, l.kind, rid, s, true); err != nil {
						return nil, err
					}
					if err := crmEvent(ctx, tx, v, l.kind, rid, "shared", map[string]any{
						"subject_kind": s.SubjectKind, "subject": crmSubjectName(ctx, tx, s), "level": s.Level, "with_deal": id,
					}); err != nil {
						return nil, err
					}
				}
				result.Cascaded++
			}
		}
	}

	if err := insertCRMAudit(ctx, tx, CRMAuditEntry{
		OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
		Action: "record.shares_set", SubjectKind: kind, SubjectId: fmt.Sprint(id),
		Detail: map[string]any{"shares": want, "cascade": cascade},
	}); err != nil {
		return nil, err
	}
	return result, tx.Commit(ctx)
}

// crmUpsertShare writes one share. With raiseOnly, an existing share keeps
// the higher of its level and the new one: cascading never lowers access
// someone already had.
func crmUpsertShare(ctx context.Context, tx pgx.Tx, v CRMViewer, kind string, id int64, s CRMShareInput, raiseOnly bool) error {
	n := structs.CRMLevelFromName(s.Level)
	var user any
	var team any
	switch s.SubjectKind {
	case "user":
		user = s.UserId
	case "team":
		team = s.TeamId
	}
	update := "level = EXCLUDED.level"
	if raiseOnly {
		update = "level = GREATEST(crm_shares.level, EXCLUDED.level)"
	}
	_, err := tx.Exec(ctx, fmt.Sprintf(`
		INSERT INTO crm_shares (organization_id, record_kind, record_id, subject_kind, subject_user_id, subject_team_id, level, shared_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))
		ON CONFLICT (record_kind, record_id, subject_kind, COALESCE(subject_user_id, ''), COALESCE(subject_team_id, 0))
		DO UPDATE SET %s, updated_at = NOW();
	`, update), v.OrgId, kind, id, s.SubjectKind, user, team, n, v.actor())
	return err
}

// CRMShareMany adds one share to several records the caller manages, raising
// but never lowering what is there (bulk "Share…"). Returns how many records
// it reached.
func (a *AppDB) CRMShareMany(ctx context.Context, v CRMViewer, kind string, ids []int64, s CRMShareInput) (int, error) {
	n := structs.CRMLevelFromName(s.Level)
	if n == structs.CRMLevelNone || (s.SubjectKind == "everyone" && n > structs.CRMLevelEdit) {
		return 0, crmInvalid("level", "pick a level the share can have")
	}
	switch s.SubjectKind {
	case "user":
		if strings.TrimSpace(s.UserId) == "" {
			return 0, crmInvalid("user_id", "pick a person")
		}
	case "team", "everyone":
	default:
		return 0, crmInvalid("subject_kind", "share with a person, a team or everyone")
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if s.SubjectKind == "team" {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM notification_teams WHERE id = $1 AND organization_id = $2);`, s.TeamId, v.OrgId).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			return 0, crmInvalid("team_id", "that team isn't one of SFLuv's teams")
		}
	}
	count := 0
	for _, id := range ids {
		lvl, err := crmRecordLevel(ctx, tx, v, kind, id, true)
		if err != nil {
			return 0, err
		}
		if lvl < structs.CRMLevelManage {
			continue
		}
		if s.SubjectKind == "user" {
			var owner *string
			if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT owner_id FROM %s WHERE id = $1;`, structs.CRMTableFor(kind)), id).Scan(&owner); err != nil {
				return 0, err
			}
			if owner != nil && *owner == s.UserId {
				continue
			}
		}
		if err := crmUpsertShare(ctx, tx, v, kind, id, s, true); err != nil {
			return 0, err
		}
		if err := crmEvent(ctx, tx, v, kind, id, "shared", map[string]any{
			"subject_kind": s.SubjectKind, "subject": crmSubjectName(ctx, tx, s), "level": s.Level,
		}); err != nil {
			return 0, err
		}
		count++
	}
	return count, tx.Commit(ctx)
}
