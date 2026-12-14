// Package mockgmail stands in for Google sign-in and the Gmail REST API, so
// the CRM's Gmail features can be tried on a local stack with no Google
// account.
//
// It is for local development only. It never makes a network call, every
// person and organization in its mailboxes is fictional, and the backend
// mounts it only when it is not running in production. It serves the subset
// of Google's endpoints that crmmail calls, with the same paths, request
// shapes and response fields, so the real client runs against it unchanged
// once crmmail.UseMock points at it.
package mockgmail

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SFLuv/app/backend/crmmail"
)

const (
	stateVersion = 1
	gmailScope   = "https://www.googleapis.com/auth/gmail.modify"
	accessTTL    = time.Hour
	codeTTL      = 10 * time.Minute
	uploadLimit  = 40 << 20
	jsonLimit    = 1 << 20
	day          = 24 * time.Hour
)

// Options configures the mock.
type Options struct {
	BaseURL      string // what crmmail.UseMock was given, e.g. http://localhost:8080/dev/gmail
	StatePath    string // JSON file mailboxes and grants persist to; "" keeps everything in memory
	ClientID     string // the OAuth client id/secret the backend uses (crmmail.MockClientID/Secret by default)
	ClientSecret string
	Domain       string        // the Workspace domain the CRM allows, e.g. sfluv.org
	ReplyDelay   time.Duration // how long a mock correspondent takes to answer; 0 means 45s
	Logf         func(format string, args ...any)
}

// Server is the mock. All of its state sits behind one mutex: it serves one
// developer's browser and backend, where simplicity matters more than
// throughput.
type Server struct {
	opts   Options
	prefix string // the path BaseURL is served under, for links and redirects

	mu    sync.Mutex
	st    *state
	dirty bool
	codes map[string]*authCode // sign-in codes live only in memory
	ids   map[string]bool      // every message and draft id ever handed out

	cast   []*person
	byMail map[string]*person

	mux *http.ServeMux
}

// state is everything that persists.
type state struct {
	Version   int                     `json:"version"`
	History   uint64                  `json:"history"`
	Seq       uint64                  `json:"seq"`
	Mailboxes map[string]*mailbox     `json:"mailboxes"`
	Grants    map[string]*grant       `json:"grants"`
	Tokens    map[string]*accessToken `json:"access_tokens"`
}

type mailbox struct {
	Email       string              `json:"email"`
	Name        string              `json:"name"`
	Created     time.Time           `json:"created"`
	RateLimited bool                `json:"rate_limited"`
	Labels      []*userLabel        `json:"labels"`
	LabelSeq    int                 `json:"label_seq"`
	Messages    map[string]*message `json:"messages"`
	Drafts      map[string]string   `json:"drafts"` // draft id → message id
	// Its calendar and contacts (workspace.go).
	Events         map[string]*calEvent `json:"events,omitempty"`
	Contacts       []*gContact          `json:"contacts,omitempty"`
	ContactSeq     uint64               `json:"contact_seq,omitempty"`
	ContactsSeeded bool                 `json:"contacts_seeded,omitempty"`
}

type message struct {
	ID       string   `json:"id"`
	ThreadID string   `json:"thread_id"`
	Labels   []string `json:"labels"`
	Raw      []byte   `json:"raw"`
	Internal int64    `json:"internal_ms"`
	History  uint64   `json:"history"`
	Seq      uint64   `json:"seq"`
	// VisibleAt hides a scheduled reply until it is due, so it "arrives"
	// later without a timer that would not survive a restart.
	VisibleAt int64 `json:"visible_at_ms,omitempty"`

	parsed *parsedMessage
}

type userLabel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Text       string `json:"text_color"`
	Background string `json:"background_color"`
}

type grant struct {
	ID       string    `json:"id"`
	Email    string    `json:"email"`
	ClientID string    `json:"client_id"`
	Scope    string    `json:"scope"`
	Refresh  string    `json:"refresh_token"`
	Revoked  bool      `json:"revoked"`
	Created  time.Time `json:"created"`
}

type accessToken struct {
	Grant   string    `json:"grant"`
	Expires time.Time `json:"expires"`
}

func freshState() *state {
	return &state{
		Version:   stateVersion,
		Mailboxes: map[string]*mailbox{},
		Grants:    map[string]*grant{},
		Tokens:    map[string]*accessToken{},
	}
}

// New builds the mock and loads its saved state, if any.
func New(opts Options) (*Server, error) {
	opts.BaseURL = strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	prefix := ""
	if opts.BaseURL != "" {
		u, err := url.Parse(opts.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("mockgmail: BaseURL %q isn't a URL: %w", opts.BaseURL, err)
		}
		prefix = strings.TrimRight(u.Path, "/")
	}
	if opts.ClientID == "" {
		opts.ClientID = crmmail.MockClientID
	}
	if opts.ClientSecret == "" {
		opts.ClientSecret = crmmail.MockClientSecret
	}
	opts.Domain = strings.ToLower(strings.TrimSpace(opts.Domain))
	if opts.Domain == "" {
		opts.Domain = "sfluv.org"
	}
	if opts.ReplyDelay <= 0 {
		opts.ReplyDelay = 45 * time.Second
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	s := &Server{opts: opts, prefix: prefix, codes: map[string]*authCode{}, ids: map[string]bool{}}
	s.cast = newCast(opts.Domain)
	s.byMail = map[string]*person{}
	for _, p := range s.cast {
		s.byMail[p.Email] = p
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	s.routes()
	return s, nil
}

func (s *Server) logf(format string, args ...any) { s.opts.Logf(format, args...) }

// ServeHTTP serves the mock. It expects to be mounted behind
// http.StripPrefix, so paths arrive as /token, /gmail/v1/users/me/threads…
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "" {
		// The bare mount point: ServeMux would redirect to the host's root.
		u := *r.URL
		u.Path = "/"
		r2 := *r
		r2.URL = &u
		r = &r2
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	m := http.NewServeMux()
	csrf := http.NewCrossOriginProtection()

	m.HandleFunc("GET /{$}", s.handlePanel)
	m.HandleFunc("GET /people.csv", s.handlePeopleCSV)
	m.Handle("POST /panel/{action}", csrf.Handler(http.HandlerFunc(s.handlePanelAction)))

	m.HandleFunc("GET /o/oauth2/v2/auth", s.handleAuthorize)
	m.Handle("POST /o/oauth2/v2/auth/approve", csrf.Handler(http.HandlerFunc(s.handleApprove)))
	m.HandleFunc("POST /token", s.handleToken)
	m.HandleFunc("POST /revoke", s.handleRevoke)
	m.HandleFunc("/v1/userinfo", s.handleUserInfo)

	const g = "/gmail/v1/users/me"
	m.Handle("GET "+g+"/labels", s.api(0, s.listLabels))
	m.Handle("GET "+g+"/labels/{id}", s.api(0, s.getLabel))
	m.Handle("GET "+g+"/threads", s.api(0, s.listThreads))
	m.Handle("GET "+g+"/threads/{id}", s.api(0, s.getThread))
	m.Handle("POST "+g+"/threads/{id}/modify", s.api(jsonLimit, s.modifyThread))
	m.Handle("POST "+g+"/threads/{id}/trash", s.api(jsonLimit, s.trashThread))
	m.Handle("POST "+g+"/threads/{id}/untrash", s.api(jsonLimit, s.untrashThread))
	m.Handle("GET "+g+"/messages/{id}", s.api(0, s.getMessage))
	m.Handle("GET "+g+"/messages/{id}/attachments/{aid}", s.api(0, s.getAttachment))
	m.Handle("GET "+g+"/settings/sendAs", s.api(0, s.listSendAs))
	m.Handle("GET "+g+"/drafts", s.api(0, s.listDrafts))
	m.Handle("DELETE "+g+"/drafts/{id}", s.api(0, s.deleteDraft))

	const u = "/upload/gmail/v1/users/me"
	m.Handle("POST "+u+"/messages/send", s.api(uploadLimit, s.sendMessage))
	m.Handle("POST "+u+"/drafts", s.api(uploadLimit, s.createDraft))
	m.Handle("PUT "+u+"/drafts/{id}", s.api(uploadLimit, s.updateDraft))

	const cal = "/calendar/v3/calendars/primary/events"
	calendar := []string{crmmail.ScopeCalendar}
	m.Handle("POST "+cal, s.apiFor(jsonLimit, calendar, s.insertEvent))
	m.Handle("GET "+cal+"/{id}", s.apiFor(0, calendar, s.getEvent))
	m.Handle("PATCH "+cal+"/{id}", s.apiFor(jsonLimit, calendar, s.patchEvent))
	m.Handle("DELETE "+cal+"/{id}", s.apiFor(0, calendar, s.deleteEvent))
	m.HandleFunc("GET /event/{mailbox}/{id}", s.handleEventPage)
	m.HandleFunc("GET /meet/{code}", s.handleMeetPage)

	const people = "/people/v1"
	contacts := []string{crmmail.ScopeContacts}
	m.Handle("GET "+people+"/people:searchContacts", s.apiFor(0, contacts, s.searchContacts))
	m.Handle("GET "+people+"/otherContacts:search", s.apiFor(0, []string{crmmail.ScopeOtherContacts}, s.searchOtherContacts))
	m.Handle("GET "+people+"/people:searchDirectoryPeople", s.apiFor(0, []string{crmmail.ScopeDirectory}, s.searchDirectory))
	m.Handle("GET "+people+"/people/me/connections", s.apiFor(0, contacts, s.listConnections))
	m.Handle("POST "+people+"/people:createContact", s.apiFor(jsonLimit, contacts, s.createContact))

	notFound := func(w http.ResponseWriter, r *http.Request) {
		gmailError(w, http.StatusNotFound, "The mock doesn't implement "+r.Method+" "+r.URL.Path)
	}
	m.HandleFunc("/gmail/", notFound)
	m.HandleFunc("/upload/", notFound)
	m.HandleFunc("/calendar/v3/", notFound)
	m.HandleFunc("/people/v1/", notFound)
	s.mux = m
}

// ── Persistence ──────────────────────────────────────────────────────────────

func (s *Server) load() error {
	s.st = freshState()
	if s.opts.StatePath == "" {
		return nil
	}
	data, err := os.ReadFile(s.opts.StatePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("mockgmail: reading %s: %w", s.opts.StatePath, err)
	}
	var st state
	if err := json.Unmarshal(data, &st); err != nil || st.Version != stateVersion {
		if err == nil {
			err = fmt.Errorf("unknown version %d", st.Version)
		}
		s.logf("mock gmail: %s couldn't be read (%v); starting over with no mailboxes", s.opts.StatePath, err)
		s.dirty = true
		s.flush()
		return nil
	}
	if st.Mailboxes == nil {
		st.Mailboxes = map[string]*mailbox{}
	}
	if st.Grants == nil {
		st.Grants = map[string]*grant{}
	}
	if st.Tokens == nil {
		st.Tokens = map[string]*accessToken{}
	}
	for key, mb := range st.Mailboxes {
		if mb == nil {
			delete(st.Mailboxes, key)
			continue
		}
		if mb.Messages == nil {
			mb.Messages = map[string]*message{}
		}
		if mb.Drafts == nil {
			mb.Drafts = map[string]string{}
		}
		for id, m := range mb.Messages {
			if m == nil {
				delete(mb.Messages, id)
				continue
			}
			s.ids[id] = true
		}
		for id := range mb.Drafts {
			s.ids[id] = true
		}
	}
	s.st = &st
	return nil
}

// flush saves the state if anything changed. Callers hold s.mu.
func (s *Server) flush() {
	if !s.dirty {
		return
	}
	s.dirty = false
	if s.opts.StatePath == "" {
		return
	}
	s.pruneTokens(time.Now())
	data, err := json.Marshal(s.st)
	if err == nil {
		err = writeAtomic(s.opts.StatePath, data)
	}
	if err != nil {
		s.logf("mock gmail: couldn't save %s: %v", s.opts.StatePath, err)
	}
}

// writeAtomic replaces path in one step, so a crash mid-write never leaves a
// half-written state file behind.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp)
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// pruneTokens drops access tokens long expired, so the file doesn't grow
// with every refresh.
func (s *Server) pruneTokens(now time.Time) {
	for tok, at := range s.st.Tokens {
		if now.Sub(at.Expires) > day {
			delete(s.st.Tokens, tok)
		}
	}
}

// ── Messages ─────────────────────────────────────────────────────────────────

// touch records a change to a message. Gmail's historyId is one counter
// that every change moves forward.
func (s *Server) touch(m *message) {
	s.st.History++
	m.History = s.st.History
	s.dirty = true
}

// addMessage stores a raw message. An empty threadID starts a new thread,
// named after its first message as Gmail does.
func (s *Server) addMessage(mb *mailbox, raw []byte, threadID string, labels []string, at time.Time) *message {
	id := s.newID(at)
	if threadID == "" {
		threadID = id
	}
	s.st.Seq++
	m := &message{ID: id, ThreadID: threadID, Labels: slices.Clone(labels), Raw: raw, Internal: at.UnixMilli(), Seq: s.st.Seq}
	if m.Labels == nil {
		m.Labels = []string{}
	}
	mb.Messages[id] = m
	s.touch(m)
	return m
}

func (s *Server) deleteMessage(mb *mailbox, id string) {
	delete(mb.Messages, id)
	s.st.History++
	s.dirty = true
}

// promoteDue lets scheduled replies whose time has come arrive, moving the
// history counter as a real delivery would.
func (s *Server) promoteDue(now time.Time) {
	ms := now.UnixMilli()
	for _, mb := range s.st.Mailboxes {
		for _, m := range mb.Messages {
			if m.VisibleAt != 0 && m.VisibleAt <= ms {
				m.VisibleAt = 0
				s.touch(m)
				s.logf("mock gmail: a reply from %s arrived in %s", s.parsed(m).fromAddr, mb.Email)
			}
		}
	}
}

func (m *message) has(label string) bool { return slices.Contains(m.Labels, label) }

func (m *message) addLabel(label string) bool {
	if m.has(label) {
		return false
	}
	m.Labels = append(m.Labels, label)
	return true
}

func (m *message) removeLabel(label string) bool {
	i := slices.Index(m.Labels, label)
	if i < 0 {
		return false
	}
	m.Labels = slices.Delete(m.Labels, i, i+1)
	return true
}

func (m *message) visible(ms int64) bool { return m.VisibleAt == 0 || m.VisibleAt <= ms }

func (m *message) spamOrTrash() bool { return m.has("SPAM") || m.has("TRASH") }

func sortMessages(list []*message) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Internal != list[j].Internal {
			return list[i].Internal < list[j].Internal
		}
		return list[i].Seq < list[j].Seq
	})
}

// threadsOf groups a mailbox's visible messages by thread, oldest first.
func threadsOf(mb *mailbox, ms int64) map[string][]*message {
	out := map[string][]*message{}
	for _, m := range mb.Messages {
		if m.visible(ms) {
			out[m.ThreadID] = append(out[m.ThreadID], m)
		}
	}
	for _, list := range out {
		sortMessages(list)
	}
	return out
}

// threadMessages is one thread's visible messages, oldest first.
func threadMessages(mb *mailbox, id string, ms int64) []*message {
	var out []*message
	for _, m := range mb.Messages {
		if m.ThreadID == id && m.visible(ms) {
			out = append(out, m)
		}
	}
	sortMessages(out)
	return out
}

// ── Ids and tokens ───────────────────────────────────────────────────────────

// newID makes a 16-hex-digit id that, like Gmail's, sorts by time.
func (s *Server) newID(at time.Time) string {
	for {
		n := uint64(at.UnixMilli())<<20 | rand.Uint64N(1<<20)
		id := fmt.Sprintf("%016x", n)
		if !s.ids[id] {
			s.ids[id] = true
			return id
		}
	}
}

func (s *Server) newDraftID() string {
	for {
		id := "r" + strconv.FormatUint(1e18+rand.Uint64N(8e18), 10)
		if !s.ids[id] {
			s.ids[id] = true
			return id
		}
	}
}

func randToken(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rand.Uint32())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func randHex(n int) string {
	const digits = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = digits[rand.IntN(16)]
	}
	return string(b)
}

// Page tokens are offsets, wrapped so callers treat them as opaque.
func pageToken(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("o" + strconv.Itoa(offset)))
}

func readPageToken(tok string) (int, bool) {
	if tok == "" {
		return 0, true
	}
	b, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil || len(b) < 2 || b[0] != 'o' {
		return 0, false
	}
	n, err := strconv.Atoi(string(b[1:]))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func maxResults(q url.Values, def, limit int) int {
	n, err := strconv.Atoi(q.Get("maxResults"))
	if err != nil || n <= 0 {
		return def
	}
	return min(n, limit)
}

// ── Responses ────────────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var gmailStatus = map[int]string{
	400: "INVALID_ARGUMENT",
	401: "UNAUTHENTICATED",
	403: "PERMISSION_DENIED",
	404: "NOT_FOUND",
	413: "INVALID_ARGUMENT",
	429: "RESOURCE_EXHAUSTED",
	500: "INTERNAL",
}

// gmailError writes an error in the shape Google's APIs use.
func gmailError(w http.ResponseWriter, code int, msg string) {
	status := gmailStatus[code]
	if status == "" {
		status = "UNKNOWN"
	}
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mock-gmail", error="invalid_token"`)
	}
	writeJSON(w, code, map[string]any{"error": map[string]any{"code": code, "message": msg, "status": status}})
}

// call is one authenticated Gmail request.
type call struct {
	w    http.ResponseWriter
	r    *http.Request
	mb   *mailbox
	now  time.Time
	ms   int64
	body []byte
}

// api wraps a Gmail endpoint: it reads the body (before taking the lock, so
// a slow upload doesn't stall everything else), checks the bearer token and
// the mailbox's rate-limit switch, and saves whatever the handler changed.
func (s *Server) api(limit int64, h func(c *call)) http.Handler {
	return s.apiFor(limit, []string{gmailScope}, h)
}

// apiFor wraps an endpoint of any of the APIs, which needs one of scopes.
func (s *Server) apiFor(limit int64, scopes []string, h func(c *call)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		if limit > 0 {
			b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
			if err != nil {
				var tooBig *http.MaxBytesError
				if errors.As(err, &tooBig) {
					gmailError(w, http.StatusRequestEntityTooLarge, "Request payload size exceeds the limit")
					return
				}
				gmailError(w, http.StatusBadRequest, "The request body couldn't be read")
				return
			}
			body = b
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		now := time.Now()
		s.promoteDue(now)
		defer s.flush()
		g := s.grantFor(r, now)
		if g == nil {
			gmailError(w, http.StatusUnauthorized, "Request had invalid authentication credentials. Expected OAuth 2 access token, login cookie or other valid authentication credential.")
			return
		}
		granted := false
		for _, want := range scopes {
			granted = granted || hasScope(g.Scope, want)
		}
		if !granted {
			gmailError(w, http.StatusForbidden, "Request had insufficient authentication scopes.")
			return
		}
		mb := s.st.Mailboxes[g.Email]
		if mb.RateLimited {
			gmailError(w, http.StatusTooManyRequests, "Too many requests for this user (the mock's rate limit is switched on).")
			return
		}
		h(&call{w: w, r: r, mb: mb, now: now, ms: now.UnixMilli(), body: body})
	})
}
