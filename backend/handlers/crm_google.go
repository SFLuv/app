package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SFLuv/app/backend/crmmail"
	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/go-chi/chi/v5"
)

// Google beyond Gmail, on the same connection: address suggestions the way
// Gmail makes them, meetings on Google Calendar, and Google Contacts.
//
// Everything here runs with the person's own connection and never during a
// warp (a warp carries no mail permission), so an admin working as someone
// can't search their contacts or change their calendar.

// ── Record sections ──────────────────────────────────────────────────────────

// ListCRMRecordActivities lists one kind of activity on a record, for its
// Notes, Meetings or Tasks section.
func (a *AppService) ListCRMRecordActivities(w http.ResponseWriter, r *http.Request) {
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
	items, err := a.db.CRMRecordActivities(r.Context(), v, kind, id, r.URL.Query().Get("kind"), 300)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GetCRMRecordSummary counts a record's sections.
func (a *AppService) GetCRMRecordSummary(w http.ResponseWriter, r *http.Request) {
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
	s, err := a.db.CRMSummarize(r.Context(), v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// ListCRMRecordMail is a record's Emails section: the threads linked to it,
// newest first, readable by anyone who can see the record.
func (a *AppService) ListCRMRecordMail(w http.ResponseWriter, r *http.Request) {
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
	if err := a.db.CRMRequireLevel(ctx, v, kind, id, structs.CRMLevelView); err != nil {
		a.crmFail(w, err)
		return
	}
	before := time.Now().Add(24 * time.Hour)
	if raw := r.URL.Query().Get("before"); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			before = t
		}
	}
	threads, err := a.db.CRMMailThreadsForRecord(ctx, v, kind, id, before, 30)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": threads})
}

// GetCRMRecordTeam lists the CRM's people who can see a record, as meeting
// guests: its owner and everyone it's shared with.
func (a *AppService) GetCRMRecordTeam(w http.ResponseWriter, r *http.Request) {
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
	team, err := a.db.CRMRecordTeam(r.Context(), v, kind, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": team})
}

// GetCRMLinkedAttachment downloads an attachment from a linked thread, for
// anyone who can see a record the thread is on. Only a thread's text is kept
// in the CRM, so the file is read from Gmail through the connection that
// linked it: the person who linked a thread to a shared record shared it
// whole.
func (a *AppService) GetCRMLinkedAttachment(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	threadId, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such thread", http.StatusNotFound)
		return
	}
	messageId, ok := crmID(r, "message")
	if !ok {
		http.Error(w, "no such message", http.StatusNotFound)
		return
	}
	ctx := r.Context()
	accountId, gmailId, raw, err := a.db.CRMLinkedAttachmentSource(ctx, v, threadId, messageId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	var list []crmmail.AttachmentInfo
	_ = json.Unmarshal([]byte(raw), &list)
	want := chi.URLParam(r, "attachment")
	var found *crmmail.AttachmentInfo
	for i := range list {
		if list[i].Id == want {
			found = &list[i]
			break
		}
	}
	if found == nil {
		http.Error(w, "no such attachment", http.StatusNotFound)
		return
	}
	gone := func() {
		http.Error(w, "the Gmail account this thread was linked from isn't connected any more, so its attachments can't be fetched", http.StatusGone)
	}
	if accountId == 0 {
		gone()
		return
	}
	account, err := a.db.CRMMailAccount(ctx, accountId, "")
	if err != nil {
		gone()
		return
	}
	if owner, err := a.ResolveCRMAccess(ctx, account.UserId); err != nil || !owner.Permissions.Mail {
		gone()
		return
	}
	client, err := a.crmMailClient(ctx, account)
	if err != nil {
		if errors.Is(err, crmmail.ErrNeedsAuth) {
			gone()
			return
		}
		a.crmMailFail(w, account, err)
		return
	}
	data, err := client.Attachment(ctx, gmailId, found.Id)
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	name := strings.Map(func(c rune) rune {
		if c == '"' || c == '\r' || c == '\n' || c == '\\' || c == '/' {
			return '_'
		}
		return c
	}, found.Name)
	if name == "" {
		name = "attachment"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// ── Connections ──────────────────────────────────────────────────────────────

type crmGoogleConn struct {
	account *db.CRMMailAccount
	client  *crmmail.Client
}

// crmGoogleConns opens the caller's working connections that have a service.
// missing is whether some connection lacks it (and would gain it by being
// connected again).
func (a *AppService) crmGoogleConns(ctx context.Context, access *CRMAccess, has func(db.CRMGoogleServices) bool) (conns []crmGoogleConn, missing bool) {
	if !access.Permissions.Mail {
		return nil, false
	}
	if _, _, err := crmMailReady(); err != nil {
		return nil, false
	}
	accounts, err := a.db.CRMMailAccounts(ctx, access.UserId)
	if err != nil {
		return nil, false
	}
	for _, account := range accounts {
		if account.Status != "active" {
			continue
		}
		if !has(account.Services) {
			missing = true
			continue
		}
		client, err := a.crmMailClient(ctx, account)
		if err != nil {
			continue
		}
		conns = append(conns, crmGoogleConn{account: account, client: client})
	}
	return conns, missing
}

// ── Address suggestions ──────────────────────────────────────────────────────

// crmSuggestion is someone offered while an address is typed.
type crmSuggestion struct {
	Email        string   `json:"email"`
	Name         string   `json:"name,omitempty"`
	FirstName    string   `json:"first_name,omitempty"`
	LastName     string   `json:"last_name,omitempty"`
	Photo        string   `json:"photo,omitempty"`
	Source       string   `json:"source"` // contact | team | google_contact | directory | google_other
	ContactId    int64    `json:"contact_id,omitempty"`
	UserId       string   `json:"user_id,omitempty"`
	Title        string   `json:"title,omitempty"`
	Organization string   `json:"organization,omitempty"`
	Phones       []string `json:"phones,omitempty"`
}

var crmSourceRank = map[string]int{"contact": 0, "team": 1, crmmail.SourceContact: 2, crmmail.SourceDirectory: 3, crmmail.SourceOther: 4}

// crmSuggestions merges suggestions by address: the first source to name
// someone keeps them, and later ones fill in what it didn't know.
type crmSuggestions struct {
	byEmail map[string]*crmSuggestion
	order   []string
}

func newCRMSuggestions() *crmSuggestions {
	return &crmSuggestions{byEmail: map[string]*crmSuggestion{}}
}

func (s *crmSuggestions) add(in crmSuggestion) {
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if in.Email == "" {
		return
	}
	have := s.byEmail[in.Email]
	if have == nil {
		c := in
		s.byEmail[in.Email] = &c
		s.order = append(s.order, in.Email)
		return
	}
	if have.Name == "" {
		have.Name, have.FirstName, have.LastName = in.Name, in.FirstName, in.LastName
	}
	if have.Photo == "" {
		have.Photo = in.Photo
	}
	if have.Title == "" {
		have.Title = in.Title
	}
	if have.Organization == "" {
		have.Organization = in.Organization
	}
	if len(have.Phones) == 0 {
		have.Phones = in.Phones
	}
	if have.ContactId == 0 {
		have.ContactId = in.ContactId
	}
	if have.UserId == "" {
		have.UserId = in.UserId
	}
}

func (s *crmSuggestions) list(q string, limit int) []crmSuggestion {
	out := make([]crmSuggestion, 0, len(s.order))
	for _, e := range s.order {
		out = append(out, *s.byEmail[e])
	}
	q = strings.ToLower(q)
	sort.SliceStable(out, func(i, j int) bool {
		// The address typed in full first, then the CRM's own people, then
		// Google's, in the order Gmail trusts them.
		ei, ej := out[i].Email == q, out[j].Email == q
		if ei != ej {
			return ei
		}
		return crmSourceRank[out[i].Source] < crmSourceRank[out[j].Source]
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func personSuggestion(p crmmail.Person, email, source string) crmSuggestion {
	given, family := p.GivenFamily()
	org, title := p.Org()
	return crmSuggestion{Email: email, Name: p.Name(), FirstName: given, LastName: family, Photo: p.Photo(),
		Source: source, Title: title, Organization: org, Phones: p.Phones()}
}

// crmGoogleSearch runs Gmail's three suggestion sources across the caller's
// connections at once, giving up on any that's slow.
func (a *AppService) crmGoogleSearch(ctx context.Context, conns []crmGoogleConn, q string) map[string][]crmmail.Person {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := map[string][]crmmail.Person{}
	run := func(source string, search func() ([]crmmail.Person, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			people, err := search()
			if err != nil {
				if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
					a.logger.Logf("crm people: %s search failed: %s", source, err)
				}
				return
			}
			mu.Lock()
			out[source] = append(out[source], people...)
			mu.Unlock()
		}()
	}
	for _, c := range conns {
		client := c.client
		if c.account.Services.Contacts {
			run(crmmail.SourceContact, func() ([]crmmail.Person, error) { return client.SearchContacts(ctx, q, 8) })
		}
		if c.account.Services.Directory {
			run(crmmail.SourceDirectory, func() ([]crmmail.Person, error) { return client.SearchDirectory(ctx, q, 8) })
		}
		if c.account.Services.Other {
			run(crmmail.SourceOther, func() ([]crmmail.Person, error) { return client.SearchOtherContacts(ctx, q, 8) })
		}
	}
	wg.Wait()
	return out
}

func crmHasContactsSearch(s db.CRMGoogleServices) bool { return s.Contacts || s.Other || s.Directory }

// SuggestCRMPeople offers people for an address being typed: CRM contacts,
// the CRM's own team, and (with a Google connection) the person's Google
// Contacts, the people Gmail has seen them write to, and the directory.
func (a *AppService) SuggestCRMPeople(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		q = q[:200]
	}
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"items": []crmSuggestion{}})
		return
	}
	ctx := r.Context()
	lower := strings.ToLower(q)
	set := newCRMSuggestions()

	contacts, err := a.db.CRMSuggestContacts(ctx, v, q, 8)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	for _, c := range contacts {
		for i, e := range c.Emails {
			// The first address always; the rest only when they're what was typed.
			if i == 0 || strings.HasPrefix(e, lower) {
				set.add(crmSuggestion{Email: e, Name: c.Name, Source: "contact", ContactId: c.Id, Title: c.JobTitle})
			}
		}
	}

	people, err := a.db.CRMPeople(ctx, v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	teamEmails, err := a.db.CRMTeamEmails(ctx, v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	for _, p := range people {
		named := strings.Contains(strings.ToLower(p.Name), lower)
		for _, e := range teamEmails[p.Id] {
			if named || strings.HasPrefix(e, lower) {
				set.add(crmSuggestion{Email: e, Name: p.Name, Source: "team", UserId: p.Id})
			}
		}
	}

	conns, missing := a.crmGoogleConns(ctx, access, crmHasContactsSearch)
	if len(conns) > 0 {
		found := a.crmGoogleSearch(ctx, conns, q)
		for _, source := range []string{crmmail.SourceContact, crmmail.SourceDirectory, crmmail.SourceOther} {
			for _, p := range found[source] {
				for i, e := range p.Emails() {
					if i == 0 || strings.HasPrefix(e, lower) {
						set.add(personSuggestion(p, e, source))
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":           set.list(q, 10),
		"google_searched": len(conns) > 0,
		"google_missing":  missing && len(conns) == 0,
	})
}

// mailDomainCache remembers whether a domain takes mail, for an hour.
var mailDomainCache sync.Map

type mailDomainEntry struct {
	status string
	at     time.Time
}

var reservedDomains = []string{".example", ".test", ".invalid", ".localhost"}

// crmMailDomainStatus says whether a domain can receive mail: ok (it has a
// mail server, or an address that serves as one), none (it doesn't exist or
// says it takes no mail), or unknown (DNS didn't answer in time).
func crmMailDomainStatus(ctx context.Context, domain string) string {
	domain = strings.TrimSuffix(strings.ToLower(domain), ".")
	for _, suffix := range reservedDomains {
		if strings.HasSuffix(domain, suffix) || domain == strings.TrimPrefix(suffix, ".") {
			// The mock's fictional people live on .example domains.
			if crmmail.MockURL() != "" {
				return "ok"
			}
			return "none"
		}
	}
	if cached, ok := mailDomainCache.Load(domain); ok {
		e := cached.(mailDomainEntry)
		if time.Since(e.at) < time.Hour {
			return e.status
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	status := "unknown"
	mx, err := net.DefaultResolver.LookupMX(ctx, domain)
	var dnsErr *net.DNSError
	switch {
	case err == nil && len(mx) == 1 && (mx[0].Host == "." || mx[0].Host == ""):
		status = "none" // a null MX: the domain says it takes no mail
	case err == nil && len(mx) > 0:
		status = "ok"
	case err == nil || (errors.As(err, &dnsErr) && dnsErr.IsNotFound):
		// No mail server named: a domain's own address serves as one.
		if hosts, herr := net.DefaultResolver.LookupHost(ctx, domain); herr == nil && len(hosts) > 0 {
			status = "ok"
		} else if errors.As(herr, &dnsErr) && dnsErr.IsNotFound {
			status = "none"
		}
	}
	if status != "unknown" {
		mailDomainCache.Store(domain, mailDomainEntry{status: status, at: time.Now()})
	}
	return status
}

func crmValidAddress(email string) bool {
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 254 {
		return false
	}
	at := strings.LastIndex(email, "@")
	return at > 0 && strings.Contains(email[at+1:], ".")
}

// LookupCRMAddress checks one address the way Gmail does when it's typed in
// full: whether it's an address at all, whether its domain takes mail, and
// whose it is, from the CRM, the team or Google.
func (a *AppService) LookupCRMAddress(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("email")))
	out := map[string]any{"email": email, "valid": false}
	if !crmValidAddress(email) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx := r.Context()
	out["valid"] = true
	domain := email[strings.LastIndex(email, "@")+1:]

	var status string
	var person *crmSuggestion
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		status = crmMailDomainStatus(ctx, domain)
	}()

	if contacts, err := a.db.CRMContactsByEmail(ctx, v, email); err == nil && len(contacts) > 0 {
		c := contacts[0]
		person = &crmSuggestion{Email: email, Name: c.Name, Source: "contact", ContactId: c.Id, Title: c.JobTitle}
	}
	if person == nil {
		if emails, err := a.db.CRMTeamEmails(ctx, v.OrgId); err == nil {
			if people, err := a.db.CRMPeople(ctx, v.OrgId); err == nil {
				for _, p := range people {
					for _, e := range emails[p.Id] {
						if e == email && person == nil {
							person = &crmSuggestion{Email: email, Name: p.Name, Source: "team", UserId: p.Id}
						}
					}
				}
			}
		}
	}
	// Google fills in a name and picture even for someone already in the CRM.
	if conns, _ := a.crmGoogleConns(ctx, access, crmHasContactsSearch); len(conns) > 0 {
		found := a.crmGoogleSearch(ctx, conns, email)
	search:
		for _, source := range []string{crmmail.SourceContact, crmmail.SourceDirectory, crmmail.SourceOther} {
			for _, p := range found[source] {
				for _, e := range p.Emails() {
					if e != email {
						continue
					}
					g := personSuggestion(p, email, source)
					if person == nil {
						person = &g
					} else {
						set := newCRMSuggestions()
						set.add(*person)
						set.add(g)
						merged := *set.byEmail[email]
						person = &merged
					}
					break search
				}
			}
		}
	}
	wg.Wait()
	out["mail_domain"] = status
	if person != nil {
		out["person"] = person
	}
	writeJSON(w, http.StatusOK, out)
}

// ── Calendar ─────────────────────────────────────────────────────────────────

// crmCalendarRequest is what a meeting's form asks of the calendar.
type crmCalendarRequest struct {
	// AccountId is the connection whose calendar it goes on.
	AccountId int64 `json:"account_id"`
	// Meet adds a Google Meet link.
	Meet bool `json:"meet"`
	// Notify has Google email the guests an invitation (or the change).
	Notify bool `json:"notify"`
}

// crmCalendarOutcome is what happened to a meeting's calendar event.
type crmCalendarOutcome struct {
	Status    string `json:"status"` // synced | error | skipped
	Error     string `json:"error,omitempty"`
	EventLink string `json:"event_link,omitempty"`
	MeetLink  string `json:"meet_link,omitempty"`
}

var errCRMCalendarOff = errors.New("calendars can only be used with your own Gmail access in the CRM")

func crmCalendarMessage(email string, err error) string {
	var api *crmmail.APIError
	switch {
	case errors.Is(err, errCRMCalendarOff):
		return "Calendars can't be used while working as someone else, or without Gmail access in the CRM."
	case errors.Is(err, crmmail.ErrMissingScope):
		return fmt.Sprintf("%s wasn't given Google Calendar access. Connect it again in CRM settings, then save the meeting again.", email)
	case errors.Is(err, crmmail.ErrNeedsAuth):
		return fmt.Sprintf("%s needs to be connected again in CRM settings.", email)
	case errors.Is(err, crmmail.ErrRateLimited):
		return "Google is busy right now. Save the meeting again in a minute."
	case errors.As(err, &api):
		return "Google Calendar refused it: " + api.Message
	case errors.Is(err, db.ErrCRMNotFound):
		return "That Google account isn't connected to your CRM."
	}
	return "Google Calendar couldn't be reached. Save the meeting again to retry."
}

// crmCalendarConn opens the caller's own connection for its calendar.
func (a *AppService) crmCalendarConn(ctx context.Context, access *CRMAccess, accountId int64) (*db.CRMMailAccount, *crmmail.Client, error) {
	if !access.Permissions.Mail {
		return nil, nil, errCRMCalendarOff
	}
	account, err := a.db.CRMMailAccount(ctx, accountId, access.UserId)
	if err != nil {
		return nil, nil, err
	}
	if !account.Services.Calendar {
		return account, nil, crmmail.ErrMissingScope
	}
	client, err := a.crmMailClient(ctx, account)
	if err != nil {
		return account, nil, err
	}
	return account, client, nil
}

func crmEventInput(act *db.CRMCalendarActivity, organizer string, meet bool) crmmail.EventInput {
	guests := make([]crmmail.CalendarAttendee, 0, len(act.Attendees))
	for _, at := range act.Attendees {
		guests = append(guests, crmmail.CalendarAttendee{Email: at.Email, DisplayName: at.Name, ResponseStatus: at.Response})
	}
	summary := strings.TrimSpace(act.Title)
	if summary == "" {
		summary = "Meeting"
	}
	in := crmmail.EventInput{
		ActivityId:  fmt.Sprint(act.Id),
		Summary:     summary,
		Description: act.Agenda,
		Location:    act.Location,
		Start:       act.OccurredAt,
		Attendees:   crmmail.GuestsFrom(organizer, guests),
		Meet:        meet,
	}
	if act.EndsAt != nil {
		in.End = *act.EndsAt
	}
	return in
}

// crmAttendeesFrom mirrors an event's guest list back into the CRM: Google's
// replies, the CRM's knowledge of who each guest is, and guests the
// organizer added in Google Calendar.
func crmAttendeesFrom(have []structs.CRMAttendee, ev *crmmail.CalendarEvent, organizer string) []structs.CRMAttendee {
	known := map[string]structs.CRMAttendee{}
	for _, at := range have {
		known[strings.ToLower(at.Email)] = at
	}
	out := []structs.CRMAttendee{}
	organizer = strings.ToLower(organizer)
	if at, ok := known[organizer]; ok {
		at.Response = "accepted"
		out = append(out, at)
	}
	for _, g := range ev.Attendees {
		email := strings.ToLower(g.Email)
		if email == organizer || g.Self || g.Organizer {
			continue
		}
		at, ok := known[email]
		if !ok {
			at = structs.CRMAttendee{Email: email, Name: g.DisplayName, Kind: "guest"}
		}
		at.Response = g.ResponseStatus
		out = append(out, at)
	}
	return out
}

func (a *AppService) crmCalendarFailed(ctx context.Context, actId, accountId int64, email string, err error) crmCalendarOutcome {
	msg := crmCalendarMessage(email, err)
	if accountId > 0 {
		if serr := a.db.CRMSetActivityCalendar(ctx, actId, db.CRMCalendarResult{AccountId: accountId, Status: "error", Error: msg}); serr != nil {
			a.logger.Logf("crm calendar: error saving a failure on %d: %s", actId, serr)
		}
	}
	if !errors.Is(err, crmmail.ErrMissingScope) && !errors.Is(err, errCRMCalendarOff) {
		a.logger.Logf("crm calendar: activity %d: %s", actId, err)
	}
	return crmCalendarOutcome{Status: "error", Error: msg}
}

// crmCalendarInsert puts a meeting on the caller's calendar.
func (a *AppService) crmCalendarInsert(ctx context.Context, access *CRMAccess, act *db.CRMCalendarActivity, accountId int64, meet, notify bool) crmCalendarOutcome {
	account, client, err := a.crmCalendarConn(ctx, access, accountId)
	email := ""
	if account != nil {
		email = account.Email
	}
	if err != nil {
		storeId := int64(0)
		if account != nil {
			storeId = account.Id
		}
		return a.crmCalendarFailed(ctx, act.Id, storeId, email, err)
	}
	ev, err := client.InsertEvent(ctx, crmEventInput(act, account.Email, meet), notify)
	if err != nil {
		return a.crmCalendarFailed(ctx, act.Id, account.Id, email, err)
	}
	res := db.CRMCalendarResult{AccountId: account.Id, EventId: ev.Id, Link: ev.HtmlLink, MeetLink: ev.MeetLink(), Status: "synced",
		Attendees: crmAttendeesFrom(act.Attendees, ev, account.Email)}
	if err := a.db.CRMSetActivityCalendar(ctx, act.Id, res); err != nil {
		a.logger.Logf("crm calendar: event %s made but not saved on %d: %s", ev.Id, act.Id, err)
	}
	return crmCalendarOutcome{Status: "synced", EventLink: ev.HtmlLink, MeetLink: ev.MeetLink()}
}

// crmCalendarUpdate rewrites a meeting's event after it changed in the CRM.
// Only the person whose calendar it's on can: anyone else's change stays in
// the CRM, and they're told.
func (a *AppService) crmCalendarUpdate(ctx context.Context, access *CRMAccess, act *db.CRMCalendarActivity, meet, notify bool) crmCalendarOutcome {
	if act.AccountUserId != access.UserId || !access.Permissions.Mail {
		return crmCalendarOutcome{Status: "skipped", Error: fmt.Sprintf("It's on %s's calendar, so the event there wasn't changed.", act.AccountEmail)}
	}
	accountId := int64(0)
	if act.AccountId != nil {
		accountId = *act.AccountId
	}
	account, client, err := a.crmCalendarConn(ctx, access, accountId)
	if err != nil {
		return a.crmCalendarFailed(ctx, act.Id, accountId, act.AccountEmail, err)
	}
	ev, err := client.UpdateEvent(ctx, act.EventId, crmEventInput(act, account.Email, meet && act.MeetLink == ""), notify)
	var api *crmmail.APIError
	if errors.As(err, &api) && (api.Status == http.StatusNotFound || api.Status == http.StatusGone) {
		// Deleted in Google Calendar: put it back as a new event.
		return a.crmCalendarInsert(ctx, access, act, accountId, meet || act.MeetLink != "", notify)
	}
	if err != nil {
		return a.crmCalendarFailed(ctx, act.Id, accountId, account.Email, err)
	}
	res := db.CRMCalendarResult{AccountId: account.Id, EventId: ev.Id, Link: ev.HtmlLink, MeetLink: ev.MeetLink(), Status: "synced",
		Attendees: crmAttendeesFrom(act.Attendees, ev, account.Email)}
	if err := a.db.CRMSetActivityCalendar(ctx, act.Id, res); err != nil {
		a.logger.Logf("crm calendar: error saving event %s on %d: %s", ev.Id, act.Id, err)
	}
	return crmCalendarOutcome{Status: "synced", EventLink: ev.HtmlLink, MeetLink: ev.MeetLink()}
}

// crmCalendarAfterCreate puts a new meeting on a calendar when its form asked.
func (a *AppService) crmCalendarAfterCreate(ctx context.Context, access *CRMAccess, id int64, req *crmCalendarRequest) *crmCalendarOutcome {
	if req == nil || req.AccountId <= 0 {
		return nil
	}
	act, err := a.db.CRMActivityForCalendar(ctx, access.OrganizationId, id)
	if err != nil || (act.Kind != "meeting" && act.Kind != "call") {
		return nil
	}
	out := a.crmCalendarInsert(ctx, access, act, req.AccountId, req.Meet, req.Notify)
	return &out
}

// crmCalendarAfterUpdate brings a meeting's event in line with an edit: it
// changes the event, or puts the meeting on a calendar for the first time,
// or retries one that failed.
func (a *AppService) crmCalendarAfterUpdate(ctx context.Context, access *CRMAccess, id int64, in db.CRMActivityInput, req *crmCalendarRequest) *crmCalendarOutcome {
	act, err := a.db.CRMActivityForCalendar(ctx, access.OrganizationId, id)
	if err != nil || (act.Kind != "meeting" && act.Kind != "call") {
		return nil
	}
	changed := in.Title != nil || in.Agenda != nil || in.Location != nil || in.OccurredAt != nil || in.EndsAt != nil || in.Attendees != nil ||
		(req != nil && req.Meet && act.MeetLink == "")
	notify := req == nil || req.Notify
	meet := req != nil && req.Meet
	switch {
	case act.EventId != "" && act.Status != "cancelled":
		if !changed {
			return nil
		}
		out := a.crmCalendarUpdate(ctx, access, act, meet, notify)
		return &out
	case req != nil && req.AccountId > 0:
		out := a.crmCalendarInsert(ctx, access, act, req.AccountId, meet, notify)
		return &out
	case act.Status == "error" && act.EventId == "" && act.AccountId != nil && act.AccountUserId == access.UserId && changed:
		out := a.crmCalendarInsert(ctx, access, act, *act.AccountId, meet, notify)
		return &out
	}
	return nil
}

// crmCalendarAfterDelete cancels a deleted meeting's event, when it's on the
// caller's own calendar; Google tells the guests it's off.
func (a *AppService) crmCalendarAfterDelete(ctx context.Context, access *CRMAccess, act *db.CRMCalendarActivity) *crmCalendarOutcome {
	if act == nil || act.EventId == "" || act.Status == "cancelled" {
		return nil
	}
	if act.AccountUserId != access.UserId || !access.Permissions.Mail || act.AccountId == nil {
		return &crmCalendarOutcome{Status: "skipped", Error: fmt.Sprintf("The event is on %s's calendar and is still there.", act.AccountEmail)}
	}
	_, client, err := a.crmCalendarConn(ctx, access, *act.AccountId)
	if err == nil {
		err = client.DeleteEvent(ctx, act.EventId, len(act.Attendees) > 0)
	}
	if err != nil {
		a.logger.Logf("crm calendar: cancelling the event of %d: %s", act.Id, err)
		return &crmCalendarOutcome{Status: "error", Error: "The meeting is gone from the CRM, but its calendar event couldn't be cancelled: " + crmCalendarMessage(act.AccountEmail, err)}
	}
	return &crmCalendarOutcome{Status: "synced"}
}

// crmFollowCalendars brings meetings up to date with their events: guests'
// replies, and an event moved, changed in place or cancelled from Google
// Calendar itself.
func (a *AppService) crmFollowCalendars(ctx context.Context) {
	if _, _, err := crmMailReady(); err != nil {
		return
	}
	list, err := a.db.CRMCalendarToFollow(ctx, 200)
	if err != nil {
		a.logger.Logf("crm calendar: error listing meetings to follow: %s", err)
		return
	}
	clients := map[int64]*crmmail.Client{}
	broken := map[int64]bool{}
	for _, act := range list {
		if ctx.Err() != nil || act.AccountId == nil {
			return
		}
		accountId := *act.AccountId
		if broken[accountId] {
			continue
		}
		client, ok := clients[accountId]
		if !ok {
			account, err := a.db.CRMMailAccount(ctx, accountId, "")
			if err != nil || !account.Services.Calendar {
				broken[accountId] = true
				continue
			}
			if owner, err := a.ResolveCRMAccess(ctx, account.UserId); err != nil || !owner.Permissions.Mail {
				broken[accountId] = true
				continue
			}
			if client, err = a.crmMailClient(ctx, account); err != nil {
				broken[accountId] = true
				continue
			}
			clients[accountId] = client
		}
		ev, err := client.GetEvent(ctx, act.EventId)
		var api *crmmail.APIError
		if errors.As(err, &api) && (api.Status == http.StatusNotFound || api.Status == http.StatusGone) {
			_ = a.db.CRMCalendarFollowed(ctx, act.Id, act.OccurredAt, act.EndsAt, act.Location, act.Attendees, true)
			continue
		}
		if err != nil {
			if errors.Is(err, crmmail.ErrRateLimited) || errors.Is(err, crmmail.ErrNeedsAuth) {
				broken[accountId] = true
			}
			_ = a.db.CRMCalendarTouched(ctx, act.Id)
			continue
		}
		start, ok := ev.Start.Time()
		if !ok {
			start = act.OccurredAt
		}
		end := act.EndsAt
		if t, ok := ev.End.Time(); ok {
			end = &t
		}
		if err := a.db.CRMCalendarFollowed(ctx, act.Id, start, end, ev.Location, crmAttendeesFrom(act.Attendees, ev, act.AccountEmail), ev.Status == "cancelled"); err != nil {
			a.logger.Logf("crm calendar: error saving meeting %d: %s", act.Id, err)
		}
	}
}

// ── Google Contacts ──────────────────────────────────────────────────────────

// ListCRMContactSyncs is the caller's Google Contacts sync, per connection.
func (a *AppService) ListCRMContactSyncs(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	list, err := a.db.CRMContactSyncs(r.Context(), access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": list})
}

// SetCRMContactSync turns a connection's sync on (running a first pass at
// once) or off. Contacts already brought in stay.
func (a *AppService) SetCRMContactSync(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "account")
	if !ok {
		http.Error(w, "no such account", http.StatusNotFound)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !crmDecode(w, r, 4<<10, &req) {
		return
	}
	ctx := r.Context()
	account, err := a.db.CRMMailAccount(ctx, id, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	if req.Enabled && !account.Services.Contacts {
		http.Error(w, account.Email+" wasn't given Google Contacts access. Connect it again first.", http.StatusConflict)
		return
	}
	if req.Enabled && !access.Permissions.Edit {
		http.Error(w, "bringing contacts in needs permission to create CRM records", http.StatusForbidden)
		return
	}
	if err := a.db.CRMSetContactSync(ctx, id, access.UserId, req.Enabled); err != nil {
		a.crmFail(w, err)
		return
	}
	if !req.Enabled {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	result, err := a.crmSyncContacts(ctx, account)
	out := map[string]any{"enabled": true, "result": result}
	if err != nil {
		out["error"] = crmContactSyncMessage(account.Email, err)
	}
	writeJSON(w, http.StatusOK, out)
}

// RunCRMContactSync runs a connection's sync now.
func (a *AppService) RunCRMContactSync(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "account")
	if !ok {
		http.Error(w, "no such account", http.StatusNotFound)
		return
	}
	ctx := r.Context()
	account, err := a.db.CRMMailAccount(ctx, id, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	result, err := a.crmSyncContacts(ctx, account)
	out := map[string]any{"result": result}
	if err != nil {
		out["error"] = crmContactSyncMessage(account.Email, err)
	}
	writeJSON(w, http.StatusOK, out)
}

func crmContactSyncMessage(email string, err error) string {
	switch {
	case errors.Is(err, crmmail.ErrMissingScope):
		return email + " wasn't given Google Contacts access. Connect it again in CRM settings."
	case errors.Is(err, crmmail.ErrNeedsAuth):
		return email + " needs to be connected again in CRM settings."
	case errors.Is(err, crmmail.ErrRateLimited):
		return "Google is busy right now; the next pass will try again."
	}
	return err.Error()
}

// crmContactSyncResult counts one pass.
type crmContactSyncResult struct {
	Added   int `json:"added"`
	Linked  int `json:"linked"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

var crmContactSyncLocks sync.Map

// crmSyncContacts runs one pass of a connection's Google Contacts into its
// owner's CRM: new contacts are created (or linked to a contact they can
// already edit with the same address), changed ones updated, deleted ones
// let go of. Google is the source for what it holds (names, addresses,
// numbers, job title); everything else on the CRM contact is left alone.
func (a *AppService) crmSyncContacts(ctx context.Context, account *db.CRMMailAccount) (crmContactSyncResult, error) {
	var result crmContactSyncResult
	lock, _ := crmContactSyncLocks.LoadOrStore(account.Id, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	if !mu.TryLock() {
		return result, errors.New("a sync of this account is already running")
	}
	defer mu.Unlock()

	fail := func(err error) (crmContactSyncResult, error) {
		_ = a.db.CRMContactSyncDone(ctx, account.Id, "", result.Added, result.Linked, crmContactSyncMessage(account.Email, err))
		return result, err
	}
	if !account.Services.Contacts {
		return fail(crmmail.ErrMissingScope)
	}
	access, err := a.ResolveCRMAccess(ctx, account.UserId)
	if err != nil {
		return fail(err)
	}
	if !access.Permissions.Mail || !access.Permissions.Edit {
		return fail(errors.New("the CRM permissions to bring contacts in (mail and edit) are gone"))
	}
	v := access.Viewer()
	client, err := a.crmMailClient(ctx, account)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	token, err := a.db.CRMContactSyncToken(ctx, account.Id)
	if err != nil {
		return fail(err)
	}
	people := []crmmail.Person{}
	page, next := "", ""
	for pages := 0; pages < 40; pages++ {
		res, err := client.ListConnections(ctx, page, token)
		if errors.Is(err, crmmail.ErrSyncExpired) && token != "" {
			token, page, people = "", "", people[:0]
			continue
		}
		if err != nil {
			return fail(err)
		}
		people = append(people, res.Connections...)
		if res.NextPageToken == "" {
			next = res.NextSyncToken
			break
		}
		page = res.NextPageToken
	}
	resources := make([]string, 0, len(people))
	for _, p := range people {
		resources = append(resources, p.ResourceName)
	}
	links, err := a.db.CRMGoogleLinks(ctx, account.Id, resources)
	if err != nil {
		return fail(err)
	}
	for _, p := range people {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		if err := a.crmSyncPerson(ctx, v, account.Id, p, links, &result); err != nil {
			a.logger.Logf("crm contacts: account %d, %s: %s", account.Id, p.ResourceName, err)
			result.Skipped++
		}
	}
	if err := a.db.CRMContactSyncDone(ctx, account.Id, next, result.Added, result.Linked, ""); err != nil {
		return result, err
	}
	return result, nil
}

func crmPhoneKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// crmSyncValues is what a Google contact changes on a CRM contact. With
// overwrite (a contact that came from Google), Google's names and job title
// win; otherwise (a contact linked by address) only blanks are filled.
// Addresses and numbers are only ever added.
func crmSyncValues(c *db.CRMSyncContact, p crmmail.Person, overwrite bool) map[string]any {
	values := map[string]any{}
	given, family := p.GivenFamily()
	if overwrite {
		if given != "" && given != c.FirstName {
			values["first_name"] = given
		}
		if family != "" && family != c.LastName {
			values["last_name"] = family
		}
	} else if strings.TrimSpace(c.FirstName+c.LastName) == "" && given+family != "" {
		values["first_name"], values["last_name"] = given, family
	}
	emails := append([]string{}, c.Emails...)
	have := map[string]bool{}
	for _, e := range emails {
		have[strings.ToLower(e)] = true
	}
	for _, e := range p.Emails() {
		if !have[e] && crmValidAddress(e) && len(emails) < 20 {
			have[e] = true
			emails = append(emails, e)
		}
	}
	if len(emails) != len(c.Emails) {
		values["emails"] = toAnySlice(emails)
	}
	phones := append([]string{}, c.Phones...)
	havePhone := map[string]bool{}
	for _, n := range phones {
		havePhone[crmPhoneKey(n)] = true
	}
	for _, n := range p.Phones() {
		if k := crmPhoneKey(n); k != "" && !havePhone[k] && len(phones) < 20 {
			havePhone[k] = true
			phones = append(phones, n)
		}
	}
	if len(phones) != len(c.Phones) {
		values["phones"] = toAnySlice(phones)
	}
	_, title := p.Org()
	if title != "" && title != c.JobTitle && (overwrite || c.JobTitle == "") {
		values["job_title"] = title
	}
	return values
}

func toAnySlice(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func (a *AppService) crmSyncPerson(ctx context.Context, v db.CRMViewer, accountId int64, p crmmail.Person, links map[string]db.CRMGoogleLink, result *crmContactSyncResult) error {
	link, linked := links[p.ResourceName]
	if p.Deleted() {
		if linked {
			return a.db.CRMGoogleDropLink(ctx, accountId, p.ResourceName)
		}
		return nil
	}
	emails := p.Emails()
	given, family := p.GivenFamily()
	if given+family == "" && len(emails) == 0 {
		return nil
	}
	if linked {
		if link.Etag == p.Etag {
			return nil
		}
		c, err := a.db.CRMContactForSync(ctx, v, link.ContactId)
		if err != nil || c.Deleted || c.Level < structs.CRMLevelEdit {
			// Deleted or no longer theirs in the CRM: left as it is.
			return a.db.CRMGoogleSetLink(ctx, accountId, p.ResourceName, link.ContactId, p.Etag)
		}
		if values := crmSyncValues(c, p, true); len(values) > 0 {
			if _, err := a.db.CRMUpdateRecord(ctx, v, structs.CRMKindContact, c.Id, values); err != nil {
				return err
			}
			result.Updated++
		}
		return a.db.CRMGoogleSetLink(ctx, accountId, p.ResourceName, c.Id, p.Etag)
	}
	if len(emails) > 0 {
		matches, err := a.db.CRMMailContactsFor(ctx, v, emails, structs.CRMLevelEdit)
		if err != nil {
			return err
		}
		for _, e := range emails {
			if len(matches[e]) == 0 {
				continue
			}
			c, err := a.db.CRMContactForSync(ctx, v, matches[e][0].Id)
			if err != nil {
				return err
			}
			if values := crmSyncValues(c, p, false); len(values) > 0 {
				if _, err := a.db.CRMUpdateRecord(ctx, v, structs.CRMKindContact, c.Id, values); err != nil {
					return err
				}
			}
			result.Linked++
			return a.db.CRMGoogleSetLink(ctx, accountId, p.ResourceName, c.Id, p.Etag)
		}
	}
	valid := []string{}
	for _, e := range emails {
		if crmValidAddress(e) && len(valid) < 20 {
			valid = append(valid, e)
		}
	}
	_, title := p.Org()
	values := map[string]any{"first_name": given, "last_name": family, "emails": toAnySlice(valid), "job_title": title}
	if phones := p.Phones(); len(phones) > 0 {
		if len(phones) > 20 {
			phones = phones[:20]
		}
		values["phones"] = toAnySlice(phones)
	}
	id, err := a.db.CRMCreateRecord(ctx, v, structs.CRMKindContact, values)
	var invalid *db.CRMValidationError
	if errors.As(err, &invalid) && invalid.Field == "phones" {
		// A number the CRM won't take shouldn't keep the person out.
		delete(values, "phones")
		id, err = a.db.CRMCreateRecord(ctx, v, structs.CRMKindContact, values)
	}
	if err != nil {
		return err
	}
	if err := a.db.CRMMarkCreatedFrom(ctx, structs.CRMKindContact, id, "google_contacts"); err != nil {
		a.logger.Logf("crm contacts: marking %d as from Google: %s", id, err)
	}
	result.Added++
	return a.db.CRMGoogleSetLink(ctx, accountId, p.ResourceName, id, p.Etag)
}

// crmSyncAllContacts is the background pass for everyone who turned sync on.
func (a *AppService) crmSyncAllContacts(ctx context.Context) {
	if _, _, err := crmMailReady(); err != nil {
		return
	}
	accounts, err := a.db.CRMContactSyncAccounts(ctx, 50)
	if err != nil {
		a.logger.Logf("crm contacts: error listing accounts to sync: %s", err)
		return
	}
	for _, account := range accounts {
		if ctx.Err() != nil {
			return
		}
		if _, err := a.crmSyncContacts(ctx, account); err != nil && !errors.Is(err, crmmail.ErrRateLimited) {
			a.logger.Logf("crm contacts: account %d: %s", account.Id, err)
		}
	}
}

// GetCRMContactGoogle says which of the caller's connections hold a contact
// in their Google Contacts.
func (a *AppService) GetCRMContactGoogle(w http.ResponseWriter, r *http.Request) {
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
	if err := a.db.CRMRequireLevel(ctx, v, structs.CRMKindContact, id, structs.CRMLevelView); err != nil {
		a.crmFail(w, err)
		return
	}
	accounts, err := a.db.CRMGoogleAccountsForContact(ctx, access.UserId, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

// SaveCRMContactToGoogle adds a CRM contact to the caller's Google Contacts,
// so it's on their phone and in Gmail's suggestions.
func (a *AppService) SaveCRMContactToGoogle(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such contact", http.StatusNotFound)
		return
	}
	var req struct {
		AccountId int64 `json:"account_id"`
	}
	if !crmDecode(w, r, 4<<10, &req) {
		return
	}
	ctx := r.Context()
	c, err := a.db.CRMContactForSync(ctx, v, id)
	if err != nil || c.Deleted || c.Level < structs.CRMLevelView {
		a.crmFail(w, db.ErrCRMNotFound)
		return
	}
	account, err := a.db.CRMMailAccount(ctx, req.AccountId, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	if !account.Services.Contacts {
		http.Error(w, account.Email+" wasn't given Google Contacts access. Connect it again in CRM settings.", http.StatusConflict)
		return
	}
	already, err := a.db.CRMGoogleAccountsForContact(ctx, access.UserId, id)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	for _, have := range already {
		if have == account.Id {
			http.Error(w, "it's already in "+account.Email+"'s Google Contacts", http.StatusConflict)
			return
		}
	}
	client, err := a.crmMailClient(ctx, account)
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	org := ""
	if companies, _, err := a.db.CRMLinked(ctx, v, structs.CRMKindContact, id, structs.CRMKindCompany); err == nil && len(companies) > 0 {
		org, _ = companies[0]["title"].(string)
	}
	person, err := client.CreateContact(ctx, crmmail.NewContact{GivenName: c.FirstName, FamilyName: c.LastName, Emails: c.Emails,
		Phones: c.Phones, Organization: org, Title: c.JobTitle})
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	if err := a.db.CRMGoogleSetLink(ctx, account.Id, person.ResourceName, id, person.Etag); err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account_id": account.Id})
}
