package handlers

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
)

// Email groups: lists of addresses for mass email, shared by the whole CRM.
// See db/crm_email_groups.go for what the three self-updating groups hold and
// how consent is worked out.

type crmEmailGroupView struct {
	*db.CRMEmailGroup
	MemberCount   int `json:"member_count"`
	MailableCount int `json:"mailable_count"`
	ExcludedCount int `json:"excluded_count"`
}

type crmEmailMemberView struct {
	Email       string                `json:"email"`
	Name        string                `json:"name"`
	Consent     string                `json:"consent"`
	ConsentNote string                `json:"consent_note"`
	Contact     *structs.CRMRecordRef `json:"contact,omitempty"`
	User        *struct {
		Id   string `json:"id"`
		Name string `json:"name"`
	} `json:"user,omitempty"`
	Source  string             `json:"source"`
	AddedAt *time.Time         `json:"added_at,omitempty"`
	AddedBy *structs.CRMPerson `json:"added_by,omitempty"`
}

// crmEmailGroupFail writes the email-group errors, then the CRM's usual ones.
func (a *AppService) crmEmailGroupFail(w http.ResponseWriter, err error) {
	if errors.Is(err, db.ErrCRMEmailGroupSystem) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	a.crmFail(w, err)
}

// crmLoadEmailGroup reads {id} from the path, making sure the self-updating
// groups exist first.
func (a *AppService) crmLoadEmailGroup(w http.ResponseWriter, r *http.Request, access *CRMAccess) (*db.CRMEmailGroup, bool) {
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such group", http.StatusNotFound)
		return nil, false
	}
	g, err := a.db.CRMEmailGroup(r.Context(), access.OrganizationId, id)
	if err != nil {
		a.crmEmailGroupFail(w, err)
		return nil, false
	}
	return g, true
}

func crmCountConsent(members []db.CRMEmailMember, consent map[string]db.CRMEmailConsentInfo) (mailable, excluded int) {
	for _, m := range members {
		if consent[m.Email].Consent == db.CRMConsentOK {
			mailable++
		} else {
			excluded++
		}
	}
	return mailable, excluded
}

// ListCRMEmailGroups is every group with how many will and won't receive mail.
func (a *AppService) ListCRMEmailGroups(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := a.db.CRMEnsureEmailGroups(ctx, access.OrganizationId); err != nil {
		a.crmFail(w, err)
		return
	}
	groups, err := a.db.CRMEmailGroups(ctx, access.OrganizationId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	members := make([][]db.CRMEmailMember, len(groups))
	all := []string{}
	for i, g := range groups {
		if members[i], err = a.db.CRMEmailGroupMembers(ctx, g); err != nil {
			a.crmFail(w, err)
			return
		}
		for _, m := range members[i] {
			all = append(all, m.Email)
		}
	}
	consent, err := a.db.CRMEmailConsent(ctx, access.OrganizationId, db.SortEmails(all))
	if err != nil {
		a.crmFail(w, err)
		return
	}
	out := make([]crmEmailGroupView, len(groups))
	for i, g := range groups {
		mailable, excluded := crmCountConsent(members[i], consent)
		out[i] = crmEmailGroupView{CRMEmailGroup: g, MemberCount: len(members[i]), MailableCount: mailable, ExcludedCount: excluded}
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out})
}

// GetCRMEmailGroup is one group with its counts.
func (a *AppService) GetCRMEmailGroup(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	ctx := r.Context()
	members, err := a.db.CRMEmailGroupMembers(ctx, g)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	emails := make([]string, len(members))
	for i, m := range members {
		emails[i] = m.Email
	}
	consent, err := a.db.CRMEmailConsent(ctx, access.OrganizationId, emails)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	mailable, excluded := crmCountConsent(members, consent)
	writeJSON(w, http.StatusOK, crmEmailGroupView{CRMEmailGroup: g, MemberCount: len(members), MailableCount: mailable, ExcludedCount: excluded})
}

// CreateCRMEmailGroup makes a group kept by hand.
func (a *AppService) CreateCRMEmailGroup(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !crmDecode(w, r, 8<<10, &req) {
		return
	}
	ctx := r.Context()
	if err := a.db.CRMEnsureEmailGroups(ctx, access.OrganizationId); err != nil {
		a.crmFail(w, err)
		return
	}
	id, err := a.db.CRMCreateEmailGroup(ctx, access.OrganizationId, access.ActorId, req.Name, req.Description)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	a.crmEmailAudit(ctx, access, "email_group.create", "email_group", id, map[string]string{"name": req.Name})
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// UpdateCRMEmailGroup renames a group kept by hand.
func (a *AppService) UpdateCRMEmailGroup(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !crmDecode(w, r, 8<<10, &req) {
		return
	}
	if err := a.db.CRMUpdateEmailGroup(r.Context(), access.OrganizationId, g.Id, req.Name, req.Description); err != nil {
		a.crmEmailGroupFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteCRMEmailGroup removes a group kept by hand.
func (a *AppService) DeleteCRMEmailGroup(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	if err := a.db.CRMDeleteEmailGroup(r.Context(), access.OrganizationId, g.Id); err != nil {
		a.crmEmailGroupFail(w, err)
		return
	}
	a.crmEmailAudit(r.Context(), access, "email_group.delete", "email_group", g.Id, map[string]string{"name": g.Name})
	w.WriteHeader(http.StatusNoContent)
}

// ListCRMEmailGroupMembers is one page of a group: who, whether they'll get
// mass email and why not, and the contact and account behind each address.
func (a *AppService) ListCRMEmailGroupMembers(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	ctx := r.Context()
	members, err := a.db.CRMEmailGroupMembers(ctx, g)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	emails := make([]string, len(members))
	for i, m := range members {
		emails[i] = m.Email
	}
	consent, err := a.db.CRMEmailConsent(ctx, access.OrganizationId, emails)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	filter := r.URL.Query().Get("filter")
	shown := []db.CRMEmailMember{}
	for _, m := range members {
		if q != "" && !strings.Contains(m.Email, q) && !strings.Contains(strings.ToLower(m.Name), q) {
			continue
		}
		ok := consent[m.Email].Consent == db.CRMConsentOK
		if filter == "mailable" && !ok || filter == "excluded" && ok {
			continue
		}
		shown = append(shown, m)
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	per, _ := strconv.Atoi(r.URL.Query().Get("per"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 200 {
		per = 50
	}
	start := (page - 1) * per
	end := start + per
	if start > len(shown) {
		start = len(shown)
	}
	if end > len(shown) {
		end = len(shown)
	}
	slice := shown[start:end]
	pageEmails := make([]string, len(slice))
	for i, m := range slice {
		pageEmails[i] = m.Email
	}
	contacts, err := a.db.CRMContactsForEmails(ctx, v, pageEmails)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	out := make([]crmEmailMemberView, len(slice))
	for i, m := range slice {
		info := consent[m.Email]
		view := crmEmailMemberView{Email: m.Email, Name: m.Name, Consent: info.Consent, ConsentNote: info.Note, Source: m.Source, AddedAt: m.AddedAt, AddedBy: m.AddedBy}
		if c, ok := contacts[m.Email]; ok {
			c := c
			view.Contact = &c
		}
		if info.UserId != "" {
			view.User = &struct {
				Id   string `json:"id"`
				Name string `json:"name"`
			}{info.UserId, info.UserName}
			if view.Name == "" {
				view.Name = info.UserName
			}
		}
		out[i] = view
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out, "total": len(shown), "page": page, "per": per})
}

// AddCRMEmailGroupMembers adds addresses, or CRM contacts (their first
// address), to a group kept by hand.
func (a *AppService) AddCRMEmailGroupMembers(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	var req struct {
		Members    []db.CRMEmailInput `json:"members"`
		ContactIds []int64            `json:"contact_ids"`
	}
	if !crmDecode(w, r, 4<<20, &req) {
		return
	}
	ctx := r.Context()
	members := req.Members
	for _, id := range req.ContactIds {
		name, emails, err := a.db.CRMContactEmailList(ctx, v, id)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		if len(emails) > 0 {
			members = append(members, db.CRMEmailInput{Email: emails[0], Name: name})
		}
	}
	added, already, invalid, err := a.db.CRMAddEmailGroupMembers(ctx, g, access.ActorId, "manual", members)
	if err != nil {
		a.crmEmailGroupFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "already": already, "invalid": invalid})
}

// RemoveCRMEmailGroupMembers takes addresses out of a group kept by hand.
func (a *AppService) RemoveCRMEmailGroupMembers(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	var req struct {
		Emails []string `json:"emails"`
	}
	if !crmDecode(w, r, 4<<20, &req) {
		return
	}
	removed, err := a.db.CRMRemoveEmailGroupMembers(r.Context(), g, req.Emails)
	if err != nil {
		a.crmEmailGroupFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": removed})
}

// ── CSV ──────────────────────────────────────────────────────────────────────

const (
	crmEmailCSVMaxBytes = 5 << 20
	crmEmailCSVMaxRows  = 20000
)

// crmEmailCSV reads a CSV sent as text: a header row and the rows under it.
func crmEmailCSV(raw string) ([]string, [][]string, error) {
	data := bytes.TrimPrefix([]byte(raw), []byte("\xEF\xBB\xBF"))
	if len(data) == 0 {
		return nil, nil, fmt.Errorf("the file is empty")
	}
	if len(data) > crmEmailCSVMaxBytes {
		return nil, nil, fmt.Errorf("the file is larger than 5 MB")
	}
	if !utf8.Valid(data) {
		return nil, nil, fmt.Errorf("save the file as UTF-8 CSV and try again")
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("that isn't a CSV file this can read: %w", err)
	}
	if len(records) == 0 {
		return nil, nil, fmt.Errorf("the file is empty")
	}
	if len(records)-1 > crmEmailCSVMaxRows {
		return nil, nil, fmt.Errorf("import at most %d rows at a time", crmEmailCSVMaxRows)
	}
	headers := records[0]
	for i, h := range headers {
		headers[i] = strings.TrimSpace(h)
	}
	return headers, records[1:], nil
}

func crmColumn(headers []string, name string) int {
	if name == "" {
		return -1
	}
	for i, h := range headers {
		if strings.EqualFold(h, name) {
			return i
		}
	}
	return -1
}

func crmRowCell(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

// crmGuessEmailColumns picks the columns that look like the address and the
// name, by header first and then by what's in them.
func crmGuessEmailColumns(headers []string, rows [][]string) (email, name, first, last string) {
	for _, h := range headers {
		l := strings.ToLower(h)
		switch {
		case email == "" && strings.Contains(l, "mail"):
			email = h
		case name == "" && (l == "name" || l == "full name" || l == "full_name" || l == "contact" || l == "display name"):
			name = h
		case first == "" && (strings.Contains(l, "first") || l == "given name"):
			first = h
		case last == "" && (strings.Contains(l, "last") || strings.Contains(l, "surname") || l == "family name"):
			last = h
		}
	}
	if email == "" {
		// The column whose cells are mostly addresses.
		best, bestHits := -1, 0
		for i := range headers {
			hits := 0
			for j, row := range rows {
				if j >= 20 {
					break
				}
				if db.CRMNormalizeEmail(crmRowCell(row, i)) != "" {
					hits++
				}
			}
			if hits > bestHits {
				best, bestHits = i, hits
			}
		}
		if best >= 0 {
			email = headers[best]
		}
	}
	if name != "" {
		first, last = "", ""
	}
	return email, name, first, last
}

// PreviewCRMEmailGroupImport reads a CSV and guesses its columns.
func (a *AppService) PreviewCRMEmailGroupImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CSV string `json:"csv"`
	}
	if !crmDecode(w, r, crmEmailCSVMaxBytes+(1<<20), &req) {
		return
	}
	headers, rows, err := crmEmailCSV(req.CSV)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "field": "csv"})
		return
	}
	email, name, first, last := crmGuessEmailColumns(headers, rows)
	sample := rows
	if len(sample) > 5 {
		sample = sample[:5]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"headers": headers, "sample": sample, "rows": len(rows),
		"email_column": email, "name_column": name, "first_name_column": first, "last_name_column": last,
	})
}

// ImportCRMEmailGroup adds a CSV's addresses to a group kept by hand. A name
// column, when chosen, wins over first and last name columns.
func (a *AppService) ImportCRMEmailGroup(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	var req struct {
		CSV             string `json:"csv"`
		EmailColumn     string `json:"email_column"`
		NameColumn      string `json:"name_column"`
		FirstNameColumn string `json:"first_name_column"`
		LastNameColumn  string `json:"last_name_column"`
	}
	if !crmDecode(w, r, crmEmailCSVMaxBytes+(1<<20), &req) {
		return
	}
	headers, rows, err := crmEmailCSV(req.CSV)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "field": "csv"})
		return
	}
	emailAt := crmColumn(headers, req.EmailColumn)
	if emailAt < 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "choose the column with the email addresses", "field": "email_column"})
		return
	}
	nameAt, firstAt, lastAt := crmColumn(headers, req.NameColumn), crmColumn(headers, req.FirstNameColumn), crmColumn(headers, req.LastNameColumn)
	members := make([]db.CRMEmailInput, 0, len(rows))
	for _, row := range rows {
		name := crmRowCell(row, nameAt)
		if nameAt < 0 {
			name = strings.TrimSpace(crmRowCell(row, firstAt) + " " + crmRowCell(row, lastAt))
		}
		if crmRowCell(row, emailAt) == "" && name == "" {
			continue
		}
		members = append(members, db.CRMEmailInput{Email: crmRowCell(row, emailAt), Name: name})
	}
	added, already, invalid, err := a.db.CRMAddEmailGroupMembers(r.Context(), g, access.ActorId, "import", members)
	if err != nil {
		a.crmEmailGroupFail(w, err)
		return
	}
	a.crmEmailAudit(r.Context(), access, "email_group.import", "email_group", g.Id, map[string]int{"rows": len(rows), "added": added})
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "already": already, "invalid": invalid, "rows": len(rows)})
}

// ExportCRMEmailGroup downloads a group as CSV, with whether each address
// receives mass email.
func (a *AppService) ExportCRMEmailGroup(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	g, ok := a.crmLoadEmailGroup(w, r, access)
	if !ok {
		return
	}
	ctx := r.Context()
	members, err := a.db.CRMEmailGroupMembers(ctx, g)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	emails := make([]string, len(members))
	for i, m := range members {
		emails[i] = m.Email
	}
	consent, err := a.db.CRMEmailConsent(ctx, access.OrganizationId, emails)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	var buf bytes.Buffer
	out := csv.NewWriter(&buf)
	_ = out.Write([]string{"email", "name", "receives_mass_email", "reason"})
	for _, m := range members {
		info := consent[m.Email]
		receives := "yes"
		if info.Consent != db.CRMConsentOK {
			receives = "no"
		}
		_ = out.Write([]string{crmCell(m.Email), crmCell(m.Name), receives, crmCell(info.Note)})
	}
	out.Flush()
	a.crmEmailAudit(ctx, access, "email_group.export", "email_group", g.Id, map[string]int{"rows": len(members)})
	filename := strings.Map(func(c rune) rune {
		if c == '"' || c == '\\' || c == '/' || c < 32 {
			return '_'
		}
		return c
	}, g.Name)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, filename))
	_, _ = w.Write(buf.Bytes())
}

// ── A contact's groups ───────────────────────────────────────────────────────

// GetCRMContactEmailGroups is the groups a contact's addresses are in, and
// whether each address receives mass email.
func (a *AppService) GetCRMContactEmailGroups(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such contact", http.StatusNotFound)
		return
	}
	ctx := r.Context()
	_, raw, err := a.db.CRMContactEmailList(ctx, v, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	emails := []string{}
	for _, e := range raw {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			emails = append(emails, e)
		}
	}
	if err := a.db.CRMEnsureEmailGroups(ctx, access.OrganizationId); err != nil {
		a.crmFail(w, err)
		return
	}
	groups, err := a.db.CRMEmailGroups(ctx, access.OrganizationId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	in, err := a.db.CRMEmailGroupsWith(ctx, access.OrganizationId, emails)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	consent, err := a.db.CRMEmailConsent(ctx, access.OrganizationId, emails)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	type groupOut struct {
		Id        int64    `json:"id"`
		Name      string   `json:"name"`
		Kind      string   `json:"kind"`
		SystemKey string   `json:"system_key,omitempty"`
		Emails    []string `json:"emails"`
		CanRemove bool     `json:"can_remove"`
	}
	outGroups := []groupOut{}
	for _, g := range groups {
		found, ok := in[g.Id]
		if !ok {
			continue
		}
		outGroups = append(outGroups, groupOut{Id: g.Id, Name: g.Name, Kind: g.Kind, SystemKey: g.SystemKey, Emails: found,
			CanRemove: g.SystemKey == "" && access.Permissions.Edit})
	}
	type addressOut struct {
		Email       string `json:"email"`
		Consent     string `json:"consent"`
		ConsentNote string `json:"consent_note"`
	}
	addresses := []addressOut{}
	for _, e := range emails {
		info := consent[e]
		addresses = append(addresses, addressOut{Email: e, Consent: info.Consent, ConsentNote: info.Note})
	}
	sort.SliceStable(outGroups, func(i, j int) bool { return outGroups[i].Kind == "system" && outGroups[j].Kind != "system" })
	writeJSON(w, http.StatusOK, map[string]any{"groups": outGroups, "addresses": addresses})
}

// crmEmailAudit records an action on email groups or mass email.
func (a *AppService) crmEmailAudit(ctx context.Context, access *CRMAccess, action, kind string, id int64, detail any) {
	if err := a.db.InsertCRMAudit(ctx, db.CRMAuditEntry{
		OrganizationId: access.OrganizationId, ActorId: access.ActorId, Via: access.Via,
		Action: action, SubjectKind: kind, SubjectId: strconv.FormatInt(id, 10), Detail: detail,
	}); err != nil {
		a.logger.Logf("crm: writing audit for %s: %s", action, err)
	}
}
