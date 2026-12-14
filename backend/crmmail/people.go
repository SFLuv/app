package crmmail

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Google Contacts and the Workspace directory, through the People API.
//
// Three places Gmail itself draws on when it suggests an address: the
// person's saved contacts, their "Other contacts" (everyone Gmail has seen
// them write to), and the domain's directory. The CRM searches all three
// live with the person's own token for its address suggestions, and stores
// none of it; only the opt-in sync copies saved contacts into the CRM.

// PersonName is one name on a person.
type PersonName struct {
	DisplayName string `json:"displayName,omitempty"`
	GivenName   string `json:"givenName,omitempty"`
	FamilyName  string `json:"familyName,omitempty"`
}

// PersonEmail is one address on a person.
type PersonEmail struct {
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
}

// PersonPhone is one number on a person.
type PersonPhone struct {
	Value         string `json:"value"`
	CanonicalForm string `json:"canonicalForm,omitempty"`
	Type          string `json:"type,omitempty"`
}

// PersonOrganization is where a person works.
type PersonOrganization struct {
	Name  string `json:"name,omitempty"`
	Title string `json:"title,omitempty"`
}

// PersonPhoto is a person's picture.
type PersonPhoto struct {
	Url     string `json:"url,omitempty"`
	Default bool   `json:"default,omitempty"`
}

// PersonMetadata says whether a synced person was deleted.
type PersonMetadata struct {
	Deleted bool `json:"deleted,omitempty"`
}

// Person is a contact or directory profile.
type Person struct {
	ResourceName   string               `json:"resourceName,omitempty"`
	Etag           string               `json:"etag,omitempty"`
	Metadata       *PersonMetadata      `json:"metadata,omitempty"`
	Names          []PersonName         `json:"names,omitempty"`
	EmailAddresses []PersonEmail        `json:"emailAddresses,omitempty"`
	PhoneNumbers   []PersonPhone        `json:"phoneNumbers,omitempty"`
	Organizations  []PersonOrganization `json:"organizations,omitempty"`
	Photos         []PersonPhoto        `json:"photos,omitempty"`
}

// Name is how the person is called, or "".
func (p *Person) Name() string {
	for _, n := range p.Names {
		if v := strings.TrimSpace(n.DisplayName); v != "" {
			return v
		}
		if v := strings.TrimSpace(n.GivenName + " " + n.FamilyName); v != "" {
			return v
		}
	}
	return ""
}

// GivenFamily splits the name the way a CRM contact holds it.
func (p *Person) GivenFamily() (string, string) {
	for _, n := range p.Names {
		if n.GivenName != "" || n.FamilyName != "" {
			return strings.TrimSpace(n.GivenName), strings.TrimSpace(n.FamilyName)
		}
		if d := strings.TrimSpace(n.DisplayName); d != "" {
			if i := strings.LastIndex(d, " "); i > 0 {
				return d[:i], d[i+1:]
			}
			return d, ""
		}
	}
	return "", ""
}

// Emails are the person's addresses, lower-cased and without repeats.
func (p *Person) Emails() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, e := range p.EmailAddresses {
		v := strings.ToLower(strings.TrimSpace(e.Value))
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// Phones are the person's numbers, as written.
func (p *Person) Phones() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, n := range p.PhoneNumbers {
		v := strings.TrimSpace(n.Value)
		key := n.CanonicalForm
		if key == "" {
			key = v
		}
		if v != "" && !seen[key] {
			seen[key] = true
			out = append(out, v)
		}
	}
	return out
}

// Org is the person's first organization and title.
func (p *Person) Org() (string, string) {
	for _, o := range p.Organizations {
		if o.Name != "" || o.Title != "" {
			return strings.TrimSpace(o.Name), strings.TrimSpace(o.Title)
		}
	}
	return "", ""
}

// Photo is the person's own picture, not Google's generated initials.
func (p *Person) Photo() string {
	for _, ph := range p.Photos {
		if ph.Url != "" && !ph.Default {
			return ph.Url
		}
	}
	return ""
}

// Deleted reports a person a sync says is gone.
func (p *Person) Deleted() bool { return p.Metadata != nil && p.Metadata.Deleted }

const personFields = "names,emailAddresses,phoneNumbers,organizations,photos"

// Where a suggestion came from, best first.
const (
	SourceContact   = "google_contact"
	SourceDirectory = "directory"
	SourceOther     = "google_other"
)

// warmed remembers which tokens' search caches were warmed recently. Google
// asks for an empty query before searching contacts, so the cache behind
// search is current; once per account every few minutes is plenty.
var warmed sync.Map

func (c *Client) warm(ctx context.Context, path string, readMask string) {
	key := c.token[:min(len(c.token), 24)] + path
	if at, ok := warmed.Load(key); ok && time.Since(at.(time.Time)) < 5*time.Minute {
		return
	}
	warmed.Store(key, time.Now())
	q := url.Values{}
	q.Set("query", "")
	q.Set("readMask", readMask)
	_ = c.call(ctx, http.MethodGet, endpoints.people, path, q, nil, nil)
}

type searchResults struct {
	Results []struct {
		Person Person `json:"person"`
	} `json:"results"`
}

// SearchContacts searches the person's saved contacts by name, address,
// phone or organization.
func (c *Client) SearchContacts(ctx context.Context, query string, limit int) ([]Person, error) {
	c.warm(ctx, "/people:searchContacts", personFields)
	q := url.Values{}
	q.Set("query", query)
	q.Set("readMask", personFields)
	q.Set("pageSize", strconv.Itoa(clampPage(limit)))
	var res searchResults
	if err := c.call(ctx, http.MethodGet, endpoints.people, "/people:searchContacts", q, nil, &res); err != nil {
		return nil, err
	}
	out := make([]Person, 0, len(res.Results))
	for _, r := range res.Results {
		out = append(out, r.Person)
	}
	return out, nil
}

// SearchOtherContacts searches the people Gmail has seen the person write to.
func (c *Client) SearchOtherContacts(ctx context.Context, query string, limit int) ([]Person, error) {
	const mask = "names,emailAddresses,phoneNumbers,photos"
	c.warm(ctx, "/otherContacts:search", mask)
	q := url.Values{}
	q.Set("query", query)
	q.Set("readMask", mask)
	q.Set("pageSize", strconv.Itoa(clampPage(limit)))
	var res searchResults
	if err := c.call(ctx, http.MethodGet, endpoints.people, "/otherContacts:search", q, nil, &res); err != nil {
		return nil, err
	}
	out := make([]Person, 0, len(res.Results))
	for _, r := range res.Results {
		out = append(out, r.Person)
	}
	return out, nil
}

// SearchDirectory searches the Workspace directory: colleagues' profiles and
// the domain's shared contacts.
func (c *Client) SearchDirectory(ctx context.Context, query string, limit int) ([]Person, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("readMask", personFields)
	q.Set("pageSize", strconv.Itoa(clampPage(limit)))
	q.Add("sources", "DIRECTORY_SOURCE_TYPE_DOMAIN_PROFILE")
	q.Add("sources", "DIRECTORY_SOURCE_TYPE_DOMAIN_CONTACT")
	var res struct {
		People []Person `json:"people"`
	}
	if err := c.call(ctx, http.MethodGet, endpoints.people, "/people:searchDirectoryPeople", q, nil, &res); err != nil {
		return nil, err
	}
	return res.People, nil
}

func clampPage(n int) int {
	if n <= 0 {
		return 10
	}
	if n > 30 {
		return 30
	}
	return n
}

// ErrSyncExpired means a contacts sync token is too old to continue from:
// the next pass starts over from the full list.
var ErrSyncExpired = errors.New("the contacts sync token expired")

// ConnectionsPage is one page of the person's saved contacts.
type ConnectionsPage struct {
	Connections   []Person `json:"connections"`
	NextPageToken string   `json:"nextPageToken"`
	NextSyncToken string   `json:"nextSyncToken"`
}

// ListConnections lists the person's saved contacts. With a sync token from
// an earlier pass, only what changed since then, deletions included.
func (c *Client) ListConnections(ctx context.Context, pageToken, syncToken string) (*ConnectionsPage, error) {
	q := url.Values{}
	q.Set("personFields", personFields+",metadata")
	q.Set("pageSize", "500")
	q.Set("requestSyncToken", "true")
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	if syncToken != "" {
		q.Set("syncToken", syncToken)
	}
	var out ConnectionsPage
	err := c.call(ctx, http.MethodGet, endpoints.people, "/people/me/connections", q, nil, &out)
	var api *APIError
	if errors.As(err, &api) && (api.Status == http.StatusGone ||
		(api.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(api.Message), "sync token"))) {
		return nil, ErrSyncExpired
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// NewContact is a CRM contact being added to someone's Google Contacts.
type NewContact struct {
	GivenName    string
	FamilyName   string
	Emails       []string
	Phones       []string
	Organization string
	Title        string
}

// CreateContact adds a contact to the person's Google Contacts.
func (c *Client) CreateContact(ctx context.Context, in NewContact) (*Person, error) {
	p := Person{}
	if in.GivenName != "" || in.FamilyName != "" {
		p.Names = []PersonName{{GivenName: in.GivenName, FamilyName: in.FamilyName}}
	}
	for _, e := range in.Emails {
		p.EmailAddresses = append(p.EmailAddresses, PersonEmail{Value: e})
	}
	for _, n := range in.Phones {
		p.PhoneNumbers = append(p.PhoneNumbers, PersonPhone{Value: n})
	}
	if in.Organization != "" || in.Title != "" {
		p.Organizations = []PersonOrganization{{Name: in.Organization, Title: in.Title}}
	}
	q := url.Values{}
	q.Set("personFields", personFields)
	var out Person
	if err := c.call(ctx, http.MethodPost, endpoints.people, "/people:createContact", q, p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
