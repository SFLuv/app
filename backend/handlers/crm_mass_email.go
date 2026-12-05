package handlers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/utils"
	"github.com/go-chi/chi/v5"
)

// Mass email: one email to every address in some email groups, sent through
// Mailgun from SFLuv's no_reply address. Drafts until scheduled; sending is
// scheduling, even for a few seconds from now. See db/crm_mass_email.go.

type crmMassEmailView struct {
	*db.CRMMassEmail
	FromEmail string `json:"from_email"`
	FromName  string `json:"from_name"`
}

func (a *AppService) crmMassEmailFail(w http.ResponseWriter, err error) {
	if errors.Is(err, db.ErrCRMMassEmailLocked) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	a.crmFail(w, err)
}

func (a *AppService) crmLoadMassEmail(w http.ResponseWriter, r *http.Request, access *CRMAccess) (*db.CRMMassEmail, bool) {
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such email", http.StatusNotFound)
		return nil, false
	}
	m, err := a.db.CRMGetMassEmail(r.Context(), access.OrganizationId, id)
	if err != nil {
		a.crmFail(w, err)
		return nil, false
	}
	return m, true
}

func crmMassEmailOut(m *db.CRMMassEmail) crmMassEmailView {
	from, name := utils.MassEmailFrom()
	return crmMassEmailView{CRMMassEmail: m, FromEmail: from, FromName: name}
}

// ListCRMMassEmails is every mass email, briefly.
func (a *AppService) ListCRMMassEmails(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	list, err := a.db.CRMListMassEmails(ctx, access.OrganizationId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	groups, err := a.db.CRMEmailGroups(ctx, access.OrganizationId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	names := map[int64]string{}
	for _, g := range groups {
		names[g.Id] = g.Name
	}
	type groupRef struct {
		Id   int64  `json:"id"`
		Name string `json:"name"`
	}
	type summary struct {
		Id          int64                 `json:"id"`
		Subject     string                `json:"subject"`
		Status      string                `json:"status"`
		ScheduledAt *time.Time            `json:"scheduled_at,omitempty"`
		FinishedAt  *time.Time            `json:"finished_at,omitempty"`
		Groups      []groupRef            `json:"groups"`
		Counts      db.CRMMassEmailCounts `json:"counts"`
		UpdatedAt   time.Time             `json:"updated_at"`
		UpdatedBy   any                   `json:"updated_by,omitempty"`
	}
	out := make([]summary, 0, len(list))
	for _, m := range list {
		s := summary{Id: m.Id, Subject: m.Subject, Status: m.Status, ScheduledAt: m.ScheduledAt, FinishedAt: m.FinishedAt,
			Groups: []groupRef{}, Counts: m.Counts, UpdatedAt: m.UpdatedAt}
		if m.UpdatedBy != nil {
			s.UpdatedBy = m.UpdatedBy
		}
		for _, id := range m.GroupIds {
			if name, ok := names[id]; ok {
				s.Groups = append(s.Groups, groupRef{id, name})
			}
		}
		out = append(out, s)
	}
	writeJSON(w, http.StatusOK, map[string]any{"emails": out})
}

// GetCRMMassEmail is one mass email in full.
func (a *AppService) GetCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	m, ok := a.crmLoadMassEmail(w, r, access)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, crmMassEmailOut(m))
}

// crmDefaultMassEmailBlocks is where a new email starts.
var crmDefaultMassEmailBlocks = json.RawMessage(`[{"type":"heading","text":"A headline for your email"},{"type":"text","text":"Hi {{first_name | there}},\n\nWrite your message here."}]`)

// CreateCRMMassEmail saves a new draft.
func (a *AppService) CreateCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var d db.CRMMassEmailDraft
	if !crmDecode(w, r, 4<<20, &d) {
		return
	}
	if len(d.Blocks) == 0 || string(d.Blocks) == "null" || string(d.Blocks) == "[]" {
		d.Blocks = crmDefaultMassEmailBlocks
	}
	id, err := a.db.CRMCreateMassEmail(r.Context(), access.OrganizationId, access.ActorId, d)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	a.crmEmailAudit(r.Context(), access, "mass_email.create", "mass_email", id, nil)
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// UpdateCRMMassEmail saves changes to a draft or a scheduled email.
func (a *AppService) UpdateCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such email", http.StatusNotFound)
		return
	}
	var d db.CRMMassEmailDraft
	if !crmDecode(w, r, 4<<20, &d) {
		return
	}
	ctx := r.Context()
	if err := a.db.CRMUpdateMassEmail(ctx, access.OrganizationId, id, access.ActorId, d); err != nil {
		a.crmMassEmailFail(w, err)
		return
	}
	m, err := a.db.CRMGetMassEmail(ctx, access.OrganizationId, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, crmMassEmailOut(m))
}

// DeleteCRMMassEmail removes one that isn't sending.
func (a *AppService) DeleteCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such email", http.StatusNotFound)
		return
	}
	if err := a.db.CRMDeleteMassEmail(r.Context(), access.OrganizationId, id, access.ActorId); err != nil {
		a.crmMassEmailFail(w, err)
		return
	}
	a.crmEmailAudit(r.Context(), access, "mass_email.delete", "mass_email", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

// DuplicateCRMMassEmail starts a new draft from any email.
func (a *AppService) DuplicateCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	m, ok := a.crmLoadMassEmail(w, r, access)
	if !ok {
		return
	}
	subject := m.Subject
	if subject != "" && !strings.HasPrefix(subject, "Copy of ") {
		subject = "Copy of " + subject
	}
	id, err := a.db.CRMCreateMassEmail(r.Context(), access.OrganizationId, access.ActorId, db.CRMMassEmailDraft{
		Subject: subject, Preheader: m.Preheader, Headline: m.Headline, Blocks: m.Blocks,
		GroupIds: m.GroupIds, ExcludeGroupIds: m.ExcludeGroupIds, ReplyTo: m.ReplyTo,
	})
	if err != nil {
		a.crmFail(w, err)
		return
	}
	a.crmEmailAudit(r.Context(), access, "mass_email.duplicate", "mass_email", id, map[string]int64{"from": m.Id})
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// ScheduleCRMMassEmail sets an email to go out. It has to be complete and have
// someone to go to. A time just past (a slow clock, or "send now") means now.
func (a *AppService) ScheduleCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	m, ok := a.crmLoadMassEmail(w, r, access)
	if !ok {
		return
	}
	var req struct {
		At time.Time `json:"at"`
	}
	if !crmDecode(w, r, 1<<10, &req) {
		return
	}
	invalid := func(field, msg string) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": msg, "field": field})
	}
	now := time.Now()
	switch {
	case req.At.IsZero():
		invalid("at", "choose when to send it")
		return
	case req.At.Before(now.Add(-10 * time.Minute)):
		invalid("at", "that time has passed; choose one from now on")
		return
	case req.At.After(now.AddDate(1, 0, 0)):
		invalid("at", "schedule it within the next year")
		return
	}
	if req.At.Before(now) {
		req.At = now
	}
	if strings.TrimSpace(m.Subject) == "" {
		invalid("subject", "give the email a subject before sending it")
		return
	}
	blocks, err := parseMassEmailBlocks(m.Blocks)
	if err != nil || len(blocks) == 0 {
		invalid("blocks", "the email has no content yet")
		return
	}
	if len(m.GroupIds) == 0 {
		invalid("group_ids", "choose at least one email group to send it to")
		return
	}
	audience, _, err := a.crmMassEmailAudience(r.Context(), access.OrganizationId, m.GroupIds, m.ExcludeGroupIds)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	if audience.Mailable == 0 {
		invalid("group_ids", "nobody in those groups can receive it")
		return
	}
	if err := a.db.CRMScheduleMassEmail(r.Context(), access.OrganizationId, m.Id, access.ActorId, req.At); err != nil {
		a.crmMassEmailFail(w, err)
		return
	}
	a.crmEmailAudit(r.Context(), access, "mass_email.schedule", "mass_email", m.Id, map[string]any{"at": req.At, "recipients": audience.Mailable})
	m, err = a.db.CRMGetMassEmail(r.Context(), access.OrganizationId, m.Id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, crmMassEmailOut(m))
}

// UnscheduleCRMMassEmail puts a scheduled email back to a draft.
func (a *AppService) UnscheduleCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such email", http.StatusNotFound)
		return
	}
	if err := a.db.CRMUnscheduleMassEmail(r.Context(), access.OrganizationId, id, access.ActorId); err != nil {
		a.crmMassEmailFail(w, err)
		return
	}
	a.crmEmailAudit(r.Context(), access, "mass_email.unschedule", "mass_email", id, nil)
	m, err := a.db.CRMGetMassEmail(r.Context(), access.OrganizationId, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, crmMassEmailOut(m))
}

// testUnsubscribeToken marks the unsubscribe link in a test email: following
// it changes nothing.
const testUnsubscribeToken = "test"

// SendCRMMassEmailTest sends the email to one SFLuv team member exactly as it
// will go out, apart from "TEST: " before the subject.
func (a *AppService) SendCRMMassEmailTest(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	m, ok := a.crmLoadMassEmail(w, r, access)
	if !ok {
		return
	}
	var req struct {
		UserId string `json:"user_id"`
	}
	if !crmDecode(w, r, 1<<10, &req) {
		return
	}
	ctx := r.Context()
	team, err := a.db.CRMHouseTeam(ctx, access.OrganizationId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	var to *struct{ email, name string }
	for _, p := range team {
		if p.Id == req.UserId {
			to = &struct{ email, name string }{p.Email, p.Name}
		}
	}
	if to == nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "send tests to a member of the SFLuv organization", "field": "user_id"})
		return
	}
	if strings.TrimSpace(m.Subject) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "give the email a subject first", "field": "subject"})
		return
	}
	blocks, err := parseMassEmailBlocks(m.Blocks)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	sender := utils.NewEmailSender()
	if sender == nil {
		http.Error(w, "email isn't set up on this server", http.StatusServiceUnavailable)
		return
	}
	name := to.name
	if name == to.email {
		name = ""
	}
	if err := a.crmSendMassCopy(ctx, sender, m, blocks, to.email, name, testUnsubscribeToken, true); err != nil {
		a.logger.Logf("crm: test send of mass email %d to %s: %s", m.Id, to.email, err)
		http.Error(w, "the test couldn't be sent: "+err.Error(), http.StatusBadGateway)
		return
	}
	a.crmEmailAudit(ctx, access, "mass_email.test", "mass_email", m.Id, map[string]string{"to": to.email})
	writeJSON(w, http.StatusOK, map[string]string{"sent_to": to.email})
}

// crmMassUnsubscribeURL is the link in one person's copy.
func crmMassUnsubscribeURL(token string) string {
	return publicURL("/mail/unsubscribe?t=" + token)
}

// crmSendMassCopy renders and sends one copy, with the unsubscribe headers
// mail providers expect of bulk mail (RFC 8058 one-click).
func (a *AppService) crmSendMassCopy(ctx context.Context, sender *utils.EmailSender, m *db.CRMMassEmail, blocks []massEmailBlock, email, name, token string, test bool) error {
	unsubscribe := crmMassUnsubscribeURL(token)
	rendered := renderMassEmail(m.Subject, m.Preheader, m.Headline, blocks, massEmailPersonOf(email, name), unsubscribe)
	subject := rendered.Subject
	if test {
		subject = "TEST: " + subject
	}
	from, fromName := utils.MassEmailFrom()
	_, err := sender.SendMass(ctx, utils.MassMessage{
		To: email, ToName: name, Subject: subject, HTML: rendered.HTML, Text: rendered.Text,
		FromEmail: from, FromName: fromName, ReplyTo: m.ReplyTo,
		Headers: map[string]string{
			"List-Unsubscribe":      "<" + unsubscribe + ">",
			"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		},
		Tags: []string{"mass-email"},
	})
	return err
}

// PreviewCRMMassEmail renders an unsaved draft, as the viewer would get it.
func (a *AppService) PreviewCRMMassEmail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var d db.CRMMassEmailDraft
	if !crmDecode(w, r, 4<<20, &d) {
		return
	}
	blocks, err := parseMassEmailBlocks(d.Blocks)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "field": "blocks"})
		return
	}
	me := a.crmSamplePerson(r.Context(), access)
	rendered := renderMassEmail(d.Subject, d.Preheader, d.Headline, blocks, me, crmMassUnsubscribeURL(testUnsubscribeToken))
	writeJSON(w, http.StatusOK, map[string]string{"html": rendered.HTML, "subject": rendered.Subject})
}

// GetCRMMassEmailHTML is a saved email as the viewer would get it, as a page,
// for previews and thumbnails. Served as a download-proof document: no
// scripts run in it, whatever it holds.
func (a *AppService) GetCRMMassEmailHTML(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	m, ok := a.crmLoadMassEmail(w, r, access)
	if !ok {
		return
	}
	blocks, err := parseMassEmailBlocks(m.Blocks)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	rendered := renderMassEmail(m.Subject, m.Preheader, m.Headline, blocks, a.crmSamplePerson(r.Context(), access), crmMassUnsubscribeURL(testUnsubscribeToken))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src * data:; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, rendered.HTML)
}

// crmSamplePerson fills merge fields in a preview with the viewer.
func (a *AppService) crmSamplePerson(ctx context.Context, access *CRMAccess) massEmailPerson {
	p, err := a.db.CRMPerson(ctx, access.ActorId)
	if err != nil || p.Email == "" {
		return massEmailPersonOf("you@example.com", "Alex Rivera")
	}
	name := p.Name
	if name == p.Email {
		name = ""
	}
	return massEmailPersonOf(p.Email, name)
}

// crmAudience is who an email would reach.
type crmAudience struct {
	Total        int `json:"total"`
	Mailable     int `json:"mailable"`
	Declined     int `json:"declined"`
	Unsubscribed int `json:"unsubscribed"`
	Invalid      int `json:"invalid"`
	Groups       []struct {
		Id    int64  `json:"id"`
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"groups"`
}

// crmMassEmailAudience reads the groups now: everyone in the groups sent to,
// less everyone in the groups left out, each with what sending would do.
func (a *AppService) crmMassEmailAudience(ctx context.Context, orgId int64, include, exclude []int64) (crmAudience, []db.CRMMassEmailRecipient, error) {
	out := crmAudience{}
	out.Groups = []struct {
		Id    int64  `json:"id"`
		Name  string `json:"name"`
		Count int    `json:"count"`
	}{}
	names := map[string]string{}
	order := []string{}
	for _, id := range include {
		g, err := a.db.CRMEmailGroup(ctx, orgId, id)
		if errors.Is(err, db.ErrCRMNotFound) {
			continue
		}
		if err != nil {
			return out, nil, err
		}
		members, err := a.db.CRMEmailGroupMembers(ctx, g)
		if err != nil {
			return out, nil, err
		}
		out.Groups = append(out.Groups, struct {
			Id    int64  `json:"id"`
			Name  string `json:"name"`
			Count int    `json:"count"`
		}{g.Id, g.Name, len(members)})
		for _, m := range members {
			if existing, seen := names[m.Email]; !seen {
				names[m.Email] = m.Name
				order = append(order, m.Email)
			} else if existing == "" && m.Name != "" {
				names[m.Email] = m.Name
			}
		}
	}
	for _, id := range exclude {
		g, err := a.db.CRMEmailGroup(ctx, orgId, id)
		if errors.Is(err, db.ErrCRMNotFound) {
			continue
		}
		if err != nil {
			return out, nil, err
		}
		members, err := a.db.CRMEmailGroupMembers(ctx, g)
		if err != nil {
			return out, nil, err
		}
		for _, m := range members {
			delete(names, m.Email)
		}
	}
	kept := []string{}
	for _, e := range order {
		if _, ok := names[e]; ok {
			kept = append(kept, e)
		}
	}
	consent, err := a.db.CRMEmailConsent(ctx, orgId, kept)
	if err != nil {
		return out, nil, err
	}
	rows := make([]db.CRMMassEmailRecipient, 0, len(kept))
	for _, e := range kept {
		status := "queued"
		switch consent[e].Consent {
		case db.CRMConsentOK:
			out.Mailable++
		case db.CRMConsentDeclined:
			out.Declined++
			status = "skipped_declined"
		case db.CRMConsentUnsubscribed:
			out.Unsubscribed++
			status = "skipped_unsubscribed"
		default:
			out.Invalid++
			status = "skipped_invalid"
		}
		name := names[e]
		if name == "" {
			name = consent[e].UserName
			if name == e {
				name = ""
			}
		}
		rows = append(rows, db.CRMMassEmailRecipient{Email: e, Name: name, Status: status})
	}
	out.Total = len(kept)
	return out, rows, nil
}

// CRMMassEmailAudience counts who a choice of groups would reach, unsaved.
func (a *AppService) CRMMassEmailAudience(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var req struct {
		GroupIds        []int64 `json:"group_ids"`
		ExcludeGroupIds []int64 `json:"exclude_group_ids"`
	}
	if !crmDecode(w, r, 64<<10, &req) {
		return
	}
	audience, _, err := a.crmMassEmailAudience(r.Context(), access.OrganizationId, req.GroupIds, req.ExcludeGroupIds)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, audience)
}

// ListCRMMassEmailRecipients is one page of who an email went to and how.
func (a *AppService) ListCRMMassEmailRecipients(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	m, ok := a.crmLoadMassEmail(w, r, access)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	per := 50
	list, total, err := a.db.CRMMassEmailRecipients(r.Context(), m.Id, r.URL.Query().Get("status"), page, per)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recipients": list, "total": total, "page": page, "per": per})
}

// ListCRMMassEmailTestRecipients is who a test can go to: the SFLuv team.
func (a *AppService) ListCRMMassEmailTestRecipients(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	team, err := a.db.CRMHouseTeam(r.Context(), access.OrganizationId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	type person struct {
		UserId string `json:"user_id"`
		Name   string `json:"name"`
		Email  string `json:"email"`
	}
	out := make([]person, 0, len(team))
	for _, p := range team {
		out = append(out, person{p.Id, p.Name, p.Email})
	}
	writeJSON(w, http.StatusOK, out)
}

// UploadCRMEmailImage stores an image for a mass email. The bytes decide what
// it is, not the name, since it's served to anyone.
func (a *AppService) UploadCRMEmailImage(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(maxEventPhotoBytes); err != nil {
		http.Error(w, "that upload couldn't be read", http.StatusBadRequest)
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("image")
	if err != nil {
		http.Error(w, "choose an image", http.StatusBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxEventPhotoBytes+1))
	if err != nil || len(data) == 0 {
		http.Error(w, "the image is empty", http.StatusBadRequest)
		return
	}
	if len(data) > maxEventPhotoBytes {
		http.Error(w, fmt.Sprintf("images can be at most %d MB", maxEventPhotoBytes>>20), http.StatusRequestEntityTooLarge)
		return
	}
	contentType := resolvePartnerLogoContentType(data, header.Filename)
	if contentType == "" || contentType == "image/svg+xml" {
		// SVG is left out: most email clients don't show it.
		http.Error(w, "use a PNG, JPEG, GIF or WebP image", http.StatusBadRequest)
		return
	}
	id, err := a.db.CRMAddEmailImage(r.Context(), access.OrganizationId, access.ActorId, data, contentType)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id, "url": publicURL("/crm/email-images/" + id)})
}

// GetCRMEmailImage serves an image in a mass email. Public by necessity: an
// email client can't sign in. Ids are random.
func (a *AppService) GetCRMEmailImage(w http.ResponseWriter, r *http.Request) {
	data, contentType, err := a.db.CRMEmailImage(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, db.ErrCRMNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		a.logger.Logf("crm: reading email image: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// ── Sending ──────────────────────────────────────────────────────────────────

// crmRunMassEmails sends every mass email whose time has come, one at a time,
// and resumes any a restart cut short. Called on the leader's ticker.
func (a *AppService) crmRunMassEmails(ctx context.Context) {
	for ctx.Err() == nil {
		m, err := a.db.CRMClaimDueMassEmail(ctx)
		if err != nil {
			a.logger.Logf("crm: claiming due mass email: %s", err)
			return
		}
		if m == nil {
			return
		}
		a.crmSendMassEmail(ctx, m)
	}
}

// crmSendMassEmail sends one mass email to everyone still queued for it. The
// groups are read only the first time, so a resumed send goes to exactly the
// people it was going to.
func (a *AppService) crmSendMassEmail(ctx context.Context, m *db.CRMMassEmail) {
	fail := func(msg string) {
		a.logger.Logf("crm: mass email %d failed: %s", m.Id, msg)
		if err := a.db.CRMFinishMassEmail(ctx, m.Id, "failed", msg); err != nil {
			a.logger.Logf("crm: marking mass email %d failed: %s", m.Id, err)
		}
	}
	blocks, err := parseMassEmailBlocks(m.Blocks)
	if err != nil {
		fail(err.Error())
		return
	}
	taken, err := a.db.CRMRecipientsTaken(ctx, m.Id)
	if err != nil {
		a.logger.Logf("crm: mass email %d: %s", m.Id, err)
		return
	}
	if !taken {
		_, rows, err := a.crmMassEmailAudience(ctx, m.OrganizationId, m.GroupIds, m.ExcludeGroupIds)
		if err != nil {
			a.logger.Logf("crm: reading mass email %d's groups: %s", m.Id, err)
			return // tried again on the next tick
		}
		if len(rows) == 0 {
			fail("its groups were empty when it was time to send")
			return
		}
		if err := a.db.CRMTakeRecipients(ctx, m.Id, rows); err != nil {
			a.logger.Logf("crm: recording mass email %d's recipients: %s", m.Id, err)
			return
		}
	}
	sender := utils.NewEmailSender()
	if sender == nil {
		fail("email isn't set up on this server (Mailgun)")
		return
	}
	testMode := utils.NotificationTestModeEnabled()
	wroteSample := false
	lastError := ""
	for ctx.Err() == nil {
		batch, err := a.db.CRMQueuedRecipients(ctx, m.Id, 40)
		if err != nil {
			a.logger.Logf("crm: mass email %d: %s", m.Id, err)
			return
		}
		if len(batch) == 0 {
			break
		}
		if testMode {
			// A local stack writes one copy to disk, not one per person, and
			// marks the rest as sent: nothing reaches anyone either way.
			for _, r := range batch {
				if !wroteSample {
					if err := a.crmSendMassCopy(ctx, sender, m, blocks, r.Email, r.Name, r.UnsubscribeToken, false); err != nil {
						a.logger.Logf("crm: writing a test copy of mass email %d: %s", m.Id, err)
					}
					wroteSample = true
				}
				_ = a.db.CRMMarkRecipient(ctx, m.Id, r.Email, "sent", "test-mode", "", false)
			}
			continue
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		sem := make(chan struct{}, 4)
		for _, r := range batch {
			wg.Add(1)
			go func(r db.CRMMassEmailRecipient) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				err := a.crmSendMassCopy(ctx, sender, m, blocks, r.Email, r.Name, r.UnsubscribeToken, false)
				if err == nil {
					_ = a.db.CRMMarkRecipient(ctx, m.Id, r.Email, "sent", "", "", false)
					return
				}
				mu.Lock()
				lastError = err.Error()
				mu.Unlock()
				_ = a.db.CRMMarkRecipient(ctx, m.Id, r.Email, "failed", "", err.Error(), utils.MassSendRetryable(err))
			}(r)
		}
		wg.Wait()
	}
	if ctx.Err() != nil {
		return // the server is stopping; the next leader picks it up
	}
	done, err := a.db.CRMGetMassEmail(ctx, m.OrganizationId, m.Id)
	if err != nil {
		a.logger.Logf("crm: mass email %d: %s", m.Id, err)
		return
	}
	if done.Counts.Sent == 0 && done.Counts.Failed > 0 {
		fail("no copy could be sent: " + lastError)
		return
	}
	if err := a.db.CRMFinishMassEmail(ctx, m.Id, "sent", lastError); err != nil {
		a.logger.Logf("crm: finishing mass email %d: %s", m.Id, err)
	}
	if err := a.db.InsertCRMAudit(ctx, db.CRMAuditEntry{
		OrganizationId: m.OrganizationId, Action: "mass_email.sent", SubjectKind: "mass_email", SubjectId: strconv.FormatInt(m.Id, 10),
		Detail: done.Counts,
	}); err != nil {
		a.logger.Logf("crm: writing audit for mass email %d: %s", m.Id, err)
	}
}

// ── Unsubscribing ────────────────────────────────────────────────────────────

// CRMUnsubscribe is the unsubscribe link in every mass email, unique to each
// recipient's copy, and one click either way:
//
//   - A mail provider's own Unsubscribe button (Gmail, Yahoo, Apple Mail) POSTs
//     to it with List-Unsubscribe=One-Click (RFC 8058), and that unsubscribes
//     at once.
//   - The footer link opens a page that unsubscribes as soon as it loads in a
//     browser: a script on it posts the form. Mail security scanners fetch
//     every link in an email, but they don't run the page's script, so they
//     can't unsubscribe anyone by looking. With scripts off the page shows the
//     button instead.
//
// Unsubscribing stops all SFLuv mass email to the address, turns off the
// account's email opt-in and ends a volunteer-list subscription
// (CRMSuppressEmail), so the address leaves the automatic lists by itself.
func (a *AppService) CRMUnsubscribe(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("t"))
	if token == "" && r.Method == http.MethodPost {
		_ = r.ParseForm()
		token = strings.TrimSpace(r.PostFormValue("t"))
	}
	page := func(status int, title, body string, form, auto bool) {
		writeUnsubscribePage(w, status, title, body, token, form, auto)
	}
	if token == testUnsubscribeToken {
		page(http.StatusOK, "This was a test email", "The unsubscribe link in a test email doesn't change anything. In the real email, this is where people unsubscribe.", false, false)
		return
	}
	ctx := r.Context()
	orgId, massEmailId, email, err := a.db.CRMRecipientByToken(ctx, token)
	if err != nil {
		if !errors.Is(err, db.ErrCRMNotFound) {
			a.logger.Logf("crm: unsubscribe lookup: %s", err)
		}
		page(http.StatusNotFound, "This link doesn't work any more", "It may have been copied incompletely. Reply to any SFLuv email, or write to "+utils.EscapeEmailHTML(utils.SupportInboxEmail())+", and we'll take you off our lists.", false, false)
		return
	}
	masked := crmMaskEmail(email)
	if r.Method == http.MethodPost {
		if err := a.db.CRMSuppressEmail(ctx, orgId, email, "unsubscribed", massEmailId); err != nil {
			a.logger.Logf("crm: unsubscribing from mass email %d: %s", massEmailId, err)
			page(http.StatusInternalServerError, "That didn't work", "Something went wrong on our side. Try again in a moment.", true, false)
			return
		}
		_ = a.db.InsertCRMAudit(ctx, db.CRMAuditEntry{OrganizationId: orgId, Action: "mass_email.unsubscribe", SubjectKind: "mass_email", SubjectId: strconv.FormatInt(massEmailId, 10)})
		page(http.StatusOK, "You're unsubscribed", utils.EscapeEmailHTML(masked)+" won't get SFLuv mass email any more. Messages about your own account, like receipts, may still arrive.", false, false)
		return
	}
	if already, err := a.db.CRMEmailSuppressed(ctx, orgId, email); err == nil && already {
		page(http.StatusOK, "You're already unsubscribed", utils.EscapeEmailHTML(masked)+" doesn't get SFLuv mass email.", false, false)
		return
	}
	page(http.StatusOK, "Unsubscribing…", "Taking "+utils.EscapeEmailHTML(masked)+" off SFLuv mass email.", true, true)
}

// writeUnsubscribePage is the unsubscribe link's page. form adds the
// Unsubscribe button; auto also posts it as soon as the page loads, through a
// script allowed by a nonce, which a browser runs and a link scanner doesn't.
func writeUnsubscribePage(w http.ResponseWriter, status int, title, body, token string, form, auto bool) {
	scriptSrc, script := "", ""
	if form && auto {
		nonce := make([]byte, 16)
		if _, err := rand.Read(nonce); err == nil {
			n := base64.StdEncoding.EncodeToString(nonce)
			scriptSrc = "; script-src 'nonce-" + n + "'"
			script = `<script nonce="` + n + `">document.getElementById("unsubscribe").submit();</script>`
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src https:; form-action 'self'"+scriptSrc)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	button := ""
	if form {
		button = `<form id="unsubscribe" method="post"><input type="hidden" name="t" value="` + utils.EscapeEmailHTML(token) + `" />` +
			`<button type="submit" style="margin-top:20px; padding:12px 22px; border:0; border-radius:10px; background:#eb6c6c; color:#fff; font-size:15px; font-weight:600; cursor:pointer;">Unsubscribe</button></form>`
	}
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8" /><meta name="viewport" content="width=device-width, initial-scale=1" />`+
		`<title>`+utils.EscapeEmailHTML(title)+` · SFLuv</title></head>`+
		`<body style="margin:0; background:#f6f7fb; font-family:'Helvetica Neue', Arial, sans-serif; color:#111827;">`+
		`<div style="max-width:520px; margin:48px auto; padding:32px 28px; background:#fff; border-radius:16px; box-shadow:0 10px 30px rgba(15,23,42,0.08);">`+
		`<img src="https://app.sfluv.org/icon.png" alt="SFLuv" width="40" height="40" style="display:block; border-radius:10px; margin-bottom:16px;" />`+
		`<h1 style="margin:0 0 10px; font-size:22px;">`+utils.EscapeEmailHTML(title)+`</h1>`+
		`<p style="margin:0; font-size:15px; line-height:1.6; color:#374151;">`+body+`</p>`+button+script+
		`</div></body></html>`)
}

// crmMaskEmail shows enough of an address for its owner to recognise it:
// j•••@example.org.
func crmMaskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at <= 1 {
		return email
	}
	return email[:1] + strings.Repeat("•", 3) + email[at:]
}
