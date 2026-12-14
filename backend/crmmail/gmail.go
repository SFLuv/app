package crmmail

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
)

// The Gmail REST API, called with one person's token. Only Google's API host
// is ever contacted (or, on a local stack, the mock; see UseMock): every path
// below is fixed and only ids are substituted.

// ErrRateLimited means Gmail asked us to slow down.
var ErrRateLimited = fmt.Errorf("gmail is rate limiting this account; try again in a moment")

// APIError is a refusal from Gmail.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("gmail: %s (%d)", e.Message, e.Status) }

// Client calls Gmail as one account.
type Client struct {
	token string
	http  *http.Client
}

// NewClient is a client for one access token.
func NewClient(accessToken string) *Client {
	return &Client{token: accessToken, http: &http.Client{Timeout: 60 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, endpoint string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't reach Gmail: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return ErrNeedsAuth
	case res.StatusCode == http.StatusTooManyRequests:
		return ErrRateLimited
	case res.StatusCode >= 400:
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if res.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(e.Error.Message), "rate") {
			return ErrRateLimited
		}
		if res.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(e.Error.Message), "insufficient authentication scopes") {
			return ErrMissingScope
		}
		return &APIError{Status: res.StatusCode, Message: e.Error.Message}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = data
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	endpoint := endpoints.gmail + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	return c.do(ctx, http.MethodGet, endpoint, nil, "", out)
}

func (c *Client) post(ctx context.Context, path string, body any, out any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, endpoints.gmail+path, bytes.NewReader(encoded), "application/json", out)
}

// call reaches another Google API (Calendar, People) with the same token
// and the same error handling. base is one of the fixed endpoints; only the
// path and query vary.
func (c *Client) call(ctx context.Context, method, base, path string, q url.Values, body any, out any) error {
	endpoint := base + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	if body == nil {
		return c.do(ctx, method, endpoint, nil, "", out)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.do(ctx, method, endpoint, bytes.NewReader(encoded), "application/json", out)
}

func idPath(id string) string { return url.PathEscape(id) }

// ── Types ────────────────────────────────────────────────────────────────────

// Header is one message header.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Part is one MIME part as Gmail returns it.
type Part struct {
	PartId   string   `json:"partId"`
	MimeType string   `json:"mimeType"`
	Filename string   `json:"filename"`
	Headers  []Header `json:"headers"`
	Body     struct {
		AttachmentId string `json:"attachmentId"`
		Size         int    `json:"size"`
		Data         string `json:"data"`
	} `json:"body"`
	Parts []Part `json:"parts"`
}

// Message is one Gmail message.
type Message struct {
	Id           string   `json:"id"`
	ThreadId     string   `json:"threadId"`
	LabelIds     []string `json:"labelIds"`
	Snippet      string   `json:"snippet"`
	InternalDate string   `json:"internalDate"`
	SizeEstimate int      `json:"sizeEstimate"`
	Payload      *Part    `json:"payload"`
}

// Thread is a conversation.
type Thread struct {
	Id        string    `json:"id"`
	Snippet   string    `json:"snippet"`
	HistoryId string    `json:"historyId"`
	Messages  []Message `json:"messages"`
}

// ThreadList is one page of threads.
type ThreadList struct {
	Threads []struct {
		Id      string `json:"id"`
		Snippet string `json:"snippet"`
	} `json:"threads"`
	NextPageToken      string `json:"nextPageToken"`
	ResultSizeEstimate int    `json:"resultSizeEstimate"`
}

// ── Reading ──────────────────────────────────────────────────────────────────

// ListThreads lists one page of threads, newest first.
func (c *Client) ListThreads(ctx context.Context, labels []string, query, pageToken string, max int) (*ThreadList, error) {
	q := url.Values{}
	for _, l := range labels {
		q.Add("labelIds", l)
	}
	if query != "" {
		q.Set("q", query)
	}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	if max <= 0 || max > 100 {
		max = 25
	}
	q.Set("maxResults", strconv.Itoa(max))
	var out ThreadList
	return &out, c.get(ctx, "/threads", q, &out)
}

// GetThread reads a thread. "metadata" brings the headers named, "full" the
// bodies, "minimal" only ids and labels.
func (c *Client) GetThread(ctx context.Context, id, format string, headers []string) (*Thread, error) {
	q := url.Values{}
	q.Set("format", format)
	for _, h := range headers {
		q.Add("metadataHeaders", h)
	}
	var out Thread
	return &out, c.get(ctx, "/threads/"+idPath(id), q, &out)
}

// GetMessage reads one message.
func (c *Client) GetMessage(ctx context.Context, id, format string, headers []string) (*Message, error) {
	q := url.Values{}
	q.Set("format", format)
	for _, h := range headers {
		q.Add("metadataHeaders", h)
	}
	var out Message
	return &out, c.get(ctx, "/messages/"+idPath(id), q, &out)
}

// ModifyThread adds and removes labels on every message in a thread.
func (c *Client) ModifyThread(ctx context.Context, id string, add, remove []string) error {
	return c.post(ctx, "/threads/"+idPath(id)+"/modify", map[string][]string{"addLabelIds": add, "removeLabelIds": remove}, nil)
}

// TrashThread moves a thread to the trash; UntrashThread brings it back.
func (c *Client) TrashThread(ctx context.Context, id string) error {
	return c.post(ctx, "/threads/"+idPath(id)+"/trash", map[string]string{}, nil)
}

func (c *Client) UntrashThread(ctx context.Context, id string) error {
	return c.post(ctx, "/threads/"+idPath(id)+"/untrash", map[string]string{}, nil)
}

// Attachment reads one attachment's bytes.
func (c *Client) Attachment(ctx context.Context, messageId, attachmentId string) ([]byte, error) {
	var out struct {
		Data string `json:"data"`
	}
	if err := c.get(ctx, "/messages/"+idPath(messageId)+"/attachments/"+idPath(attachmentId), nil, &out); err != nil {
		return nil, err
	}
	return decodeB64(out.Data)
}

// Label is a Gmail label: a system one (INBOX, SPAM…) or the person's own.
// Counts are only filled in by GetLabel.
type Label struct {
	Id             string `json:"id"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	ThreadsTotal   int    `json:"threadsTotal"`
	ThreadsUnread  int    `json:"threadsUnread"`
	MessagesTotal  int    `json:"messagesTotal"`
	MessagesUnread int    `json:"messagesUnread"`
	Color          *struct {
		Text       string `json:"textColor"`
		Background string `json:"backgroundColor"`
	} `json:"color,omitempty"`
	LabelListVisibility string `json:"labelListVisibility"`
}

// ListLabels lists every label on the account, without counts.
func (c *Client) ListLabels(ctx context.Context) ([]Label, error) {
	var out struct {
		Labels []Label `json:"labels"`
	}
	if err := c.get(ctx, "/labels", nil, &out); err != nil {
		return nil, err
	}
	return out.Labels, nil
}

// GetLabel reads one label with its counts.
func (c *Client) GetLabel(ctx context.Context, id string) (*Label, error) {
	var out Label
	return &out, c.get(ctx, "/labels/"+idPath(id), nil, &out)
}

// SendAs is an address the account can send as.
type SendAs struct {
	Email       string `json:"sendAsEmail"`
	DisplayName string `json:"displayName"`
	IsDefault   bool   `json:"isDefault"`
	IsPrimary   bool   `json:"isPrimary"`
	Status      string `json:"verificationStatus"`
	// Signature is the address's Gmail signature, as HTML.
	Signature string `json:"signature"`
}

// SendAsAddresses lists the account's send-as aliases that work.
func (c *Client) SendAsAddresses(ctx context.Context) ([]SendAs, error) {
	var out struct {
		SendAs []SendAs `json:"sendAs"`
	}
	if err := c.get(ctx, "/settings/sendAs", nil, &out); err != nil {
		return nil, err
	}
	usable := []SendAs{}
	for _, s := range out.SendAs {
		if s.IsPrimary || s.Status == "accepted" {
			s.Email = strings.ToLower(s.Email)
			usable = append(usable, s)
		}
	}
	return usable, nil
}

// ── Writing ──────────────────────────────────────────────────────────────────

// Sent is what a send or draft returns.
type Sent struct {
	Id       string `json:"id"`
	ThreadId string `json:"threadId"`
	Message  *struct {
		Id       string `json:"id"`
		ThreadId string `json:"threadId"`
	} `json:"message"`
}

// uploadRFC822 sends a raw message with JSON metadata through Gmail's upload
// endpoint, which takes messages up to 35 MB where the plain one stops far
// sooner.
func (c *Client) uploadRFC822(ctx context.Context, method, path string, metadata any, raw []byte, out any) error {
	boundary := randomBoundary()
	var body bytes.Buffer
	meta, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	fmt.Fprintf(&body, "--%s\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n%s\r\n", boundary, meta)
	fmt.Fprintf(&body, "--%s\r\nContent-Type: message/rfc822\r\n\r\n", boundary)
	body.Write(raw)
	fmt.Fprintf(&body, "\r\n--%s--\r\n", boundary)
	return c.do(ctx, method, endpoints.upload+path+"?uploadType=multipart", &body, "multipart/related; boundary="+boundary, out)
}

// Send sends a message, in a thread when threadId is set.
func (c *Client) Send(ctx context.Context, raw []byte, threadId string) (*Sent, error) {
	meta := map[string]string{}
	if threadId != "" {
		meta["threadId"] = threadId
	}
	var out Sent
	return &out, c.uploadRFC822(ctx, http.MethodPost, "/messages/send", meta, raw, &out)
}

// SaveDraft saves a draft, in a thread when threadId is set.
func (c *Client) SaveDraft(ctx context.Context, raw []byte, threadId string) (*Sent, error) {
	meta := map[string]any{"message": map[string]string{}}
	if threadId != "" {
		meta["message"] = map[string]string{"threadId": threadId}
	}
	var out Sent
	return &out, c.uploadRFC822(ctx, http.MethodPost, "/drafts", meta, raw, &out)
}

// UpdateDraft replaces a draft's message, keeping its draft id.
func (c *Client) UpdateDraft(ctx context.Context, draftId string, raw []byte, threadId string) (*Sent, error) {
	message := map[string]string{}
	if threadId != "" {
		message["threadId"] = threadId
	}
	var out Sent
	return &out, c.uploadRFC822(ctx, http.MethodPut, "/drafts/"+idPath(draftId), map[string]any{"id": draftId, "message": message}, raw, &out)
}

// DeleteDraft discards a draft for good (drafts don't go to the trash).
func (c *Client) DeleteDraft(ctx context.Context, draftId string) error {
	return c.do(ctx, http.MethodDelete, endpoints.gmail+"/drafts/"+idPath(draftId), nil, "", nil)
}

// Draft is one entry of the drafts list.
type Draft struct {
	Id      string `json:"id"`
	Message struct {
		Id       string `json:"id"`
		ThreadId string `json:"threadId"`
	} `json:"message"`
}

// DraftForMessage finds the draft a message belongs to, or "" when it's not
// a draft. Gmail only names drafts by their own ids, so the list is read
// until it turns up.
func (c *Client) DraftForMessage(ctx context.Context, messageId string) (string, error) {
	pageToken := ""
	for page := 0; page < 10; page++ {
		q := url.Values{}
		q.Set("maxResults", "100")
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		var out struct {
			Drafts        []Draft `json:"drafts"`
			NextPageToken string  `json:"nextPageToken"`
		}
		if err := c.get(ctx, "/drafts", q, &out); err != nil {
			return "", err
		}
		for _, d := range out.Drafts {
			if d.Message.Id == messageId {
				return d.Id, nil
			}
		}
		if out.NextPageToken == "" {
			return "", nil
		}
		pageToken = out.NextPageToken
	}
	return "", nil
}

func randomBoundary() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	return "crm" + hex.EncodeToString(raw)
}

// ── Parsing ──────────────────────────────────────────────────────────────────

// AttachmentInfo describes an attachment without its bytes.
type AttachmentInfo struct {
	Id   string `json:"id"`
	Name string `json:"name"`
	Mime string `json:"mime"`
	Size int    `json:"size"`
}

// Parsed is a message as the CRM shows and stores it.
type Parsed struct {
	Id        string   `json:"id"`
	ThreadId  string   `json:"thread_id"`
	From      string   `json:"from"`
	FromEmail string   `json:"from_email"`
	To        []string `json:"to"`
	Cc        []string `json:"cc"`
	// Bcc is only on the sender's own copy, as on a draft.
	Bcc         []string         `json:"bcc"`
	Subject     string           `json:"subject"`
	Date        time.Time        `json:"date"`
	Snippet     string           `json:"snippet"`
	Text        string           `json:"body_text"`
	HTML        string           `json:"body_html"`
	Attachments []AttachmentInfo `json:"attachments"`
	Labels      []string         `json:"labels"`
	// MessageIdHeader and References thread a reply.
	MessageIdHeader string `json:"-"`
	References      string `json:"-"`
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	if out, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return out, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

var wordDecoder = &mime.WordDecoder{CharsetReader: charset.NewReaderLabel}

func headerOf(headers []Header, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			if decoded, err := wordDecoder.DecodeHeader(h.Value); err == nil {
				return decoded
			}
			return h.Value
		}
	}
	return ""
}

// rawHeaderOf is a header as sent, RFC 2047 words and all: an address list
// has to be split before its names are decoded, or "Ramírez, José" would split
// into two addresses at its comma.
func rawHeaderOf(headers []Header, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

// displayAddress is "Name <email>" for people to read: the name decoded, and
// quoted when it holds a comma or anything else that would split it.
func displayAddress(a *mail.Address) string {
	if a.Name == "" {
		return a.Address
	}
	name := a.Name
	if strings.ContainsAny(name, `,;:<>@()[]"\`) {
		name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return fmt.Sprintf("%s <%s>", name, a.Address)
}

// Addresses splits an address header, as sent, into "Name <email>" strings.
func Addresses(value string) []string {
	if strings.TrimSpace(value) == "" {
		return []string{}
	}
	parser := mail.AddressParser{WordDecoder: wordDecoder}
	list, err := parser.ParseList(value)
	if err != nil {
		out := []string{}
		for _, p := range strings.Split(value, ",") {
			if p = strings.TrimSpace(p); p != "" {
				if decoded, err := wordDecoder.DecodeHeader(p); err == nil {
					p = decoded
				}
				out = append(out, p)
			}
		}
		return out
	}
	// Decoded for people to read ("Zoë <z@x.org>"), not re-encoded as a
	// header would be; CleanAddresses encodes again when sending.
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, displayAddress(a))
	}
	return out
}

// EmailOf pulls the bare, lowercased address out of "Name <email>".
func EmailOf(value string) string {
	if a, err := mail.ParseAddress(value); err == nil {
		return strings.ToLower(a.Address)
	}
	value = strings.TrimSpace(value)
	if i := strings.LastIndex(value, "<"); i >= 0 {
		value = strings.TrimSuffix(value[i+1:], ">")
	}
	return strings.ToLower(strings.TrimSpace(value))
}

// NameOf is the display name of "Name <email>", or the address.
func NameOf(value string) string {
	if a, err := mail.ParseAddress(value); err == nil {
		if a.Name != "" {
			return a.Name
		}
		return a.Address
	}
	if i := strings.LastIndex(value, "<"); i > 0 {
		if name := strings.Trim(strings.TrimSpace(value[:i]), `"`); name != "" {
			return name
		}
	}
	return value
}

func partCharset(p *Part) string {
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, "Content-Type") {
			if _, params, err := mime.ParseMediaType(h.Value); err == nil {
				return params["charset"]
			}
		}
	}
	return ""
}

func decodePart(p *Part) string {
	raw, err := decodeB64(p.Body.Data)
	if err != nil {
		return ""
	}
	cs := strings.ToLower(partCharset(p))
	if cs != "" && cs != "utf-8" && cs != "us-ascii" {
		if reader, err := charset.NewReaderLabel(cs, bytes.NewReader(raw)); err == nil {
			if converted, err := io.ReadAll(reader); err == nil {
				return string(converted)
			}
		}
	}
	return strings.ToValidUTF8(string(raw), "�")
}

func walk(p *Part, out *Parsed) {
	if p == nil {
		return
	}
	isAttachment := p.Filename != "" && p.Body.AttachmentId != ""
	switch {
	case isAttachment:
		out.Attachments = append(out.Attachments, AttachmentInfo{Id: p.Body.AttachmentId, Name: p.Filename, Mime: p.MimeType, Size: p.Body.Size})
	case p.MimeType == "text/plain" && out.Text == "" && p.Body.Data != "":
		out.Text = decodePart(p)
	case p.MimeType == "text/html" && out.HTML == "" && p.Body.Data != "":
		out.HTML = decodePart(p)
	}
	for i := range p.Parts {
		walk(&p.Parts[i], out)
	}
}

// Parse turns a Gmail message into what the CRM shows.
func Parse(m *Message) *Parsed {
	labels := m.LabelIds
	if labels == nil {
		labels = []string{}
	}
	out := &Parsed{Id: m.Id, ThreadId: m.ThreadId, Snippet: htmlUnescape(m.Snippet), Labels: labels, Attachments: []AttachmentInfo{}}
	if ms, err := strconv.ParseInt(m.InternalDate, 10, 64); err == nil {
		out.Date = time.UnixMilli(ms)
	}
	if m.Payload == nil {
		return out
	}
	h := m.Payload.Headers
	if from := Addresses(rawHeaderOf(h, "From")); len(from) > 0 {
		out.From = from[0]
	} else {
		out.From = headerOf(h, "From")
	}
	out.FromEmail = EmailOf(out.From)
	out.To = Addresses(rawHeaderOf(h, "To"))
	out.Cc = Addresses(rawHeaderOf(h, "Cc"))
	out.Bcc = Addresses(rawHeaderOf(h, "Bcc"))
	out.Subject = headerOf(h, "Subject")
	out.MessageIdHeader = headerOf(h, "Message-ID")
	out.References = headerOf(h, "References")
	walk(m.Payload, out)
	return out
}

func htmlUnescape(s string) string {
	return strings.NewReplacer("&#39;", "'", "&quot;", `"`, "&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(s)
}

// ── Building ─────────────────────────────────────────────────────────────────

// Outgoing is a message to send.
type Outgoing struct {
	From     string
	FromName string
	To       []string
	Cc       []string
	Bcc      []string
	Subject  string
	Text     string
	HTML     string
	// InReplyTo and References thread a reply; set from the message replied to.
	InReplyTo  string
	References string
	Files      []File
	// Draft allows a message with no recipients yet.
	Draft bool
}

// File is an attachment to send.
type File struct {
	Name string
	Mime string
	Data []byte
}

// MaxSendBytes bounds a message with its attachments (Gmail's own limit is 25 MB
// of attachments).
const MaxSendBytes = 24 << 20

func noBreaks(s string) bool { return !strings.ContainsAny(s, "\r\n") }

// CleanAddresses validates a list of addresses and returns them as bare
// emails or "Name <email>".
func CleanAddresses(list []string) ([]string, error) {
	out := []string{}
	for _, raw := range list {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !noBreaks(raw) {
			return nil, fmt.Errorf("%q isn't an email address", raw)
		}
		a, err := mail.ParseAddress(raw)
		if err != nil {
			return nil, fmt.Errorf("%q isn't an email address", raw)
		}
		out = append(out, a.String())
	}
	return out, nil
}

func wrap76(s string) string {
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76])
		b.WriteString("\r\n")
		s = s[76:]
	}
	b.WriteString(s)
	return b.String()
}

// Build makes the RFC 822 message.
func (o *Outgoing) Build() ([]byte, error) {
	for _, v := range []string{o.From, o.FromName, o.Subject, o.InReplyTo, o.References} {
		if !noBreaks(v) {
			return nil, fmt.Errorf("a header can't contain a line break")
		}
	}
	if len(o.To)+len(o.Cc)+len(o.Bcc) == 0 && !o.Draft {
		return nil, fmt.Errorf("add at least one recipient")
	}
	from := (&mail.Address{Name: o.FromName, Address: o.From}).String()
	var b bytes.Buffer
	header := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\r\n", name, value)
		}
	}
	header("From", from)
	header("To", strings.Join(o.To, ", "))
	header("Cc", strings.Join(o.Cc, ", "))
	header("Bcc", strings.Join(o.Bcc, ", "))
	header("Subject", mime.QEncoding.Encode("utf-8", o.Subject))
	header("Date", time.Now().Format(time.RFC1123Z))
	header("In-Reply-To", o.InReplyTo)
	header("References", o.References)
	header("MIME-Version", "1.0")

	text := o.Text
	if text == "" && o.HTML != "" {
		text = stripTags(o.HTML)
	}
	alt := randomBoundary()
	body := func(w *bytes.Buffer) {
		fmt.Fprintf(w, "Content-Type: multipart/alternative; boundary=%s\r\n\r\n", alt)
		fmt.Fprintf(w, "--%s\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n", alt, wrap76(base64.StdEncoding.EncodeToString([]byte(text))))
		if o.HTML != "" {
			fmt.Fprintf(w, "--%s\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n", alt, wrap76(base64.StdEncoding.EncodeToString([]byte(o.HTML))))
		}
		fmt.Fprintf(w, "--%s--\r\n", alt)
	}
	if len(o.Files) == 0 {
		body(&b)
	} else {
		mixed := randomBoundary()
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%s\r\n\r\n--%s\r\n", mixed, mixed)
		body(&b)
		for _, f := range o.Files {
			name := strings.Map(func(r rune) rune {
				if r == '"' || r == '\r' || r == '\n' || r == '\\' {
					return '_'
				}
				return r
			}, f.Name)
			ct := f.Mime
			if ct == "" || !noBreaks(ct) {
				ct = "application/octet-stream"
			}
			fmt.Fprintf(&b, "--%s\r\nContent-Type: %s; name=\"%s\"\r\nContent-Disposition: attachment; filename=\"%s\"\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n",
				mixed, ct, mime.QEncoding.Encode("utf-8", name), mime.QEncoding.Encode("utf-8", name), wrap76(base64.StdEncoding.EncodeToString(f.Data)))
		}
		fmt.Fprintf(&b, "--%s--\r\n", mixed)
	}
	if b.Len() > MaxSendBytes*4/3+1<<20 {
		return nil, fmt.Errorf("the message is too large to send (Gmail allows about 25 MB of attachments)")
	}
	return b.Bytes(), nil
}

// stripTags is a plain-text stand-in for an HTML body, for the text part.
func stripTags(html string) string {
	var b strings.Builder
	in := false
	for _, r := range strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "</p>", "\n\n", "</div>", "\n").Replace(html) {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return htmlUnescape(strings.TrimSpace(b.String()))
}
