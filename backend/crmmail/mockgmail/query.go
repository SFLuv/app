package mockgmail

import (
	"strconv"
	"strings"
	"time"
	"unicode"
)

// A pragmatic subset of Gmail's search language. Terms are ANDed, "OR"
// (upper case, as in Gmail) joins the terms either side of it, a leading "-"
// negates a term, and parentheses group. Operators and values match without
// regard to case; anything not understood is searched for as text, which is
// also what Gmail does with an operator it doesn't know.

type qNode interface{}

type qTerm struct{ op, val string }

type qNot struct{ n qNode }

type qAnd []qNode

type qOr []qNode

var queryOps = map[string]bool{
	"from": true, "to": true, "cc": true, "bcc": true, "subject": true,
	"is": true, "has": true, "filename": true, "in": true, "label": true,
	"after": true, "before": true, "newer_than": true, "older_than": true,
}

type qParser struct {
	s []rune
	i int
}

func parseQuery(q string) qNode {
	if strings.TrimSpace(q) == "" {
		return nil
	}
	p := &qParser{s: []rune(q)}
	return p.sequence(false, "")
}

func (p *qParser) eof() bool  { return p.i >= len(p.s) }
func (p *qParser) peek() rune { return p.s[p.i] }

func (p *qParser) skipSpace() {
	for !p.eof() && unicode.IsSpace(p.peek()) {
		p.i++
	}
}

// sequence reads terms until the end, or a ")" when inside a group. defOp is
// the operator bare words take, as in subject:(a b).
func (p *qParser) sequence(inGroup bool, defOp string) qNode {
	var items qAnd
	or := false
	for {
		p.skipSpace()
		if p.eof() {
			break
		}
		if p.peek() == ')' {
			p.i++
			if inGroup {
				break
			}
			continue
		}
		if p.atOr() && len(items) > 0 {
			p.i += 2
			or = true
			continue
		}
		n := p.unit(defOp)
		if n == nil {
			continue
		}
		if or {
			last := items[len(items)-1]
			if group, ok := last.(qOr); ok {
				items[len(items)-1] = append(group, n)
			} else {
				items[len(items)-1] = qOr{last, n}
			}
			or = false
			continue
		}
		items = append(items, n)
	}
	return items
}

func (p *qParser) atOr() bool {
	if p.i+2 > len(p.s) || string(p.s[p.i:p.i+2]) != "OR" {
		return false
	}
	return p.i+2 == len(p.s) || unicode.IsSpace(p.s[p.i+2]) || p.s[p.i+2] == '('
}

func (p *qParser) unit(defOp string) qNode {
	neg := false
	if p.peek() == '-' && p.i+1 < len(p.s) && !unicode.IsSpace(p.s[p.i+1]) {
		neg = true
		p.i++
	}
	var n qNode
	switch p.peek() {
	case '(':
		p.i++
		n = p.sequence(true, defOp)
	case '"':
		n = qTerm{op: defOp, val: p.quoted()}
	default:
		word := p.bare()
		if word == "" {
			p.i++
			return nil
		}
		k := strings.IndexByte(word, ':')
		if k <= 0 || !queryOps[strings.ToLower(word[:k])] {
			n = qTerm{op: defOp, val: word}
			break
		}
		op, rest := strings.ToLower(word[:k]), word[k+1:]
		switch {
		case rest != "":
			n = qTerm{op: op, val: rest}
		case !p.eof() && p.peek() == '"':
			n = qTerm{op: op, val: p.quoted()}
		case !p.eof() && p.peek() == '(':
			p.i++
			n = p.sequence(true, op)
		default:
			n = qTerm{op: defOp, val: word}
		}
	}
	if neg {
		return qNot{n}
	}
	return n
}

func (p *qParser) quoted() string {
	p.i++ // the opening quote
	start := p.i
	for !p.eof() && p.peek() != '"' {
		p.i++
	}
	v := string(p.s[start:p.i])
	if !p.eof() {
		p.i++
	}
	return v
}

func (p *qParser) bare() string {
	start := p.i
	for !p.eof() {
		r := p.peek()
		if unicode.IsSpace(r) || r == '(' || r == ')' || r == '"' {
			break
		}
		p.i++
	}
	return string(p.s[start:p.i])
}

// wantsSpamTrash reports whether a query asks for spam or trash itself, which
// is what makes Gmail include them in a search.
func wantsSpamTrash(n qNode, negated bool) bool {
	switch n := n.(type) {
	case qAnd:
		for _, c := range n {
			if wantsSpamTrash(c, negated) {
				return true
			}
		}
	case qOr:
		for _, c := range n {
			if wantsSpamTrash(c, negated) {
				return true
			}
		}
	case qNot:
		return wantsSpamTrash(n.n, !negated)
	case qTerm:
		if negated || (n.op != "in" && n.op != "label") {
			return false
		}
		switch strings.ToLower(n.val) {
		case "spam", "trash", "anywhere":
			return true
		}
	}
	return false
}

// matcher evaluates a query against one message.
type matcher struct {
	s   *Server
	mb  *mailbox
	now time.Time
	m   *message
	p   *parsedMessage
}

func (x *matcher) match(n qNode) bool {
	switch n := n.(type) {
	case nil:
		return true
	case qAnd:
		for _, c := range n {
			if !x.match(c) {
				return false
			}
		}
		return true
	case qOr:
		for _, c := range n {
			if x.match(c) {
				return true
			}
		}
		return false
	case qNot:
		return !x.match(n.n)
	case qTerm:
		return x.term(n)
	}
	return false
}

func containsFold(hay, needle string) bool {
	needle = strings.ToLower(strings.Join(strings.Fields(needle), " "))
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(strings.Join(strings.Fields(hay), " ")), needle)
}

var systemByName = map[string]string{
	"inbox": "INBOX", "sent": "SENT", "draft": "DRAFT", "drafts": "DRAFT", "spam": "SPAM",
	"trash": "TRASH", "starred": "STARRED", "important": "IMPORTANT", "unread": "UNREAD",
}

func labelKey(name string) string {
	return strings.NewReplacer(" ", "-", "_", "-", "/", "-").Replace(strings.ToLower(strings.TrimSpace(name)))
}

// textMatch looks for words in the message's haystack, which parseMessage
// has already lowercased and collapsed to single spaces.
func (x *matcher) textMatch(words string) bool {
	return strings.Contains(x.p.search, strings.ToLower(strings.Join(strings.Fields(words), " ")))
}

func (x *matcher) term(t qTerm) bool {
	v := strings.ToLower(t.val)
	text := func() bool { return x.textMatch(t.op + ":" + t.val) }
	if t.op != "" && t.val == "" {
		return text()
	}
	me := func(s string) string {
		if s == "me" {
			return x.mb.Email
		}
		return s
	}
	switch t.op {
	case "":
		return x.textMatch(t.val)
	case "from":
		return containsFold(x.p.from, me(v))
	case "to":
		return containsFold(x.p.to+"\n"+x.p.cc+"\n"+x.p.bcc, me(v))
	case "cc":
		return containsFold(x.p.cc, me(v))
	case "bcc":
		return containsFold(x.p.bcc, me(v))
	case "subject":
		return containsFold(x.p.subject, v)
	case "filename":
		for _, f := range x.p.files {
			if containsFold(f, v) {
				return true
			}
		}
		return false
	case "has":
		if v == "attachment" {
			return x.p.attachments > 0
		}
		return text()
	case "is":
		switch v {
		case "unread":
			return x.m.has("UNREAD")
		case "read":
			return !x.m.has("UNREAD")
		case "starred":
			return x.m.has("STARRED")
		case "important":
			return x.m.has("IMPORTANT")
		}
		return text()
	case "in":
		switch v {
		case "anywhere":
			return true
		case "chats":
			return false
		}
		if id, ok := systemByName[v]; ok && id != "UNREAD" {
			return x.m.has(id)
		}
		return text()
	case "label":
		if id, ok := systemByName[v]; ok {
			return x.m.has(id)
		}
		for _, l := range x.mb.Labels {
			if labelKey(l.Name) == labelKey(v) {
				return x.m.has(l.ID)
			}
		}
		return false
	case "after", "before":
		at, ok := parseQueryDate(v)
		if !ok {
			return text()
		}
		if t.op == "after" {
			return x.m.Internal >= at.UnixMilli()
		}
		return x.m.Internal < at.UnixMilli()
	case "newer_than", "older_than":
		cutoff, ok := relativeCutoff(v, x.now)
		if !ok {
			return text()
		}
		if t.op == "newer_than" {
			return x.m.Internal > cutoff.UnixMilli()
		}
		return x.m.Internal < cutoff.UnixMilli()
	}
	return text()
}

func parseQueryDate(v string) (time.Time, bool) {
	for _, layout := range []string{"2006/1/2", "2006-1-2"} {
		if t, err := time.ParseInLocation(layout, v, time.Local); err == nil {
			return t, true
		}
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil && secs > 0 {
		return time.Unix(secs, 0), true
	}
	return time.Time{}, false
}

func relativeCutoff(v string, now time.Time) (time.Time, bool) {
	if len(v) < 2 {
		return time.Time{}, false
	}
	n, err := strconv.Atoi(v[:len(v)-1])
	if err != nil || n < 0 {
		return time.Time{}, false
	}
	switch v[len(v)-1] {
	case 'h':
		return now.Add(-time.Duration(n) * time.Hour), true
	case 'd':
		return now.AddDate(0, 0, -n), true
	case 'm':
		return now.AddDate(0, -n, 0), true
	case 'y':
		return now.AddDate(-n, 0, 0), true
	}
	return time.Time{}, false
}
