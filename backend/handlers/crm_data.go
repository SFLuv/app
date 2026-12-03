package handlers

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
)

// CSV in and out of the CRM, and merging two records into one.
//
// Exports read the same visible set the list does, so a file can never hold a
// record the person can't open. Imports create records owned by the person
// importing; a row that matches one they can already see updates it, is
// skipped, or is created anyway, as they choose.

const (
	crmImportMaxBytes = 5 << 20
	crmImportMaxRows  = 5000
	crmExportMaxRows  = 10000
)

// crmCell escapes a value that a spreadsheet would run as a formula.
func crmCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func crmCSVValue(f structs.CRMField, record structs.CRMRecord, meta map[int64]string) string {
	var value any
	if f.Custom {
		props, _ := record["props"].(map[string]any)
		value = props[strings.TrimPrefix(f.Key, "props.")]
	} else {
		value = record[f.Key]
	}
	switch v := value.(type) {
	case nil:
		return ""
	case []any:
		parts := make([]string, 0, len(v))
		for _, p := range v {
			parts = append(parts, fmt.Sprint(p))
		}
		return strings.Join(parts, "; ")
	case float64:
		switch f.Type {
		case structs.CRMFieldMoney:
			return strconv.FormatFloat(v/100, 'f', 2, 64)
		case structs.CRMFieldStage, structs.CRMFieldPipeline:
			return meta[int64(v)]
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "yes"
		}
		return "no"
	case string:
		if f.Type == structs.CRMFieldOwner {
			if owner, ok := record["owner"].(structs.CRMPerson); ok {
				return owner.Name
			}
		}
		if f.Type == structs.CRMFieldSelect {
			for _, o := range f.Options {
				if o.Value == v {
					return o.Label
				}
			}
		}
		return v
	}
	return fmt.Sprint(value)
}

// ExportCRMRecords downloads a list as CSV: its search, filters and sort,
// every page, up to 10,000 rows.
func (a *AppService) ExportCRMRecords(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind, ok := crmKind(w, r)
	if !ok {
		return
	}
	query, err := crmListQuery(r)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	ctx := r.Context()
	fields, err := a.db.CRMFields(ctx, v.OrgId, kind)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	pipelines, err := a.db.CRMListPipelines(ctx, v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	names := map[int64]string{}
	for _, p := range pipelines {
		names[p.Id] = p.Name
		for _, s := range p.Stages {
			names[s.Id] = s.Name
		}
	}

	var buf bytes.Buffer
	out := csv.NewWriter(&buf)
	header := []string{"ID"}
	for _, f := range fields {
		header = append(header, f.Label)
	}
	if kind != structs.CRMKindCompany {
		header = append(header, "Organization")
	}
	_ = out.Write(header)
	rows := 0
	query.PageSize = 500
	for page := 1; rows < crmExportMaxRows; page++ {
		query.Page = page
		items, total, err := a.db.CRMListRecords(ctx, v, kind, query)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		for _, item := range items {
			line := []string{fmt.Sprint(item["id"])}
			for _, f := range fields {
				line = append(line, crmCell(crmCSVValue(f, item, names)))
			}
			if kind != structs.CRMKindCompany {
				org := ""
				if c, ok := item["company"].(map[string]any); ok {
					org, _ = c["title"].(string)
				}
				line = append(line, crmCell(org))
			}
			_ = out.Write(line)
			rows++
		}
		if len(items) == 0 || page*query.PageSize >= total {
			break
		}
	}
	out.Flush()
	_ = a.db.InsertCRMAudit(ctx, db.CRMAuditEntry{
		OrganizationId: v.OrgId, ActorId: v.ActorId, ActingAsId: crmActingAs(v), Via: v.Via,
		Action: "records.exported", SubjectKind: kind, Detail: map[string]int{"rows": rows},
	})
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="crm-%s-%s.csv"`, kind, time.Now().Format("2006-01-02")))
	// A byte-order mark so spreadsheet apps read it as UTF-8.
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	_, _ = w.Write(buf.Bytes())
}

func crmActingAs(v db.CRMViewer) string {
	if v.ActorId != "" && v.ActorId != v.UserId {
		return v.UserId
	}
	return ""
}

// crmReadCSV reads an uploaded CSV: its header and rows.
func crmReadCSV(w http.ResponseWriter, r *http.Request) ([]string, [][]string, bool) {
	if err := r.ParseMultipartForm(crmImportMaxBytes + 1<<20); err != nil {
		http.Error(w, "upload a CSV file of at most 5 MB", http.StatusBadRequest)
		return nil, nil, false
	}
	file, head, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "upload a CSV file", http.StatusBadRequest)
		return nil, nil, false
	}
	defer file.Close()
	if head.Size > crmImportMaxBytes {
		http.Error(w, "the file is larger than 5 MB", http.StatusRequestEntityTooLarge)
		return nil, nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, crmImportMaxBytes+1))
	if err != nil {
		http.Error(w, "the file couldn't be read", http.StatusBadRequest)
		return nil, nil, false
	}
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if !utf8.Valid(data) {
		http.Error(w, "save the file as UTF-8 CSV and try again", http.StatusBadRequest)
		return nil, nil, false
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		http.Error(w, "that isn't a CSV file this can read: "+err.Error(), http.StatusBadRequest)
		return nil, nil, false
	}
	if len(records) < 2 {
		http.Error(w, "the file needs a header row and at least one row", http.StatusBadRequest)
		return nil, nil, false
	}
	if len(records)-1 > crmImportMaxRows {
		http.Error(w, fmt.Sprintf("the file has more than %d rows; split it", crmImportMaxRows), http.StatusBadRequest)
		return nil, nil, false
	}
	header := records[0]
	for i := range header {
		header[i] = strings.TrimSpace(header[i])
	}
	return header, records[1:], true
}

// crmGuessField matches a column header to a field.
func crmGuessField(kind, header string, fields []structs.CRMField) string {
	h := strings.ToLower(strings.TrimSpace(header))
	h = strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(h)
	aliases := map[string]string{
		"email": "emails", "email address": "emails", "e mail": "emails", "emails": "emails",
		"phone": "phones", "phone number": "phones", "mobile": "phones", "phones": "phones",
		"first": "first_name", "first name": "first_name", "given name": "first_name",
		"last": "last_name", "last name": "last_name", "surname": "last_name", "family name": "last_name",
		"title": "job_title", "job title": "job_title", "position": "job_title",
		"company": "company", "company name": "company", "organization": "company", "organisation": "company", "org": "company",
		"lifecycle stage": "lifecycle_stage", "lifecycle": "lifecycle_stage", "stage": "stage_id",
		"lead status": "lead_status", "website": "website", "url": "website", "domain": "domain",
		"amount": "amount_cents", "value": "amount_cents", "deal value": "amount_cents",
		"close date": "close_date", "expected gift date": "close_date", "expected date": "close_date", "deal name": "name", "name": "name", "tags": "tags", "tag": "tags",
		"city": "city", "state": "region", "region": "region", "country": "country", "zip": "postal_code",
		"postal code": "postal_code", "address": "address", "street": "address", "industry": "industry",
		"description": "description", "notes": "description",
	}
	if kind == structs.CRMKindContact && h == "name" {
		return "full_name"
	}
	if kind == structs.CRMKindDeal && h == "company" {
		return "company"
	}
	if key, ok := aliases[h]; ok {
		if key == "company" && kind == structs.CRMKindCompany {
			return "name"
		}
		for _, f := range fields {
			if f.Key == key && f.Editable {
				return key
			}
		}
		if key == "company" || key == "full_name" {
			return key
		}
	}
	for _, f := range fields {
		if f.Editable && strings.EqualFold(f.Label, header) {
			return f.Key
		}
	}
	return ""
}

// PreviewCRMImport reads a CSV and suggests how its columns map onto fields.
func (a *AppService) PreviewCRMImport(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind, ok := crmKind(w, r)
	if !ok {
		return
	}
	header, rows, ok := crmReadCSV(w, r)
	if !ok {
		return
	}
	fields, err := a.db.CRMFields(r.Context(), v.OrgId, kind)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	mapping := map[string]string{}
	for _, h := range header {
		mapping[h] = crmGuessField(kind, h, fields)
	}
	sample := rows
	if len(sample) > 10 {
		sample = sample[:10]
	}
	writeJSON(w, http.StatusOK, map[string]any{"headers": header, "rows": sample, "total": len(rows), "mapping": mapping})
}

type crmImportOptions struct {
	// Mapping is column header → field key ("" skips; "company" links an
	// organization by name; "full_name" splits into first and last).
	Mapping map[string]string `json:"mapping"`
	// Duplicates: update, skip or create.
	Duplicates string `json:"duplicates"`
	// Tag is added to every imported record, so the import can be found.
	Tag string `json:"tag"`
}

type crmImportProblem struct {
	Row     int    `json:"row"`
	Message string `json:"message"`
}

// ImportCRMRecords imports a CSV with a mapping.
func (a *AppService) ImportCRMRecords(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind, ok := crmKind(w, r)
	if !ok {
		return
	}
	header, rows, ok := crmReadCSV(w, r)
	if !ok {
		return
	}
	var opts crmImportOptions
	if err := json.Unmarshal([]byte(r.FormValue("options")), &opts); err != nil {
		http.Error(w, "the import options couldn't be read", http.StatusBadRequest)
		return
	}
	if opts.Duplicates != "update" && opts.Duplicates != "skip" && opts.Duplicates != "create" {
		opts.Duplicates = "update"
	}
	ctx := r.Context()
	fields, err := a.db.CRMFields(ctx, v.OrgId, kind)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	known := map[string]bool{"company": kind != structs.CRMKindCompany, "full_name": kind == structs.CRMKindContact}
	for _, f := range fields {
		if f.Editable && f.Type != structs.CRMFieldOwner && f.Type != structs.CRMFieldPipeline {
			known[f.Key] = true
		}
	}
	columns := map[int]string{}
	for i, h := range header {
		key := opts.Mapping[h]
		if key == "" {
			continue
		}
		if !known[key] {
			a.crmFail(w, &db.CRMValidationError{Field: h, Message: "can't be imported into " + key})
			return
		}
		columns[i] = key
	}
	if len(columns) == 0 {
		a.crmFail(w, &db.CRMValidationError{Field: "mapping", Message: "map at least one column"})
		return
	}
	stageByName := map[string]int64{}
	if kind == structs.CRMKindDeal {
		pipelines, err := a.db.CRMListPipelines(ctx, v.OrgId)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		for _, p := range pipelines {
			for _, s := range p.Stages {
				if _, taken := stageByName[strings.ToLower(s.Name)]; !taken {
					stageByName[strings.ToLower(s.Name)] = s.Id
				}
			}
		}
	}

	created, updated, skipped := 0, 0, 0
	problems := []crmImportProblem{}
	fail := func(row int, err error) {
		skipped++
		if len(problems) < 50 {
			msg := err.Error()
			var invalid *db.CRMValidationError
			if errors.As(err, &invalid) {
				msg = invalid.Error()
			}
			problems = append(problems, crmImportProblem{Row: row, Message: msg})
		}
	}
	for n, row := range rows {
		rowNum := n + 2
		values := map[string]any{}
		company := ""
		for i, key := range columns {
			if i >= len(row) {
				continue
			}
			cell := strings.TrimSpace(row[i])
			if cell == "" {
				continue
			}
			switch key {
			case "company":
				company = cell
			case "full_name":
				parts := strings.Fields(cell)
				if len(parts) > 0 {
					values["first_name"] = parts[0]
					values["last_name"] = strings.Join(parts[1:], " ")
				}
			case "stage_id":
				if id, ok := stageByName[strings.ToLower(cell)]; ok {
					values["stage_id"] = id
				} else {
					values["stage_id"] = cell
				}
			case "tags", "emails", "phones":
				if prev, ok := values[key].(string); ok {
					cell = prev + "," + cell
				}
				values[key] = cell
			default:
				values[key] = cell
			}
		}
		if len(values) == 0 && company == "" {
			continue
		}
		if opts.Tag != "" {
			tags, _ := values["tags"].(string)
			values["tags"] = strings.Trim(tags+","+opts.Tag, ",")
		}
		dupId, dupLevel, err := a.db.CRMFindDuplicate(ctx, v, kind, values)
		if err != nil {
			fail(rowNum, err)
			continue
		}
		id := int64(0)
		switch {
		case dupId > 0 && opts.Duplicates == "skip":
			skipped++
			continue
		case dupId > 0 && opts.Duplicates == "update":
			if dupLevel < structs.CRMLevelEdit {
				fail(rowNum, fmt.Errorf("matches a record you can't edit"))
				continue
			}
			// Lists add to what's there rather than replace it.
			if current, err := a.db.CRMGetRecord(ctx, v, kind, dupId); err == nil {
				for _, key := range []string{"emails", "phones", "tags"} {
					if add, ok := values[key].(string); ok {
						have := []string{}
						if list, ok := current[key].([]any); ok {
							for _, x := range list {
								have = append(have, fmt.Sprint(x))
							}
						}
						values[key] = strings.Trim(strings.Join(have, ",")+","+add, ",")
					}
				}
			}
			if _, err := a.db.CRMUpdateRecord(ctx, v, kind, dupId, values); err != nil {
				fail(rowNum, err)
				continue
			}
			id = dupId
			updated++
		default:
			newId, err := a.db.CRMCreateRecord(ctx, v, kind, values)
			if err != nil {
				fail(rowNum, err)
				continue
			}
			id = newId
			created++
		}
		if company != "" && kind != structs.CRMKindCompany {
			companyId, err := a.db.CRMFindOrCreateCompany(ctx, v, company)
			if err == nil && companyId > 0 {
				_ = a.db.CRMLink(ctx, v, kind, id, structs.CRMKindCompany, companyId, true)
			}
		}
	}
	_ = a.db.InsertCRMAudit(ctx, db.CRMAuditEntry{
		OrganizationId: v.OrgId, ActorId: v.ActorId, ActingAsId: crmActingAs(v), Via: v.Via,
		Action: "records.imported", SubjectKind: kind,
		Detail: map[string]any{"created": created, "updated": updated, "skipped": skipped, "rows": len(rows)},
	})
	writeJSON(w, http.StatusOK, map[string]any{"created": created, "updated": updated, "skipped": skipped, "problems": problems})
}

// MergeCRMRecords merges another record into this one.
func (a *AppService) MergeCRMRecords(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind, ok := crmKind(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such record", http.StatusNotFound)
		return
	}
	var req struct {
		OtherId int64 `json:"other_id"`
	}
	if !crmDecode(w, r, 1<<10, &req) {
		return
	}
	if err := a.db.CRMMerge(r.Context(), v, kind, id, req.OtherId); err != nil {
		a.crmFail(w, err)
		return
	}
	rec, err := a.db.CRMGetRecord(r.Context(), v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}
