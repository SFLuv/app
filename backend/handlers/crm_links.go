package handlers

import (
	"context"
	"net/http"
	"strings"

	"github.com/SFLuv/app/backend/db"
)

// SFLUV items on CRM records. Summaries go to anyone who can see the record;
// details restricted elsewhere in the app go only to platform admins, who see
// them there — so attaching an item never widens who can read it. In a warp
// the rule is the person's, not the admin's.

func (a *AppService) crmSearchItems(ctx context.Context, t, q string) ([]db.CRMItem, error) {
	q = strings.TrimSpace(q)
	switch t {
	case "event":
		if a.bot == nil || a.bot.db == nil {
			return []db.CRMItem{}, nil
		}
		return a.bot.db.CRMSearchEvents(ctx, q, 10)
	case "transaction":
		if len(q) < 10 || !strings.HasPrefix(q, "0x") {
			return []db.CRMItem{}, nil
		}
		found, err := a.ponderDb.CRMTransfersByHash(ctx, []string{q})
		if err != nil {
			return nil, err
		}
		out := []db.CRMItem{}
		for _, it := range found {
			it.Details = nil
			out = append(out, it)
		}
		return out, nil
	default:
		if q == "" {
			return []db.CRMItem{}, nil
		}
		return a.db.CRMSearchItems(ctx, t, q, 10)
	}
}

func (a *AppService) crmResolveItems(ctx context.Context, t string, refs []string) (map[string]db.CRMItem, error) {
	switch t {
	case "event":
		if a.bot == nil || a.bot.db == nil {
			return map[string]db.CRMItem{}, nil
		}
		return a.bot.db.CRMResolveEvents(ctx, refs)
	case "transaction":
		return a.ponderDb.CRMTransfersByHash(ctx, refs)
	default:
		return a.db.CRMResolveItems(ctx, t, refs)
	}
}

// crmItemSearch is how far one viewer may search a type: "full" (by name),
// "exact" (an exact email, address or hash only), or "none". Searching is
// how someone finds an item, so it follows what the app already lets them
// look up: the user directory, wallets, support requests and form
// submissions are admin screens, while partner organizations, merchants,
// workflows and events are not secret to staff. Exact lookups confirm only
// what the person already knows (an email they have, a public address).
func crmItemSearch(t string, admin bool) string {
	if admin {
		return "full"
	}
	switch t {
	case "user", "wallet", "transaction":
		return "exact"
	case "support_request", "form_submission":
		return "none"
	}
	return "full"
}

// crmSeesAdminData is whether this request may see what the app keeps to
// platform admins. In a warp it takes both people: working as a platform
// admin doesn't make the admin doing it one.
func (a *AppService) crmSeesAdminData(ctx context.Context, access *CRMAccess) bool {
	if !a.IsAdmin(ctx, access.UserId) {
		return false
	}
	return access.ActorId == "" || access.ActorId == access.UserId || a.IsAdmin(ctx, access.ActorId)
}

// GetCRMItemTypes is what can be attached to records, and how far the
// caller can search each.
func (a *AppService) GetCRMItemTypes(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	admin := a.crmSeesAdminData(r.Context(), access)
	out := []map[string]any{}
	for _, t := range db.CRMItemTypes {
		mode := crmItemSearch(t.Type, admin)
		hint := t.Hint
		if mode == "exact" {
			switch t.Type {
			case "user":
				hint = "Type their exact email address"
			case "wallet":
				hint = "Paste the full wallet address"
			}
		}
		out = append(out, map[string]any{"type": t.Type, "label": t.Label, "plural": t.Plural, "kinds": t.Kinds, "hint": hint, "search": mode})
	}
	writeJSON(w, http.StatusOK, out)
}

// SearchCRMItems finds SFLUV items of one type to attach.
func (a *AppService) SearchCRMItems(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	t := r.URL.Query().Get("type")
	if !db.IsCRMItemType(t) {
		http.Error(w, "no such kind of SFLUV item", http.StatusBadRequest)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	switch crmItemSearch(t, a.crmSeesAdminData(r.Context(), access)) {
	case "none":
		http.Error(w, "only SFLUV admins can search these", http.StatusForbidden)
		return
	case "exact":
		var items []db.CRMItem
		var err error
		switch t {
		case "user":
			items, err = a.db.CRMExactItems(r.Context(), "user", strings.ToLower(q))
		case "wallet":
			items, err = a.db.CRMExactItems(r.Context(), "wallet", strings.ToLower(q))
		default:
			items, err = a.crmSearchItems(r.Context(), t, q)
		}
		if err != nil {
			a.crmFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	items, err := a.crmSearchItems(r.Context(), t, q)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GetCRMRecordItems is a record's attached SFLUV items, read live, and items
// that look like they belong on it.
func (a *AppService) GetCRMRecordItems(w http.ResponseWriter, r *http.Request) {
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
	ctx := r.Context()
	record, err := a.db.CRMGetRecord(ctx, v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	links, err := a.db.CRMItemLinks(ctx, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	byType := map[string][]string{}
	for _, l := range links {
		byType[l.Type] = append(byType[l.Type], l.Ref)
	}
	resolved := map[string]map[string]db.CRMItem{}
	for t, refs := range byType {
		found, err := a.crmResolveItems(ctx, t, refs)
		if err != nil {
			a.logger.Logf("crm: resolving %s items: %s", t, err)
			found = map[string]db.CRMItem{}
		}
		resolved[t] = found
	}
	details := a.crmSeesAdminData(ctx, access)
	items := []db.CRMItem{}
	attached := map[string]bool{}
	for _, l := range links {
		attached[l.Type+":"+l.Ref] = true
		it, found := resolved[l.Type][l.Ref]
		if !found {
			it = db.CRMItem{Type: l.Type, Ref: l.Ref, Title: l.Label, Missing: true}
		}
		if found && details {
			if it.Type != "transaction" {
				if err := a.db.CRMItemDetails(ctx, &it); err != nil {
					a.logger.Logf("crm: item details for %s %s: %s", it.Type, it.Ref, err)
				}
			}
		} else if found {
			it.Details = nil
			it.Restricted = db.CRMItemHasDetails(it.Type) || it.Type == "transaction"
		}
		linkedAt := l.LinkedAt
		it.LinkId, it.LinkedBy, it.LinkedAt = l.Id, l.LinkedBy, &linkedAt
		items = append(items, it)
	}
	suggestions := []db.CRMItem{}
	if record["level"].(int) >= 3 {
		found, err := a.db.CRMSuggestItems(ctx, kind, record)
		if err != nil {
			a.logger.Logf("crm: item suggestions for %s %d: %s", kind, id, err)
		}
		for _, it := range found {
			if !attached[it.Type+":"+it.Ref] {
				attached[it.Type+":"+it.Ref] = true
				suggestions = append(suggestions, it)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "suggestions": suggestions, "details": details})
}

// LinkCRMItem attaches an item to a record the caller can edit. It follows
// the same limits as searching: someone who may only look an item up by an
// exact value has to give that value (or pick one of the record's own
// suggestions), so ids can't be tried one after another to read items they
// couldn't find.
func (a *AppService) LinkCRMItem(w http.ResponseWriter, r *http.Request) {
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
		Type string `json:"type"`
		Ref  string `json:"ref"`
		// Value is the exact email or address an exact-only lookup used.
		Value string `json:"value"`
	}
	if !crmDecode(w, r, 4<<10, &req) {
		return
	}
	if !db.IsCRMItemType(req.Type) || strings.TrimSpace(req.Ref) == "" {
		http.Error(w, "pick something to attach", http.StatusBadRequest)
		return
	}
	ref := strings.TrimSpace(req.Ref)
	if req.Type == "transaction" {
		ref = strings.ToLower(ref)
	}
	ctx := r.Context()
	switch crmItemSearch(req.Type, a.crmSeesAdminData(ctx, access)) {
	case "none":
		http.Error(w, "only SFLUV admins can attach these", http.StatusForbidden)
		return
	case "exact":
		if req.Type != "transaction" {
			allowed := map[string]bool{}
			if found, err := a.db.CRMExactItems(ctx, req.Type, strings.ToLower(strings.TrimSpace(req.Value))); err == nil {
				for _, it := range found {
					allowed[it.Ref] = true
				}
			}
			if rec, err := a.db.CRMGetRecord(ctx, v, kind, id); err == nil {
				if suggested, err := a.db.CRMSuggestItems(ctx, kind, rec); err == nil {
					for _, it := range suggested {
						if it.Type == req.Type {
							allowed[it.Ref] = true
						}
					}
				}
			}
			if !allowed[ref] {
				http.Error(w, "that item doesn't exist in SFLUV", http.StatusNotFound)
				return
			}
		}
	}
	found, err := a.crmResolveItems(ctx, req.Type, []string{ref})
	if err != nil {
		a.crmFail(w, err)
		return
	}
	it, exists := found[ref]
	if !exists {
		http.Error(w, "that item doesn't exist in SFLUV", http.StatusNotFound)
		return
	}
	linkId, err := a.db.CRMLinkItem(ctx, v, kind, id, req.Type, ref, it.Title)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"link_id": linkId})
}

// UnlinkCRMItem removes an item from a record.
func (a *AppService) UnlinkCRMItem(w http.ResponseWriter, r *http.Request) {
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
	linkId, ok := crmID(r, "link")
	if !ok {
		http.Error(w, "no such link", http.StatusNotFound)
		return
	}
	if err := a.db.CRMUnlinkItem(r.Context(), v, kind, id, linkId); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
