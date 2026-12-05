package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Merging records, and the duplicate lookups import uses.

// CRMFindDuplicate finds a record of the kind that the caller can see and
// that matches: a contact by any email, an organization by domain or exact
// name, a deal by exact name. Returns its id and the caller's level, or zero.
func (a *AppDB) CRMFindDuplicate(ctx context.Context, v CRMViewer, kind string, values map[string]any) (int64, int, error) {
	var where string
	var arg any
	switch kind {
	case structs.CRMKindContact:
		emails, _ := crmStrings(values["emails"])
		lower := []string{}
		for _, e := range emails {
			lower = append(lower, strings.ToLower(e))
		}
		if len(lower) == 0 {
			return 0, 0, nil
		}
		where, arg = "r.emails && $4::text[]", lower
	case structs.CRMKindCompany:
		domain, _ := crmString(values["domain"])
		name, _ := crmString(values["name"])
		if domain != "" {
			where, arg = "LOWER(r.domain) = LOWER($4)", strings.TrimPrefix(strings.ToLower(domain), "www.")
		} else if name != "" {
			where, arg = "LOWER(r.name) = LOWER($4)", name
		} else {
			return 0, 0, nil
		}
	case structs.CRMKindDeal:
		name, _ := crmString(values["name"])
		if name == "" {
			return 0, 0, nil
		}
		where, arg = "LOWER(r.name) = LOWER($4)", name
	default:
		return 0, 0, nil
	}
	var id int64
	var level int
	err := a.db.QueryRow(ctx, fmt.Sprintf(`
		SELECT r.id, crm_level('%s', r.id, r.owner_id, $2, $3)
		FROM %s r
		WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND %s AND crm_level('%s', r.id, r.owner_id, $2, $3) > 0
		ORDER BY crm_level('%s', r.id, r.owner_id, $2, $3) DESC, r.updated_at DESC
		LIMIT 1;
	`, kind, structs.CRMTableFor(kind), where, kind, kind), v.OrgId, v.UserId, v.CRMAdmin, arg).Scan(&id, &level)
	if err == pgx.ErrNoRows {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return id, v.Cap(level), nil
}

// CRMFindOrCreateCompany is how import links a contact or deal to an
// organization named in a column: the caller's matching one, or a new one.
func (a *AppDB) CRMFindOrCreateCompany(ctx context.Context, v CRMViewer, name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, nil
	}
	id, level, err := a.CRMFindDuplicate(ctx, v, structs.CRMKindCompany, map[string]any{"name": name})
	if err != nil {
		return 0, err
	}
	if id > 0 && level > 0 {
		return id, nil
	}
	return a.CRMCreateRecord(ctx, v, structs.CRMKindCompany, map[string]any{"name": name})
}

func isEmptyValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case []any:
		return len(t) == 0
	}
	return false
}

// CRMMerge merges `other` into `keep`: empty fields are filled from it, lists
// (emails, phones, tags) combined, and everything attached to it — links to
// other records, the timeline, shares, mail threads, SFLUV items — moved
// over. `other` is then deleted. The caller manages both.
func (a *AppDB) CRMMerge(ctx context.Context, v CRMViewer, kind string, keep, other int64) error {
	if keep == other {
		return crmInvalid("other_id", "pick a different record to merge in")
	}
	table := structs.CRMTableFor(kind)
	if table == "" {
		return ErrCRMNotFound
	}
	fields, err := a.CRMFields(ctx, v.OrgId, kind)
	if err != nil {
		return err
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, id := range []int64{keep, other} {
		level, err := crmRecordLevel(ctx, tx, v, kind, id, true)
		if err != nil {
			return err
		}
		if err := crmCheckLevel(level, structs.CRMLevelManage); err != nil {
			return err
		}
	}
	read := func(id int64) (map[string]any, error) {
		var raw string
		if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT to_jsonb(r)::text FROM %s r WHERE r.id = $1;`, table), id).Scan(&raw); err != nil {
			return nil, err
		}
		row := map[string]any{}
		return row, json.Unmarshal([]byte(raw), &row)
	}
	kept, err := read(keep)
	if err != nil {
		return err
	}
	gone, err := read(other)
	if err != nil {
		return err
	}

	sets := []string{"updated_at = NOW()"}
	args := []any{keep}
	keptProps, _ := kept["props"].(map[string]any)
	goneProps, _ := gone["props"].(map[string]any)
	if keptProps == nil {
		keptProps = map[string]any{}
	}
	for _, f := range fields {
		if f.Custom {
			key := strings.TrimPrefix(f.Key, "props.")
			if isEmptyValue(keptProps[key]) && !isEmptyValue(goneProps[key]) {
				keptProps[key] = goneProps[key]
			}
			continue
		}
		if !f.Editable || f.Column == "" || f.Type == structs.CRMFieldOwner || f.Type == structs.CRMFieldStage || f.Type == structs.CRMFieldPipeline {
			continue
		}
		switch f.Type {
		case structs.CRMFieldTags, structs.CRMFieldEmails, structs.CRMFieldPhones:
			a1, _ := crmStrings(kept[f.Column])
			a2, _ := crmStrings(gone[f.Column])
			merged := crmDedupe(append(a1, a2...), f.Type != structs.CRMFieldPhones)
			if len(merged) != len(a1) {
				args = append(args, merged)
				sets = append(sets, fmt.Sprintf("%s = $%d", f.Column, len(args)))
			}
		default:
			if isEmptyValue(kept[f.Column]) && !isEmptyValue(gone[f.Column]) {
				args = append(args, gone[f.Column])
				cast := ""
				switch f.Type {
				case structs.CRMFieldMoney:
					cast = "::bigint"
				case structs.CRMFieldDate:
					cast = "::date"
				}
				sets = append(sets, fmt.Sprintf("%s = $%d%s", f.Column, len(args), cast))
			}
		}
	}
	encoded, _ := json.Marshal(keptProps)
	args = append(args, string(encoded))
	sets = append(sets, fmt.Sprintf("props = $%d::jsonb", len(args)))
	if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET %s WHERE id = $1;`, table, strings.Join(sets, ", ")), args...); err != nil {
		return fmt.Errorf("error merging fields: %w", err)
	}

	// Links to other records.
	for _, otherKind := range structs.CRMKinds {
		if otherKind == kind {
			continue
		}
		lt, col, otherCol, ok := crmLinkTable(kind, otherKind)
		if !ok {
			continue
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`
			INSERT INTO %[1]s (%[2]s, %[3]s) SELECT $1, %[3]s FROM %[1]s WHERE %[2]s = $2 ON CONFLICT DO NOTHING;
			`, lt, col, otherCol), keep, other); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = $1;`, lt, col), other); err != nil {
			return err
		}
	}
	// The timeline, shares, mail and SFLUV items. Each statement takes only
	// the parameters it uses: Postgres can't type one that goes unused.
	type move struct {
		sql  string
		args []any
	}
	moveAll := []any{keep, other, kind}
	removeOld := []any{other, kind}
	moves := []move{
		{`INSERT INTO crm_activity_records (activity_id, record_kind, record_id)
			SELECT activity_id, record_kind, $1 FROM crm_activity_records WHERE record_kind = $3 AND record_id = $2 ON CONFLICT DO NOTHING`, moveAll},
		{`DELETE FROM crm_activity_records WHERE record_kind = $2 AND record_id = $1`, removeOld},
		{`UPDATE crm_events SET record_id = $1 WHERE record_kind = $3 AND record_id = $2`, moveAll},
		{`INSERT INTO crm_mail_thread_links (thread_id, record_kind, record_id, linked_by, acting_as_id, linked_at)
			SELECT thread_id, record_kind, $1, linked_by, acting_as_id, linked_at FROM crm_mail_thread_links WHERE record_kind = $3 AND record_id = $2 ON CONFLICT DO NOTHING`, moveAll},
		{`DELETE FROM crm_mail_thread_links WHERE record_kind = $2 AND record_id = $1`, removeOld},
		{`INSERT INTO crm_item_links (organization_id, record_kind, record_id, item_type, item_ref, label, linked_by, acting_as_id, linked_at)
			SELECT organization_id, record_kind, $1, item_type, item_ref, label, linked_by, acting_as_id, linked_at FROM crm_item_links WHERE record_kind = $3 AND record_id = $2 ON CONFLICT DO NOTHING`, moveAll},
		{`DELETE FROM crm_item_links WHERE record_kind = $2 AND record_id = $1`, removeOld},
		{`INSERT INTO crm_shares (organization_id, record_kind, record_id, subject_kind, subject_user_id, subject_team_id, level, shared_by)
			SELECT s.organization_id, s.record_kind, $1, s.subject_kind, s.subject_user_id, s.subject_team_id, s.level, s.shared_by
			FROM crm_shares s WHERE s.record_kind = $3 AND s.record_id = $2
				AND (s.subject_user_id IS NULL OR s.subject_user_id IS DISTINCT FROM (SELECT owner_id FROM ` + table + ` WHERE id = $1))
			ON CONFLICT (record_kind, record_id, subject_kind, COALESCE(subject_user_id, ''), COALESCE(subject_team_id, 0))
			DO UPDATE SET level = GREATEST(crm_shares.level, EXCLUDED.level), updated_at = NOW()`, moveAll},
		{`DELETE FROM crm_shares WHERE record_kind = $2 AND record_id = $1`, removeOld},
	}
	for _, m := range moves {
		if _, err := tx.Exec(ctx, m.sql, m.args...); err != nil {
			return fmt.Errorf("error moving merged records: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1;`, table), other); err != nil {
		return err
	}
	var title string
	if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT %s FROM %s r WHERE r.id = $1;`, CRMTitleSQL(kind, "r"), table), other).Scan(&title); err != nil {
		return err
	}
	if err := crmEvent(ctx, tx, v, kind, keep, "merged", map[string]any{"title": title, "id": other}); err != nil {
		return err
	}
	if err := insertCRMAudit(ctx, tx, CRMAuditEntry{
		OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
		Action: "records.merged", SubjectKind: kind, SubjectId: fmt.Sprint(keep), Detail: map[string]any{"merged": other},
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
