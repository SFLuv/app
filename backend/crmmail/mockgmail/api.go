package mockgmail

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math/rand/v2"
	"mime"
	"mime/multipart"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The Gmail endpoints crmmail uses, under /gmail/v1/users/me and
// /upload/gmail/v1/users/me.

var systemLabels = []string{"INBOX", "SENT", "DRAFT", "SPAM", "TRASH", "UNREAD", "STARRED", "IMPORTANT"}

const notFoundMessage = "Requested entity was not found."

type labelColor struct {
	TextColor       string `json:"textColor"`
	BackgroundColor string `json:"backgroundColor"`
}

type labelJSON struct {
	ID                    string      `json:"id"`
	Name                  string      `json:"name"`
	Type                  string      `json:"type"`
	MessageListVisibility string      `json:"messageListVisibility,omitempty"`
	LabelListVisibility   string      `json:"labelListVisibility,omitempty"`
	Color                 *labelColor `json:"color,omitempty"`
	MessagesTotal         *int        `json:"messagesTotal,omitempty"`
	MessagesUnread        *int        `json:"messagesUnread,omitempty"`
	ThreadsTotal          *int        `json:"threadsTotal,omitempty"`
	ThreadsUnread         *int        `json:"threadsUnread,omitempty"`
}

func systemLabelJSON(id string) labelJSON {
	l := labelJSON{ID: id, Name: id, Type: "system"}
	switch id {
	case "INBOX", "SENT", "DRAFT", "STARRED", "IMPORTANT":
		l.LabelListVisibility, l.MessageListVisibility = "labelShow", "hide"
	case "SPAM", "TRASH":
		l.LabelListVisibility, l.MessageListVisibility = "labelHide", "hide"
	}
	return l
}

func userLabelJSON(u *userLabel) labelJSON {
	return labelJSON{ID: u.ID, Name: u.Name, Type: "user", MessageListVisibility: "show", LabelListVisibility: "labelShow",
		Color: &labelColor{TextColor: u.Text, BackgroundColor: u.Background}}
}

func (mb *mailbox) userLabel(id string) *userLabel {
	for _, l := range mb.Labels {
		if l.ID == id {
			return l
		}
	}
	return nil
}

func (mb *mailbox) knownLabel(id string) bool {
	return contains(systemLabels, id) || mb.userLabel(id) != nil
}

func (s *Server) listLabels(c *call) {
	out := make([]labelJSON, 0, len(systemLabels)+len(c.mb.Labels))
	for _, id := range systemLabels {
		out = append(out, systemLabelJSON(id))
	}
	for _, l := range c.mb.Labels {
		out = append(out, userLabelJSON(l))
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"labels": out})
}

func (s *Server) getLabel(c *call) {
	id := c.r.PathValue("id")
	var out labelJSON
	if contains(systemLabels, id) {
		out = systemLabelJSON(id)
	} else if u := c.mb.userLabel(id); u != nil {
		out = userLabelJSON(u)
	} else {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	// SPAM and TRASH count what's in them; every other label leaves out
	// what's in spam or trash, as Gmail's counts do.
	itself := id == "SPAM" || id == "TRASH"
	var mt, mu int
	threads, unread := map[string]bool{}, map[string]bool{}
	for _, m := range c.mb.Messages {
		if !m.visible(c.ms) || !m.has(id) || (!itself && m.spamOrTrash()) {
			continue
		}
		mt++
		threads[m.ThreadID] = true
		if m.has("UNREAD") {
			mu++
			unread[m.ThreadID] = true
		}
	}
	tt, tu := len(threads), len(unread)
	out.MessagesTotal, out.MessagesUnread, out.ThreadsTotal, out.ThreadsUnread = &mt, &mu, &tt, &tu
	writeJSON(c.w, http.StatusOK, out)
}

// ── Threads and messages ─────────────────────────────────────────────────────

type threadRef struct {
	ID        string `json:"id"`
	Snippet   string `json:"snippet"`
	HistoryID string `json:"historyId"`
}

func (s *Server) listThreads(c *call) {
	q := c.r.URL.Query()
	labelIDs := q["labelIds"]
	for _, l := range labelIDs {
		if !c.mb.knownLabel(l) {
			gmailError(c.w, http.StatusBadRequest, "Invalid label: "+l)
			return
		}
	}
	query := parseQuery(q.Get("q"))
	includeSpamTrash := q.Get("includeSpamTrash") == "true" || contains(labelIDs, "SPAM") || contains(labelIDs, "TRASH") || wantsSpamTrash(query, false)
	offset, ok := readPageToken(q.Get("pageToken"))
	if !ok {
		gmailError(c.w, http.StatusBadRequest, "Invalid pageToken")
		return
	}
	limit := maxResults(q, 100, 500)

	type hit struct {
		ref    threadRef
		latest int64
		seq    uint64
	}
	hits := []hit{}
	for tid, msgs := range threadsOf(c.mb, c.ms) {
		candidates := msgs[:0:0]
		for _, m := range msgs {
			if includeSpamTrash || !m.spamOrTrash() {
				candidates = append(candidates, m)
			}
		}
		matched := false
		for _, m := range candidates {
			if hasAll(m, labelIDs) && (query == nil || (&matcher{s: s, mb: c.mb, now: c.now, m: m, p: s.parsed(m)}).match(query)) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		last := candidates[len(candidates)-1]
		hits = append(hits, hit{ref: threadRef{ID: tid, Snippet: s.parsed(last).snippet, HistoryID: strconv.FormatUint(threadHistory(msgs), 10)}, latest: last.Internal, seq: last.Seq})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].latest != hits[j].latest {
			return hits[i].latest > hits[j].latest
		}
		return hits[i].seq > hits[j].seq
	})
	out := struct {
		Threads            []threadRef `json:"threads,omitempty"`
		NextPageToken      string      `json:"nextPageToken,omitempty"`
		ResultSizeEstimate int         `json:"resultSizeEstimate"`
	}{ResultSizeEstimate: len(hits)}
	for i := offset; i < len(hits) && i < offset+limit; i++ {
		out.Threads = append(out.Threads, hits[i].ref)
	}
	if offset+limit < len(hits) {
		out.NextPageToken = pageToken(offset + limit)
	}
	writeJSON(c.w, http.StatusOK, out)
}

func hasAll(m *message, labels []string) bool {
	for _, l := range labels {
		if !m.has(l) {
			return false
		}
	}
	return true
}

func threadHistory(msgs []*message) uint64 {
	var h uint64
	for _, m := range msgs {
		h = max(h, m.History)
	}
	return h
}

type partJSON struct {
	PartID   string     `json:"partId"`
	MimeType string     `json:"mimeType"`
	Filename string     `json:"filename"`
	Headers  []hdr      `json:"headers"`
	Body     bodyJSON   `json:"body"`
	Parts    []partJSON `json:"parts,omitempty"`
}

type bodyJSON struct {
	AttachmentID string `json:"attachmentId,omitempty"`
	Size         int    `json:"size"`
	Data         string `json:"data,omitempty"`
}

type metadataPayload struct {
	MimeType string `json:"mimeType"`
	Headers  []hdr  `json:"headers"`
}

type messageJSON struct {
	ID           string   `json:"id"`
	ThreadID     string   `json:"threadId"`
	LabelIDs     []string `json:"labelIds,omitempty"`
	Snippet      string   `json:"snippet"`
	HistoryID    string   `json:"historyId"`
	InternalDate string   `json:"internalDate"`
	SizeEstimate int      `json:"sizeEstimate"`
	Payload      any      `json:"payload,omitempty"`
	Raw          string   `json:"raw,omitempty"`
}

func partToJSON(p *mimePart, messageID string) partJSON {
	out := partJSON{PartID: p.id, MimeType: p.mimeType, Filename: p.filename, Headers: p.headers}
	if out.Headers == nil {
		out.Headers = []hdr{}
	}
	if len(p.parts) > 0 {
		for _, c := range p.parts {
			out.Parts = append(out.Parts, partToJSON(c, messageID))
		}
		return out
	}
	out.Body.Size = len(p.body)
	switch {
	case p.attachment:
		out.Body.AttachmentID = attachmentID(messageID, p.id)
	case len(p.body) > 0:
		out.Body.Data = base64.URLEncoding.EncodeToString(p.body)
	}
	return out
}

// readFormat checks ?format= and collects ?metadataHeaders=.
func readFormat(c *call) (string, []string, bool) {
	q := c.r.URL.Query()
	format := strings.ToLower(q.Get("format"))
	switch format {
	case "":
		format = "full"
	case "full", "metadata", "minimal", "raw":
	default:
		gmailError(c.w, http.StatusBadRequest, fmt.Sprintf("Invalid value at 'format' (%s)", q.Get("format")))
		return "", nil, false
	}
	return format, q["metadataHeaders"], true
}

func (s *Server) messageToJSON(m *message, format string, names []string) messageJSON {
	p := s.parsed(m)
	out := messageJSON{
		ID: m.ID, ThreadID: m.ThreadID, LabelIDs: m.Labels, Snippet: p.snippet,
		HistoryID: strconv.FormatUint(m.History, 10), InternalDate: strconv.FormatInt(m.Internal, 10), SizeEstimate: len(m.Raw),
	}
	switch format {
	case "full":
		payload := partToJSON(p.root, m.ID)
		out.Payload = &payload
	case "metadata":
		headers := []hdr{}
		for _, h := range p.headers {
			if len(names) == 0 || hasName(names, h.Name) {
				headers = append(headers, h)
			}
		}
		out.Payload = &metadataPayload{MimeType: p.root.mimeType, Headers: headers}
	case "raw":
		out.Raw = base64.URLEncoding.EncodeToString(m.Raw)
	}
	return out
}

func hasName(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func (s *Server) getThread(c *call) {
	format, names, ok := readFormat(c)
	if !ok {
		return
	}
	id := c.r.PathValue("id")
	msgs := threadMessages(c.mb, id, c.ms)
	if len(msgs) == 0 {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	out := struct {
		ID        string        `json:"id"`
		HistoryID string        `json:"historyId"`
		Messages  []messageJSON `json:"messages"`
	}{ID: id, HistoryID: strconv.FormatUint(threadHistory(msgs), 10)}
	for _, m := range msgs {
		out.Messages = append(out.Messages, s.messageToJSON(m, format, names))
	}
	writeJSON(c.w, http.StatusOK, out)
}

func (s *Server) getMessage(c *call) {
	format, names, ok := readFormat(c)
	if !ok {
		return
	}
	m := c.mb.Messages[c.r.PathValue("id")]
	if m == nil || !m.visible(c.ms) {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	writeJSON(c.w, http.StatusOK, s.messageToJSON(m, format, names))
}

func (s *Server) getAttachment(c *call) {
	m := c.mb.Messages[c.r.PathValue("id")]
	if m == nil || !m.visible(c.ms) {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	aid := c.r.PathValue("aid")
	part := findAttachment(s.parsed(m).root, m.ID, aid)
	if part == nil {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"attachmentId": aid, "size": len(part.body), "data": base64.URLEncoding.EncodeToString(part.body)})
}

// ── Changing threads ─────────────────────────────────────────────────────────

// relabel applies a change to every visible message of a thread and answers
// with the thread, as Gmail does.
func (s *Server) relabel(c *call, add, remove []string) {
	id := c.r.PathValue("id")
	msgs := threadMessages(c.mb, id, c.ms)
	if len(msgs) == 0 {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	for _, l := range append(append([]string{}, add...), remove...) {
		// DRAFT is refused because a draft is more than a label: it has an
		// entry in the drafts list that a label change can't make or undo.
		if !c.mb.knownLabel(l) || l == "DRAFT" {
			gmailError(c.w, http.StatusBadRequest, "Invalid label: "+l)
			return
		}
	}
	type brief struct {
		ID       string   `json:"id"`
		ThreadID string   `json:"threadId"`
		LabelIDs []string `json:"labelIds,omitempty"`
	}
	out := struct {
		ID        string  `json:"id"`
		HistoryID string  `json:"historyId"`
		Messages  []brief `json:"messages"`
	}{ID: id}
	for _, m := range msgs {
		changed := false
		for _, l := range add {
			changed = m.addLabel(l) || changed
		}
		for _, l := range remove {
			changed = m.removeLabel(l) || changed
		}
		if changed {
			s.touch(m)
		}
		out.Messages = append(out.Messages, brief{ID: m.ID, ThreadID: m.ThreadID, LabelIDs: m.Labels})
	}
	out.HistoryID = strconv.FormatUint(threadHistory(msgs), 10)
	writeJSON(c.w, http.StatusOK, out)
}

func (s *Server) modifyThread(c *call) {
	var req struct {
		AddLabelIDs    []string `json:"addLabelIds"`
		RemoveLabelIDs []string `json:"removeLabelIds"`
	}
	if len(bytes.TrimSpace(c.body)) > 0 {
		if err := json.Unmarshal(c.body, &req); err != nil {
			gmailError(c.w, http.StatusBadRequest, "Invalid JSON payload received.")
			return
		}
	}
	s.relabel(c, req.AddLabelIDs, req.RemoveLabelIDs)
}

// Trash only adds TRASH, keeping every other label, so untrash puts the
// thread back exactly where it was.
func (s *Server) trashThread(c *call)   { s.relabel(c, []string{"TRASH"}, nil) }
func (s *Server) untrashThread(c *call) { s.relabel(c, nil, []string{"TRASH"}) }

// ── Send-as ──────────────────────────────────────────────────────────────────

type sendAsJSON struct {
	Email        string `json:"sendAsEmail"`
	DisplayName  string `json:"displayName"`
	ReplyTo      string `json:"replyToAddress"`
	Signature    string `json:"signature"`
	IsPrimary    bool   `json:"isPrimary,omitempty"`
	IsDefault    bool   `json:"isDefault,omitempty"`
	TreatAsAlias bool   `json:"treatAsAlias"`
	Status       string `json:"verificationStatus,omitempty"`
}

// sendAs is the primary address, a shared alias that works and one still
// awaiting verification, which the client must not offer.
func (s *Server) sendAs(mb *mailbox) []sendAsJSON {
	sig := fmt.Sprintf(`<div dir="ltr"><b>%s</b><br>SF Luv &middot; <a href="https://%s">%s</a></div>`,
		html.EscapeString(mb.Name), html.EscapeString(s.opts.Domain), html.EscapeString(s.opts.Domain))
	out := []sendAsJSON{{Email: mb.Email, DisplayName: mb.Name, Signature: sig, IsPrimary: true, IsDefault: true, Status: "accepted"}}
	if domainOf(mb.Email) != s.opts.Domain {
		return out
	}
	if hello := "hello@" + s.opts.Domain; mb.Email != hello {
		out = append(out, sendAsJSON{Email: hello, DisplayName: "SF Luv", Signature: `<div dir="ltr">SF Luv</div>`, TreatAsAlias: true, Status: "accepted"})
	}
	if press := "press@" + s.opts.Domain; mb.Email != press {
		out = append(out, sendAsJSON{Email: press, DisplayName: "SF Luv Press", TreatAsAlias: true, Status: "pending"})
	}
	return out
}

func (s *Server) listSendAs(c *call) {
	writeJSON(c.w, http.StatusOK, map[string]any{"sendAs": s.sendAs(c.mb)})
}

func (s *Server) canSendAs(mb *mailbox, addr string) bool {
	for _, a := range s.sendAs(mb) {
		if strings.EqualFold(a.Email, addr) && (a.IsPrimary || a.Status == "accepted") {
			return true
		}
	}
	return false
}

// ── Uploads ──────────────────────────────────────────────────────────────────

// readUpload splits a Gmail upload into its JSON metadata and raw message.
func readUpload(c *call) (meta []byte, raw []byte, problem string) {
	switch c.r.URL.Query().Get("uploadType") {
	case "multipart":
		mt, params, err := mime.ParseMediaType(c.r.Header.Get("Content-Type"))
		if err != nil || !strings.HasPrefix(mt, "multipart/") || params["boundary"] == "" {
			return nil, nil, "A multipart upload needs a multipart/related body"
		}
		mr := multipart.NewReader(bytes.NewReader(c.body), params["boundary"])
		first, err := mr.NextRawPart()
		if err != nil {
			return nil, nil, "The upload's metadata part is missing"
		}
		if meta, err = io.ReadAll(io.LimitReader(first, jsonLimit)); err != nil {
			return nil, nil, "The upload's metadata part couldn't be read"
		}
		second, err := mr.NextRawPart()
		if err != nil {
			return nil, nil, "The upload's message part is missing"
		}
		if raw, err = io.ReadAll(second); err != nil {
			return nil, nil, "The upload's message part couldn't be read"
		}
	case "media":
		raw = c.body
	default:
		return nil, nil, "Unsupported uploadType; use multipart or media"
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil, "'raw' RFC822 payload message string or uploading message via /upload/* URL required"
	}
	return meta, raw, ""
}

// prepare fills in the headers Gmail adds to an outgoing message.
func (s *Server) prepare(mb *mailbox, raw []byte, now time.Time) []byte {
	headers, _ := splitMessage(raw)
	if headerValue(headers, "From") == "" {
		raw = withHeader(raw, "From", mailAddress(mb.Name, mb.Email))
	}
	if headerValue(headers, "Date") == "" {
		raw = withHeader(raw, "Date", now.Format(time.RFC1123Z))
	}
	if headerValue(headers, "Message-ID") == "" {
		raw = withHeader(raw, "Message-ID", newMessageID("mock-gmail.example"))
	}
	return raw
}

// threadFor picks a new message's thread: the one asked for when it exists
// here, else the thread of a message it replies to, else a new one ("").
func (s *Server) threadFor(mb *mailbox, asked string, p *parsedMessage, ms int64) string {
	if asked != "" && len(threadMessages(mb, asked, ms)) > 0 {
		return asked
	}
	return s.threadByRefs(mb, p.refs, ms)
}

func (s *Server) threadByRefs(mb *mailbox, refs []string, ms int64) string {
	if len(refs) == 0 {
		return ""
	}
	want := map[string]bool{}
	for _, r := range refs {
		want[r] = true
	}
	var best *message
	for _, m := range mb.Messages {
		if !m.visible(ms) || !want[s.parsed(m).messageID] {
			continue
		}
		if best == nil || m.Internal > best.Internal {
			best = m
		}
	}
	if best == nil {
		return ""
	}
	return best.ThreadID
}

type sentJSON struct {
	ID       string   `json:"id"`
	ThreadID string   `json:"threadId"`
	LabelIDs []string `json:"labelIds,omitempty"`
}

func (s *Server) sendMessage(c *call) {
	meta, raw, problem := readUpload(c)
	if problem != "" {
		gmailError(c.w, http.StatusBadRequest, problem)
		return
	}
	var md struct {
		ThreadID string `json:"threadId"`
	}
	if len(bytes.TrimSpace(meta)) > 0 {
		if err := json.Unmarshal(meta, &md); err != nil {
			gmailError(c.w, http.StatusBadRequest, "Invalid JSON payload received.")
			return
		}
	}
	headers, _ := splitMessage(raw)
	var rcpts []string
	for _, name := range []string{"To", "Cc", "Bcc"} {
		rcpts = append(rcpts, addressList(headerValue(headers, name))...)
	}
	if len(rcpts) == 0 {
		gmailError(c.w, http.StatusBadRequest, "Recipient address required")
		return
	}
	if from := headerValue(headers, "From"); from != "" && !s.canSendAs(c.mb, emailOf(from)) {
		gmailError(c.w, http.StatusBadRequest, fmt.Sprintf("Invalid From header: %s isn't an address this account can send as", emailOf(from)))
		return
	}
	raw = s.prepare(c.mb, raw, c.now)
	p := parseMessage(raw)
	labels := []string{"SENT"}
	self := contains(rcpts, c.mb.Email)
	if self {
		// Mail to yourself is one message in both Sent and the inbox, which is
		// how Gmail shows it.
		labels = append(labels, "INBOX", "UNREAD")
	}
	sent := s.addMessage(c.mb, raw, s.threadFor(c.mb, md.ThreadID, p, c.ms), labels, c.now)
	sent.parsed = p

	copyRaw := withoutHeader(raw, "Bcc")
	seen := map[string]bool{c.mb.Email: true}
	for _, rcpt := range rcpts {
		if seen[rcpt] {
			continue
		}
		seen[rcpt] = true
		if other := s.st.Mailboxes[rcpt]; other != nil {
			s.addMessage(other, copyRaw, s.threadByRefs(other, p.refs, c.ms), []string{"INBOX", "UNREAD"}, c.now)
			s.logf("mock gmail: delivered %s's message to %s", c.mb.Email, rcpt)
		}
		if who := s.byMail[rcpt]; who != nil {
			s.scheduleReply(c.mb, sent, who, c.now)
		}
	}
	s.logf("mock gmail: %s sent %q", c.mb.Email, p.subject)
	writeJSON(c.w, http.StatusOK, sentJSON{ID: sent.ID, ThreadID: sent.ThreadID, LabelIDs: sent.Labels})
}

// scheduleReply has a fixture correspondent answer a sent message after
// ReplyDelay, give or take 30%, in the sender's thread.
func (s *Server) scheduleReply(mb *mailbox, sent *message, who *person, now time.Time) {
	delay := time.Duration(float64(s.opts.ReplyDelay) * (0.7 + 0.6*rand.Float64()))
	at := now.Add(delay)
	parent := s.parsed(sent)
	raw := s.composeReply(who, parent, time.UnixMilli(sent.Internal), headerValue(parent.headers, "From"), at)
	m := s.addMessage(mb, raw, sent.ThreadID, []string{"INBOX", "UNREAD"}, at)
	m.VisibleAt = at.UnixMilli()
	s.logf("mock gmail: %s will reply to %s in about %s", who.Email, mb.Email, delay.Round(time.Second))
}

func (s *Server) createDraft(c *call) {
	meta, raw, problem := readUpload(c)
	if problem != "" {
		gmailError(c.w, http.StatusBadRequest, problem)
		return
	}
	var md struct {
		Message struct {
			ThreadID string `json:"threadId"`
		} `json:"message"`
	}
	if len(bytes.TrimSpace(meta)) > 0 {
		if err := json.Unmarshal(meta, &md); err != nil {
			gmailError(c.w, http.StatusBadRequest, "Invalid JSON payload received.")
			return
		}
	}
	raw = s.prepare(c.mb, raw, c.now)
	p := parseMessage(raw)
	m := s.addMessage(c.mb, raw, s.threadFor(c.mb, md.Message.ThreadID, p, c.ms), []string{"DRAFT"}, c.now)
	m.parsed = p
	id := s.newDraftID()
	c.mb.Drafts[id] = m.ID
	writeJSON(c.w, http.StatusOK, map[string]any{"id": id, "message": sentJSON{ID: m.ID, ThreadID: m.ThreadID, LabelIDs: m.Labels}})
}

func (s *Server) updateDraft(c *call) {
	id := c.r.PathValue("id")
	old := c.mb.Messages[c.mb.Drafts[id]]
	if old == nil {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	_, raw, problem := readUpload(c)
	if problem != "" {
		gmailError(c.w, http.StatusBadRequest, problem)
		return
	}
	raw = s.prepare(c.mb, raw, c.now)
	thread := old.ThreadID
	s.deleteMessage(c.mb, old.ID)
	m := s.addMessage(c.mb, raw, thread, []string{"DRAFT"}, c.now)
	c.mb.Drafts[id] = m.ID
	writeJSON(c.w, http.StatusOK, map[string]any{"id": id, "message": sentJSON{ID: m.ID, ThreadID: m.ThreadID, LabelIDs: m.Labels}})
}

func (s *Server) listDrafts(c *call) {
	q := c.r.URL.Query()
	offset, ok := readPageToken(q.Get("pageToken"))
	if !ok {
		gmailError(c.w, http.StatusBadRequest, "Invalid pageToken")
		return
	}
	limit := maxResults(q, 100, 500)
	type entry struct {
		id string
		m  *message
	}
	all := []entry{}
	for id, mid := range c.mb.Drafts {
		if m := c.mb.Messages[mid]; m != nil && m.visible(c.ms) {
			all = append(all, entry{id, m})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].m.Internal != all[j].m.Internal {
			return all[i].m.Internal > all[j].m.Internal
		}
		return all[i].m.Seq > all[j].m.Seq
	})
	type draftRef struct {
		ID      string `json:"id"`
		Message struct {
			ID       string `json:"id"`
			ThreadID string `json:"threadId"`
		} `json:"message"`
	}
	out := struct {
		Drafts             []draftRef `json:"drafts,omitempty"`
		NextPageToken      string     `json:"nextPageToken,omitempty"`
		ResultSizeEstimate int        `json:"resultSizeEstimate"`
	}{ResultSizeEstimate: len(all)}
	for i := offset; i < len(all) && i < offset+limit; i++ {
		var d draftRef
		d.ID, d.Message.ID, d.Message.ThreadID = all[i].id, all[i].m.ID, all[i].m.ThreadID
		out.Drafts = append(out.Drafts, d)
	}
	if offset+limit < len(all) {
		out.NextPageToken = pageToken(offset + limit)
	}
	writeJSON(c.w, http.StatusOK, out)
}

// deleteDraft discards a draft for good. Its thread disappears with it when
// the draft was all there was.
func (s *Server) deleteDraft(c *call) {
	id := c.r.PathValue("id")
	mid, ok := c.mb.Drafts[id]
	if !ok {
		gmailError(c.w, http.StatusNotFound, notFoundMessage)
		return
	}
	delete(c.mb.Drafts, id)
	s.deleteMessage(c.mb, mid)
	c.w.WriteHeader(http.StatusNoContent)
}
