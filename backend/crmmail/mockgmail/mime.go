package mockgmail

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
)

// Messages are stored as the raw RFC 822 bytes they were sent or seeded
// with, and every payload Gmail would return is derived from those bytes.
// Headers are kept in their original order with their raw values, because
// Gmail returns them that way and the client decodes them itself.

type hdr struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type mimePart struct {
	id         string
	mimeType   string
	filename   string
	headers    []hdr
	charset    string
	body       []byte // transfer-decoded, still in the part's own charset
	attachment bool
	parts      []*mimePart
}

func (p *mimePart) walk(fn func(*mimePart)) {
	fn(p)
	for _, c := range p.parts {
		c.walk(fn)
	}
}

// parsedMessage is what searching, threading and quoting need, worked out
// once per message.
type parsedMessage struct {
	headers     []hdr
	root        *mimePart
	subject     string // decoded
	from        string // decoded "Name <address>"
	fromAddr    string // bare, lowercased
	to, cc, bcc string // decoded
	text        string // readable body text
	search      string // lowercased haystack for bare words
	snippet     string // escaped as Gmail escapes it
	files       []string
	attachments int
	messageID   string
	refs        []string // ids named by In-Reply-To and References
}

func (s *Server) parsed(m *message) *parsedMessage {
	if m.parsed == nil {
		m.parsed = parseMessage(m.Raw)
	}
	return m.parsed
}

func parseMessage(raw []byte) *parsedMessage {
	headers, body := splitMessage(raw)
	root := parsePart(headers, body, "", 0)
	p := &parsedMessage{headers: headers, root: root}
	p.subject = decodeWords(headerValue(headers, "Subject"))
	p.from = decodeWords(headerValue(headers, "From"))
	p.fromAddr = emailOf(headerValue(headers, "From"))
	p.to = decodeWords(headerValue(headers, "To"))
	p.cc = decodeWords(headerValue(headers, "Cc"))
	p.bcc = decodeWords(headerValue(headers, "Bcc"))
	p.messageID = strings.TrimSpace(headerValue(headers, "Message-ID"))
	p.refs = messageIDs(headerValue(headers, "In-Reply-To") + " " + headerValue(headers, "References"))

	var plain, htmlBody string
	root.walk(func(mp *mimePart) {
		if len(mp.parts) > 0 {
			return
		}
		if mp.attachment {
			p.attachments++
			if mp.filename != "" {
				p.files = append(p.files, mp.filename)
			}
			return
		}
		switch mp.mimeType {
		case "text/plain":
			if plain == "" {
				plain = toUTF8(mp.body, mp.charset)
			}
		case "text/html":
			if htmlBody == "" {
				htmlBody = toUTF8(mp.body, mp.charset)
			}
		}
	})
	htmlText := htmlToText(htmlBody)
	p.text = strings.TrimSpace(plain)
	if p.text == "" {
		p.text = htmlText
	}
	p.snippet = makeSnippet(p.text)
	hay := strings.Join([]string{p.subject, p.from, p.to, p.cc, p.bcc, plain, htmlText, strings.Join(p.files, " ")}, "\n")
	p.search = strings.ToLower(strings.Join(strings.Fields(hay), " "))
	return p
}

// headerFields splits the header block of a raw message into its fields,
// each with its continuation lines and line endings intact, and returns the
// rest: the blank line and the body.
func headerFields(raw []byte) (fields [][]byte, rest []byte) {
	pos, start := 0, -1
	for pos < len(raw) {
		next := len(raw)
		if i := bytes.IndexByte(raw[pos:], '\n'); i >= 0 {
			next = pos + i + 1
		}
		line := raw[pos:next]
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			if start >= 0 {
				fields = append(fields, raw[start:pos])
			}
			return fields, raw[pos:]
		}
		if !(start >= 0 && (line[0] == ' ' || line[0] == '\t')) {
			if start >= 0 {
				fields = append(fields, raw[start:pos])
			}
			start = pos
		}
		pos = next
	}
	if start >= 0 {
		fields = append(fields, raw[start:pos])
	}
	return fields, nil
}

// splitMessage parses the header block (unfolded, values left encoded) and
// returns the body after the blank line.
func splitMessage(raw []byte) ([]hdr, []byte) {
	fields, rest := headerFields(raw)
	headers := make([]hdr, 0, len(fields))
	for _, f := range fields {
		name, value, ok := bytes.Cut(f, []byte(":"))
		if !ok {
			continue
		}
		n := strings.TrimSpace(string(name))
		if n == "" || strings.ContainsAny(n, " \t") {
			continue
		}
		unfolded := strings.NewReplacer("\r\n", "", "\n", "").Replace(string(value))
		headers = append(headers, hdr{Name: n, Value: strings.TrimSpace(unfolded)})
	}
	body := rest
	if bytes.HasPrefix(body, []byte("\r\n")) {
		body = body[2:]
	} else if bytes.HasPrefix(body, []byte("\n")) {
		body = body[1:]
	}
	return headers, body
}

func headerValue(headers []hdr, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func parsePart(headers []hdr, body []byte, id string, depth int) *mimePart {
	p := &mimePart{id: id, headers: headers}
	mt, params := contentType(headerValue(headers, "Content-Type"))
	p.mimeType, p.charset = mt, params["charset"]
	if strings.HasPrefix(mt, "multipart/") {
		if b := params["boundary"]; b != "" && depth < 20 {
			if chunks, err := splitMultipart(body, b); err == nil {
				for i, c := range chunks {
					ch, cb := splitMessage(c)
					childID := strconv.Itoa(i)
					if id != "" {
						childID = id + "." + childID
					}
					p.parts = append(p.parts, parsePart(ch, cb, childID, depth+1))
				}
				return p
			}
		}
		// A multipart body that can't be split is shown as plain text, which
		// is what Gmail does with one.
		p.mimeType = "text/plain"
	}
	p.body = decodeTransfer(headerValue(headers, "Content-Transfer-Encoding"), body)
	p.filename = partFilename(headers)
	disposition, _, _ := mime.ParseMediaType(headerValue(headers, "Content-Disposition"))
	p.attachment = p.filename != "" || disposition == "attachment"
	return p
}

func contentType(v string) (string, map[string]string) {
	if strings.TrimSpace(v) == "" {
		return "text/plain", map[string]string{}
	}
	mt, params, err := mime.ParseMediaType(v)
	if err != nil || params == nil {
		// Keep the type even when its parameters are malformed.
		mt = strings.ToLower(strings.TrimSpace(strings.SplitN(v, ";", 2)[0]))
		params = map[string]string{}
		if !strings.Contains(mt, "/") {
			mt = "text/plain"
		}
	}
	return mt, params
}

// splitMultipart cuts a multipart body into its parts. The line break before
// each delimiter belongs to the delimiter, as RFC 2046 says.
func splitMultipart(body []byte, boundary string) ([][]byte, error) {
	delim := []byte("--" + boundary)
	var parts [][]byte
	start, pos := -1, 0
	closed := false
	for pos < len(body) {
		next := len(body)
		if i := bytes.IndexByte(body[pos:], '\n'); i >= 0 {
			next = pos + i + 1
		}
		line := bytes.TrimRight(body[pos:next], " \t\r\n")
		if bytes.HasPrefix(line, delim) {
			rest := line[len(delim):]
			if len(rest) == 0 || string(rest) == "--" {
				if start >= 0 {
					parts = append(parts, trimEOL(body[start:pos]))
				}
				if string(rest) == "--" {
					closed = true
					break
				}
				start = next
			}
		}
		pos = next
	}
	if start >= 0 && !closed && start < len(body) {
		parts = append(parts, body[start:])
	}
	if len(parts) == 0 {
		return nil, errors.New("no parts")
	}
	return parts, nil
}

func trimEOL(b []byte) []byte {
	if bytes.HasSuffix(b, []byte("\r\n")) {
		return b[:len(b)-2]
	}
	if bytes.HasSuffix(b, []byte("\n")) {
		return b[:len(b)-1]
	}
	return b
}

func decodeTransfer(enc string, body []byte) []byte {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "base64":
		clean := make([]byte, 0, len(body))
		for _, c := range body {
			if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' {
				clean = append(clean, c)
			}
		}
		out := make([]byte, base64.RawStdEncoding.DecodedLen(len(clean)))
		n, _ := base64.RawStdEncoding.Decode(out, clean)
		return out[:n]
	case "quoted-printable":
		out, _ := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		return out
	}
	return body
}

func partFilename(headers []hdr) string {
	name := ""
	if _, params, err := mime.ParseMediaType(headerValue(headers, "Content-Disposition")); err == nil {
		name = params["filename"]
	}
	if name == "" {
		if _, params, err := mime.ParseMediaType(headerValue(headers, "Content-Type")); err == nil {
			name = params["name"]
		}
	}
	// Many mailers put RFC 2047 words inside the quoted filename; Gmail
	// decodes them, so the mock does too.
	return decodeWords(strings.TrimSpace(name))
}

// attachmentID is stable for a part of a message, so it needs no storage.
func attachmentID(messageID, partID string) string {
	sum := sha256.Sum256([]byte(messageID + "/" + partID))
	return base64.RawURLEncoding.EncodeToString(sum[:24])
}

func findAttachment(root *mimePart, messageID, id string) *mimePart {
	var found *mimePart
	root.walk(func(p *mimePart) {
		if found == nil && len(p.parts) == 0 && p.attachment && attachmentID(messageID, p.id) == id {
			found = p
		}
	})
	return found
}

// ── Raw header edits ─────────────────────────────────────────────────────────

func withoutHeader(raw []byte, name string) []byte {
	fields, rest := headerFields(raw)
	var b bytes.Buffer
	for _, f := range fields {
		if n, _, ok := bytes.Cut(f, []byte(":")); ok && strings.EqualFold(strings.TrimSpace(string(n)), name) {
			continue
		}
		b.Write(f)
	}
	b.Write(rest)
	return b.Bytes()
}

// withHeader adds a header at the end of the header block, in the message's
// own line-ending style.
func withHeader(raw []byte, name, value string) []byte {
	fields, rest := headerFields(raw)
	eol := "\r\n"
	if len(fields) > 0 && !bytes.HasSuffix(fields[0], []byte("\r\n")) && bytes.HasSuffix(fields[0], []byte("\n")) {
		eol = "\n"
	}
	var b bytes.Buffer
	for _, f := range fields {
		b.Write(f)
	}
	if b.Len() > 0 && !bytes.HasSuffix(b.Bytes(), []byte("\n")) {
		b.WriteString(eol)
	}
	b.WriteString(name + ": " + value + eol)
	if rest == nil {
		rest = []byte(eol)
	}
	b.Write(rest)
	return b.Bytes()
}

var idPattern = regexp.MustCompile(`<[^<>\s]+>`)

func messageIDs(v string) []string { return idPattern.FindAllString(v, -1) }

// ── Text ─────────────────────────────────────────────────────────────────────

var wordDecoder = &mime.WordDecoder{CharsetReader: func(cs string, input io.Reader) (io.Reader, error) {
	if normCharset(cs) == "latin1" {
		data, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		return strings.NewReader(latin1ToUTF8(data)), nil
	}
	return nil, fmt.Errorf("unsupported charset %q", cs)
}}

func decodeWords(v string) string {
	if !strings.Contains(v, "=?") {
		return v
	}
	if d, err := wordDecoder.DecodeHeader(v); err == nil {
		return d
	}
	return v
}

// emailOf is the bare, lowercased address in an address header value.
func emailOf(v string) string {
	parser := mail.AddressParser{WordDecoder: wordDecoder}
	if a, err := parser.Parse(v); err == nil {
		return strings.ToLower(a.Address)
	}
	v = strings.TrimSpace(v)
	if i := strings.LastIndex(v, "<"); i >= 0 {
		v = strings.TrimSuffix(v[i+1:], ">")
	}
	return strings.ToLower(strings.TrimSpace(v))
}

// addressList is the bare addresses in an address header value.
func addressList(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	out := []string{}
	parser := mail.AddressParser{WordDecoder: wordDecoder}
	if list, err := parser.ParseList(v); err == nil {
		for _, a := range list {
			out = append(out, strings.ToLower(a.Address))
		}
		return out
	}
	for _, piece := range strings.Split(v, ",") {
		if e := emailOf(piece); strings.Contains(e, "@") {
			out = append(out, e)
		}
	}
	return out
}

func normCharset(cs string) string {
	switch strings.ToLower(strings.TrimSpace(cs)) {
	case "iso-8859-1", "iso8859-1", "iso_8859-1", "latin1", "latin-1", "l1", "windows-1252", "cp1252", "iso-8859-15":
		return "latin1"
	case "", "us-ascii", "ascii":
		return "ascii"
	}
	return "utf-8"
}

// cp1252 covers the characters Windows mail puts where Latin-1 has
// controls; treating Latin-1 as Windows-1252 is what browsers do too.
var cp1252 = map[byte]rune{0x80: '€', 0x85: '…', 0x91: '‘', 0x92: '’', 0x93: '“', 0x94: '”', 0x96: '–', 0x97: '—', 0x99: '™'}

func latin1ToUTF8(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if r, ok := cp1252[c]; ok {
			sb.WriteRune(r)
		} else {
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

func utf8ToLatin1(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 256 {
			b = append(b, byte(r))
		} else {
			b = append(b, '?')
		}
	}
	return string(b)
}

func toUTF8(b []byte, cs string) string {
	if normCharset(cs) == "latin1" {
		return latin1ToUTF8(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

var (
	htmlDrop  = regexp.MustCompile(`(?is)<(script|style|head|title)\b.*?</(script|style|head|title)\s*>`)
	htmlBreak = regexp.MustCompile(`(?i)<(br|/p|/div|/tr|/h[1-6]|/li|/table)\b[^>]*>`)
	htmlTag   = regexp.MustCompile(`(?s)<[^>]*>`)
)

func htmlToText(s string) string {
	if s == "" {
		return ""
	}
	s = htmlDrop.ReplaceAllString(s, " ")
	s = htmlBreak.ReplaceAllString(s, "\n")
	s = htmlTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	lines := []string{}
	blank := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			if !blank && len(lines) > 0 {
				lines = append(lines, "")
			}
			blank = true
			continue
		}
		blank = false
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

var snippetEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

// makeSnippet is the first hundred or so characters of text, escaped the way
// Gmail escapes snippets.
func makeSnippet(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	if r := []rune(t); len(r) > 100 {
		t = strings.TrimSpace(string(r[:100]))
	}
	return snippetEscaper.Replace(t)
}
