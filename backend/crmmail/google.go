package crmmail

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Google sign-in for the CRM: one connection per account covers Gmail,
// Google Calendar and Google Contacts.
//
// The OAuth app is Internal to the sfluv.org Workspace, so only sfluv.org
// accounts can finish signing in; the domain is checked again here on the
// identity Google returns, so a misconfigured app can't let another domain in.

// endpoints is where Google is reached. It is always Google's own hosts,
// except on a local stack that turned on the mock (UseMock), which a
// production server refuses to do.
var endpoints = struct {
	auth, token, revoke, userInfo, gmail, upload, calendar, people string
}{
	auth:     "https://accounts.google.com/o/oauth2/v2/auth",
	token:    "https://oauth2.googleapis.com/token",
	revoke:   "https://oauth2.googleapis.com/revoke",
	userInfo: "https://openidconnect.googleapis.com/v1/userinfo",
	gmail:    "https://gmail.googleapis.com/gmail/v1/users/me",
	upload:   "https://gmail.googleapis.com/upload/gmail/v1/users/me",
	calendar: "https://www.googleapis.com/calendar/v3",
	people:   "https://people.googleapis.com/v1",
}

// The mock's own client id and secret, used when none are set.
const (
	MockClientID     = "mock-gmail-client"
	MockClientSecret = "mock-gmail-secret"
)

var mockBase string

// UseMock points every Google call at the local mock Gmail served from base
// (the backend's own /dev/gmail). It is for local stacks only: the caller
// refuses it in production, and nothing else changes where Google is.
func UseMock(base string) {
	base = strings.TrimRight(base, "/")
	mockBase = base
	endpoints.auth = base + "/o/oauth2/v2/auth"
	endpoints.token = base + "/token"
	endpoints.revoke = base + "/revoke"
	endpoints.userInfo = base + "/v1/userinfo"
	endpoints.gmail = base + "/gmail/v1/users/me"
	endpoints.upload = base + "/upload/gmail/v1/users/me"
	endpoints.calendar = base + "/calendar/v3"
	endpoints.people = base + "/people/v1"
}

// MockURL is the mock's address when it's on, or "".
func MockURL() string { return mockBase }

// What a connection can be granted. One sign-in asks for all of them, and
// Google lets the person untick any but Gmail, which the CRM requires; the
// rest are used when they're there and asked for again when they're not.
const (
	// ScopeGmail covers reading, labels, archive, drafts, trash and sending
	// (but never permanent deletion).
	ScopeGmail = "https://www.googleapis.com/auth/gmail.modify"
	// ScopeCalendar creates, changes and cancels events on the person's own
	// calendars, which is how a CRM meeting becomes an invitation. It can't
	// read or change their calendar settings or other people's calendars.
	ScopeCalendar = "https://www.googleapis.com/auth/calendar.events"
	// ScopeContacts reads the person's Google Contacts (for suggestions and
	// the opt-in sync) and adds a CRM contact to them when asked.
	ScopeContacts = "https://www.googleapis.com/auth/contacts"
	// ScopeOtherContacts reads "Other contacts": the people Gmail remembers
	// the person writing to, which is where its suggestions come from.
	ScopeOtherContacts = "https://www.googleapis.com/auth/contacts.other.readonly"
	// ScopeDirectory reads the Workspace directory, so colleagues are
	// suggested by name.
	ScopeDirectory = "https://www.googleapis.com/auth/directory.readonly"
)

// Scopes the CRM asks for: who the account is, and the services above.
var Scopes = []string{"openid", "email", ScopeGmail, ScopeCalendar, ScopeContacts, ScopeOtherContacts, ScopeDirectory}

// HasScope reports whether a space-separated grant includes a scope.
func HasScope(granted, want string) bool {
	for _, s := range strings.Fields(granted) {
		if s == want {
			return true
		}
	}
	return false
}

// ErrNeedsAuth means the account's grant is gone (revoked, expired, or the
// password changed): the person has to connect it again.
var ErrNeedsAuth = errors.New("gmail access needs to be granted again")

// ErrMissingScope means the connection works but wasn't granted the service
// asked for (it was made before the CRM asked for it, or the person unticked
// it): connecting again adds it.
var ErrMissingScope = errors.New("this Google connection wasn't given access to that; connect it again to add it")

// ErrNotConfigured means the server has no Google OAuth app set up.
var ErrNotConfigured = errors.New("gmail isn't set up on this server")

// Config is the OAuth app.
type Config struct {
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	AllowedDomain string
}

// ConfigFromEnv reads CRM_GOOGLE_CLIENT_ID, CRM_GOOGLE_CLIENT_SECRET and the web
// app's address. Google returns the person to a CRM page in the web app, not
// to the backend: that page finishes the sign-in with the person's own
// session, which is what ties a sign-in to whoever started it.
func ConfigFromEnv() (Config, error) {
	c := Config{
		ClientID:      strings.TrimSpace(os.Getenv("CRM_GOOGLE_CLIENT_ID")),
		ClientSecret:  strings.TrimSpace(os.Getenv("CRM_GOOGLE_CLIENT_SECRET")),
		AllowedDomain: strings.ToLower(strings.TrimSpace(os.Getenv("CRM_MAIL_DOMAIN"))),
	}
	if c.AllowedDomain == "" {
		c.AllowedDomain = "sfluv.org"
	}
	base := ""
	for _, key := range []string{"APP_BASE_URL", "NEXT_PUBLIC_FRONTEND_URL"} {
		if v := strings.TrimRight(strings.TrimSpace(os.Getenv(key)), "/"); v != "" {
			base = v
			break
		}
	}
	if base == "" {
		base = "http://localhost:3000"
	}
	c.RedirectURL = base + "/crm/mail/callback"
	if mockBase != "" {
		if c.ClientID == "" {
			c.ClientID = MockClientID
		}
		if c.ClientSecret == "" {
			c.ClientSecret = MockClientSecret
		}
	}
	if c.ClientID == "" || c.ClientSecret == "" {
		return c, ErrNotConfigured
	}
	return c, nil
}

// NewVerifier makes a PKCE verifier and its S256 challenge.
func NewVerifier() (verifier, challenge string, err error) {
	raw := make([]byte, 48)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// NewState makes a sign-in state and the hash it is stored under, so the
// state itself is never in the database.
func NewState() (state, hash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	state = base64.RawURLEncoding.EncodeToString(raw)
	return state, HashState(state), nil
}

// HashState is how a state is looked up.
func HashState(state string) string {
	sum := sha256.Sum256([]byte(state))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthorizeURL is where the person goes to grant access. prompt=consent and
// access_type=offline make Google issue a refresh token every time, so
// reconnecting an account always repairs it, and include_granted_scopes keeps
// what an earlier sign-in granted: reconnecting a Gmail-only connection adds
// Calendar and Contacts to it rather than starting over.
func (c Config) AuthorizeURL(state, challenge, loginHint string) string {
	q := url.Values{}
	q.Set("client_id", c.ClientID)
	q.Set("redirect_uri", c.RedirectURL)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(Scopes, " "))
	q.Set("access_type", "offline")
	q.Set("prompt", "consent select_account")
	q.Set("include_granted_scopes", "true")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("hd", c.AllowedDomain)
	if loginHint != "" {
		q.Set("login_hint", loginHint)
	}
	return endpoints.auth + "?" + q.Encode()
}

// Token is what Google's token endpoint returns.
type Token struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// Expiry is when the access token stops working.
func (t *Token) Expiry() time.Time {
	return time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

func (c Config) tokenRequest(ctx context.Context, form url.Values) (*Token, error) {
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoints.token, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach Google: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var t Token
	_ = json.Unmarshal(body, &t)
	if res.StatusCode != http.StatusOK {
		if t.Error == "invalid_grant" {
			return nil, ErrNeedsAuth
		}
		return nil, fmt.Errorf("google refused the token request (%d %s)", res.StatusCode, t.Error)
	}
	return &t, nil
}

// Exchange trades the sign-in code for tokens.
func (c Config) Exchange(ctx context.Context, code, verifier string) (*Token, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("code_verifier", verifier)
	form.Set("redirect_uri", c.RedirectURL)
	return c.tokenRequest(ctx, form)
}

// Refresh gets a fresh access token.
func (c Config) Refresh(ctx context.Context, refreshToken string) (*Token, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	return c.tokenRequest(ctx, form)
}

// Revoke ends the grant at Google. A grant that's already gone is not an
// error: the goal is that it doesn't work, and it doesn't.
func Revoke(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	form := url.Values{}
	form.Set("token", token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoints.revoke, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusBadRequest {
		return nil
	}
	return fmt.Errorf("google refused the revocation (%d)", res.StatusCode)
}

// Identity is the account a token belongs to.
type Identity struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	HostedDomain  string `json:"hd"`
	Name          string `json:"name"`
}

// UserInfo reads who the token belongs to.
func UserInfo(ctx context.Context, accessToken string) (*Identity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoints.userInfo, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("google refused the identity request (%d)", res.StatusCode)
	}
	var id Identity
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&id); err != nil {
		return nil, err
	}
	id.Email = strings.ToLower(id.Email)
	return &id, nil
}

// Allowed reports whether an identity is in the allowed Workspace domain.
func (c Config) Allowed(id *Identity) bool {
	if id == nil || !id.EmailVerified {
		return false
	}
	domain := ""
	if at := strings.LastIndex(id.Email, "@"); at >= 0 {
		domain = id.Email[at+1:]
	}
	return domain == c.AllowedDomain && (id.HostedDomain == "" || strings.EqualFold(id.HostedDomain, c.AllowedDomain))
}
