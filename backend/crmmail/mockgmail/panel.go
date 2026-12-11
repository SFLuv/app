package mockgmail

import (
	"encoding/csv"
	"fmt"
	"html/template"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// The control panel at the mock's root: a page for poking the mailboxes the
// CRM is connected to (new mail, revoked grants, rate limits) and the cast as
// a CSV the CRM can import, so its contact suggestions match the mock mail.

type panelMailbox struct {
	Email, Name                          string
	Threads, Unread, Connections, Coming int
	RateLimited                          bool
	Contacts                             int
	Events                               []panelEvent
}

type panelView struct {
	Prefix     string
	BaseURL    string
	Domain     string
	Notice     string
	ReplyDelay string
	Persisted  bool
	Mailboxes  []panelMailbox
	Cast       []*person
}

func (s *Server) handlePanel(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	ms := now.UnixMilli()
	s.mu.Lock()
	s.promoteDue(now)
	view := panelView{Prefix: s.prefix, BaseURL: s.opts.BaseURL, Domain: s.opts.Domain, Notice: r.URL.Query().Get("notice"),
		ReplyDelay: s.opts.ReplyDelay.String(), Persisted: s.opts.StatePath != "", Cast: s.cast}
	for _, mb := range s.st.Mailboxes {
		row := panelMailbox{Email: mb.Email, Name: mb.Name, RateLimited: mb.RateLimited}
		for _, msgs := range threadsOf(mb, ms) {
			row.Threads++
			for _, m := range msgs {
				if m.has("INBOX") && m.has("UNREAD") && !m.spamOrTrash() {
					row.Unread++
					break
				}
			}
		}
		for _, m := range mb.Messages {
			if !m.visible(ms) {
				row.Coming++
			}
		}
		for _, g := range s.st.Grants {
			if g.Email == mb.Email && !g.Revoked {
				row.Connections++
			}
		}
		s.workspaceOf(mb)
		for _, c := range mb.Contacts {
			if !c.Deleted {
				row.Contacts++
			}
		}
		row.Events = s.upcoming(mb, now)
		view.Mailboxes = append(view.Mailboxes, row)
	}
	s.flush()
	s.mu.Unlock()
	sort.Slice(view.Mailboxes, func(i, j int) bool { return view.Mailboxes[i].Email < view.Mailboxes[j].Email })
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := panelPage.Execute(w, view); err != nil {
		s.logf("mock gmail: control panel: %v", err)
	}
}

func (s *Server) handlePanelAction(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	_ = r.ParseForm()
	email := strings.ToLower(strings.TrimSpace(r.PostForm.Get("email")))
	now := time.Now()
	s.mu.Lock()
	s.promoteDue(now)
	notice := s.panelAction(r.PathValue("action"), email, now)
	s.flush()
	s.mu.Unlock()
	s.logf("mock gmail: %s", notice)
	http.Redirect(w, r, s.prefix+"/?notice="+url.QueryEscape(notice), http.StatusSeeOther)
}

func (s *Server) panelAction(action, email string, now time.Time) string {
	mb := s.st.Mailboxes[email]
	if mb == nil {
		return "There's no mailbox for " + email + "."
	}
	if notice, ok := s.workspaceAction(action, mb, now); ok {
		return notice
	}
	switch action {
	case "deliver":
		return s.deliverRandom(mb, now)
	case "revoke":
		n := 0
		for _, g := range s.st.Grants {
			if g.Email == email && !g.Revoked {
				s.revokeGrant(g)
				n++
			}
		}
		return fmt.Sprintf("Revoked %d connection(s) to %s. The CRM will ask to connect it again.", n, email)
	case "ratelimit":
		mb.RateLimited = !mb.RateLimited
		s.dirty = true
		if mb.RateLimited {
			return "Rate limiting is on for " + email + ": its Gmail calls now get 429."
		}
		return "Rate limiting is off for " + email + "."
	case "reset":
		s.resetMailbox(mb, now)
		return "Reset " + email + " to its seeded mail."
	case "delete":
		for id, g := range s.st.Grants {
			if g.Email == email {
				s.revokeGrant(g)
				delete(s.st.Grants, id)
			}
		}
		delete(s.st.Mailboxes, email)
		s.dirty = true
		return "Deleted " + email + " and its connections."
	}
	return "Unknown action " + action + "."
}

// deliverRandom has someone from the cast write in: half the time as a reply
// in a recent thread they're already part of, otherwise as a new thread.
func (s *Server) deliverRandom(mb *mailbox, now time.Time) string {
	ms := now.UnixMilli()
	type option struct {
		thread string
		who    *person
		parent *message
	}
	var options []option
	for tid, msgs := range threadsOf(mb, ms) {
		var parent *message
		for i := len(msgs) - 1; i >= 0; i-- {
			if !msgs[i].has("DRAFT") {
				parent = msgs[i]
				break
			}
		}
		if parent == nil || parent.spamOrTrash() || now.Sub(time.UnixMilli(parent.Internal)) > 14*day {
			continue
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			if p := s.byMail[s.parsed(msgs[i]).fromAddr]; p != nil && p.Email != mb.Email {
				options = append(options, option{tid, p, parent})
				break
			}
		}
	}
	sort.Slice(options, func(i, j int) bool { return options[i].thread < options[j].thread })
	if len(options) > 0 && rand.IntN(2) == 0 {
		o := options[rand.IntN(len(options))]
		parent := s.parsed(o.parent)
		raw := s.composeReply(o.who, parent, time.UnixMilli(o.parent.Internal), mailAddress(mb.Name, mb.Email), now)
		s.addMessage(mb, raw, o.thread, []string{"INBOX", "UNREAD"}, now)
		return fmt.Sprintf("%s replied to %s in “%s”.", o.who.Name, mb.Email, parent.subject)
	}
	var cast []*person
	for _, p := range s.cast {
		if p.Email != mb.Email {
			cast = append(cast, p)
		}
	}
	p := cast[rand.IntN(len(cast))]
	s.addMessage(mb, s.composeFresh(p, mb, now), "", []string{"INBOX", "UNREAD"}, now)
	return fmt.Sprintf("%s wrote to %s: “%s”.", p.Name, mb.Email, p.topic[0])
}

func (s *Server) handlePeopleCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="mock-gmail-people.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.WriteAll(s.peopleRows())
}

var panelPage = template.Must(template.Must(pageTemplates.Clone()).New("panel").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mock Gmail</title><style>{{template "css"}}</style></head>
<body><main class="wide">
<p class="tag">Mock Gmail for local testing. Nothing here reaches Google.</p>
<h1>Mock Gmail</h1>
<p class="sub">Serving Google sign-in, the Gmail API, Google Calendar and the People API at <code>{{.BaseURL}}</code> for the {{.Domain}} CRM.
Mailboxes appear when someone signs in through the CRM's Connect Gmail.
People in the cast reply about {{.ReplyDelay}} after you write to them.
{{if .Persisted}}Everything is saved across restarts.{{else}}Nothing is saved: a restart starts over.{{end}}</p>
{{if .Notice}}<p class="notice">{{.Notice}}</p>{{end}}

<h2>Mailboxes</h2>
{{if .Mailboxes}}<div class="scroll"><table>
<tr><th>Mailbox</th><th>Threads</th><th>Unread in inbox</th><th>Connections</th><th></th></tr>
{{range .Mailboxes}}<tr>
<td><b>{{.Email}}</b><br><span class="hint">{{.Name}}{{if .Coming}} · {{.Coming}} repl{{if eq .Coming 1}}y{{else}}ies{{end}} on the way{{end}}{{if .RateLimited}} · <span class="error">rate limited</span>{{end}}</span></td>
<td>{{.Threads}}</td><td>{{.Unread}}</td><td>{{.Connections}}</td>
<td class="tools">
<form method="post" action="{{$.Prefix}}/panel/deliver"><input type="hidden" name="email" value="{{.Email}}"><button>Deliver a new message</button></form>
<form method="post" action="{{$.Prefix}}/panel/revoke"><input type="hidden" name="email" value="{{.Email}}"><button>Revoke its connections</button></form>
<form method="post" action="{{$.Prefix}}/panel/ratelimit"><input type="hidden" name="email" value="{{.Email}}"><button>Rate-limit {{if .RateLimited}}off{{else}}on{{end}}</button></form>
<form method="post" action="{{$.Prefix}}/panel/reset"><input type="hidden" name="email" value="{{.Email}}"><button>Reset mailbox</button></form>
<form method="post" action="{{$.Prefix}}/panel/delete"><input type="hidden" name="email" value="{{.Email}}"><button class="danger">Delete mailbox</button></form>
<br><span class="hint">Google Contacts ({{.Contacts}}):</span>
<form method="post" action="{{$.Prefix}}/panel/contact-add"><input type="hidden" name="email" value="{{.Email}}"><button>Add one</button></form>
<form method="post" action="{{$.Prefix}}/panel/contact-change"><input type="hidden" name="email" value="{{.Email}}"><button>Change one</button></form>
<form method="post" action="{{$.Prefix}}/panel/contact-delete"><input type="hidden" name="email" value="{{.Email}}"><button>Delete one</button></form>
<br><span class="hint">Calendar:</span>
<form method="post" action="{{$.Prefix}}/panel/event-move"><input type="hidden" name="email" value="{{.Email}}"><button>Move the next meeting an hour</button></form>
<form method="post" action="{{$.Prefix}}/panel/event-cancel"><input type="hidden" name="email" value="{{.Email}}"><button>Cancel the next meeting</button></form>
{{if .Events}}<ul class="hint">{{range .Events}}<li><a href="{{.Link}}">{{if .Summary}}{{.Summary}}{{else}}(No title){{end}}</a> · {{.When}}{{if .Cancelled}} · cancelled{{end}}{{if .Replies}} · {{.Replies}}{{end}}</li>{{end}}</ul>{{end}}
</td></tr>
{{end}}</table></div>
{{else}}<p class="hint">No mailboxes yet. Connect Gmail in the CRM's settings and sign in here with any address.</p>{{end}}

<h2>The cast</h2>
<p class="hint">The people the seeded mail is from. Import <a href="{{.Prefix}}/people.csv">people.csv</a> into the CRM's contacts so its suggestions and automatic linking match the mail.</p>
<div class="scroll"><table>
<tr><th>Name</th><th>Email</th><th>Title</th><th>Organization</th></tr>
{{range .Cast}}<tr><td>{{.Name}}</td><td>{{.Email}}</td><td>{{.Title}}</td><td>{{.Org}}</td></tr>
{{end}}</table></div>
</main></body></html>`))
