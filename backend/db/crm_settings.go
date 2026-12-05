package db

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// What everyone in the CRM shares: pipelines and their stages, custom fields
// and tags. Records are personal; the vocabulary they are described in is
// not, so two people looking at a shared deal see the same stages.

// crmDefaultStages seed the first pipeline, once per organization.
var crmDefaultStages = []structs.CRMStage{
	{Name: "Identified", Probability: 10, Outcome: "open"},
	{Name: "Cultivating", Probability: 25, Outcome: "open"},
	{Name: "Ask made", Probability: 50, Outcome: "open"},
	{Name: "Pledged", Probability: 90, Outcome: "open"},
	{Name: "Received", Probability: 100, Outcome: "won"},
	{Name: "Declined", Probability: 0, Outcome: "lost"},
}

// CRMEnsureDefaults creates the default pipeline the first time the CRM is
// used. Safe to call on every read: an advisory lock keeps two first visits
// from seeding twice.
func (a *AppDB) CRMEnsureDefaults(ctx context.Context, orgId int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := a.crmEnsureDefaultsTx(ctx, tx, orgId); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *AppDB) crmEnsureDefaultsTx(ctx context.Context, tx pgx.Tx, orgId int64) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_pipelines WHERE organization_id = $1);`, orgId).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('crm-defaults'), $1::int);`, orgId); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_pipelines WHERE organization_id = $1);`, orgId).Scan(&exists); err != nil || exists {
		return err
	}
	var pipelineId int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO crm_pipelines (organization_id, name, position) VALUES ($1, 'Donor pipeline', 0) RETURNING id;
	`, orgId).Scan(&pipelineId); err != nil {
		return err
	}
	for i, s := range crmDefaultStages {
		if _, err := tx.Exec(ctx, `
			INSERT INTO crm_stages (pipeline_id, name, position, probability, outcome) VALUES ($1, $2, $3, $4, $5);
		`, pipelineId, s.Name, i, s.Probability, s.Outcome); err != nil {
			return err
		}
	}
	return nil
}

// ── Pipelines ────────────────────────────────────────────────────────────────

// CRMListPipelines returns every pipeline with its stages, in order.
func (a *AppDB) CRMListPipelines(ctx context.Context, orgId int64) ([]structs.CRMPipeline, error) {
	if err := a.CRMEnsureDefaults(ctx, orgId); err != nil {
		return nil, err
	}
	rows, err := a.db.Query(ctx, `
		SELECT p.id, p.name, p.position, s.id, s.name, s.position, s.probability, s.outcome
		FROM crm_pipelines p
		LEFT JOIN crm_stages s ON s.pipeline_id = p.id
		WHERE p.organization_id = $1
		ORDER BY p.position, p.id, s.position, s.id;
	`, orgId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pipelines := []structs.CRMPipeline{}
	for rows.Next() {
		var p structs.CRMPipeline
		var sid *int64
		var sname, soutcome *string
		var spos, sprob *int
		if err := rows.Scan(&p.Id, &p.Name, &p.Position, &sid, &sname, &spos, &sprob, &soutcome); err != nil {
			return nil, err
		}
		if n := len(pipelines); n == 0 || pipelines[n-1].Id != p.Id {
			p.Stages = []structs.CRMStage{}
			pipelines = append(pipelines, p)
		}
		if sid != nil {
			last := &pipelines[len(pipelines)-1]
			last.Stages = append(last.Stages, structs.CRMStage{
				Id: *sid, PipelineId: p.Id, Name: *sname, Position: *spos, Probability: *sprob, Outcome: *soutcome,
			})
		}
	}
	return pipelines, rows.Err()
}

// CRMStageInput is one stage as settings saves it. Id zero adds a stage.
type CRMStageInput struct {
	Id          int64  `json:"id"`
	Name        string `json:"name"`
	Probability int    `json:"probability"`
	Outcome     string `json:"outcome"`
}

// CRMSavePipeline creates (id zero) or replaces a pipeline and its stages.
// A stage left out is removed; one that still holds deals moves them to
// `moveTo`'s matching position first, or the save is refused.
func (a *AppDB) CRMSavePipeline(ctx context.Context, v CRMViewer, id int64, name string, stages []CRMStageInput) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return 0, crmInvalid("name", "a pipeline needs a name (at most 120 characters)")
	}
	if len(stages) == 0 || len(stages) > 30 {
		return 0, crmInvalid("stages", "a pipeline needs between 1 and 30 stages")
	}
	hasOpen := false
	for i := range stages {
		stages[i].Name = strings.TrimSpace(stages[i].Name)
		if stages[i].Name == "" || len(stages[i].Name) > 80 {
			return 0, crmInvalid("stages", "every stage needs a name (at most 80 characters)")
		}
		if stages[i].Outcome == "" {
			stages[i].Outcome = "open"
		}
		if stages[i].Outcome != "open" && stages[i].Outcome != "won" && stages[i].Outcome != "lost" {
			return 0, crmInvalid("stages", "a stage is open, won or lost")
		}
		if stages[i].Probability < 0 || stages[i].Probability > 100 {
			return 0, crmInvalid("stages", "probability is between 0 and 100")
		}
		if stages[i].Outcome == "open" {
			hasOpen = true
		}
	}
	if !hasOpen {
		return 0, crmInvalid("stages", "a pipeline needs at least one open stage")
	}

	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	if id == 0 {
		if err := tx.QueryRow(ctx, `
			INSERT INTO crm_pipelines (organization_id, name, position)
			VALUES ($1, $2, COALESCE((SELECT MAX(position) + 1 FROM crm_pipelines WHERE organization_id = $1), 0))
			RETURNING id;
		`, v.OrgId, name).Scan(&id); err != nil {
			return 0, err
		}
	} else {
		tag, err := tx.Exec(ctx, `UPDATE crm_pipelines SET name = $3 WHERE id = $1 AND organization_id = $2;`, id, v.OrgId, name)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() == 0 {
			return 0, ErrCRMNotFound
		}
	}

	keep := []int64{}
	for i, s := range stages {
		if s.Id > 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE crm_stages SET name = $3, position = $4, probability = $5, outcome = $6
				WHERE id = $1 AND pipeline_id = $2;
			`, s.Id, id, s.Name, i, s.Probability, s.Outcome)
			if err != nil {
				return 0, err
			}
			if tag.RowsAffected() == 0 {
				return 0, crmInvalid("stages", "a stage doesn't belong to this pipeline")
			}
			keep = append(keep, s.Id)
			continue
		}
		var sid int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO crm_stages (pipeline_id, name, position, probability, outcome) VALUES ($1, $2, $3, $4, $5) RETURNING id;
		`, id, s.Name, i, s.Probability, s.Outcome).Scan(&sid); err != nil {
			return 0, err
		}
		keep = append(keep, sid)
	}

	// Removed stages: their deals (deleted ones included, which still point at
	// them) move to the pipeline's first open stage.
	var firstOpen int64
	if err := tx.QueryRow(ctx, `
		SELECT id FROM crm_stages WHERE pipeline_id = $1 AND id = ANY($2) AND outcome = 'open' ORDER BY position LIMIT 1;
	`, id, keep).Scan(&firstOpen); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE crm_deals SET stage_id = $3, stage_entered_at = NOW(), closed_at = NULL
		WHERE pipeline_id = $1 AND NOT (stage_id = ANY($2));
	`, id, keep, firstOpen); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM crm_stages WHERE pipeline_id = $1 AND NOT (id = ANY($2));`, id, keep); err != nil {
		return 0, err
	}
	if err := insertCRMAudit(ctx, tx, CRMAuditEntry{
		OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
		Action: "settings.pipeline_saved", SubjectKind: "pipeline", SubjectId: fmt.Sprint(id),
		Detail: map[string]any{"name": name, "stages": stages},
	}); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// CRMDeletePipeline removes a pipeline, moving its deals into another.
func (a *AppDB) CRMDeletePipeline(ctx context.Context, v CRMViewer, id, moveTo int64) error {
	if moveTo <= 0 || id == moveTo {
		return crmInvalid("move_to", "pick another pipeline for its deals")
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM crm_pipelines WHERE organization_id = $1;`, v.OrgId).Scan(&count); err != nil {
		return err
	}
	if count <= 1 {
		return crmInvalid("pipeline", "the CRM needs at least one pipeline")
	}
	target, stage, err := crmDefaultStage(ctx, tx, v.OrgId, moveTo)
	if err != nil {
		return err
	}
	if target != moveTo {
		return crmInvalid("move_to", "pick one of the CRM's pipelines for its deals")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE crm_deals SET pipeline_id = $2, stage_id = $3, stage_entered_at = NOW(), closed_at = NULL
		WHERE pipeline_id = $1;
	`, id, target, stage); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM crm_pipelines WHERE id = $1 AND organization_id = $2;`, id, v.OrgId)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCRMNotFound
	}
	if err := insertCRMAudit(ctx, tx, CRMAuditEntry{
		OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
		Action: "settings.pipeline_deleted", SubjectKind: "pipeline", SubjectId: fmt.Sprint(id),
		Detail: map[string]any{"moved_to": moveTo},
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ── Custom fields ────────────────────────────────────────────────────────────

// CRMListProperties returns a kind's custom fields in order.
func (a *AppDB) CRMListProperties(ctx context.Context, orgId int64, kind string) ([]structs.CRMProperty, error) {
	rows, err := a.db.Query(ctx, `
		SELECT id, object_kind, key, label, field_type, options, position
		FROM crm_properties
		WHERE organization_id = $1 AND ($2 = '' OR object_kind = $2)
		ORDER BY object_kind, position, id;
	`, orgId, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	props := []structs.CRMProperty{}
	for rows.Next() {
		var p structs.CRMProperty
		var options []byte
		if err := rows.Scan(&p.Id, &p.ObjectKind, &p.Key, &p.Label, &p.FieldType, &options, &p.Position); err != nil {
			return nil, err
		}
		p.Options = []structs.CRMOption{}
		_ = json.Unmarshal(options, &p.Options)
		props = append(props, p)
	}
	return props, rows.Err()
}

var crmPropertyKeyRe = regexp.MustCompile(`[^a-z0-9]+`)

var crmCustomFieldTypes = map[string]bool{
	structs.CRMFieldText: true, structs.CRMFieldTextarea: true, structs.CRMFieldNumber: true,
	structs.CRMFieldDate: true, structs.CRMFieldSelect: true, structs.CRMFieldCheckbox: true,
	structs.CRMFieldURL: true, structs.CRMFieldEmail: true, structs.CRMFieldPhone: true,
}

// CRMSaveProperty creates (id zero) or changes a custom field. A field's key
// and type are fixed once it exists, since records already hold values under
// them; its label, options and position can change.
func (a *AppDB) CRMSaveProperty(ctx context.Context, v CRMViewer, p structs.CRMProperty) (int64, error) {
	p.Label = strings.TrimSpace(p.Label)
	if p.Label == "" || len(p.Label) > 80 {
		return 0, crmInvalid("label", "a field needs a name (at most 80 characters)")
	}
	opts := []structs.CRMOption{}
	for _, o := range p.Options {
		o.Label = strings.TrimSpace(o.Label)
		if o.Label == "" {
			continue
		}
		if o.Value == "" {
			o.Value = strings.Trim(crmPropertyKeyRe.ReplaceAllString(strings.ToLower(o.Label), "_"), "_")
		}
		opts = append(opts, o)
	}
	encoded, _ := json.Marshal(opts)

	if p.Id > 0 {
		tag, err := a.db.Exec(ctx, `
			UPDATE crm_properties SET label = $3, options = $4::jsonb, position = $5
			WHERE id = $1 AND organization_id = $2;
		`, p.Id, v.OrgId, p.Label, string(encoded), p.Position)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() == 0 {
			return 0, ErrCRMNotFound
		}
		_ = a.InsertCRMAudit(ctx, CRMAuditEntry{OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
			Action: "settings.field_saved", SubjectKind: "property", SubjectId: fmt.Sprint(p.Id), Detail: p})
		return p.Id, nil
	}

	if !structs.IsCRMKind(p.ObjectKind) {
		return 0, crmInvalid("object_kind", "pick contacts, organizations or deals")
	}
	if !crmCustomFieldTypes[p.FieldType] {
		return 0, crmInvalid("field_type", "isn't a field type")
	}
	if p.FieldType == structs.CRMFieldSelect && len(opts) == 0 {
		return 0, crmInvalid("options", "a choice field needs at least one choice")
	}
	key := strings.Trim(crmPropertyKeyRe.ReplaceAllString(strings.ToLower(p.Label), "_"), "_")
	if key == "" {
		key = "field"
	}
	if len(key) > 40 {
		key = key[:40]
	}
	for _, f := range structs.CRMFieldsFor(p.ObjectKind) {
		if f.Key == key {
			key += "_custom"
		}
	}
	taken := map[string]bool{}
	rows, err := a.db.Query(ctx, `SELECT key FROM crm_properties WHERE organization_id = $1 AND object_kind = $2;`, v.OrgId, p.ObjectKind)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return 0, err
		}
		taken[k] = true
	}
	rows.Close()
	unique := key
	for n := 2; taken[unique]; n++ {
		unique = fmt.Sprintf("%s_%d", key, n)
	}
	var id int64
	if err := a.db.QueryRow(ctx, `
		INSERT INTO crm_properties (organization_id, object_kind, key, label, field_type, options, position)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb,
			COALESCE((SELECT MAX(position) + 1 FROM crm_properties WHERE organization_id = $1 AND object_kind = $2), 0))
		RETURNING id;
	`, v.OrgId, p.ObjectKind, unique, p.Label, p.FieldType, string(encoded)).Scan(&id); err != nil {
		return 0, err
	}
	_ = a.InsertCRMAudit(ctx, CRMAuditEntry{OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
		Action: "settings.field_added", SubjectKind: "property", SubjectId: fmt.Sprint(id), Detail: p})
	return id, nil
}

// CRMDeleteProperty removes a custom field and its values from every record.
func (a *AppDB) CRMDeleteProperty(ctx context.Context, v CRMViewer, id int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var kind, key string
	if err := tx.QueryRow(ctx, `
		DELETE FROM crm_properties WHERE id = $1 AND organization_id = $2 RETURNING object_kind, key;
	`, id, v.OrgId).Scan(&kind, &key); err != nil {
		if err == pgx.ErrNoRows {
			return ErrCRMNotFound
		}
		return err
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET props = props - $2 WHERE organization_id = $1 AND props ? $2;`, structs.CRMTableFor(kind)), v.OrgId, key); err != nil {
		return err
	}
	if err := insertCRMAudit(ctx, tx, CRMAuditEntry{OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
		Action: "settings.field_deleted", SubjectKind: "property", SubjectId: fmt.Sprint(id), Detail: map[string]string{"kind": kind, "key": key}}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ── Tags ─────────────────────────────────────────────────────────────────────

var crmTagColors = map[string]bool{"gray": true, "red": true, "orange": true, "yellow": true, "green": true, "teal": true, "blue": true, "purple": true, "pink": true}

// CRMListTags returns every tag with how many records the caller can see use it.
func (a *AppDB) CRMListTags(ctx context.Context, v CRMViewer) ([]structs.CRMTag, error) {
	rows, err := a.db.Query(ctx, `
		SELECT t.id, t.name, t.color,
			(SELECT COUNT(*) FROM crm_contacts r WHERE r.organization_id = $1 AND r.deleted_at IS NULL
				AND EXISTS (SELECT 1 FROM unnest(r.tags) x WHERE LOWER(x) = LOWER(t.name))
				AND crm_level('contact', r.id, r.owner_id, $2, $3) > 0)
			+ (SELECT COUNT(*) FROM crm_companies r WHERE r.organization_id = $1 AND r.deleted_at IS NULL
				AND EXISTS (SELECT 1 FROM unnest(r.tags) x WHERE LOWER(x) = LOWER(t.name))
				AND crm_level('company', r.id, r.owner_id, $2, $3) > 0)
			+ (SELECT COUNT(*) FROM crm_deals r WHERE r.organization_id = $1 AND r.deleted_at IS NULL
				AND EXISTS (SELECT 1 FROM unnest(r.tags) x WHERE LOWER(x) = LOWER(t.name))
				AND crm_level('deal', r.id, r.owner_id, $2, $3) > 0)
		FROM crm_tags t WHERE t.organization_id = $1
		ORDER BY LOWER(t.name);
	`, v.OrgId, v.UserId, v.CRMAdmin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []structs.CRMTag{}
	for rows.Next() {
		var t structs.CRMTag
		if err := rows.Scan(&t.Id, &t.Name, &t.Color, &t.Uses); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

// CRMSaveTag renames or recolors a tag everywhere it is used (every record,
// not only the caller's: a tag is shared vocabulary), or adds one.
func (a *AppDB) CRMSaveTag(ctx context.Context, v CRMViewer, id int64, name, color string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 40 {
		return 0, crmInvalid("name", "a tag needs a name (at most 40 characters)")
	}
	if color == "" {
		color = "gray"
	}
	if !crmTagColors[color] {
		return 0, crmInvalid("color", "isn't one of the tag colors")
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if id == 0 {
		if err := tx.QueryRow(ctx, `
			INSERT INTO crm_tags (organization_id, name, color) VALUES ($1, $2, $3)
			ON CONFLICT (organization_id, LOWER(name)) DO UPDATE SET color = EXCLUDED.color
			RETURNING id;
		`, v.OrgId, name, color).Scan(&id); err != nil {
			return 0, err
		}
		return id, tx.Commit(ctx)
	}
	var old string
	if err := tx.QueryRow(ctx, `SELECT name FROM crm_tags WHERE id = $1 AND organization_id = $2 FOR UPDATE;`, id, v.OrgId).Scan(&old); err != nil {
		if err == pgx.ErrNoRows {
			return 0, ErrCRMNotFound
		}
		return 0, err
	}
	if !strings.EqualFold(old, name) {
		var clash bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_tags WHERE organization_id = $1 AND LOWER(name) = LOWER($2) AND id <> $3);`, v.OrgId, name, id).Scan(&clash); err != nil {
			return 0, err
		}
		if clash {
			return 0, crmInvalid("name", "there's already a tag called %q", name)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE crm_tags SET name = $3, color = $4 WHERE id = $1 AND organization_id = $2;`, id, v.OrgId, name, color); err != nil {
		return 0, err
	}
	if old != name {
		for _, table := range []string{"crm_companies", "crm_contacts", "crm_deals"} {
			if _, err := tx.Exec(ctx, fmt.Sprintf(`
				UPDATE %s SET tags = ARRAY(SELECT CASE WHEN LOWER(t) = LOWER($2) THEN $3 ELSE t END FROM unnest(tags) t)
				WHERE organization_id = $1 AND EXISTS (SELECT 1 FROM unnest(tags) t WHERE LOWER(t) = LOWER($2));
			`, table), v.OrgId, old, name); err != nil {
				return 0, err
			}
		}
	}
	return id, tx.Commit(ctx)
}

// CRMDeleteTag removes a tag from the list and from every record.
func (a *AppDB) CRMDeleteTag(ctx context.Context, v CRMViewer, id int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var name string
	if err := tx.QueryRow(ctx, `DELETE FROM crm_tags WHERE id = $1 AND organization_id = $2 RETURNING name;`, id, v.OrgId).Scan(&name); err != nil {
		if err == pgx.ErrNoRows {
			return ErrCRMNotFound
		}
		return err
	}
	for _, table := range []string{"crm_companies", "crm_contacts", "crm_deals"} {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`
			UPDATE %s SET tags = ARRAY(SELECT t FROM unnest(tags) t WHERE LOWER(t) <> LOWER($2))
			WHERE organization_id = $1 AND EXISTS (SELECT 1 FROM unnest(tags) t WHERE LOWER(t) = LOWER($2));
		`, table), v.OrgId, name); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ── Saved views ──────────────────────────────────────────────────────────────

// CRMListViews returns the caller's own saved views of one kind.
func (a *AppDB) CRMListViews(ctx context.Context, v CRMViewer, kind string) ([]structs.CRMView, error) {
	rows, err := a.db.Query(ctx, `
		SELECT id, object_kind, name, config, created_at, updated_at
		FROM crm_views WHERE organization_id = $1 AND owner_id = $2 AND object_kind = $3
		ORDER BY LOWER(name);
	`, v.OrgId, v.UserId, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := []structs.CRMView{}
	for rows.Next() {
		var view structs.CRMView
		var config []byte
		if err := rows.Scan(&view.Id, &view.ObjectKind, &view.Name, &config, &view.CreatedAt, &view.UpdatedAt); err != nil {
			return nil, err
		}
		view.Config = map[string]any{}
		_ = json.Unmarshal(config, &view.Config)
		views = append(views, view)
	}
	return views, rows.Err()
}

// CRMSaveView creates (id zero) or replaces one of the caller's views.
func (a *AppDB) CRMSaveView(ctx context.Context, v CRMViewer, id int64, kind, name string, config map[string]any) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return 0, crmInvalid("name", "a view needs a name (at most 80 characters)")
	}
	if !structs.IsCRMKind(kind) {
		return 0, crmInvalid("object_kind", "isn't a kind of record")
	}
	encoded, err := json.Marshal(config)
	if err != nil || len(encoded) > 16<<10 {
		return 0, crmInvalid("config", "is too large")
	}
	if id == 0 {
		err = a.db.QueryRow(ctx, `
			INSERT INTO crm_views (organization_id, owner_id, object_kind, name, config) VALUES ($1, $2, $3, $4, $5::jsonb) RETURNING id;
		`, v.OrgId, v.UserId, kind, name, string(encoded)).Scan(&id)
		return id, err
	}
	tag, err := a.db.Exec(ctx, `
		UPDATE crm_views SET name = $4, config = $5::jsonb, updated_at = NOW()
		WHERE id = $1 AND organization_id = $2 AND owner_id = $3;
	`, id, v.OrgId, v.UserId, name, string(encoded))
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrCRMNotFound
	}
	return id, nil
}

// CRMDeleteView removes one of the caller's views.
func (a *AppDB) CRMDeleteView(ctx context.Context, v CRMViewer, id int64) error {
	tag, err := a.db.Exec(ctx, `DELETE FROM crm_views WHERE id = $1 AND organization_id = $2 AND owner_id = $3;`, id, v.OrgId, v.UserId)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCRMNotFound
	}
	return nil
}

// ── People and teams ─────────────────────────────────────────────────────────

// CRMPeople lists everyone who can open the CRM: house admins and the
// superadmin, house members with any CRM grant, and platform admins.
func (a *AppDB) CRMPeople(ctx context.Context, orgId int64) ([]structs.CRMPerson, error) {
	rows, err := a.db.Query(ctx, `
		SELECT u.id, COALESCE(NULLIF(u.contact_name, ''), u.contact_email, u.id), COALESCE(u.contact_email, '')
		FROM users u
		LEFT JOIN organization_members om ON om.user_id = u.id AND om.organization_id = $1
		WHERE u.active = TRUE AND (
			u.is_admin
			OR om.role IN ('admin', 'superadmin')
			OR (om.user_id IS NOT NULL AND EXISTS (
				SELECT 1 FROM organization_member_permissions p
				WHERE p.organization_id = $1 AND p.user_id = u.id AND p.role_type = $2
			))
		)
		ORDER BY LOWER(COALESCE(NULLIF(u.contact_name, ''), u.contact_email, u.id));
	`, orgId, structs.OrgRoleTypeCRM)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	people := []structs.CRMPerson{}
	for rows.Next() {
		var p structs.CRMPerson
		if err := rows.Scan(&p.Id, &p.Name, &p.Email); err != nil {
			return nil, err
		}
		people = append(people, p)
	}
	return people, rows.Err()
}

// CRMPerson reads one user's name and email.
func (a *AppDB) CRMPerson(ctx context.Context, userId string) (structs.CRMPerson, error) {
	p := structs.CRMPerson{Id: userId}
	err := a.db.QueryRow(ctx, `
		SELECT COALESCE(NULLIF(contact_name, ''), contact_email, id), COALESCE(contact_email, '') FROM users WHERE id = $1;
	`, userId).Scan(&p.Name, &p.Email)
	if err == pgx.ErrNoRows {
		return p, nil
	}
	return p, err
}

// CRMTeams lists the house organization's notification teams.
func (a *AppDB) CRMTeams(ctx context.Context, orgId int64) ([]structs.CRMTeam, error) {
	rows, err := a.db.Query(ctx, `
		SELECT t.id, t.name, (SELECT COUNT(*) FROM notification_team_members m WHERE m.team_id = t.id)
		FROM notification_teams t WHERE t.organization_id = $1
		ORDER BY LOWER(t.name);
	`, orgId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	teams := []structs.CRMTeam{}
	for rows.Next() {
		var t structs.CRMTeam
		if err := rows.Scan(&t.Id, &t.Name, &t.Members); err != nil {
			return nil, err
		}
		teams = append(teams, t)
	}
	return teams, rows.Err()
}

// CRMTeamMembers lists a team's member ids.
func (a *AppDB) CRMTeamMembers(ctx context.Context, orgId, teamId int64) ([]string, error) {
	rows, err := a.db.Query(ctx, `
		SELECT m.user_id FROM notification_team_members m
		JOIN notification_teams t ON t.id = m.team_id
		WHERE m.team_id = $1 AND t.organization_id = $2;
	`, teamId, orgId)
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
