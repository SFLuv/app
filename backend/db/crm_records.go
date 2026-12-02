package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// CRM records: organizations, contacts and deals, read and written through
// the field registry in structs/crm.go.
//
// Visibility is never decided here in Go. Every read joins crm_level(), the
// SQL function the migration defines, and keeps rows above zero; every write
// re-reads the level inside its transaction. The handler layer decides what
// the caller's CRM permissions allow on top of that (CRMViewer.Cap).

// Errors the handlers map to statuses.
var (
	// ErrCRMNotFound covers both "no such record" and "you can't see it", so
	// a record's existence is not disclosed to someone without access.
	ErrCRMNotFound = errors.New("not found")
	// ErrCRMForbidden is a record the caller can see but not change this way.
	ErrCRMForbidden = errors.New("forbidden")
)

// CRMValidationError is a value that cannot be saved, with the field it is in.
type CRMValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *CRMValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

func crmInvalid(field, format string, args ...any) error {
	return &CRMValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// CRMViewer is whose CRM a request works in, and who is really acting.
type CRMViewer struct {
	OrgId int64
	// UserId is whose CRM this is: the caller, or the person a CRM admin is
	// working as.
	UserId string
	// ActorId is the real person, always.
	ActorId string
	// Via is app, warp or agent.
	Via string
	// CRMAdmin holds records nobody owns.
	CRMAdmin bool
	// MaxLevel caps every record level: view only, without crm.edit.
	MaxLevel int
}

// actingAs is the acting_as_id to stamp: set only when the actor worked as
// somebody else.
func (v CRMViewer) actingAs() string {
	if v.ActorId != "" && v.ActorId != v.UserId {
		return v.UserId
	}
	return ""
}

func (v CRMViewer) actor() string {
	if v.ActorId != "" {
		return v.ActorId
	}
	return v.UserId
}

func (v CRMViewer) via() string {
	if v.Via == "" {
		return "app"
	}
	return v.Via
}

// Cap applies the caller's permissions to a record level.
func (v CRMViewer) Cap(level int) int {
	if v.MaxLevel > 0 && level > v.MaxLevel {
		return v.MaxLevel
	}
	return level
}

// ── Fields ───────────────────────────────────────────────────────────────────

// CRMFields is a kind's built-in fields followed by its custom fields.
func (a *AppDB) CRMFields(ctx context.Context, orgId int64, kind string) ([]structs.CRMField, error) {
	fields := structs.CRMFieldsFor(kind)
	if fields == nil {
		return nil, fmt.Errorf("unknown record kind %q", kind)
	}
	props, err := a.CRMListProperties(ctx, orgId, kind)
	if err != nil {
		return nil, err
	}
	for _, p := range props {
		fields = append(fields, structs.CRMField{
			Key:      "props." + p.Key,
			Label:    p.Label,
			Type:     p.FieldType,
			Options:  p.Options,
			Editable: true,
			Sortable: p.FieldType != structs.CRMFieldTextarea,
			Custom:   true,
			MaxLen:   5000,
		})
	}
	return fields, nil
}

func crmFieldByKey(fields []structs.CRMField, key string) (structs.CRMField, bool) {
	for _, f := range fields {
		if f.Key == key {
			return f, true
		}
	}
	return structs.CRMField{}, false
}

// ── Normalizing input ────────────────────────────────────────────────────────

var crmDateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func crmString(raw any) (string, bool) {
	switch v := raw.(type) {
	case nil:
		return "", true
	case string:
		return strings.TrimSpace(v), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	}
	return "", false
}

func crmStrings(raw any) ([]string, bool) {
	switch v := raw.(type) {
	case nil:
		return []string{}, true
	case string:
		if strings.TrimSpace(v) == "" {
			return []string{}, true
		}
		parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '\n' })
		out := []string{}
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out, true
	case []any:
		out := []string{}
		for _, item := range v {
			s, ok := crmString(item)
			if !ok {
				return nil, false
			}
			if s != "" {
				out = append(out, s)
			}
		}
		return out, true
	case []string:
		return v, true
	}
	return nil, false
}

func crmDedupe(values []string, fold bool) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range values {
		k := v
		if fold {
			k = strings.ToLower(v)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, v)
	}
	return out
}

func crmValidEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s && strings.Contains(s, "@")
}

// crmNormalize turns one incoming value into what the column stores. The
// returned value is ready to bind as a SQL argument; for custom fields it is
// what goes into props.
func crmNormalize(f structs.CRMField, raw any) (any, error) {
	limit := f.MaxLen
	if limit == 0 {
		limit = 2000
	}
	switch f.Type {
	case structs.CRMFieldText, structs.CRMFieldTextarea, structs.CRMFieldPhone:
		s, ok := crmString(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be text")
		}
		if len(s) > limit {
			return nil, crmInvalid(f.Key, "is too long (at most %d characters)", limit)
		}
		if f.Required && s == "" {
			return nil, crmInvalid(f.Key, "is required")
		}
		return s, nil
	case structs.CRMFieldEmail:
		s, ok := crmString(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be an email address")
		}
		s = strings.ToLower(s)
		if s != "" && !crmValidEmail(s) {
			return nil, crmInvalid(f.Key, "%q isn't an email address", s)
		}
		return s, nil
	case structs.CRMFieldURL:
		s, ok := crmString(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be a web address")
		}
		if s == "" {
			return "", nil
		}
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, crmInvalid(f.Key, "isn't a web address")
		}
		if len(s) > limit {
			return nil, crmInvalid(f.Key, "is too long")
		}
		return s, nil
	case structs.CRMFieldSelect:
		s, ok := crmString(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be one of the choices")
		}
		if s == "" {
			if f.Key == "currency" {
				return "USD", nil
			}
			return "", nil
		}
		for _, o := range f.Options {
			if o.Value == s || strings.EqualFold(o.Label, s) {
				return o.Value, nil
			}
		}
		return nil, crmInvalid(f.Key, "%q isn't one of the choices", s)
	case structs.CRMFieldNumber:
		switch v := raw.(type) {
		case nil:
			return nil, nil
		case float64:
			return v, nil
		case string:
			v = strings.TrimSpace(strings.ReplaceAll(v, ",", ""))
			if v == "" {
				return nil, nil
			}
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, crmInvalid(f.Key, "should be a number")
			}
			return n, nil
		}
		return nil, crmInvalid(f.Key, "should be a number")
	case structs.CRMFieldMoney:
		// Cents, as an integer. Accepts a number of cents, or text with a
		// decimal point meaning a whole amount ("1,250.50").
		switch v := raw.(type) {
		case nil:
			return nil, nil
		case float64:
			if v < 0 || v > 1e15 {
				return nil, crmInvalid(f.Key, "is out of range")
			}
			return int64(v), nil
		case string:
			v = strings.TrimSpace(strings.NewReplacer(",", "", "$", "", " ", "").Replace(v))
			if v == "" {
				return nil, nil
			}
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || n < 0 || n > 1e13 {
				return nil, crmInvalid(f.Key, "should be an amount")
			}
			return int64(n*100 + 0.5), nil
		}
		return nil, crmInvalid(f.Key, "should be an amount")
	case structs.CRMFieldDate:
		s, ok := crmString(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be a date")
		}
		if s == "" {
			return nil, nil
		}
		if len(s) > 10 {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				s = t.Format("2006-01-02")
			}
		}
		if !crmDateRe.MatchString(s) {
			if t, err := time.Parse("1/2/2006", s); err == nil {
				s = t.Format("2006-01-02")
			} else {
				return nil, crmInvalid(f.Key, "should be a date (YYYY-MM-DD)")
			}
		}
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, crmInvalid(f.Key, "isn't a real date")
		}
		return s, nil
	case structs.CRMFieldCheckbox:
		switch v := raw.(type) {
		case nil:
			return false, nil
		case bool:
			return v, nil
		case string:
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "", "false", "no", "0", "n":
				return false, nil
			case "true", "yes", "1", "y", "x":
				return true, nil
			}
		}
		return nil, crmInvalid(f.Key, "should be yes or no")
	case structs.CRMFieldTags:
		values, ok := crmStrings(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be a list of tags")
		}
		out := []string{}
		for _, t := range values {
			if len(t) > 40 {
				return nil, crmInvalid(f.Key, "tag %q is too long (at most 40 characters)", t)
			}
			out = append(out, t)
		}
		out = crmDedupe(out, true)
		if len(out) > 30 {
			return nil, crmInvalid(f.Key, "has too many tags (at most 30)")
		}
		return out, nil
	case structs.CRMFieldEmails:
		values, ok := crmStrings(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be a list of email addresses")
		}
		out := []string{}
		for _, e := range values {
			e = strings.ToLower(e)
			if !crmValidEmail(e) {
				return nil, crmInvalid(f.Key, "%q isn't an email address", e)
			}
			out = append(out, e)
		}
		out = crmDedupe(out, false)
		if len(out) > 20 {
			return nil, crmInvalid(f.Key, "has too many addresses")
		}
		return out, nil
	case structs.CRMFieldPhones:
		values, ok := crmStrings(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be a list of phone numbers")
		}
		for _, p := range values {
			if len(p) > 60 {
				return nil, crmInvalid(f.Key, "%q is too long", p)
			}
		}
		out := crmDedupe(values, false)
		if len(out) > 20 {
			return nil, crmInvalid(f.Key, "has too many numbers")
		}
		return out, nil
	case structs.CRMFieldOwner:
		s, ok := crmString(raw)
		if !ok {
			return nil, crmInvalid(f.Key, "should be a person")
		}
		if s == "" {
			return nil, nil
		}
		return s, nil
	case structs.CRMFieldPipeline, structs.CRMFieldStage:
		switch v := raw.(type) {
		case float64:
			return int64(v), nil
		case int64:
			return v, nil
		case int:
			return int64(v), nil
		case string:
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return nil, crmInvalid(f.Key, "should be an id")
			}
			return n, nil
		case nil:
			return nil, nil
		}
		return nil, crmInvalid(f.Key, "should be an id")
	}
	return nil, crmInvalid(f.Key, "can't be set")
}

// crmJSONEqual compares a stored value (as JSON decoded it) with a
// normalized one, so an edit that changes nothing records no event.
func crmJSONEqual(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) == string(jb) {
		return true
	}
	// Numbers: stored bigint decodes as float64.
	if fa, ok := a.(float64); ok {
		if ib, ok := b.(int64); ok {
			return int64(fa) == ib
		}
	}
	isEmpty := func(v any) bool {
		switch t := v.(type) {
		case nil:
			return true
		case string:
			return t == ""
		case []any:
			return len(t) == 0
		case []string:
			return len(t) == 0
		}
		return false
	}
	return isEmpty(a) && isEmpty(b)
}

// ── Reading ──────────────────────────────────────────────────────────────────

// crmBaseSQL is the visible set of one kind, with the level, the owner's
// name, and what a list row shows beside the fields. $1 org, $2 user, $3
// whether the user is a CRM admin.
func crmBaseSQL(kind string) string {
	table := structs.CRMTableFor(kind)
	extra := ""
	join := ""
	switch kind {
	case structs.CRMKindContact:
		extra = `,
			(SELECT jsonb_build_object('kind', 'company', 'id', c.id, 'title', c.name)
				FROM crm_contact_companies cc
				JOIN crm_companies c ON c.id = cc.company_id AND c.deleted_at IS NULL
				WHERE cc.contact_id = r.id AND crm_level('company', c.id, c.owner_id, $2, $3) > 0
				ORDER BY cc.is_primary DESC, cc.created_at
				LIMIT 1) AS company`
	case structs.CRMKindDeal:
		extra = `,
			s.name AS stage_name, s.outcome AS stage_outcome, s.probability AS stage_probability,
			p.name AS pipeline_name,
			(SELECT jsonb_build_object('kind', 'company', 'id', c.id, 'title', c.name)
				FROM crm_deal_companies dc
				JOIN crm_companies c ON c.id = dc.company_id AND c.deleted_at IS NULL
				WHERE dc.deal_id = r.id AND crm_level('company', c.id, c.owner_id, $2, $3) > 0
				ORDER BY dc.created_at
				LIMIT 1) AS company`
		join = `
			JOIN crm_stages s ON s.id = r.stage_id
			JOIN crm_pipelines p ON p.id = r.pipeline_id`
	}
	return fmt.Sprintf(`
		SELECT r.*, crm_level('%[1]s', r.id, r.owner_id, $2, $3) AS level,
			COALESCE(NULLIF(ou.contact_name, ''), ou.contact_email, '') AS owner_name,
			COALESCE(ou.contact_email, '') AS owner_email,
			EXISTS (SELECT 1 FROM crm_shares sh WHERE sh.record_kind = '%[1]s' AND sh.record_id = r.id) AS is_shared
			%[3]s
		FROM %[2]s r
		LEFT JOIN users ou ON ou.id = r.owner_id
		%[4]s
		WHERE r.organization_id = $1 AND r.deleted_at IS NULL`, kind, table, extra, join)
}

// CRMTitleSQL is how a record's title is built from row alias r.
func CRMTitleSQL(kind, alias string) string {
	switch kind {
	case structs.CRMKindContact:
		return fmt.Sprintf(`COALESCE(NULLIF(BTRIM(%[1]s.first_name || ' ' || %[1]s.last_name), ''), %[1]s.emails[1], 'Unnamed contact')`, alias)
	default:
		return alias + ".name"
	}
}

// crmDecorate finishes a row read through to_jsonb: the kind, a title, the
// level after the caller's cap, and the owner as an object.
func crmDecorate(kind string, row map[string]any, v CRMViewer) structs.CRMRecord {
	delete(row, "organization_id")
	delete(row, "deleted_at")
	row["kind"] = kind
	if lvl, ok := row["level"].(float64); ok {
		row["level"] = v.Cap(int(lvl))
	}
	if id, ok := row["id"].(float64); ok {
		row["id"] = int64(id)
	}
	switch kind {
	case structs.CRMKindContact:
		first, _ := row["first_name"].(string)
		last, _ := row["last_name"].(string)
		title := strings.TrimSpace(first + " " + last)
		if title == "" {
			if emails, ok := row["emails"].([]any); ok && len(emails) > 0 {
				title, _ = emails[0].(string)
			}
		}
		if title == "" {
			title = "Unnamed contact"
		}
		row["title"] = title
	default:
		row["title"], _ = row["name"].(string)
	}
	if owner, ok := row["owner_id"].(string); ok && owner != "" {
		row["owner"] = structs.CRMPerson{Id: owner, Name: fmt.Sprint(row["owner_name"]), Email: fmt.Sprint(row["owner_email"])}
	} else {
		row["owner"] = nil
	}
	delete(row, "owner_name")
	delete(row, "owner_email")
	if row["props"] == nil {
		row["props"] = map[string]any{}
	}
	return structs.CRMRecord(row)
}

// CRMFilter is one condition of a list: field, operator, value.
type CRMFilter struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

// CRMListQuery is everything a list can be narrowed and ordered by.
type CRMListQuery struct {
	Search  string
	Filters []CRMFilter
	// Owner is "me", "others" (shared with me), "none", "orphaned" (no owner
	// who can still open the CRM), a user id, or empty.
	Owner string
	// Association filters: records linked to this one.
	CompanyId int64
	ContactId int64
	DealId    int64
	Tag       string
	StageId   int64
	// PipelineId narrows deals.
	PipelineId int64
	Sort       string
	Desc       bool
	Page       int
	PageSize   int
	// Ids narrows to these ids (bulk actions, exports of a selection).
	Ids []int64
}

type crmSQL struct {
	where []string
	args  []any
}

func (q *crmSQL) arg(v any) string {
	q.args = append(q.args, v)
	return "$" + strconv.Itoa(len(q.args))
}

// crmFilterSQL turns one filter into a condition on alias b.
func crmFilterSQL(q *crmSQL, fields []structs.CRMField, f CRMFilter) error {
	field, ok := crmFieldByKey(fields, f.Field)
	if !ok {
		return crmInvalid(f.Field, "isn't a field you can filter on")
	}
	var expr string
	typ := field.Type
	if field.Custom {
		key := strings.TrimPrefix(field.Key, "props.")
		keyArg := q.arg(key)
		switch typ {
		case structs.CRMFieldNumber:
			expr = fmt.Sprintf("NULLIF(b.props->>%s, '')::numeric", keyArg)
		case structs.CRMFieldDate:
			expr = fmt.Sprintf("NULLIF(b.props->>%s, '')::date", keyArg)
		case structs.CRMFieldCheckbox:
			expr = fmt.Sprintf("COALESCE((b.props->>%s)::boolean, false)", keyArg)
		default:
			expr = fmt.Sprintf("COALESCE(b.props->>%s, '')", keyArg)
		}
	} else {
		expr = "b." + field.Column
	}
	value, _ := crmString(f.Value)
	switch f.Op {
	case "empty", "not_empty":
		var empty string
		switch typ {
		case structs.CRMFieldTags, structs.CRMFieldEmails, structs.CRMFieldPhones:
			empty = fmt.Sprintf("COALESCE(cardinality(%s), 0) = 0", expr)
		case structs.CRMFieldMoney, structs.CRMFieldNumber, structs.CRMFieldDate, structs.CRMFieldDateTime, structs.CRMFieldOwner:
			empty = fmt.Sprintf("%s IS NULL", expr)
		case structs.CRMFieldCheckbox:
			empty = fmt.Sprintf("NOT %s", expr)
		default:
			empty = fmt.Sprintf("COALESCE(%s, '') = ''", expr)
		}
		if f.Op == "not_empty" {
			empty = "NOT (" + empty + ")"
		}
		q.where = append(q.where, empty)
		return nil
	}

	switch typ {
	case structs.CRMFieldTags, structs.CRMFieldEmails, structs.CRMFieldPhones:
		switch f.Op {
		case "has", "eq":
			if typ == structs.CRMFieldTags {
				q.where = append(q.where, fmt.Sprintf("EXISTS (SELECT 1 FROM unnest(%s) t WHERE LOWER(t) = LOWER(%s))", expr, q.arg(value)))
			} else {
				q.where = append(q.where, fmt.Sprintf("%s = ANY(%s)", q.arg(strings.ToLower(value)), expr))
			}
		case "not_has", "neq":
			q.where = append(q.where, fmt.Sprintf("NOT EXISTS (SELECT 1 FROM unnest(%s) t WHERE LOWER(t) = LOWER(%s))", expr, q.arg(value)))
		case "contains":
			q.where = append(q.where, fmt.Sprintf("array_to_string(%s, ' ') ILIKE %s", expr, q.arg("%"+value+"%")))
		default:
			return crmInvalid(f.Field, "can't be filtered with %q", f.Op)
		}
	case structs.CRMFieldMoney, structs.CRMFieldNumber:
		n, err := strconv.ParseFloat(strings.ReplaceAll(value, ",", ""), 64)
		if err != nil {
			return crmInvalid(f.Field, "needs a number to compare with")
		}
		if typ == structs.CRMFieldMoney {
			n = n * 100
		}
		ops := map[string]string{"eq": "=", "neq": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<="}
		op, ok := ops[f.Op]
		if !ok {
			return crmInvalid(f.Field, "can't be filtered with %q", f.Op)
		}
		q.where = append(q.where, fmt.Sprintf("%s %s %s", expr, op, q.arg(n)))
	case structs.CRMFieldDate, structs.CRMFieldDateTime:
		if !crmDateRe.MatchString(value) {
			return crmInvalid(f.Field, "needs a date (YYYY-MM-DD)")
		}
		cast := expr
		if typ == structs.CRMFieldDateTime {
			cast = fmt.Sprintf("(%s AT TIME ZONE 'America/Los_Angeles')::date", expr)
		}
		ops := map[string]string{"eq": "=", "before": "<", "after": ">", "on_or_before": "<=", "on_or_after": ">="}
		op, ok := ops[f.Op]
		if !ok {
			return crmInvalid(f.Field, "can't be filtered with %q", f.Op)
		}
		q.where = append(q.where, fmt.Sprintf("%s %s %s::date", cast, op, q.arg(value)))
	case structs.CRMFieldCheckbox:
		want := value == "true" || value == "yes" || value == "1"
		q.where = append(q.where, fmt.Sprintf("%s = %s", expr, q.arg(want)))
	case structs.CRMFieldOwner:
		switch f.Op {
		case "eq":
			q.where = append(q.where, fmt.Sprintf("%s = %s", expr, q.arg(value)))
		case "neq":
			q.where = append(q.where, fmt.Sprintf("%s IS DISTINCT FROM %s", expr, q.arg(value)))
		default:
			return crmInvalid(f.Field, "can't be filtered with %q", f.Op)
		}
	case structs.CRMFieldStage, structs.CRMFieldPipeline:
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return crmInvalid(f.Field, "needs an id")
		}
		switch f.Op {
		case "eq":
			q.where = append(q.where, fmt.Sprintf("%s = %s", expr, q.arg(id)))
		case "neq":
			q.where = append(q.where, fmt.Sprintf("%s <> %s", expr, q.arg(id)))
		default:
			return crmInvalid(f.Field, "can't be filtered with %q", f.Op)
		}
	default:
		switch f.Op {
		case "contains":
			q.where = append(q.where, fmt.Sprintf("%s ILIKE %s", expr, q.arg("%"+value+"%")))
		case "not_contains":
			q.where = append(q.where, fmt.Sprintf("%s NOT ILIKE %s", expr, q.arg("%"+value+"%")))
		case "eq":
			q.where = append(q.where, fmt.Sprintf("LOWER(%s) = LOWER(%s)", expr, q.arg(value)))
		case "neq":
			q.where = append(q.where, fmt.Sprintf("LOWER(%s) <> LOWER(%s)", expr, q.arg(value)))
		case "in":
			values, _ := crmStrings(f.Value)
			q.where = append(q.where, fmt.Sprintf("%s = ANY(%s)", expr, q.arg(values)))
		default:
			return crmInvalid(f.Field, "can't be filtered with %q", f.Op)
		}
	}
	return nil
}

// CRMListRecords returns one page of a kind's visible records, and how many
// there are in all.
func (a *AppDB) CRMListRecords(ctx context.Context, v CRMViewer, kind string, query CRMListQuery) ([]structs.CRMRecord, int, error) {
	fields, err := a.CRMFields(ctx, v.OrgId, kind)
	if err != nil {
		return nil, 0, err
	}
	q := &crmSQL{args: []any{v.OrgId, v.UserId, v.CRMAdmin}}
	q.where = append(q.where, "b.level > 0")

	if s := strings.TrimSpace(query.Search); s != "" {
		pattern := q.arg("%" + s + "%")
		parts := []string{}
		for _, f := range fields {
			if !f.Search {
				continue
			}
			switch f.Type {
			case structs.CRMFieldEmails, structs.CRMFieldPhones:
				parts = append(parts, fmt.Sprintf("array_to_string(b.%s, ' ') ILIKE %s", f.Column, pattern))
			default:
				parts = append(parts, fmt.Sprintf("b.%s ILIKE %s", f.Column, pattern))
			}
		}
		if kind == structs.CRMKindContact {
			parts = append(parts, fmt.Sprintf("(b.first_name || ' ' || b.last_name) ILIKE %s", pattern))
		}
		q.where = append(q.where, "("+strings.Join(parts, " OR ")+")")
	}
	switch query.Owner {
	case "":
	case "me":
		q.where = append(q.where, fmt.Sprintf("b.owner_id = %s", q.arg(v.UserId)))
	case "others":
		q.where = append(q.where, fmt.Sprintf("b.owner_id IS DISTINCT FROM %s", q.arg(v.UserId)))
	case "none":
		q.where = append(q.where, "b.owner_id IS NULL")
	case "orphaned":
		// Nobody owns it, or its owner can no longer open the CRM: the
		// records a CRM admin hands over when someone leaves.
		q.where = append(q.where, `(b.owner_id IS NULL OR NOT EXISTS (
			SELECT 1 FROM users u WHERE u.id = b.owner_id AND u.active AND (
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
		))`)
	default:
		q.where = append(q.where, fmt.Sprintf("b.owner_id = %s", q.arg(query.Owner)))
	}
	if query.Tag != "" {
		q.where = append(q.where, fmt.Sprintf("EXISTS (SELECT 1 FROM unnest(b.tags) t WHERE LOWER(t) = LOWER(%s))", q.arg(query.Tag)))
	}
	if len(query.Ids) > 0 {
		q.where = append(q.where, fmt.Sprintf("b.id = ANY(%s)", q.arg(query.Ids)))
	}
	if kind == structs.CRMKindDeal {
		if query.StageId > 0 {
			q.where = append(q.where, fmt.Sprintf("b.stage_id = %s", q.arg(query.StageId)))
		}
		if query.PipelineId > 0 {
			q.where = append(q.where, fmt.Sprintf("b.pipeline_id = %s", q.arg(query.PipelineId)))
		}
	}
	// Links to another record.
	link := func(table, mine, theirs string, id int64) {
		q.where = append(q.where, fmt.Sprintf("EXISTS (SELECT 1 FROM %s l WHERE l.%s = b.id AND l.%s = %s)", table, mine, theirs, q.arg(id)))
	}
	if query.CompanyId > 0 {
		switch kind {
		case structs.CRMKindContact:
			link("crm_contact_companies", "contact_id", "company_id", query.CompanyId)
		case structs.CRMKindDeal:
			link("crm_deal_companies", "deal_id", "company_id", query.CompanyId)
		}
	}
	if query.ContactId > 0 {
		switch kind {
		case structs.CRMKindCompany:
			link("crm_contact_companies", "company_id", "contact_id", query.ContactId)
		case structs.CRMKindDeal:
			link("crm_deal_contacts", "deal_id", "contact_id", query.ContactId)
		}
	}
	if query.DealId > 0 {
		switch kind {
		case structs.CRMKindCompany:
			link("crm_deal_companies", "company_id", "deal_id", query.DealId)
		case structs.CRMKindContact:
			link("crm_deal_contacts", "contact_id", "deal_id", query.DealId)
		}
	}
	for _, f := range query.Filters {
		if err := crmFilterSQL(q, fields, f); err != nil {
			return nil, 0, err
		}
	}

	order := "b.updated_at DESC"
	if query.Sort != "" {
		dir := "ASC"
		if query.Desc {
			dir = "DESC"
		}
		switch query.Sort {
		case "title", "name":
			if kind == structs.CRMKindContact {
				order = fmt.Sprintf("LOWER(b.first_name) %[1]s, LOWER(b.last_name) %[1]s", dir)
			} else {
				order = fmt.Sprintf("LOWER(b.name) %s", dir)
			}
		default:
			field, ok := crmFieldByKey(fields, query.Sort)
			if !ok || !field.Sortable {
				return nil, 0, crmInvalid(query.Sort, "isn't a field you can sort by")
			}
			if field.Custom {
				order = fmt.Sprintf("b.props->>%s %s NULLS LAST", q.arg(strings.TrimPrefix(field.Key, "props.")), dir)
			} else if field.Type == structs.CRMFieldStage {
				order = fmt.Sprintf("b.stage_probability %s", dir)
			} else if field.Type == structs.CRMFieldOwner {
				order = fmt.Sprintf("LOWER(b.owner_name) %s NULLS LAST", dir)
			} else {
				order = fmt.Sprintf("b.%s %s NULLS LAST", field.Column, dir)
			}
		}
		order += ", b.id DESC"
	}

	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 500 {
		pageSize = 500
	}
	page := query.Page
	if page < 1 {
		page = 1
	}

	sql := fmt.Sprintf(`
		WITH base AS (%s)
		SELECT to_jsonb(b)::text, COUNT(*) OVER ()
		FROM base b
		WHERE %s
		ORDER BY %s
		LIMIT %d OFFSET %d;
	`, crmBaseSQL(kind), strings.Join(q.where, " AND "), order, pageSize, (page-1)*pageSize)

	rows, err := a.db.Query(ctx, sql, q.args...)
	if err != nil {
		return nil, 0, fmt.Errorf("error listing CRM %s records: %w", kind, err)
	}
	defer rows.Close()
	items := []structs.CRMRecord{}
	total := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw, &total); err != nil {
			return nil, 0, err
		}
		row := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return nil, 0, err
		}
		items = append(items, crmDecorate(kind, row, v))
	}
	return items, total, rows.Err()
}

// CRMGetRecord reads one visible record, or ErrCRMNotFound.
func (a *AppDB) CRMGetRecord(ctx context.Context, v CRMViewer, kind string, id int64) (structs.CRMRecord, error) {
	if !structs.IsCRMKind(kind) {
		return nil, ErrCRMNotFound
	}
	var raw string
	err := a.db.QueryRow(ctx, fmt.Sprintf(`
		WITH base AS (%s AND r.id = $4)
		SELECT to_jsonb(b)::text FROM base b WHERE b.level > 0;
	`, crmBaseSQL(kind)), v.OrgId, v.UserId, v.CRMAdmin, id).Scan(&raw)
	if err == pgx.ErrNoRows {
		return nil, ErrCRMNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("error reading CRM %s %d: %w", kind, id, err)
	}
	row := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		return nil, err
	}
	return crmDecorate(kind, row, v), nil
}

// CRMRecordLevel is the caller's capped level on one record; zero when they
// can't see it or it doesn't exist.
func (a *AppDB) CRMRecordLevel(ctx context.Context, v CRMViewer, kind string, id int64) (int, error) {
	return crmRecordLevel(ctx, a.db, v, kind, id, false)
}

func crmRecordLevel(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, v CRMViewer, kind string, id int64, lock bool) (int, error) {
	table := structs.CRMTableFor(kind)
	if table == "" {
		return 0, nil
	}
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	var level int
	err := q.QueryRow(ctx, fmt.Sprintf(`
		SELECT crm_level('%s', r.id, r.owner_id, $3, $4)
		FROM %s r WHERE r.id = $1 AND r.organization_id = $2 AND r.deleted_at IS NULL%s;
	`, kind, table, suffix), id, v.OrgId, v.UserId, v.CRMAdmin).Scan(&level)
	if err == pgx.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return v.Cap(level), nil
}

// CRMRequireLevel returns ErrCRMNotFound when the record is invisible and
// ErrCRMForbidden when the caller holds less than min.
func (a *AppDB) CRMRequireLevel(ctx context.Context, v CRMViewer, kind string, id int64, min int) error {
	level, err := a.CRMRecordLevel(ctx, v, kind, id)
	if err != nil {
		return err
	}
	return crmCheckLevel(level, min)
}

func crmCheckLevel(level, min int) error {
	if level <= 0 {
		return ErrCRMNotFound
	}
	if level < min {
		return ErrCRMForbidden
	}
	return nil
}

// CRMRecordRefs resolves record references the caller can see, dropping the
// rest.
func (a *AppDB) CRMRecordRefs(ctx context.Context, v CRMViewer, kind string, ids []int64) ([]structs.CRMRecordRef, error) {
	if len(ids) == 0 || !structs.IsCRMKind(kind) {
		return []structs.CRMRecordRef{}, nil
	}
	rows, err := a.db.Query(ctx, fmt.Sprintf(`
		SELECT r.id, %s
		FROM %s r
		WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND r.id = ANY($4)
			AND crm_level('%s', r.id, r.owner_id, $2, $3) > 0;
	`, CRMTitleSQL(kind, "r"), structs.CRMTableFor(kind), kind), v.OrgId, v.UserId, v.CRMAdmin, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []structs.CRMRecordRef{}
	for rows.Next() {
		ref := structs.CRMRecordRef{Kind: kind}
		if err := rows.Scan(&ref.Id, &ref.Title); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// ── Writing ──────────────────────────────────────────────────────────────────

// crmEvent writes one timeline event inside a transaction.
func crmEvent(ctx context.Context, tx pgx.Tx, v CRMViewer, kind string, id int64, eventKind string, detail any) error {
	encoded := []byte("{}")
	if detail != nil {
		var err error
		if encoded, err = json.Marshal(detail); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO crm_events (organization_id, record_kind, record_id, actor_id, acting_as_id, via, kind, detail)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), $6, $7, $8::jsonb);
	`, v.OrgId, kind, id, v.actor(), v.actingAs(), v.via(), eventKind, encoded)
	return err
}

// crmTouchTags makes sure every tag in use is in the tag list, so settings can
// color and rename it.
func crmTouchTags(ctx context.Context, tx pgx.Tx, orgId int64, tags []string) error {
	for _, t := range tags {
		if _, err := tx.Exec(ctx, `
			INSERT INTO crm_tags (organization_id, name) VALUES ($1, $2)
			ON CONFLICT (organization_id, LOWER(name)) DO NOTHING;
		`, orgId, t); err != nil {
			return err
		}
	}
	return nil
}

// crmDefaultStage is a pipeline's first open stage, checking the pipeline is
// the organization's. With pipelineId zero, the first pipeline.
func crmDefaultStage(ctx context.Context, tx pgx.Tx, orgId, pipelineId int64) (int64, int64, error) {
	var pid, sid int64
	err := tx.QueryRow(ctx, `
		SELECT p.id, s.id FROM crm_pipelines p
		JOIN crm_stages s ON s.pipeline_id = p.id
		WHERE p.organization_id = $1 AND ($2 = 0 OR p.id = $2)
		ORDER BY p.position, p.id, (s.outcome = 'open') DESC, s.position, s.id
		LIMIT 1;
	`, orgId, pipelineId).Scan(&pid, &sid)
	if err == pgx.ErrNoRows {
		return 0, 0, crmInvalid("pipeline_id", "no pipeline to put the deal in; add one in CRM settings")
	}
	return pid, sid, err
}

// crmStageOf checks a stage belongs to the organization and returns its
// pipeline and outcome.
func crmStageOf(ctx context.Context, tx pgx.Tx, orgId, stageId int64) (int64, string, error) {
	var pid int64
	var outcome string
	err := tx.QueryRow(ctx, `
		SELECT s.pipeline_id, s.outcome FROM crm_stages s
		JOIN crm_pipelines p ON p.id = s.pipeline_id
		WHERE s.id = $1 AND p.organization_id = $2;
	`, stageId, orgId).Scan(&pid, &outcome)
	if err == pgx.ErrNoRows {
		return 0, "", crmInvalid("stage_id", "isn't a stage of this CRM")
	}
	return pid, outcome, err
}

// CRMCreateRecord adds a record owned by the viewer (or by values'
// owner_id, which the caller has checked is a CRM user) and returns its id.
func (a *AppDB) CRMCreateRecord(ctx context.Context, v CRMViewer, kind string, values map[string]any) (int64, error) {
	fields, err := a.CRMFields(ctx, v.OrgId, kind)
	if err != nil {
		return 0, err
	}
	// Owned by whose CRM it is; created_by is the real person (the admin, in
	// a warp).
	cols := []string{"organization_id", "owner_id", "created_by"}
	args := []any{v.OrgId, v.UserId, v.actor()}
	props := map[string]any{}
	var tags []string
	var pipelineId, stageId int64

	for _, f := range fields {
		raw, present := values[f.Key]
		if !present {
			if f.Required {
				return 0, crmInvalid(f.Key, "is required")
			}
			continue
		}
		if !f.Editable {
			continue
		}
		value, err := crmNormalize(f, raw)
		if err != nil {
			return 0, err
		}
		switch {
		case f.Custom:
			if value != nil && value != "" {
				props[strings.TrimPrefix(f.Key, "props.")] = value
			}
		case f.Type == structs.CRMFieldOwner:
			if s, ok := value.(string); ok && s != "" {
				args[1] = s
			}
		case f.Type == structs.CRMFieldPipeline:
			if n, ok := value.(int64); ok {
				pipelineId = n
			}
		case f.Type == structs.CRMFieldStage:
			if n, ok := value.(int64); ok {
				stageId = n
			}
		default:
			if f.Type == structs.CRMFieldTags {
				tags, _ = value.([]string)
			}
			cols = append(cols, f.Column)
			args = append(args, value)
		}
	}
	if kind == structs.CRMKindContact {
		first, _ := values["first_name"].(string)
		last, _ := values["last_name"].(string)
		emails, _ := crmStrings(values["emails"])
		if strings.TrimSpace(first+last) == "" && len(emails) == 0 {
			return 0, crmInvalid("first_name", "a contact needs a name or an email address")
		}
	}

	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	if kind == structs.CRMKindDeal {
		if err := a.crmEnsureDefaultsTx(ctx, tx, v.OrgId); err != nil {
			return 0, err
		}
		if stageId > 0 {
			pid, outcome, err := crmStageOf(ctx, tx, v.OrgId, stageId)
			if err != nil {
				return 0, err
			}
			pipelineId = pid
			if outcome != "open" {
				cols = append(cols, "closed_at")
				args = append(args, time.Now())
			}
		} else {
			if pipelineId, stageId, err = crmDefaultStage(ctx, tx, v.OrgId, pipelineId); err != nil {
				return 0, err
			}
		}
		cols = append(cols, "pipeline_id", "stage_id")
		args = append(args, pipelineId, stageId)
	}
	encodedProps, _ := json.Marshal(props)
	cols = append(cols, "props")
	args = append(args, string(encodedProps))

	placeholders := make([]string, len(cols))
	for i := range cols {
		placeholders[i] = "$" + strconv.Itoa(i+1)
		if cols[i] == "props" {
			placeholders[i] += "::jsonb"
		}
	}
	var id int64
	if err := tx.QueryRow(ctx, fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s) RETURNING id;`,
		structs.CRMTableFor(kind), strings.Join(cols, ", "), strings.Join(placeholders, ", ")), args...).Scan(&id); err != nil {
		return 0, fmt.Errorf("error creating CRM %s: %w", kind, err)
	}
	if kind == structs.CRMKindDeal {
		if _, err := tx.Exec(ctx, `
			INSERT INTO crm_deal_stage_history (deal_id, from_stage_id, to_stage_id, actor_id, acting_as_id)
			VALUES ($1, NULL, $2, NULLIF($3, ''), NULLIF($4, ''));
		`, id, stageId, v.actor(), v.actingAs()); err != nil {
			return 0, err
		}
	}
	if err := crmTouchTags(ctx, tx, v.OrgId, tags); err != nil {
		return 0, err
	}
	if err := crmEvent(ctx, tx, v, kind, id, "created", nil); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// CRMChange is one field that an update changed.
type CRMChange struct {
	Field string `json:"field"`
	Label string `json:"label"`
	From  any    `json:"from"`
	To    any    `json:"to"`
}

// CRMUpdateResult says what an update did, for notifications.
type CRMUpdateResult struct {
	Changes  []CRMChange
	NewOwner string
}

// CRMUpdateRecord applies field changes the caller is allowed to make: edit
// for fields, manage for the owner. Unchanged values record nothing.
func (a *AppDB) CRMUpdateRecord(ctx context.Context, v CRMViewer, kind string, id int64, values map[string]any) (*CRMUpdateResult, error) {
	fields, err := a.CRMFields(ctx, v.OrgId, kind)
	if err != nil {
		return nil, err
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	level, err := crmRecordLevel(ctx, tx, v, kind, id, true)
	if err != nil {
		return nil, err
	}
	if err := crmCheckLevel(level, structs.CRMLevelEdit); err != nil {
		return nil, err
	}

	var raw string
	if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT to_jsonb(r)::text FROM %s r WHERE r.id = $1;`, structs.CRMTableFor(kind)), id).Scan(&raw); err != nil {
		return nil, err
	}
	current := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &current); err != nil {
		return nil, err
	}
	currentProps, _ := current["props"].(map[string]any)
	if currentProps == nil {
		currentProps = map[string]any{}
	}

	result := &CRMUpdateResult{}
	sets := []string{}
	args := []any{id}
	propsChanged := false
	var newStage int64
	var newPipeline int64
	var tags []string

	for key, rawValue := range values {
		f, ok := crmFieldByKey(fields, key)
		if !ok || !f.Editable {
			return nil, crmInvalid(key, "can't be changed")
		}
		value, err := crmNormalize(f, rawValue)
		if err != nil {
			return nil, err
		}
		if f.Custom {
			pk := strings.TrimPrefix(f.Key, "props.")
			before := currentProps[pk]
			if crmJSONEqual(before, value) {
				continue
			}
			if value == nil || value == "" {
				delete(currentProps, pk)
			} else {
				currentProps[pk] = value
			}
			propsChanged = true
			result.Changes = append(result.Changes, CRMChange{Field: f.Key, Label: f.Label, From: before, To: value})
			continue
		}
		before := current[f.Column]
		if crmJSONEqual(before, value) {
			continue
		}
		switch f.Type {
		case structs.CRMFieldOwner:
			if level < structs.CRMLevelManage {
				return nil, ErrCRMForbidden
			}
			owner, _ := value.(string)
			if owner == "" {
				return nil, crmInvalid(f.Key, "a record needs an owner")
			}
			result.NewOwner = owner
		case structs.CRMFieldStage:
			n, _ := value.(int64)
			if n == 0 {
				return nil, crmInvalid(f.Key, "a deal needs a stage")
			}
			newStage = n
			continue
		case structs.CRMFieldPipeline:
			n, _ := value.(int64)
			if n == 0 {
				return nil, crmInvalid(f.Key, "a deal needs a pipeline")
			}
			newPipeline = n
			continue
		case structs.CRMFieldTags:
			tags, _ = value.([]string)
		}
		args = append(args, value)
		sets = append(sets, fmt.Sprintf("%s = $%d", f.Column, len(args)))
		result.Changes = append(result.Changes, CRMChange{Field: f.Key, Label: f.Label, From: before, To: value})
	}

	if kind == structs.CRMKindDeal && (newStage > 0 || newPipeline > 0) {
		if newStage == 0 {
			// A new pipeline alone: its first open stage.
			if _, newStage, err = crmDefaultStage(ctx, tx, v.OrgId, newPipeline); err != nil {
				return nil, err
			}
		}
		stageChange, err := crmMoveStageTx(ctx, tx, v, id, newStage)
		if err != nil {
			return nil, err
		}
		if stageChange != nil {
			result.Changes = append(result.Changes, *stageChange)
		}
	}
	if propsChanged {
		encoded, _ := json.Marshal(currentProps)
		args = append(args, string(encoded))
		sets = append(sets, fmt.Sprintf("props = $%d::jsonb", len(args)))
	}
	if len(sets) > 0 {
		sets = append(sets, "updated_at = NOW()")
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET %s WHERE id = $1;`, structs.CRMTableFor(kind), strings.Join(sets, ", ")), args...); err != nil {
			return nil, fmt.Errorf("error updating CRM %s %d: %w", kind, id, err)
		}
	}
	if err := crmTouchTags(ctx, tx, v.OrgId, tags); err != nil {
		return nil, err
	}
	fieldChanges := []CRMChange{}
	for _, c := range result.Changes {
		if c.Field != "stage_id" {
			fieldChanges = append(fieldChanges, c)
		}
	}
	if len(fieldChanges) > 0 {
		if err := crmEvent(ctx, tx, v, kind, id, "updated", map[string]any{"changes": fieldChanges}); err != nil {
			return nil, err
		}
	}
	return result, tx.Commit(ctx)
}

// crmMoveStageTx moves a deal, keeping its pipeline, history, time in stage
// and closed time in step. Returns nil when the deal is already there.
func crmMoveStageTx(ctx context.Context, tx pgx.Tx, v CRMViewer, dealId, stageId int64) (*CRMChange, error) {
	pipelineId, outcome, err := crmStageOf(ctx, tx, v.OrgId, stageId)
	if err != nil {
		return nil, err
	}
	var fromStage int64
	var fromName string
	if err := tx.QueryRow(ctx, `
		SELECT d.stage_id, s.name FROM crm_deals d JOIN crm_stages s ON s.id = d.stage_id WHERE d.id = $1;
	`, dealId).Scan(&fromStage, &fromName); err != nil {
		return nil, err
	}
	if fromStage == stageId {
		return nil, nil
	}
	var toName string
	if err := tx.QueryRow(ctx, `SELECT name FROM crm_stages WHERE id = $1;`, stageId).Scan(&toName); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE crm_deals SET stage_id = $2, pipeline_id = $3, stage_entered_at = NOW(), updated_at = NOW(),
			closed_at = CASE WHEN $4 = 'open' THEN NULL ELSE COALESCE(closed_at, NOW()) END
		WHERE id = $1;
	`, dealId, stageId, pipelineId, outcome); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO crm_deal_stage_history (deal_id, from_stage_id, to_stage_id, actor_id, acting_as_id)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''));
	`, dealId, fromStage, stageId, v.actor(), v.actingAs()); err != nil {
		return nil, err
	}
	if err := crmEvent(ctx, tx, v, structs.CRMKindDeal, dealId, "stage_changed", map[string]any{
		"from": map[string]any{"id": fromStage, "name": fromName},
		"to":   map[string]any{"id": stageId, "name": toName, "outcome": outcome},
	}); err != nil {
		return nil, err
	}
	return &CRMChange{Field: "stage_id", Label: "Stage", From: fromName, To: toName}, nil
}

// CRMMoveDealStage moves one deal to a stage, with edit on the deal.
func (a *AppDB) CRMMoveDealStage(ctx context.Context, v CRMViewer, dealId, stageId int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	level, err := crmRecordLevel(ctx, tx, v, structs.CRMKindDeal, dealId, true)
	if err != nil {
		return err
	}
	if err := crmCheckLevel(level, structs.CRMLevelEdit); err != nil {
		return err
	}
	if _, err := crmMoveStageTx(ctx, tx, v, dealId, stageId); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CRMDeleteRecords soft-deletes records the caller manages, returning the ids
// actually deleted.
func (a *AppDB) CRMDeleteRecords(ctx context.Context, v CRMViewer, kind string, ids []int64) ([]int64, error) {
	if !structs.IsCRMKind(kind) {
		return nil, ErrCRMNotFound
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	deleted := []int64{}
	for _, id := range ids {
		level, err := crmRecordLevel(ctx, tx, v, kind, id, true)
		if err != nil {
			return nil, err
		}
		if level < structs.CRMLevelManage {
			continue
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1;`, structs.CRMTableFor(kind)), id); err != nil {
			return nil, err
		}
		deleted = append(deleted, id)
	}
	if len(deleted) > 0 {
		if err := insertCRMAudit(ctx, tx, CRMAuditEntry{
			OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
			Action: "records.deleted", SubjectKind: kind, Detail: map[string]any{"ids": deleted},
		}); err != nil {
			return nil, err
		}
	}
	return deleted, tx.Commit(ctx)
}

// ── Links between records ────────────────────────────────────────────────────

// crmLinkTable is the table joining two kinds, and which column is which.
func crmLinkTable(a, b string) (table, colA, colB string, ok bool) {
	pair := []string{a, b}
	slices.Sort(pair)
	switch pair[0] + "/" + pair[1] {
	case "company/contact":
		table = "crm_contact_companies"
	case "company/deal":
		table = "crm_deal_companies"
	case "contact/deal":
		table = "crm_deal_contacts"
	default:
		return "", "", "", false
	}
	return table, a + "_id", b + "_id", true
}

// CRMLink links two records: edit on the first, view on the second.
func (a *AppDB) CRMLink(ctx context.Context, v CRMViewer, kind string, id int64, otherKind string, otherId int64, link bool) error {
	table, col, otherCol, ok := crmLinkTable(kind, otherKind)
	if !ok {
		return crmInvalid("kind", "those two kinds of record can't be linked")
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	level, err := crmRecordLevel(ctx, tx, v, kind, id, true)
	if err != nil {
		return err
	}
	if err := crmCheckLevel(level, structs.CRMLevelEdit); err != nil {
		return err
	}
	otherLevel, err := crmRecordLevel(ctx, tx, v, otherKind, otherId, false)
	if err != nil {
		return err
	}
	if otherLevel <= 0 && link {
		return ErrCRMNotFound
	}
	var tag pgconn.CommandTag
	switch {
	case link && table == "crm_contact_companies":
		// The first organization a contact is linked to is their primary one.
		contactId, companyId := id, otherId
		if kind == structs.CRMKindCompany {
			contactId, companyId = otherId, id
		}
		tag, err = tx.Exec(ctx, `
			INSERT INTO crm_contact_companies (contact_id, company_id, is_primary)
			VALUES ($1, $2, NOT EXISTS (SELECT 1 FROM crm_contact_companies WHERE contact_id = $1))
			ON CONFLICT DO NOTHING;
		`, contactId, companyId)
	case link:
		tag, err = tx.Exec(ctx, fmt.Sprintf(`INSERT INTO %s (%s, %s) VALUES ($1, $2) ON CONFLICT DO NOTHING;`, table, col, otherCol), id, otherId)
	default:
		tag, err = tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = $1 AND %s = $2;`, table, col, otherCol), id, otherId)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return tx.Commit(ctx)
	}
	eventKind := "linked"
	if !link {
		eventKind = "unlinked"
	}
	// Events name the other record by kind and id only. Its title is looked
	// up when a timeline is read, for readers who can see it, so a timeline
	// never shows the name of a record its reader can't open.
	if err := crmEvent(ctx, tx, v, kind, id, eventKind, map[string]any{"kind": otherKind, "id": otherId}); err != nil {
		return err
	}
	// The other side's timeline shows it too, when the caller can see it.
	if otherLevel > 0 {
		if err := crmEvent(ctx, tx, v, otherKind, otherId, eventKind, map[string]any{"kind": kind, "id": id}); err != nil {
			return err
		}
	}
	for _, k := range []string{kind, otherKind} {
		rid := id
		if k == otherKind {
			rid = otherId
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET updated_at = NOW() WHERE id = $1;`, structs.CRMTableFor(k)), rid); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CRMLinked lists the records of one kind linked to a record, that the caller
// can see, and how many more are linked that they can't.
func (a *AppDB) CRMLinked(ctx context.Context, v CRMViewer, kind string, id int64, otherKind string) ([]structs.CRMRecord, int, error) {
	q := CRMListQuery{PageSize: 200, Sort: "updated_at", Desc: true}
	switch kind {
	case structs.CRMKindCompany:
		q.CompanyId = id
	case structs.CRMKindContact:
		q.ContactId = id
	case structs.CRMKindDeal:
		q.DealId = id
	}
	items, _, err := a.CRMListRecords(ctx, v, otherKind, q)
	if err != nil {
		return nil, 0, err
	}
	table, col, _, ok := crmLinkTable(kind, otherKind)
	if !ok {
		return items, 0, nil
	}
	var all int
	if err := a.db.QueryRow(ctx, fmt.Sprintf(`
		SELECT COUNT(*) FROM %s l JOIN %s r ON r.id = l.%s_id AND r.deleted_at IS NULL WHERE l.%s = $1;
	`, table, structs.CRMTableFor(otherKind), otherKind, col), id).Scan(&all); err != nil {
		return nil, 0, err
	}
	hidden := all - len(items)
	if hidden < 0 {
		hidden = 0
	}
	return items, hidden, nil
}

// CRMSetPrimaryCompany marks one of a contact's organizations as primary.
func (a *AppDB) CRMSetPrimaryCompany(ctx context.Context, v CRMViewer, contactId, companyId int64) error {
	if err := a.CRMRequireLevel(ctx, v, structs.CRMKindContact, contactId, structs.CRMLevelEdit); err != nil {
		return err
	}
	_, err := a.db.Exec(ctx, `
		UPDATE crm_contact_companies SET is_primary = (company_id = $2) WHERE contact_id = $1;
	`, contactId, companyId)
	return err
}
