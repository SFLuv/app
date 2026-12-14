package mockgmail

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"html/template"
	"net/http"
	"net/mail"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/crmmail"
)

// Google sign-in: the consent page, the token endpoint (codes with PKCE, and
// refresh), revocation and user info. Codes, refresh tokens and access
// tokens behave as Google's do: a code works once for ten minutes, an access
// token for an hour, and revoking either token ends the whole grant.

type authCode struct {
	email, client, redirect, challenge, scope string
	expires                                   time.Time
}

// authRequest is what the sign-in page carries from the authorize URL to
// its form.
type authRequest struct {
	ClientID    string
	RedirectURI string
	State       string
	Challenge   string
	Scope       string
	LoginHint   string
	// IncludeGranted adds what earlier sign-ins granted, as Google does
	// with include_granted_scopes=true.
	IncludeGranted bool
}

func (s *Server) checkAuth(v url.Values) (authRequest, string) {
	req := authRequest{
		ClientID:       v.Get("client_id"),
		RedirectURI:    v.Get("redirect_uri"),
		State:          v.Get("state"),
		Challenge:      v.Get("code_challenge"),
		Scope:          v.Get("scope"),
		LoginHint:      v.Get("login_hint"),
		IncludeGranted: v.Get("include_granted_scopes") == "true",
	}
	if subtle.ConstantTimeCompare([]byte(req.ClientID), []byte(s.opts.ClientID)) != 1 {
		return req, "Error 401: invalid_client. The OAuth client was not found."
	}
	if v.Get("response_type") != "code" {
		return req, "Error 400: unsupported_response_type. Only response_type=code is supported."
	}
	if v.Get("code_challenge_method") != "S256" || !validChallenge(req.Challenge) {
		return req, "Error 400: invalid_request. A PKCE code_challenge with code_challenge_method=S256 is required."
	}
	u, err := url.Parse(req.RedirectURI)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return req, "Error 400: redirect_uri_mismatch. The redirect_uri must be an http or https URL."
	}
	return req, ""
}

func validChallenge(c string) bool {
	if len(c) < 43 || len(c) > 128 {
		return false
	}
	for _, r := range c {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '~') {
			return false
		}
	}
	return true
}

func hasScope(scopes, want string) bool {
	for _, s := range strings.Fields(scopes) {
		if s == want {
			return true
		}
	}
	return false
}

type signInView struct {
	Action    string
	Req       authRequest
	AppHost   string
	Domain    string
	Mailboxes []string
	Picks     []string
	Services  []scopeChoice
	Error     string
}

// scopeChoice is one service the sign-in asks for, which the person can
// untick, as Google's own consent screen lets them.
type scopeChoice struct {
	Scope, Label string
}

// knownScopes are the services the mock can grant, in the order Google
// lists them.
var knownScopes = []scopeChoice{
	{gmailScope, "Gmail: read, send and organize your mail"},
	{crmmail.ScopeCalendar, "Google Calendar: create and change events on your calendars"},
	{crmmail.ScopeContacts, "Google Contacts: see your contacts and add new ones"},
	{crmmail.ScopeOtherContacts, "Other contacts: see the people you've emailed"},
	{crmmail.ScopeDirectory, "Directory: see the people in your organization"},
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	req, problem := s.checkAuth(r.URL.Query())
	if problem != "" {
		s.signInError(w, problem)
		return
	}
	s.renderSignIn(w, req, "")
}

func (s *Server) renderSignIn(w http.ResponseWriter, req authRequest, problem string) {
	s.mu.Lock()
	mailboxes := make([]string, 0, len(s.st.Mailboxes))
	for email := range s.st.Mailboxes {
		mailboxes = append(mailboxes, email)
	}
	s.mu.Unlock()
	sort.Strings(mailboxes)
	picks := []string{}
	for _, p := range []string{"partnerships@" + s.opts.Domain, "hello@" + s.opts.Domain, "someone@example.com"} {
		if !contains(mailboxes, p) {
			picks = append(picks, p)
		}
	}
	host := req.RedirectURI
	if u, err := url.Parse(req.RedirectURI); err == nil {
		host = u.Host
	}
	view := signInView{
		Action:    s.prefix + "/o/oauth2/v2/auth/approve",
		Req:       req,
		AppHost:   host,
		Domain:    s.opts.Domain,
		Mailboxes: mailboxes,
		Picks:     picks,
		Error:     problem,
	}
	for _, k := range knownScopes {
		if hasScope(req.Scope, k.Scope) {
			view.Services = append(view.Services, k)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := signInPage.Execute(w, view); err != nil {
		s.logf("mock gmail: sign-in page: %v", err)
	}
}

func (s *Server) signInError(w http.ResponseWriter, problem string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	_ = signInErrorPage.Execute(w, problem)
}

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.signInError(w, "Error 400: the sign-in form couldn't be read.")
		return
	}
	f := r.PostForm
	req, problem := s.checkAuth(f)
	if problem != "" {
		s.signInError(w, problem)
		return
	}
	if f.Get("cancel") != "" {
		http.Redirect(w, r, withParams(req.RedirectURI, "error", "access_denied", "state", req.State), http.StatusFound)
		return
	}
	typed := strings.TrimSpace(f.Get("email"))
	choice := strings.TrimSpace(f.Get("pick"))
	if choice == "" {
		choice = typed
	}
	email, ok := cleanEmail(choice)
	if !ok {
		req.LoginHint = typed
		s.renderSignIn(w, req, "Enter a full email address, like someone@example.com.")
		return
	}
	scopes := []string{"openid", "email"}
	allowed := f["allow"]
	for _, k := range knownScopes {
		if hasScope(req.Scope, k.Scope) && contains(allowed, k.Scope) {
			scopes = append(scopes, k.Scope)
		}
	}
	now := time.Now()
	code := "4/0mock-" + randToken(32)
	s.mu.Lock()
	if req.IncludeGranted {
		for _, g := range s.st.Grants {
			if g.Email == email && g.ClientID == req.ClientID && !g.Revoked {
				for _, sc := range strings.Fields(g.Scope) {
					if !contains(scopes, sc) {
						scopes = append(scopes, sc)
					}
				}
			}
		}
	}
	scope := strings.Join(scopes, " ")
	s.ensureMailbox(email, now)
	for c, ac := range s.codes {
		if now.After(ac.expires) {
			delete(s.codes, c)
		}
	}
	s.codes[code] = &authCode{email: email, client: req.ClientID, redirect: req.RedirectURI, challenge: req.Challenge, scope: scope, expires: now.Add(codeTTL)}
	s.flush()
	s.mu.Unlock()
	s.logf("mock gmail: %s signed in (scope %q)", email, scope)
	http.Redirect(w, r, withParams(req.RedirectURI, "code", code, "state", req.State), http.StatusFound)
}

func withParams(raw string, kv ...string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String()
}

func cleanEmail(v string) (string, bool) {
	a, err := mail.ParseAddress(strings.TrimSpace(v))
	if err != nil || len(a.Address) > 254 {
		return "", false
	}
	e := strings.ToLower(a.Address)
	at := strings.LastIndex(e, "@")
	if at <= 0 || at == len(e)-1 {
		return "", false
	}
	return e, true
}

// ── Tokens ───────────────────────────────────────────────────────────────────

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, jsonLimit)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "The request body couldn't be read.")
		return
	}
	f := r.PostForm
	id, secret := f.Get("client_id"), f.Get("client_secret")
	if u, p, ok := r.BasicAuth(); ok {
		id, secret = u, p
	}
	if subtle.ConstantTimeCompare([]byte(id), []byte(s.opts.ClientID)) != 1 ||
		subtle.ConstantTimeCompare([]byte(secret), []byte(s.opts.ClientSecret)) != 1 {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "The OAuth client was not found.")
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.flush()
	switch f.Get("grant_type") {
	case "authorization_code":
		code := f.Get("code")
		c := s.codes[code]
		delete(s.codes, code) // single use, even when the exchange fails
		if c == nil || now.After(c.expires) || c.client != id {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "Malformed auth code.")
			return
		}
		if f.Get("redirect_uri") != c.redirect {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "The redirect_uri doesn't match the one the code was issued for.")
			return
		}
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if f.Get("code_verifier") == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid code verifier.")
			return
		}
		if s.st.Mailboxes[c.email] == nil {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "The account no longer exists.")
			return
		}
		g := &grant{ID: randToken(12), Email: c.email, ClientID: id, Scope: c.scope, Refresh: "1//mock-" + randToken(36), Created: now}
		s.st.Grants[g.ID] = g
		writeJSON(w, http.StatusOK, tokenResponse{AccessToken: s.issueAccess(g, now), ExpiresIn: int(accessTTL/time.Second) - 1, RefreshToken: g.Refresh, Scope: g.Scope, TokenType: "Bearer"})
	case "refresh_token":
		g := s.grantByRefresh(f.Get("refresh_token"))
		if g == nil || g.Revoked || g.ClientID != id || s.st.Mailboxes[g.Email] == nil {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "Token has been expired or revoked.")
			return
		}
		writeJSON(w, http.StatusOK, tokenResponse{AccessToken: s.issueAccess(g, now), ExpiresIn: int(accessTTL/time.Second) - 1, Scope: g.Scope, TokenType: "Bearer"})
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "Invalid grant_type: "+f.Get("grant_type"))
	}
}

func (s *Server) issueAccess(g *grant, now time.Time) string {
	tok := "ya29.mock-" + randToken(40)
	s.st.Tokens[tok] = &accessToken{Grant: g.ID, Expires: now.Add(accessTTL)}
	s.dirty = true
	return tok
}

func (s *Server) grantByRefresh(tok string) *grant {
	if tok == "" {
		return nil
	}
	for _, g := range s.st.Grants {
		if subtle.ConstantTimeCompare([]byte(g.Refresh), []byte(tok)) == 1 {
			return g
		}
	}
	return nil
}

func (s *Server) revokeGrant(g *grant) {
	g.Revoked = true
	for tok, at := range s.st.Tokens {
		if at.Grant == g.ID {
			delete(s.st.Tokens, tok)
		}
	}
	s.dirty = true
}

// handleRevoke ends a grant. As at Google, revoking the access token ends
// the refresh token too, not just that one access token.
func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	_ = r.ParseForm()
	tok := r.Form.Get("token")
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.flush()
	var g *grant
	if found := s.grantByRefresh(tok); found != nil {
		g = found
	} else if at := s.st.Tokens[tok]; at != nil {
		g = s.st.Grants[at.Grant]
		if g == nil {
			delete(s.st.Tokens, tok)
			s.dirty = true
			writeJSON(w, http.StatusOK, map[string]string{})
			return
		}
	}
	if g == nil || g.Revoked {
		oauthError(w, http.StatusBadRequest, "invalid_token", "Token expired or revoked")
		return
	}
	s.revokeGrant(g)
	s.logf("mock gmail: revoked a connection to %s", g.Email)
	writeJSON(w, http.StatusOK, map[string]string{})
}

// grantFor resolves a request's bearer token to its live grant, or nil.
func (s *Server) grantFor(r *http.Request, now time.Time) *grant {
	scheme, tok, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return nil
	}
	at := s.st.Tokens[strings.TrimSpace(tok)]
	if at == nil || !now.Before(at.Expires) {
		return nil
	}
	g := s.st.Grants[at.Grant]
	if g == nil || g.Revoked || s.st.Mailboxes[g.Email] == nil {
		return nil
	}
	return g
}

func (s *Server) handleUserInfo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.grantFor(r, time.Now())
	if g == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mock-gmail", error="invalid_token"`)
		oauthError(w, http.StatusUnauthorized, "invalid_request", "Invalid Credentials")
		return
	}
	mb := s.st.Mailboxes[g.Email]
	out := map[string]any{"sub": subFor(g.Email), "email": g.Email, "email_verified": true, "name": mb.Name}
	if d := domainOf(g.Email); d != "gmail.com" {
		out["hd"] = d
	}
	writeJSON(w, http.StatusOK, out)
}

// subFor is a stable 21-digit account id, shaped like Google's.
func subFor(email string) string {
	sum := sha256.Sum256([]byte("mock-gmail-sub:" + email))
	return fmt.Sprintf("10%019d", binary.BigEndian.Uint64(sum[:8])%1e19)
}

func domainOf(email string) string {
	if at := strings.LastIndex(email, "@"); at >= 0 {
		return strings.ToLower(email[at+1:])
	}
	return ""
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ── Pages ────────────────────────────────────────────────────────────────────

const pageCSS = `
:root{color-scheme:light dark;--bg:#f1f3f4;--card:#fff;--ink:#202124;--muted:#5f6368;--line:#dadce0;--accent:#1a73e8;--warn:#b3261e;--chip:#e8f0fe}
@media (prefers-color-scheme:dark){:root{--bg:#1f1f1f;--card:#2b2b2b;--ink:#e8eaed;--muted:#9aa0a6;--line:#444;--accent:#8ab4f8;--warn:#f28b82;--chip:#2f3b52}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.45 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{max-width:460px;margin:40px auto;padding:32px 28px;background:var(--card);border:1px solid var(--line);border-radius:12px}
main.wide{max-width:980px}
h1{font-size:22px;margin:0 0 4px}
h2{font-size:15px;margin:22px 0 8px}
.tag{display:inline-block;margin:0 0 16px;padding:4px 10px;border-radius:999px;background:var(--chip);font-size:12px}
.sub,.hint,.foot{color:var(--muted)}
.hint,.foot{font-size:13px}
.error{color:var(--warn);font-weight:600}
.notice{padding:10px 12px;border-radius:8px;background:var(--chip)}
button{font:inherit;cursor:pointer;border-radius:6px;border:1px solid var(--line);background:var(--card);color:var(--ink);padding:7px 14px}
button.primary{background:var(--accent);border-color:var(--accent);color:var(--card)}
button.account{display:block;width:100%;text-align:left;margin:0 0 6px;padding:10px 12px}
button.chip{padding:3px 10px;border-radius:999px;font-size:13px;margin:2px 0}
button.danger{color:var(--warn)}
.ghost{position:absolute;left:-10000px;width:1px;height:1px;overflow:hidden}
input[type=text]{width:100%;font:inherit;padding:9px 10px;border-radius:6px;border:1px solid var(--line);background:var(--card);color:var(--ink)}
label{display:block;margin:6px 0}
.check{margin:18px 0 4px}
.actions{display:flex;justify-content:space-between;margin-top:22px}
table{width:100%;border-collapse:collapse;font-size:14px}
th,td{text-align:left;padding:8px 6px;border-bottom:1px solid var(--line);vertical-align:top}
td form{display:inline}
.tools button{margin:2px 2px 2px 0;padding:4px 9px;font-size:13px}
.scroll{overflow-x:auto}
code{font-size:13px}
@media (max-width:600px){main{margin:0;border-radius:0;border-left:0;border-right:0;padding:24px 16px}}
`

var pageTemplates = template.Must(template.New("css").Parse(pageCSS))

var signInPage = template.Must(template.Must(pageTemplates.Clone()).New("signin").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mock Google sign-in</title><style>{{template "css"}}</style></head>
<body><main>
<p class="tag">Mock Gmail for local testing. Nothing here reaches Google.</p>
<h1>Mock Google sign-in</h1>
<p class="sub">to continue to <b>{{.AppHost}}</b></p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
<form method="post" action="{{.Action}}">
<button type="submit" name="pick" value="" class="ghost" tabindex="-1" aria-hidden="true">Continue</button>
<input type="hidden" name="client_id" value="{{.Req.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.Req.RedirectURI}}">
<input type="hidden" name="state" value="{{.Req.State}}">
<input type="hidden" name="code_challenge" value="{{.Req.Challenge}}">
<input type="hidden" name="code_challenge_method" value="S256">
<input type="hidden" name="response_type" value="code">
<input type="hidden" name="scope" value="{{.Req.Scope}}">
{{if .Req.IncludeGranted}}<input type="hidden" name="include_granted_scopes" value="true">{{end}}
{{if .Mailboxes}}<h2>Choose an account</h2>
{{range .Mailboxes}}<button type="submit" name="pick" value="{{.}}" class="account">{{.}}</button>
{{end}}<h2>Or use another account</h2>{{else}}<h2>Sign in</h2>{{end}}
<label for="email">Email</label>
<input id="email" type="text" inputmode="email" name="email" value="{{.Req.LoginHint}}" placeholder="name@{{.Domain}}" autocomplete="off">
{{if .Picks}}<p class="hint">Quick picks:
{{range .Picks}}<button type="submit" name="pick" value="{{.}}" class="chip">{{.}}</button>
{{end}}</p>{{end}}
{{if .Services}}<h2>Allow access to</h2>
{{range .Services}}<label><input type="checkbox" name="allow" value="{{.Scope}}" checked> {{.Label}}</label>
{{end}}<p class="hint">Untick any to try a partial grant. Without Gmail the CRM refuses the connection; without the others it works and asks for them again.</p>{{end}}
<div class="actions">
<button type="submit" name="cancel" value="1" formnovalidate>Cancel</button>
<button type="submit" name="pick" value="" class="primary">Continue</button>
</div>
</form>
<p class="foot">Any address can sign in here, including ones outside {{.Domain}}, so the CRM's domain check can be tried. A new address gets a freshly seeded mailbox.</p>
</main></body></html>`))

var signInErrorPage = template.Must(template.Must(pageTemplates.Clone()).New("signin-error").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mock Google sign-in: error</title><style>{{template "css"}}</style></head>
<body><main>
<p class="tag">Mock Gmail for local testing. Nothing here reaches Google.</p>
<h1>Access blocked</h1>
<p class="error">{{.}}</p>
<p class="sub">The app's sign-in request didn't match what the mock expects. Check the client id and the redirect URI it sends.</p>
</main></body></html>`))
