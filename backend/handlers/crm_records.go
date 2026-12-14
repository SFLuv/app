package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/go-chi/chi/v5"
)

// The CRM's HTTP surface for records, sharing, the timeline, tasks and
// settings. Every route sits behind RequireCRM, which resolves whose CRM the
// request works in; the data layer decides what that person may see and do
// with each record.

// crmCtx is what every CRM handler starts from.
func crmCtx(w http.ResponseWriter, r *http.Request) (*CRMAccess, db.CRMViewer, bool) {
	access, ok := CRMAccessFrom(r.Context())
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return nil, db.CRMViewer{}, false
	}
	return access, access.Viewer(), true
}

// crmFail writes an error from the data layer as the status it means.
func (a *AppService) crmFail(w http.ResponseWriter, err error) {
	var invalid *db.CRMValidationError
	switch {
	case errors.Is(err, db.ErrCRMNotFound):
		http.Error(w, "not found, or you don't have access to it", http.StatusNotFound)
	case errors.Is(err, db.ErrCRMForbidden):
		http.Error(w, "you don't have permission to do that on this record", http.StatusForbidden)
	case errors.As(err, &invalid):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": invalid.Error(), "field": invalid.Field})
	default:
		a.logger.Logf("crm: %s", err)
		http.Error(w, "something went wrong in the CRM", http.StatusInternalServerError)
	}
}

func crmDecode(w http.ResponseWriter, r *http.Request, limit int64, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(into); err != nil {
		http.Error(w, "that request couldn't be read", http.StatusBadRequest)
		return false
	}
	return true
}

func crmID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return id, err == nil && id > 0
}

// crmKind reads {kind} from the path.
func crmKind(w http.ResponseWriter, r *http.Request) (string, bool) {
	kind := chi.URLParam(r, "kind")
	if !structs.IsCRMKind(kind) {
		http.Error(w, "no such kind of record", http.StatusNotFound)
		return "", false
	}
	return kind, true
}

// crmPath is a record's page in the web app.
func crmPath(kind string, id int64) string {
	switch kind {
	case structs.CRMKindCompany:
		return fmt.Sprintf("/crm/organizations/%d", id)
	case structs.CRMKindContact:
		return fmt.Sprintf("/crm/contacts/%d", id)
	case structs.CRMKindDeal:
		return fmt.Sprintf("/crm/deals/%d", id)
	}
	return "/crm"
}

// isCRMUser reports whether someone can open the CRM at all.
func (a *AppService) isCRMUser(ctx context.Context, userId string) bool {
	access, err := a.ResolveCRMAccess(ctx, userId)
	return err == nil && access.Permissions.View
}

// crmNotify tells one person something in the app. CRM notifications never
// push to a phone: they wait in the app's notifications.
func (a *AppService) crmNotify(ctx context.Context, userId, kind, title, body, path string) {
	if userId == "" {
		return
	}
	a.recordNotification(ctx, userId, kind, title, body, map[string]string{"type": "crm", "path": path})
}

// crmName is a person's display name.
func (a *AppService) crmName(ctx context.Context, userId string) string {
	p, err := a.db.CRMPerson(ctx, userId)
	if err != nil || p.Name == "" {
		return "Someone"
	}
	return p.Name
}

// ── Metadata ─────────────────────────────────────────────────────────────────

// GetCRMMeta is everything the screens need to render records: each kind's
// fields (custom ones included), the pipelines, tags, the people and teams
// records can be owned by or shared with.
func (a *AppService) GetCRMMeta(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	fields := map[string][]structs.CRMField{}
	for _, kind := range structs.CRMKinds {
		f, err := a.db.CRMFields(ctx, v.OrgId, kind)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		fields[kind] = f
	}
	pipelines, err := a.db.CRMListPipelines(ctx, v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	tags, err := a.db.CRMListTags(ctx, v)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	people, err := a.db.CRMPeople(ctx, v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	teams, err := a.db.CRMTeams(ctx, v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	me, _ := a.db.CRMPerson(ctx, access.UserId)
	writeJSON(w, http.StatusOK, map[string]any{
		"me":        me,
		"fields":    fields,
		"pipelines": pipelines,
		"tags":      tags,
		"people":    people,
		"teams":     teams,
	})
}

// ── Records ──────────────────────────────────────────────────────────────────

func crmListQuery(r *http.Request) (db.CRMListQuery, error) {
	q := r.URL.Query()
	num := func(name string) int64 {
		n, _ := strconv.ParseInt(q.Get(name), 10, 64)
		return n
	}
	out := db.CRMListQuery{
		Search:     q.Get("q"),
		Owner:      q.Get("owner"),
		CompanyId:  num("company_id"),
		ContactId:  num("contact_id"),
		DealId:     num("deal_id"),
		Tag:        q.Get("tag"),
		StageId:    num("stage_id"),
		PipelineId: num("pipeline_id"),
		Page:       int(num("page")),
		PageSize:   int(num("page_size")),
	}
	if sort := q.Get("sort"); sort != "" {
		out.Desc = strings.HasPrefix(sort, "-")
		out.Sort = strings.TrimPrefix(sort, "-")
	}
	if raw := q.Get("filters"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &out.Filters); err != nil {
			return out, &db.CRMValidationError{Field: "filters", Message: "couldn't be read"}
		}
		if len(out.Filters) > 25 {
			return out, &db.CRMValidationError{Field: "filters", Message: "too many filters"}
		}
	}
	for _, s := range q["ids"] {
		for _, part := range strings.Split(s, ",") {
			if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil {
				out.Ids = append(out.Ids, id)
			}
		}
	}
	return out, nil
}

// ListCRMRecords is one page of a list.
func (a *AppService) ListCRMRecords(w http.ResponseWriter, r *http.Request) {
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
	items, total, err := a.db.CRMListRecords(r.Context(), v, kind, query)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	page := query.Page
	if page < 1 {
		page = 1
	}
	size := query.PageSize
	if size <= 0 {
		size = 50
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "page": page, "page_size": size})
}

type crmCreateRequest struct {
	Values map[string]any `json:"values"`
	// Links to make once it exists: other records to associate it with.
	Links []structs.CRMRecordRef `json:"links"`
}

// CreateCRMRecord adds a record owned by the caller.
func (a *AppService) CreateCRMRecord(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind, ok := crmKind(w, r)
	if !ok {
		return
	}
	var req crmCreateRequest
	if !crmDecode(w, r, 256<<10, &req) {
		return
	}
	if req.Values == nil {
		req.Values = map[string]any{}
	}
	ctx := r.Context()
	if owner, ok := req.Values["owner_id"].(string); ok && owner != "" && owner != access.UserId {
		if !a.isCRMUser(ctx, owner) {
			a.crmFail(w, &db.CRMValidationError{Field: "owner_id", Message: "that person can't open the CRM"})
			return
		}
	}
	id, err := a.db.CRMCreateRecord(ctx, v, kind, req.Values)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	for _, link := range req.Links {
		if err := a.db.CRMLink(ctx, v, kind, id, link.Kind, link.Id, true); err != nil && !errors.Is(err, db.ErrCRMNotFound) {
			a.logger.Logf("crm: linking new %s %d to %s %d: %s", kind, id, link.Kind, link.Id, err)
		}
	}
	if owner, ok := req.Values["owner_id"].(string); ok && owner != "" && owner != access.UserId {
		rec, err := a.db.CRMGetRecord(ctx, v, kind, id)
		title := ""
		if err == nil {
			title, _ = rec["title"].(string)
		}
		a.crmNotify(ctx, owner, "crm.assigned", fmt.Sprintf("%s gave you a %s", a.crmName(ctx, access.ActorId), structs.CRMKindLabel(kind, false)), title, crmPath(kind, id))
	}
	rec, err := a.db.CRMGetRecord(ctx, v, kind, id)
	if err != nil {
		// Created, but given away: it's no longer theirs to read.
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "kind": kind})
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

// GetCRMRecord is one record with what its page shows beside the fields.
func (a *AppService) GetCRMRecord(w http.ResponseWriter, r *http.Request) {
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
	ctx := r.Context()
	rec, err := a.db.CRMGetRecord(ctx, v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	linked := map[string]any{}
	for _, other := range structs.CRMKinds {
		if other == kind {
			continue
		}
		items, hidden, err := a.db.CRMLinked(ctx, v, kind, id, other)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		linked[other] = map[string]any{"items": items, "hidden": hidden}
	}
	shares, err := a.db.CRMListShares(ctx, v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	rec["linked"] = linked
	rec["shares"] = shares
	writeJSON(w, http.StatusOK, rec)
}

// UpdateCRMRecord changes fields: edit for fields, manage for the owner.
func (a *AppService) UpdateCRMRecord(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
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
	var values map[string]any
	if !crmDecode(w, r, 256<<10, &values) {
		return
	}
	ctx := r.Context()
	if owner, ok := values["owner_id"].(string); ok && owner != "" && owner != access.UserId && !a.isCRMUser(ctx, owner) {
		a.crmFail(w, &db.CRMValidationError{Field: "owner_id", Message: "that person can't open the CRM"})
		return
	}
	result, err := a.db.CRMUpdateRecord(ctx, v, kind, id, values)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	rec, err := a.db.CRMGetRecord(ctx, v, kind, id)
	if result.NewOwner != "" && result.NewOwner != access.UserId {
		title := ""
		if err == nil {
			title, _ = rec["title"].(string)
		}
		a.crmNotify(ctx, result.NewOwner, "crm.assigned", fmt.Sprintf("%s gave you a %s", a.crmName(ctx, access.ActorId), structs.CRMKindLabel(kind, false)), title, crmPath(kind, id))
	}
	if err != nil {
		// Given away, and no longer the caller's to see.
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "kind": kind, "level": 0})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// DeleteCRMRecord removes a record the caller manages.
func (a *AppService) DeleteCRMRecord(w http.ResponseWriter, r *http.Request) {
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
	if err := a.db.CRMRequireLevel(r.Context(), v, kind, id, structs.CRMLevelManage); err != nil {
		a.crmFail(w, err)
		return
	}
	if _, err := a.db.CRMDeleteRecords(r.Context(), v, kind, []int64{id}); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type crmBulkRequest struct {
	Action string  `json:"action"`
	Ids    []int64 `json:"ids"`
	// assign
	OwnerId string `json:"owner_id"`
	// tag, untag
	Tag string `json:"tag"`
	// share
	Share *db.CRMShareInput `json:"share"`
	// set: one field to one value
	Field string `json:"field"`
	Value any    `json:"value"`
}

// BulkCRMRecords applies one action to many records, skipping the ones the
// caller can't change, and says how many it changed.
func (a *AppService) BulkCRMRecords(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind, ok := crmKind(w, r)
	if !ok {
		return
	}
	var req crmBulkRequest
	if !crmDecode(w, r, 256<<10, &req) {
		return
	}
	if len(req.Ids) == 0 || len(req.Ids) > 1000 {
		http.Error(w, "pick between 1 and 1,000 records", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	changed := 0
	skipped := 0
	switch req.Action {
	case "delete":
		if !access.Permissions.Delete {
			http.Error(w, "you don't have permission to delete CRM records", http.StatusForbidden)
			return
		}
		deleted, err := a.db.CRMDeleteRecords(ctx, v, kind, req.Ids)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		changed, skipped = len(deleted), len(req.Ids)-len(deleted)
	case "share":
		if req.Share == nil {
			http.Error(w, "say who to share with", http.StatusBadRequest)
			return
		}
		if req.Share.SubjectKind == "user" && !a.isCRMUser(ctx, req.Share.UserId) {
			a.crmFail(w, &db.CRMValidationError{Field: "user_id", Message: "that person can't open the CRM"})
			return
		}
		n, err := a.db.CRMShareMany(ctx, v, kind, req.Ids, *req.Share)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		changed, skipped = n, len(req.Ids)-n
		if n > 0 && req.Share.SubjectKind == "user" && req.Share.UserId != access.UserId {
			a.crmNotify(ctx, req.Share.UserId, "crm.shared",
				fmt.Sprintf("%s shared %d %s with you", a.crmName(ctx, access.ActorId), n, structs.CRMKindLabel(kind, n != 1)),
				"", "/crm")
		}
	case "assign", "tag", "untag", "set":
		if req.Action == "assign" && req.OwnerId != access.UserId && !a.isCRMUser(ctx, req.OwnerId) {
			a.crmFail(w, &db.CRMValidationError{Field: "owner_id", Message: "that person can't open the CRM"})
			return
		}
		for _, id := range req.Ids {
			values := map[string]any{}
			switch req.Action {
			case "assign":
				values["owner_id"] = req.OwnerId
			case "set":
				if req.Field == "" || req.Field == "owner_id" {
					http.Error(w, "pick a field to set", http.StatusBadRequest)
					return
				}
				values[req.Field] = req.Value
			case "tag", "untag":
				rec, err := a.db.CRMGetRecord(ctx, v, kind, id)
				if err != nil {
					skipped++
					continue
				}
				tags := []string{}
				if list, ok := rec["tags"].([]any); ok {
					for _, t := range list {
						if s, ok := t.(string); ok && !strings.EqualFold(s, req.Tag) {
							tags = append(tags, s)
						}
					}
				}
				if req.Action == "tag" {
					tags = append(tags, req.Tag)
				}
				values["tags"] = tags
			}
			if _, err := a.db.CRMUpdateRecord(ctx, v, kind, id, values); err != nil {
				var invalid *db.CRMValidationError
				if errors.As(err, &invalid) {
					a.crmFail(w, err)
					return
				}
				skipped++
				continue
			}
			changed++
		}
		if req.Action == "assign" && changed > 0 && req.OwnerId != access.UserId {
			a.crmNotify(ctx, req.OwnerId, "crm.assigned",
				fmt.Sprintf("%s gave you %d %s", a.crmName(ctx, access.ActorId), changed, structs.CRMKindLabel(kind, changed != 1)),
				"", "/crm")
		}
	default:
		http.Error(w, "unknown bulk action", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"changed": changed, "skipped": skipped})
}

// ── Links between records ────────────────────────────────────────────────────

type crmLinkRequest struct {
	Kind string `json:"kind"`
	Id   int64  `json:"id"`
}

// LinkCRMRecords links two records (POST …/links) or unlinks them (POST
// …/links/remove).
func (a *AppService) LinkCRMRecords(w http.ResponseWriter, r *http.Request) {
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
	var req crmLinkRequest
	if !crmDecode(w, r, 4<<10, &req) {
		return
	}
	link := !strings.HasSuffix(r.URL.Path, "/remove")
	if err := a.db.CRMLink(r.Context(), v, kind, id, req.Kind, req.Id, link); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetCRMPrimaryCompany marks one of a contact's organizations as primary.
func (a *AppService) SetCRMPrimaryCompany(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such contact", http.StatusNotFound)
		return
	}
	var req crmLinkRequest
	if !crmDecode(w, r, 4<<10, &req) {
		return
	}
	if err := a.db.CRMSetPrimaryCompany(r.Context(), v, id, req.Id); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MoveCRMDealStage moves a deal (the board's drag).
func (a *AppService) MoveCRMDealStage(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such deal", http.StatusNotFound)
		return
	}
	var req struct {
		StageId int64 `json:"stage_id"`
	}
	if !crmDecode(w, r, 4<<10, &req) {
		return
	}
	if err := a.db.CRMMoveDealStage(r.Context(), v, id, req.StageId); err != nil {
		a.crmFail(w, err)
		return
	}
	rec, err := a.db.CRMGetRecord(r.Context(), v, structs.CRMKindDeal, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// GetCRMBoard is a pipeline's open and closed deals by stage.
func (a *AppService) GetCRMBoard(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	pipelines, err := a.db.CRMListPipelines(ctx, v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	pid, _ := strconv.ParseInt(r.URL.Query().Get("pipeline_id"), 10, 64)
	var pipeline *structs.CRMPipeline
	for i := range pipelines {
		if pid == 0 || pipelines[i].Id == pid {
			pipeline = &pipelines[i]
			break
		}
	}
	if pipeline == nil {
		http.Error(w, "no such pipeline", http.StatusNotFound)
		return
	}
	query, err := crmListQuery(r)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	query.PipelineId = pipeline.Id
	query.PageSize = 500
	query.Page = 1
	if query.Sort == "" {
		query.Sort, query.Desc = "updated_at", true
	}
	deals, total, err := a.db.CRMListRecords(ctx, v, structs.CRMKindDeal, query)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	byStage := map[int64][]structs.CRMRecord{}
	for _, d := range deals {
		sid := int64(0)
		if f, ok := d["stage_id"].(float64); ok {
			sid = int64(f)
		}
		byStage[sid] = append(byStage[sid], d)
	}
	columns := []map[string]any{}
	for _, s := range pipeline.Stages {
		items := byStage[s.Id]
		if items == nil {
			items = []structs.CRMRecord{}
		}
		amounts := map[string]int64{}
		for _, d := range items {
			currency, _ := d["currency"].(string)
			if amount, ok := d["amount_cents"].(float64); ok {
				amounts[currency] += int64(amount)
			}
		}
		columns = append(columns, map[string]any{"stage": s, "deals": items, "amounts": amounts})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pipeline": pipeline, "pipelines": pipelines, "columns": columns, "total": total, "truncated": total > len(deals),
	})
}

// ── Sharing ──────────────────────────────────────────────────────────────────

// GetCRMShares lists who else can open a record.
func (a *AppService) GetCRMShares(w http.ResponseWriter, r *http.Request) {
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
	shares, err := a.db.CRMListShares(r.Context(), v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, shares)
}

type crmSharesRequest struct {
	Shares []db.CRMShareInput `json:"shares"`
	// Cascade: sharing a deal also shares its contacts and organizations.
	Cascade bool `json:"cascade"`
}

// SetCRMShares replaces a record's shares and tells the people newly given
// access.
func (a *AppService) SetCRMShares(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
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
	var req crmSharesRequest
	if !crmDecode(w, r, 64<<10, &req) {
		return
	}
	if len(req.Shares) > 200 {
		http.Error(w, "too many shares", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	result, err := a.db.CRMSetShares(ctx, v, kind, id, req.Shares, req.Cascade, func(userId string) bool {
		return a.isCRMUser(ctx, userId)
	})
	if err != nil {
		a.crmFail(w, err)
		return
	}
	rec, err := a.db.CRMGetRecord(ctx, v, kind, id)
	title := ""
	if err == nil {
		title, _ = rec["title"].(string)
	}
	sharer := a.crmName(ctx, access.ActorId)
	notified := map[string]bool{access.UserId: true, access.ActorId: true}
	tell := func(userId string) {
		if notified[userId] {
			return
		}
		notified[userId] = true
		a.crmNotify(ctx, userId, "crm.shared", fmt.Sprintf("%s shared a %s with you", sharer, structs.CRMKindLabel(kind, false)), title, crmPath(kind, id))
	}
	for _, u := range result.AddedUsers {
		tell(u)
	}
	for _, t := range result.AddedTeams {
		members, err := a.db.CRMTeamMembers(ctx, v.OrgId, t)
		if err != nil {
			continue
		}
		for _, m := range members {
			if a.isCRMUser(ctx, m) {
				tell(m)
			}
		}
	}
	shares, err := a.db.CRMListShares(ctx, v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": shares, "cascaded": result.Cascaded})
}

// ── Timeline and activities ──────────────────────────────────────────────────

// GetCRMTimeline is a record's timeline, newest first.
func (a *AppService) GetCRMTimeline(w http.ResponseWriter, r *http.Request) {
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
	var before *time.Time
	if raw := r.URL.Query().Get("before"); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			before = &t
		}
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := a.db.CRMTimeline(r.Context(), v, kind, id, before, limit, a.crmTimelineMail(v, kind, id))
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// LogCRMActivity logs a note, meeting or task on a record (and any
// others named).
func (a *AppService) LogCRMActivity(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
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
		db.CRMActivityInput
		Calendar *crmCalendarRequest `json:"calendar"`
	}
	if !crmDecode(w, r, 256<<10, &req) {
		return
	}
	in := req.CRMActivityInput
	records := []structs.CRMRecordRef{{Kind: kind, Id: id}}
	for _, ref := range in.Records {
		if ref.Kind != kind || ref.Id != id {
			records = append(records, ref)
		}
	}
	in.Records = records
	ctx := r.Context()
	if in.AssigneeId != nil && *in.AssigneeId != "" && *in.AssigneeId != access.UserId && !a.isCRMUser(ctx, *in.AssigneeId) {
		a.crmFail(w, &db.CRMValidationError{Field: "assignee_id", Message: "that person can't open the CRM"})
		return
	}
	write, err := a.db.CRMCreateActivity(ctx, v, in)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	a.crmActivityNotify(ctx, access, write, in.Kind)
	out := map[string]any{"id": write.Id}
	if cal := a.crmCalendarAfterCreate(ctx, access, write.Id, req.Calendar); cal != nil {
		out["calendar"] = cal
	}
	writeJSON(w, http.StatusCreated, out)
}

func (a *AppService) crmActivityNotify(ctx context.Context, access *CRMAccess, write *db.CRMActivityWrite, kind string) {
	if write == nil {
		return
	}
	who := a.crmName(ctx, access.ActorId)
	path := "/crm/tasks"
	recordTitle := ""
	if len(write.Records) > 0 {
		path = crmPath(write.Records[0].Kind, write.Records[0].Id)
		recordTitle = write.Records[0].Title
	}
	for _, m := range write.Mentioned {
		if a.isCRMUser(ctx, m) {
			a.crmNotify(ctx, m, "crm.mention", fmt.Sprintf("%s mentioned you", who), recordTitle, path)
		}
	}
	if write.Assigned != "" && write.Assigned != access.ActorId {
		title := write.Title
		if title == "" {
			title = recordTitle
		}
		a.crmNotify(ctx, write.Assigned, "crm.task_assigned", fmt.Sprintf("%s gave you a task", who), title, path)
	}
}

// UpdateCRMActivity changes an activity, or marks a task done.
func (a *AppService) UpdateCRMActivity(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such activity", http.StatusNotFound)
		return
	}
	var req struct {
		db.CRMActivityInput
		Calendar *crmCalendarRequest `json:"calendar"`
	}
	if !crmDecode(w, r, 256<<10, &req) {
		return
	}
	in := req.CRMActivityInput
	ctx := r.Context()
	if in.AssigneeId != nil && *in.AssigneeId != "" && *in.AssigneeId != access.UserId && !a.isCRMUser(ctx, *in.AssigneeId) {
		a.crmFail(w, &db.CRMValidationError{Field: "assignee_id", Message: "that person can't open the CRM"})
		return
	}
	write, err := a.db.CRMUpdateActivity(ctx, v, id, in)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	a.crmActivityNotify(ctx, access, write, "")
	writeJSON(w, http.StatusOK, map[string]any{"calendar": a.crmCalendarAfterUpdate(ctx, access, id, in, req.Calendar)})
}

// DeleteCRMActivity removes an activity. A meeting on the caller's own
// calendar has its event cancelled too.
func (a *AppService) DeleteCRMActivity(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such activity", http.StatusNotFound)
		return
	}
	ctx := r.Context()
	act, _ := a.db.CRMActivityForCalendar(ctx, access.OrganizationId, id)
	if err := a.db.CRMDeleteActivity(ctx, v, id); err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"calendar": a.crmCalendarAfterDelete(ctx, access, act)})
}

// ListCRMTasks is the tasks list.
func (a *AppService) ListCRMTasks(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	recordId, _ := strconv.ParseInt(q.Get("record_id"), 10, 64)
	tasks, err := a.db.CRMListTasks(r.Context(), v, db.CRMTaskQuery{
		Scope: q.Get("scope"), Status: q.Get("status"), Due: q.Get("due"),
		RecordKind: q.Get("record_kind"), RecordId: recordId,
	})
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tasks})
}

// GetCRMDashboard is the CRM's front page.
func (a *AppService) GetCRMDashboard(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	pid, _ := strconv.ParseInt(r.URL.Query().Get("pipeline_id"), 10, 64)
	d, err := a.db.CRMBuildDashboard(r.Context(), v, pid)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// SearchCRM finds records of any kind by text, for pickers and the search box.
func (a *AppService) SearchCRM(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kinds := structs.CRMKinds
	if raw := r.URL.Query().Get("kinds"); raw != "" {
		kinds = []string{}
		for _, k := range strings.Split(raw, ",") {
			if structs.IsCRMKind(k) {
				kinds = append(kinds, k)
			}
		}
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 25 {
		limit = 8
	}
	results := []structs.CRMRecordRef{}
	for _, kind := range kinds {
		items, _, err := a.db.CRMListRecords(r.Context(), v, kind, db.CRMListQuery{Search: q, PageSize: limit})
		if err != nil {
			a.crmFail(w, err)
			return
		}
		for _, item := range items {
			ref := structs.CRMRecordRef{Kind: kind, Id: item["id"].(int64)}
			ref.Title, _ = item["title"].(string)
			switch kind {
			case structs.CRMKindContact:
				if emails, ok := item["emails"].([]any); ok && len(emails) > 0 {
					ref.Subtitle, _ = emails[0].(string)
				}
			case structs.CRMKindCompany:
				ref.Subtitle, _ = item["domain"].(string)
			case structs.CRMKindDeal:
				ref.Subtitle, _ = item["stage_name"].(string)
			}
			results = append(results, ref)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": results})
}

// FindCRMDuplicates warns, while a record is being created, about ones the
// caller can see that look the same: same email, same domain, same name.
func (a *AppService) FindCRMDuplicates(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind, ok := crmKind(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	excludeId, _ := strconv.ParseInt(q.Get("exclude"), 10, 64)
	seen := map[int64]bool{}
	found := []structs.CRMRecord{}
	try := func(filters []db.CRMFilter) error {
		items, _, err := a.db.CRMListRecords(r.Context(), v, kind, db.CRMListQuery{Filters: filters, PageSize: 5})
		if err != nil {
			return err
		}
		for _, item := range items {
			id := item["id"].(int64)
			if seen[id] || id == excludeId {
				continue
			}
			seen[id] = true
			found = append(found, item)
		}
		return nil
	}
	var err error
	switch kind {
	case structs.CRMKindContact:
		for _, email := range q["email"] {
			if email = strings.TrimSpace(email); email != "" && err == nil {
				err = try([]db.CRMFilter{{Field: "emails", Op: "has", Value: email}})
			}
		}
		first, last := strings.TrimSpace(q.Get("first_name")), strings.TrimSpace(q.Get("last_name"))
		if first != "" && last != "" && err == nil {
			err = try([]db.CRMFilter{{Field: "first_name", Op: "eq", Value: first}, {Field: "last_name", Op: "eq", Value: last}})
		}
	case structs.CRMKindCompany:
		if domain := strings.TrimSpace(q.Get("domain")); domain != "" {
			err = try([]db.CRMFilter{{Field: "domain", Op: "eq", Value: domain}})
		}
		if name := strings.TrimSpace(q.Get("name")); name != "" && err == nil {
			err = try([]db.CRMFilter{{Field: "name", Op: "eq", Value: name}})
		}
	case structs.CRMKindDeal:
		if name := strings.TrimSpace(q.Get("name")); name != "" {
			err = try([]db.CRMFilter{{Field: "name", Op: "eq", Value: name}})
		}
	}
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": found})
}

// ── Settings ─────────────────────────────────────────────────────────────────

// SaveCRMPipeline creates (POST) or replaces (PUT) a pipeline.
func (a *AppService) SaveCRMPipeline(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var id int64
	if r.Method == http.MethodPut {
		if id, ok = crmID(r, "id"); !ok {
			http.Error(w, "no such pipeline", http.StatusNotFound)
			return
		}
	}
	var req struct {
		Name   string             `json:"name"`
		Stages []db.CRMStageInput `json:"stages"`
	}
	if !crmDecode(w, r, 64<<10, &req) {
		return
	}
	saved, err := a.db.CRMSavePipeline(r.Context(), v, id, req.Name, req.Stages)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": saved})
}

// DeleteCRMPipeline removes a pipeline, moving its deals.
func (a *AppService) DeleteCRMPipeline(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such pipeline", http.StatusNotFound)
		return
	}
	moveTo, _ := strconv.ParseInt(r.URL.Query().Get("move_to"), 10, 64)
	if err := a.db.CRMDeletePipeline(r.Context(), v, id, moveTo); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListCRMProperties is the custom field definitions, with their ids, for
// settings (?kind= narrows to one kind).
func (a *AppService) ListCRMProperties(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind != "" && !structs.IsCRMKind(kind) {
		http.Error(w, "no such kind of record", http.StatusBadRequest)
		return
	}
	props, err := a.db.CRMListProperties(r.Context(), v.OrgId, kind)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, props)
}

// SaveCRMProperty creates (POST) or changes (PUT) a custom field.
func (a *AppService) SaveCRMProperty(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var p structs.CRMProperty
	if !crmDecode(w, r, 64<<10, &p) {
		return
	}
	p.Id = 0
	if r.Method == http.MethodPut {
		id, ok := crmID(r, "id")
		if !ok {
			http.Error(w, "no such field", http.StatusNotFound)
			return
		}
		p.Id = id
	}
	id, err := a.db.CRMSaveProperty(r.Context(), v, p)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

// DeleteCRMProperty removes a custom field and its values.
func (a *AppService) DeleteCRMProperty(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such field", http.StatusNotFound)
		return
	}
	if err := a.db.CRMDeleteProperty(r.Context(), v, id); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SaveCRMTag adds (POST) or renames and recolors (PUT) a tag.
func (a *AppService) SaveCRMTag(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var id int64
	if r.Method == http.MethodPut {
		if id, ok = crmID(r, "id"); !ok {
			http.Error(w, "no such tag", http.StatusNotFound)
			return
		}
	}
	var req struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if !crmDecode(w, r, 4<<10, &req) {
		return
	}
	saved, err := a.db.CRMSaveTag(r.Context(), v, id, req.Name, req.Color)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": saved})
}

// DeleteCRMTag removes a tag everywhere.
func (a *AppService) DeleteCRMTag(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such tag", http.StatusNotFound)
		return
	}
	if err := a.db.CRMDeleteTag(r.Context(), v, id); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── Saved views ──────────────────────────────────────────────────────────────

// ListCRMViews is the caller's saved views of one kind.
func (a *AppService) ListCRMViews(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	if !structs.IsCRMKind(kind) {
		http.Error(w, "pick a kind of record", http.StatusBadRequest)
		return
	}
	views, err := a.db.CRMListViews(r.Context(), v, kind)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, views)
}

// SaveCRMView creates (POST) or replaces (PUT) a saved view.
func (a *AppService) SaveCRMView(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var id int64
	if r.Method == http.MethodPut {
		if id, ok = crmID(r, "id"); !ok {
			http.Error(w, "no such view", http.StatusNotFound)
			return
		}
	}
	var req struct {
		Kind   string         `json:"object_kind"`
		Name   string         `json:"name"`
		Config map[string]any `json:"config"`
	}
	if !crmDecode(w, r, 32<<10, &req) {
		return
	}
	saved, err := a.db.CRMSaveView(r.Context(), v, id, req.Kind, req.Name, req.Config)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": saved})
}

// DeleteCRMView removes a saved view.
func (a *AppService) DeleteCRMView(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such view", http.StatusNotFound)
		return
	}
	if err := a.db.CRMDeleteView(r.Context(), v, id); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
