package mockgmail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"
	"unicode"
)

// Building raw RFC 822 messages for the fixtures and the mock's own
// correspondents. The output is deliberately varied (folded headers, RFC 2047
// names and subjects, quoted-printable, base64, Latin-1, nested multiparts)
// so the app's parsing meets what real mail looks like.

type attachment struct {
	name, ctype string
	data        []byte
}

type rawMail struct {
	from, to, cc   string // header values, already encoded
	subject        string // decoded; encoded on the way out
	subjectCharset string // "" (UTF-8, Q), "b" (UTF-8, B) or "iso-8859-1"
	date           time.Time
	messageID      string
	inReplyTo      string
	references     string
	extra          []hdr
	text, html     string
	textCharset    string // "" (UTF-8) or "iso-8859-1"
	textEncoding   string // "" picks 7bit or quoted-printable
	htmlEncoding   string
	files          []attachment
}

func (m *rawMail) bytes() []byte {
	var b bytes.Buffer
	put := func(name, value string) {
		if value != "" {
			b.WriteString(foldHeader(name, value))
		}
	}
	put("From", m.from)
	put("To", m.to)
	put("Cc", m.cc)
	put("Subject", encodeSubject(m.subject, m.subjectCharset))
	put("Date", m.date.Format(time.RFC1123Z))
	put("Message-ID", m.messageID)
	put("In-Reply-To", m.inReplyTo)
	put("References", m.references)
	for _, h := range m.extra {
		put(h.Name, h.Value)
	}
	put("MIME-Version", "1.0")
	root := m.root()
	for _, h := range root.headers {
		b.WriteString(h + "\r\n")
	}
	b.WriteString("\r\n")
	b.Write(root.body)
	return b.Bytes()
}

type mpart struct {
	headers []string
	body    []byte
}

func (m *rawMail) root() mpart {
	var core mpart
	switch {
	case m.text != "" && m.html != "":
		core = multipartOf("alternative", textLeaf("text/plain", m.text, m.textCharset, m.textEncoding), textLeaf("text/html", m.html, "", m.htmlEncoding))
	case m.html != "":
		core = textLeaf("text/html", m.html, "", m.htmlEncoding)
	default:
		core = textLeaf("text/plain", m.text, m.textCharset, m.textEncoding)
	}
	if len(m.files) == 0 {
		return core
	}
	parts := []mpart{core}
	for _, f := range m.files {
		parts = append(parts, mpart{
			headers: []string{
				fmt.Sprintf("Content-Type: %s; name=\"%s\"", f.ctype, f.name),
				fmt.Sprintf("Content-Disposition: attachment; filename=\"%s\"", f.name),
				"Content-Transfer-Encoding: base64",
			},
			body: []byte(wrap76(base64.StdEncoding.EncodeToString(f.data)) + "\r\n"),
		})
	}
	return multipartOf("mixed", parts...)
}

func textLeaf(ctype, text, charset, enc string) mpart {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	data, cs := []byte(text), "UTF-8"
	if charset == "iso-8859-1" {
		data, cs = []byte(utf8ToLatin1(text)), "ISO-8859-1"
	}
	if enc == "" {
		enc = "7bit"
		if !isASCII(data) || longestLine(data) > 900 {
			enc = "quoted-printable"
		}
	}
	var body []byte
	switch enc {
	case "quoted-printable":
		var b bytes.Buffer
		w := quotedprintable.NewWriter(&b)
		_, _ = w.Write(data)
		_ = w.Close()
		body = b.Bytes()
	case "base64":
		body = []byte(wrap76(base64.StdEncoding.EncodeToString(data)) + "\r\n")
	default:
		body = []byte(strings.ReplaceAll(string(data), "\n", "\r\n"))
	}
	return mpart{headers: []string{fmt.Sprintf("Content-Type: %s; charset=\"%s\"", ctype, cs), "Content-Transfer-Encoding: " + enc}, body: body}
}

func multipartOf(subtype string, parts ...mpart) mpart {
	boundary := "mock_" + randHex(20)
	var b bytes.Buffer
	for _, p := range parts {
		b.WriteString("--" + boundary + "\r\n")
		for _, h := range p.headers {
			b.WriteString(h + "\r\n")
		}
		b.WriteString("\r\n")
		b.Write(p.body)
		if !bytes.HasSuffix(p.body, []byte("\r\n")) {
			b.WriteString("\r\n")
		}
	}
	b.WriteString("--" + boundary + "--\r\n")
	return mpart{headers: []string{fmt.Sprintf("Content-Type: multipart/%s; boundary=\"%s\"", subtype, boundary)}, body: b.Bytes()}
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

func longestLine(b []byte) int {
	longest := 0
	for _, line := range bytes.Split(b, []byte("\n")) {
		longest = max(longest, len(line))
	}
	return longest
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

// foldHeader writes a header, folded at spaces when it runs past 76
// characters, as mailers do.
func foldHeader(name, value string) string {
	line := name + ": " + value
	if len(line) <= 76 {
		return line + "\r\n"
	}
	var b strings.Builder
	width := 0
	for i, word := range strings.Split(line, " ") {
		switch {
		case i == 0:
			width = len(word)
		case width+1+len(word) > 76:
			b.WriteString("\r\n")
			width = len(word) + 1
		default:
			width += len(word) + 1
		}
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(word)
	}
	b.WriteString("\r\n")
	return b.String()
}

func encodeSubject(s, charset string) string {
	switch charset {
	case "iso-8859-1":
		return mime.QEncoding.Encode("iso-8859-1", utf8ToLatin1(s))
	case "b":
		return mime.BEncoding.Encode("utf-8", s)
	}
	return mime.QEncoding.Encode("utf-8", s)
}

func mailAddress(name, email string) string {
	return (&mail.Address{Name: name, Address: email}).String()
}

func newMessageID(domain string) string {
	return fmt.Sprintf("<%s.%s@%s>", randHex(12), strings.ToLower(randToken(6)), domain)
}

func replySubject(subject string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(subject)), "re:") {
		return subject
	}
	return "Re: " + subject
}

// replyReferences continues a thread's References chain, per RFC 5322.
func replyReferences(parent *parsedMessage) string {
	refs := headerValue(parent.headers, "References")
	if refs == "" {
		refs = headerValue(parent.headers, "In-Reply-To")
	}
	return strings.TrimSpace(refs + " " + parent.messageID)
}

func quoteOf(parent *parsedMessage, at time.Time) string {
	lines := strings.Split(strings.TrimSpace(parent.text), "\n")
	if len(lines) > 40 {
		lines = append(lines[:40], "[…]")
	}
	for i, l := range lines {
		l = strings.TrimRightFunc(l, unicode.IsSpace)
		if l == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + l
		}
	}
	return fmt.Sprintf("On %s, %s wrote:\n%s", at.Format("Mon, Jan 2, 2006 at 3:04 PM"), parent.from, strings.Join(lines, "\n"))
}

// composeReply is one of the cast answering parent, quoting it.
func (s *Server) composeReply(p *person, parent *parsedMessage, parentAt time.Time, to string, at time.Time) []byte {
	line := p.replies[rand.IntN(len(p.replies))]
	body := "Hi,\n\n" + line + "\n\n" + p.signoff + "\n\n" + quoteOf(parent, parentAt)
	rm := &rawMail{
		from: p.from(), to: to, subject: replySubject(parent.subject), date: at,
		messageID: newMessageID(p.domain()), inReplyTo: parent.messageID, references: replyReferences(parent),
		text: body, textEncoding: "quoted-printable",
	}
	return rm.bytes()
}

// composeFresh is one of the cast starting a new conversation.
func (s *Server) composeFresh(p *person, mb *mailbox, at time.Time) []byte {
	rm := &rawMail{
		from: p.from(), to: mailAddress(mb.Name, mb.Email), subject: p.topic[0], date: at,
		messageID: newMessageID(p.domain()), text: "Hi,\n\n" + p.topic[1] + "\n\n" + p.signoff,
	}
	return rm.bytes()
}
