package mockgmail

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/crmmail"
)

// Google Calendar and the People API, for the CRM's meetings, address
// suggestions and contacts sync. Each mailbox has a calendar and a contact
// list of its own: its saved contacts are part of the cast, the rest of the
// cast are its "other contacts" (people it has written to), and the
// directory is everyone at the CRM's domain. Cast members invited to a
// meeting reply on their own a little while later, as they answer mail.

type calAttendee struct {
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	Response string `json:"response"`
}

type calEvent struct {
	ID          string            `json:"id"`
	Summary     string            `json:"summary"`
	Description string            `json:"description"`
	Location    string            `json:"location"`
	Start       time.Time         `json:"start"`
	End         time.Time         `json:"end"`
	Attendees   []calAttendee     `json:"attendees"`
	Meet        string            `json:"meet,omitempty"`
	Status      string            `json:"status"` // confirmed | cancelled
	Private     map[string]string `json:"private,omitempty"`
	Created     time.Time         `json:"created"`
	Updated     time.Time         `json:"updated"`
	// Invited is when guests were last told about it, which is what their
	// replies count from.
	Invited time.Time `json:"invited"`
}

type gContact struct {
	ID      string `json:"id"` // people/c…
	Etag    string `json:"etag"`
	Given   string `json:"given"`
	Family  string `json:"family"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Org     string `json:"org"`
	Title   string `json:"title"`
	Seq     uint64 `json:"seq"`
	Deleted bool   `json:"deleted,omitempty"`
}

func (c *gContact) name() string { return strings.TrimSpace(c.Given + " " + c.Family) }

// ── Shared ───────────────────────────────────────────────────────────────────

// workspaceOf makes sure a mailbox has its calendar and contacts, seeding
// the contacts the first time (and for mailboxes saved before the mock had
// them).
func (s *Server) workspaceOf(mb *mailbox) {
	if mb.Events == nil {
		mb.Events = map[string]*calEvent{}
		s.dirty = true
	}
	if mb.ContactsSeeded {
		return
	}
	mb.ContactsSeeded = true
	s.dirty = true
	saved := 0
	for _, p := range s.cast {
		if p.Email == mb.Email || saved >= 6 {
			continue
		}
		saved++
		s.addContact(mb, &gContact{Given: p.First, Family: p.Last, Email: p.Email, Phone: p.Phone, Org: p.Org, Title: p.Title})
	}
}

func (s *Server) addContact(mb *mailbox, c *gContact) *gContact {
	mb.ContactSeq++
	c.ID = fmt.Sprintf("people/c%d%04d", mb.Created.Unix()%100000, mb.ContactSeq)
	c.Seq = mb.ContactSeq
	c.Etag = fmt.Sprintf("%%EgUBAj0DLhoEAQIFByIM%d", c.Seq)
	mb.Contacts = append(mb.Contacts, c)
	s.dirty = true
	return c
}

func (s *Server) touchContact(mb *mailbox, c *gContact) {
	mb.ContactSeq++
	c.Seq = mb.ContactSeq
	c.Etag = fmt.Sprintf("%%EgUBAj0DLhoEAQIFByIM%d", c.Seq)
	s.dirty = true
}

func (s *Server) saved(mb *mailbox, email string) bool {
	for _, c := range mb.Contacts {
		if !c.Deleted && strings.EqualFold(c.Email, email) {
			return true
		}
	}
	return false
}

// personJSON is a contact in the People API's shape.
func personJSON(resource, etag, given, family, email, phone, org, title string, deleted bool) map[string]any {
	p := map[string]any{"resourceName": resource, "etag": etag}
	if deleted {
		p["metadata"] = map[string]any{"deleted": true}
		return p
	}
	if given != "" || family != "" {
		p["names"] = []map[string]string{{"displayName": strings.TrimSpace(given + " " + family), "givenName": given, "familyName": family}}
	}
	if email != "" {
		p["emailAddresses"] = []map[string]string{{"value": email}}
	}
	if phone != "" {
		canonical := "+" + strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, phone)
		p["phoneNumbers"] = []map[string]string{{"value": phone, "canonicalForm": canonical}}
	}
	if org != "" || title != "" {
		p["organizations"] = []map[string]string{{"name": org, "title": title}}
	}
	return p
}

func contactJSON(c *gContact) map[string]any {
	return personJSON(c.ID, c.Etag, c.Given, c.Family, c.Email, c.Phone, c.Org, c.Title, c.Deleted)
}

func castJSON(kind string, p *person) map[string]any {
	sum := sha256.Sum256([]byte(kind + p.Email))
	return personJSON(fmt.Sprintf("%s/%d", kind, binary.BigEndian.Uint32(sum[:4])), "", p.First, p.Last, p.Email, p.Phone, p.Org, p.Title, false)
}

// matches is how Google's people search matches: the query as the start of
// any word of the name, the address, or the organization.
func matches(query string, fields ...string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return false
	}
	for _, f := range fields {
		f = strings.ToLower(f)
		if strings.HasPrefix(f, q) {
			return true
		}
		for _, word := range strings.FieldsFunc(f, func(r rune) bool { return r == ' ' || r == '@' || r == '.' || r == '-' || r == '&' }) {
			if strings.HasPrefix(word, q) {
				return true
			}
		}
	}
	return false
}

func pageSize(c *call, def int) int {
	n, err := strconv.Atoi(c.r.URL.Query().Get("pageSize"))
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// ── People ───────────────────────────────────────────────────────────────────

func (s *Server) searchContacts(c *call) {
	s.workspaceOf(c.mb)
	q := c.r.URL.Query().Get("query")
	results := []map[string]any{}
	for _, ct := range c.mb.Contacts {
		if !ct.Deleted && matches(q, ct.name(), ct.Email, ct.Org) && len(results) < pageSize(c, 10) {
			results = append(results, map[string]any{"person": contactJSON(ct)})
		}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) searchOtherContacts(c *call) {
	s.workspaceOf(c.mb)
	q := c.r.URL.Query().Get("query")
	results := []map[string]any{}
	for _, p := range s.cast {
		if p.Email == c.mb.Email || s.saved(c.mb, p.Email) || domainOf(p.Email) == s.opts.Domain {
			continue
		}
		if matches(q, p.Name, p.Email) && len(results) < pageSize(c, 10) {
			// Other contacts carry only what Gmail saw: a name and an address.
			results = append(results, map[string]any{"person": personJSON("otherContacts/"+strings.TrimPrefix(castJSON("o", p)["resourceName"].(string), "o/"), "", p.First, p.Last, p.Email, "", "", "", false)})
		}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) searchDirectory(c *call) {
	q := c.r.URL.Query().Get("query")
	people := []map[string]any{}
	seen := map[string]bool{c.mb.Email: true}
	for _, p := range s.cast {
		if domainOf(p.Email) == s.opts.Domain && !seen[p.Email] && matches(q, p.Name, p.Email) {
			seen[p.Email] = true
			people = append(people, castJSON("people", p))
		}
	}
	emails := make([]string, 0, len(s.st.Mailboxes))
	for e := range s.st.Mailboxes {
		emails = append(emails, e)
	}
	sort.Strings(emails)
	for _, e := range emails {
		mb := s.st.Mailboxes[e]
		if domainOf(e) != s.opts.Domain || seen[e] || !matches(q, mb.Name, e) {
			continue
		}
		seen[e] = true
		given, family, _ := strings.Cut(mb.Name, " ")
		sum := sha256.Sum256([]byte("dir" + e))
		people = append(people, personJSON(fmt.Sprintf("people/%d", binary.BigEndian.Uint32(sum[:4])), "", given, family, e, "", "SF Luv", "", false))
	}
	if n := pageSize(c, 10); len(people) > n {
		people = people[:n]
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"people": people})
}

// listConnections lists saved contacts, all of them or (with a sync token)
// what changed since it was issued, deletions included.
func (s *Server) listConnections(c *call) {
	s.workspaceOf(c.mb)
	q := c.r.URL.Query()
	var since uint64
	incremental := false
	if tok := q.Get("syncToken"); tok != "" {
		n, err := strconv.ParseUint(strings.TrimPrefix(tok, "mock-sync-"), 10, 64)
		if err != nil || !strings.HasPrefix(tok, "mock-sync-") || n > c.mb.ContactSeq {
			gmailError(c.w, http.StatusBadRequest, "Sync token is expired. Clear local cache and retry call without the sync token.")
			return
		}
		since, incremental = n, true
	}
	list := []*gContact{}
	for _, ct := range c.mb.Contacts {
		if incremental && ct.Seq > since {
			list = append(list, ct)
		} else if !incremental && !ct.Deleted {
			list = append(list, ct)
		}
	}
	offset, _ := strconv.Atoi(q.Get("pageToken"))
	size := pageSize(c, 100)
	if offset > len(list) {
		offset = len(list)
	}
	end := min(offset+size, len(list))
	out := map[string]any{"totalItems": len(list)}
	conns := []map[string]any{}
	for _, ct := range list[offset:end] {
		conns = append(conns, contactJSON(ct))
	}
	out["connections"] = conns
	if end < len(list) {
		out["nextPageToken"] = strconv.Itoa(end)
	} else if q.Get("requestSyncToken") == "true" {
		out["nextSyncToken"] = fmt.Sprintf("mock-sync-%d", c.mb.ContactSeq)
	}
	writeJSON(c.w, http.StatusOK, out)
}

func (s *Server) createContact(c *call) {
	s.workspaceOf(c.mb)
	var in crmmail.Person
	if err := json.Unmarshal(c.body, &in); err != nil {
		gmailError(c.w, http.StatusBadRequest, "Invalid JSON payload received.")
		return
	}
	ct := &gContact{}
	ct.Given, ct.Family = in.GivenFamily()
	if emails := in.Emails(); len(emails) > 0 {
		ct.Email = emails[0]
	}
	if phones := in.Phones(); len(phones) > 0 {
		ct.Phone = phones[0]
	}
	ct.Org, ct.Title = in.Org()
	if ct.name() == "" && ct.Email == "" {
		gmailError(c.w, http.StatusBadRequest, "Request must contain at least one name or email address.")
		return
	}
	s.addContact(c.mb, ct)
	s.logf("mock gmail: %s saved %s to its contacts", c.mb.Email, ct.Email)
	writeJSON(c.w, http.StatusOK, contactJSON(ct))
}

// More fictional people, for the panel's "add a contact".
var extraContacts = []gContact{
	{Given: "Rosa", Family: "Delgado", Email: "rosa@marigoldmarket.example", Phone: "+1 415 555 0171", Org: "Marigold Market", Title: "Co-owner"},
	{Given: "Felix", Family: "Hartmann", Email: "felix@tidepoolarts.example", Phone: "+1 415 555 0184", Org: "Tidepool Arts Collective", Title: "Curator"},
	{Given: "Imani", Family: "Brooks", Email: "imani.brooks@cedarlanefund.example", Phone: "+1 415 555 0112", Org: "Cedar Lane Fund", Title: "Grants Manager"},
	{Given: "Tomás", Family: "Ibarra", Email: "tomas@saltwaterbikes.example", Phone: "+1 415 555 0193", Org: "Saltwater Bike Co-op", Title: "Mechanic"},
	{Given: "Hana", Family: "Sato", Email: "hana@paperlanternpress.example", Phone: "+1 415 555 0147", Org: "Paper Lantern Press", Title: "Editor"},
}

// ── Calendar ─────────────────────────────────────────────────────────────────

type eventTimeJSON struct {
	DateTime string `json:"dateTime,omitempty"`
	Date     string `json:"date,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

func (t eventTimeJSON) parse() (time.Time, bool) {
	if t.DateTime != "" {
		v, err := time.Parse(time.RFC3339, t.DateTime)
		return v, err == nil
	}
	if t.Date != "" {
		v, err := time.Parse("2006-01-02", t.Date)
		return v, err == nil
	}
	return time.Time{}, false
}

// replyFor is how a cast member answers an invitation: mostly yes, now and
// then maybe or no, always the same answer for the same meeting.
func replyFor(email, eventID string) string {
	sum := sha256.Sum256([]byte(email + "|" + eventID))
	switch n := sum[0] % 20; {
	case n < 14:
		return "accepted"
	case n < 17:
		return "tentative"
	default:
		return "declined"
	}
}

// answer has invited cast members reply once their reply delay has passed.
func (s *Server) answer(ev *calEvent, now time.Time) {
	if ev.Status == "cancelled" || now.Sub(ev.Invited) < s.opts.ReplyDelay {
		return
	}
	for i := range ev.Attendees {
		a := &ev.Attendees[i]
		if a.Response == "needsAction" && s.byMail[a.Email] != nil {
			a.Response = replyFor(a.Email, ev.ID)
			s.dirty = true
		}
	}
}

func (s *Server) eventJSON(mb *mailbox, ev *calEvent) map[string]any {
	out := map[string]any{
		"id":        ev.ID,
		"status":    ev.Status,
		"htmlLink":  fmt.Sprintf("%s/event/%s/%s", s.opts.BaseURL, mb.Email, ev.ID),
		"summary":   ev.Summary,
		"start":     eventTimeJSON{DateTime: ev.Start.Format(time.RFC3339), TimeZone: crmmail.CalendarZone},
		"end":       eventTimeJSON{DateTime: ev.End.Format(time.RFC3339), TimeZone: crmmail.CalendarZone},
		"updated":   ev.Updated.Format(time.RFC3339),
		"organizer": map[string]any{"email": mb.Email, "self": true},
	}
	if ev.Description != "" {
		out["description"] = ev.Description
	}
	if ev.Location != "" {
		out["location"] = ev.Location
	}
	if len(ev.Attendees) > 0 {
		list := []map[string]any{{"email": mb.Email, "organizer": true, "self": true, "responseStatus": "accepted"}}
		for _, a := range ev.Attendees {
			item := map[string]any{"email": a.Email, "responseStatus": a.Response}
			if a.Name != "" {
				item["displayName"] = a.Name
			}
			list = append(list, item)
		}
		out["attendees"] = list
	}
	if ev.Meet != "" {
		out["hangoutLink"] = ev.Meet
		out["conferenceData"] = map[string]any{"entryPoints": []map[string]string{{"entryPointType": "video", "uri": ev.Meet}}}
	}
	if len(ev.Private) > 0 {
		out["extendedProperties"] = map[string]any{"private": ev.Private}
	}
	return out
}

type eventInput struct {
	Summary     *string        `json:"summary"`
	Description *string        `json:"description"`
	Location    *string        `json:"location"`
	Start       *eventTimeJSON `json:"start"`
	End         *eventTimeJSON `json:"end"`
	Attendees   *[]struct {
		Email          string `json:"email"`
		DisplayName    string `json:"displayName"`
		ResponseStatus string `json:"responseStatus"`
		Organizer      bool   `json:"organizer"`
		Self           bool   `json:"self"`
	} `json:"attendees"`
	ConferenceData *struct {
		CreateRequest *struct {
			RequestId string `json:"requestId"`
		} `json:"createRequest"`
	} `json:"conferenceData"`
	ExtendedProperties *struct {
		Private map[string]string `json:"private"`
	} `json:"extendedProperties"`
}

// apply writes what a request carries onto an event, and says whether the
// guests should hear about it.
func (s *Server) apply(c *call, mb *mailbox, ev *calEvent, in eventInput) (string, bool) {
	if in.Summary != nil {
		ev.Summary = *in.Summary
	}
	if in.Description != nil {
		ev.Description = *in.Description
	}
	if in.Location != nil {
		ev.Location = *in.Location
	}
	if in.Start != nil {
		t, ok := in.Start.parse()
		if !ok {
			return "Invalid start time.", false
		}
		ev.Start = t
	}
	if in.End != nil {
		t, ok := in.End.parse()
		if !ok {
			return "Invalid end time.", false
		}
		ev.End = t
	}
	if !ev.End.After(ev.Start) {
		return "The specified time range is empty.", false
	}
	if in.Attendees != nil {
		before := map[string]string{}
		for _, a := range ev.Attendees {
			before[a.Email] = a.Response
		}
		ev.Attendees = nil
		for _, a := range *in.Attendees {
			email := strings.ToLower(strings.TrimSpace(a.Email))
			if email == "" || email == mb.Email || a.Organizer || a.Self {
				continue
			}
			if _, ok := cleanEmail(email); !ok {
				return "Invalid attendee email.", false
			}
			response := a.ResponseStatus
			if response == "" {
				response = before[email]
			}
			if response == "" {
				response = "needsAction"
			}
			ev.Attendees = append(ev.Attendees, calAttendee{Email: email, Name: a.DisplayName, Response: response})
		}
	}
	if in.ConferenceData != nil && in.ConferenceData.CreateRequest != nil && ev.Meet == "" && c.r.URL.Query().Get("conferenceDataVersion") == "1" {
		code := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' {
				return r
			}
			return 'a' + r%26
		}, strings.ToLower(randToken(10)))
		ev.Meet = fmt.Sprintf("%s/meet/%s-%s-%s", s.opts.BaseURL, code[:3], code[3:7], code[7:10])
	}
	if in.ExtendedProperties != nil && in.ExtendedProperties.Private != nil {
		ev.Private = in.ExtendedProperties.Private
	}
	ev.Updated = c.now
	return "", c.r.URL.Query().Get("sendUpdates") == "all"
}

func (s *Server) notifyGuests(mb *mailbox, ev *calEvent, what string, now time.Time) {
	if len(ev.Attendees) == 0 {
		return
	}
	ev.Invited = now
	names := []string{}
	for _, a := range ev.Attendees {
		names = append(names, a.Email)
	}
	s.logf("mock gmail: %s %s %q to %s", mb.Email, what, ev.Summary, strings.Join(names, ", "))
}

func (s *Server) insertEvent(c *call) {
	s.workspaceOf(c.mb)
	var in eventInput
	if err := json.Unmarshal(c.body, &in); err != nil {
		gmailError(c.w, http.StatusBadRequest, "Invalid JSON payload received.")
		return
	}
	if in.Start == nil || in.End == nil {
		gmailError(c.w, http.StatusBadRequest, "Missing time range.")
		return
	}
	ev := &calEvent{ID: strings.ToLower(randToken(26)), Status: "confirmed", Created: c.now, Invited: c.now}
	problem, notify := s.apply(c, c.mb, ev, in)
	if problem != "" {
		gmailError(c.w, http.StatusBadRequest, problem)
		return
	}
	c.mb.Events[ev.ID] = ev
	s.dirty = true
	if notify {
		s.notifyGuests(c.mb, ev, "invited", c.now)
	}
	writeJSON(c.w, http.StatusOK, s.eventJSON(c.mb, ev))
}

func (s *Server) eventFor(c *call) *calEvent {
	s.workspaceOf(c.mb)
	ev := c.mb.Events[c.r.PathValue("id")]
	if ev == nil {
		gmailError(c.w, http.StatusNotFound, "Not Found")
		return nil
	}
	s.answer(ev, c.now)
	return ev
}

func (s *Server) getEvent(c *call) {
	if ev := s.eventFor(c); ev != nil {
		writeJSON(c.w, http.StatusOK, s.eventJSON(c.mb, ev))
	}
}

func (s *Server) patchEvent(c *call) {
	ev := s.eventFor(c)
	if ev == nil {
		return
	}
	if ev.Status == "cancelled" {
		gmailError(c.w, http.StatusGone, "Resource has been deleted")
		return
	}
	var in eventInput
	if err := json.Unmarshal(c.body, &in); err != nil {
		gmailError(c.w, http.StatusBadRequest, "Invalid JSON payload received.")
		return
	}
	saved := *ev
	saved.Attendees = append([]calAttendee(nil), ev.Attendees...)
	problem, notify := s.apply(c, c.mb, ev, in)
	if problem != "" {
		*ev = saved
		gmailError(c.w, http.StatusBadRequest, problem)
		return
	}
	s.dirty = true
	if notify {
		s.notifyGuests(c.mb, ev, "updated", c.now)
	}
	writeJSON(c.w, http.StatusOK, s.eventJSON(c.mb, ev))
}

func (s *Server) deleteEvent(c *call) {
	ev := s.eventFor(c)
	if ev == nil {
		return
	}
	if ev.Status == "cancelled" {
		gmailError(c.w, http.StatusGone, "Resource has been deleted")
		return
	}
	ev.Status = "cancelled"
	ev.Updated = c.now
	s.dirty = true
	if c.r.URL.Query().Get("sendUpdates") == "all" {
		s.notifyGuests(c.mb, ev, "cancelled", c.now)
	}
	c.w.WriteHeader(http.StatusNoContent)
}

// ── Pages: an event, a Meet link ─────────────────────────────────────────────

func (s *Server) handleEventPage(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	mb := s.st.Mailboxes[strings.ToLower(r.PathValue("mailbox"))]
	var ev *calEvent
	if mb != nil && mb.Events != nil {
		ev = mb.Events[r.PathValue("id")]
		if ev != nil {
			s.answer(ev, time.Now())
			s.flush()
		}
	}
	var view map[string]any
	if ev != nil {
		view = map[string]any{"Mailbox": mb.Email, "Ev": ev, "Prefix": s.prefix,
			"When": ev.Start.Format("Mon Jan 2, 2006 3:04 PM") + " – " + ev.End.Format("3:04 PM MST")}
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if view == nil {
		w.WriteHeader(http.StatusNotFound)
		_ = signInErrorPage.Execute(w, "There's no such event in the mock calendar.")
		return
	}
	_ = eventPage.Execute(w, view)
}

func (s *Server) handleMeetPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = meetPage.Execute(w, r.PathValue("code"))
}

var eventPage = template.Must(template.Must(pageTemplates.Clone()).New("event").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Ev.Summary}} · Mock Calendar</title><style>{{template "css"}}</style></head>
<body><main>
<p class="tag">Mock Google Calendar for local testing. Nothing here reaches Google.</p>
<h1>{{if .Ev.Summary}}{{.Ev.Summary}}{{else}}(No title){{end}}</h1>
<p class="sub">{{.When}}{{if eq .Ev.Status "cancelled"}} · <span class="error">cancelled</span>{{end}}</p>
{{if .Ev.Location}}<p>{{.Ev.Location}}</p>{{end}}
{{if .Ev.Meet}}<p><a href="{{.Ev.Meet}}">{{.Ev.Meet}}</a></p>{{end}}
{{if .Ev.Description}}<p style="white-space:pre-wrap">{{.Ev.Description}}</p>{{end}}
<h2>Guests</h2>
<p>{{.Mailbox}} <span class="hint">organizer</span></p>
{{range .Ev.Attendees}}<p>{{if .Name}}{{.Name}} &lt;{{.Email}}&gt;{{else}}{{.Email}}{{end}} <span class="hint">{{.Response}}</span></p>
{{else}}<p class="hint">Nobody else invited.</p>{{end}}
<p class="foot"><a href="{{.Prefix}}/">Back to the mock's control panel</a></p>
</main></body></html>`))

var meetPage = template.Must(template.Must(pageTemplates.Clone()).New("meet").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mock Meet</title><style>{{template "css"}}</style></head>
<body><main>
<p class="tag">Mock Google Meet for local testing. Nothing here reaches Google.</p>
<h1>{{.}}</h1>
<p class="sub">A real meeting would have a Google Meet call here. There's nothing to join in the mock.</p>
</main></body></html>`))

// ── Panel actions ────────────────────────────────────────────────────────────

func (s *Server) nextEvent(mb *mailbox, now time.Time) *calEvent {
	var next *calEvent
	for _, ev := range mb.Events {
		if ev.Status != "cancelled" && ev.End.After(now) && (next == nil || ev.Start.Before(next.Start)) {
			next = ev
		}
	}
	return next
}

// workspaceAction runs the panel's calendar and contacts buttons.
func (s *Server) workspaceAction(action string, mb *mailbox, now time.Time) (string, bool) {
	s.workspaceOf(mb)
	live := []*gContact{}
	for _, c := range mb.Contacts {
		if !c.Deleted {
			live = append(live, c)
		}
	}
	pick := func() *gContact {
		if len(live) == 0 {
			return nil
		}
		return live[int(now.UnixNano()/1000)%len(live)]
	}
	switch action {
	case "contact-add":
		for _, x := range extraContacts {
			if !s.saved(mb, x.Email) {
				c := x
				s.addContact(mb, &c)
				return fmt.Sprintf("Added %s to %s's Google contacts.", c.name(), mb.Email), true
			}
		}
		return "Every extra contact is already saved; delete one first.", true
	case "contact-change":
		c := pick()
		if c == nil {
			return "There are no contacts to change.", true
		}
		if strings.HasPrefix(c.Title, "Senior ") {
			c.Title = strings.TrimPrefix(c.Title, "Senior ")
		} else {
			c.Title = "Senior " + c.Title
		}
		s.touchContact(mb, c)
		return fmt.Sprintf("Changed %s's job title to %q in %s's Google contacts.", c.name(), c.Title, mb.Email), true
	case "contact-delete":
		c := pick()
		if c == nil {
			return "There are no contacts to delete.", true
		}
		c.Deleted = true
		s.touchContact(mb, c)
		return fmt.Sprintf("Deleted %s from %s's Google contacts.", c.name(), mb.Email), true
	case "event-move":
		ev := s.nextEvent(mb, now)
		if ev == nil {
			return "There's no upcoming meeting on " + mb.Email + "'s calendar.", true
		}
		ev.Start, ev.End, ev.Updated = ev.Start.Add(time.Hour), ev.End.Add(time.Hour), now
		s.dirty = true
		return fmt.Sprintf("Moved %q an hour later in Google Calendar, as its organizer might.", ev.Summary), true
	case "event-cancel":
		ev := s.nextEvent(mb, now)
		if ev == nil {
			return "There's no upcoming meeting on " + mb.Email + "'s calendar.", true
		}
		ev.Status, ev.Updated = "cancelled", now
		s.dirty = true
		return fmt.Sprintf("Cancelled %q in Google Calendar.", ev.Summary), true
	}
	return "", false
}

// upcoming lists a mailbox's next events, for the panel.
func (s *Server) upcoming(mb *mailbox, now time.Time) []panelEvent {
	out := []panelEvent{}
	for _, ev := range mb.Events {
		if ev.End.Before(now.Add(-24 * time.Hour)) {
			continue
		}
		s.answer(ev, now)
		replies := map[string]int{}
		for _, a := range ev.Attendees {
			replies[a.Response]++
		}
		parts := []string{}
		for _, k := range []string{"accepted", "tentative", "declined", "needsAction"} {
			if replies[k] > 0 {
				label := k
				if k == "needsAction" {
					label = "no reply"
				}
				parts = append(parts, fmt.Sprintf("%d %s", replies[k], label))
			}
		}
		out = append(out, panelEvent{Summary: ev.Summary, When: ev.Start.Format("Mon Jan 2 3:04 PM"), Link: fmt.Sprintf("%s/event/%s/%s", s.prefix, mb.Email, ev.ID),
			Cancelled: ev.Status == "cancelled", Replies: strings.Join(parts, ", "), at: ev.Start})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

type panelEvent struct {
	Summary, When, Link, Replies string
	Cancelled                    bool
	at                           time.Time
}
