package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/SFLuv/app/backend/utils"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Rendering mass email: blocks into SFLuv-styled HTML, the same for the
// preview, the test and the send, so what was approved is what goes out.

// massEmailBlock is one block as the editor saves it.
type massEmailBlock struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Level int    `json:"level"`
	Label string `json:"label"`
	URL   string `json:"url"`
	Alt   string `json:"alt"`
	Link  string `json:"link"`
	HTML  string `json:"html"`
}

// massEmailPerson is who a copy is for, for merge fields.
type massEmailPerson struct {
	Email     string
	Name      string
	FirstName string
	LastName  string
}

func massEmailPersonOf(email, name string) massEmailPerson {
	name = strings.TrimSpace(name)
	p := massEmailPerson{Email: email, Name: name}
	if name != "" {
		parts := strings.Fields(name)
		p.FirstName = parts[0]
		if len(parts) > 1 {
			p.LastName = strings.Join(parts[1:], " ")
		}
	}
	return p
}

var massEmailMergePattern = regexp.MustCompile(`\{\{\s*([a-zA-Z_]+)\s*(?:\|\s*([^}]*?)\s*)?\}\}`)

// massEmailMerge fills {{first_name}}, {{last_name}}, {{name}} and {{email}},
// each with an optional fallback: {{first_name | there}}. Unknown fields are
// left as they are, so a typo shows in the preview rather than vanishing.
func massEmailMerge(text string, p massEmailPerson, escape bool) string {
	return massEmailMergePattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := massEmailMergePattern.FindStringSubmatch(match)
		var value string
		switch strings.ToLower(parts[1]) {
		case "first_name":
			value = p.FirstName
		case "last_name":
			value = p.LastName
		case "name":
			value = p.Name
		case "email":
			value = p.Email
		default:
			return match
		}
		if strings.TrimSpace(value) == "" {
			value = parts[2]
		}
		if escape {
			return utils.EscapeEmailHTML(value)
		}
		return value
	})
}

var massEmailItalicStar = regexp.MustCompile(`\*([^*\n]+)\*`)

// massEmailText turns a text block into HTML. As for event blasts, everything
// is escaped first and only a closed set of markers becomes tags: **bold**,
// *italic* or _italic_, [label](https://…), and lines starting "- " as a list.
// Links must be http(s).
func massEmailText(text string) string {
	escaped := utils.EscapeEmailHTML(strings.ReplaceAll(text, "\r\n", "\n"))
	escaped = blastLinkPattern.ReplaceAllStringFunc(escaped, func(match string) string {
		parts := blastLinkPattern.FindStringSubmatch(match)
		label, target := parts[1], strings.ReplaceAll(parts[2], "&amp;", "&")
		if !isSafePartnerLink(target) {
			return label
		}
		return fmt.Sprintf(`<a href="%s" style="color:#eb6c6c; text-decoration:underline;">%s</a>`, utils.EscapeEmailHTML(target), label)
	})
	escaped = blastBoldPattern.ReplaceAllString(escaped, "<strong>$1</strong>")
	escaped = massEmailItalicStar.ReplaceAllString(escaped, "<em>$1</em>")
	escaped = blastItalicPattern.ReplaceAllString(escaped, "<em>$1</em>")

	var out strings.Builder
	for _, paragraph := range strings.Split(escaped, "\n\n") {
		paragraph = strings.Trim(paragraph, "\n")
		if strings.TrimSpace(paragraph) == "" {
			continue
		}
		var lines, items []string
		flushLines := func() {
			if len(lines) > 0 {
				fmt.Fprintf(&out, `<p style="margin:0 0 16px; font-size:15px; line-height:1.65; color:#1f2937;">%s</p>`, strings.Join(lines, "<br />"))
				lines = nil
			}
		}
		flushItems := func() {
			if len(items) > 0 {
				out.WriteString(`<ul style="margin:0 0 16px; padding-left:22px; font-size:15px; line-height:1.65; color:#1f2937;">`)
				for _, item := range items {
					fmt.Fprintf(&out, `<li style="margin:0 0 6px;">%s</li>`, item)
				}
				out.WriteString(`</ul>`)
				items = nil
			}
		}
		for _, line := range strings.Split(paragraph, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "• ") {
				flushLines()
				items = append(items, strings.TrimSpace(trimmed[2:]))
				continue
			}
			flushItems()
			lines = append(lines, line)
		}
		flushLines()
		flushItems()
	}
	return out.String()
}

// Elements imported HTML may not carry: anything that runs, loads a page, or
// takes input.
var massEmailDroppedElements = map[atom.Atom]bool{
	atom.Script: true, atom.Iframe: true, atom.Frame: true, atom.Frameset: true, atom.Object: true,
	atom.Embed: true, atom.Applet: true, atom.Form: true, atom.Input: true, atom.Button: true,
	atom.Textarea: true, atom.Select: true, atom.Base: true, atom.Link: true, atom.Meta: true,
	atom.Title: true, atom.Noscript: true,
}

// massEmailCleanHTML keeps imported HTML as written, minus scripts, event
// handlers, javascript: and data: links, and elements that load other pages or
// take input. Email clients ignore most of that anyway; this keeps the preview
// and anyone's browser safe too.
func massEmailCleanHTML(raw string) string {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(raw), body)
	if err != nil {
		return utils.EscapeEmailHTML(raw)
	}
	var clean func(n *html.Node)
	clean = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode && massEmailDroppedElements[c.DataAtom] || c.Type == html.CommentNode {
				n.RemoveChild(c)
			} else {
				if c.Type == html.ElementNode {
					c.Attr = massEmailCleanAttrs(c.Attr)
				}
				clean(c)
			}
			c = next
		}
	}
	var b bytes.Buffer
	for _, n := range nodes {
		if n.Type == html.ElementNode && massEmailDroppedElements[n.DataAtom] || n.Type == html.CommentNode {
			continue
		}
		if n.Type == html.ElementNode {
			n.Attr = massEmailCleanAttrs(n.Attr)
		}
		clean(n)
		_ = html.Render(&b, n)
	}
	return b.String()
}

func massEmailCleanAttrs(attrs []html.Attribute) []html.Attribute {
	out := attrs[:0]
	for _, a := range attrs {
		key := strings.ToLower(a.Key)
		value := strings.ToLower(strings.Join(strings.Fields(a.Val), ""))
		if strings.HasPrefix(key, "on") || key == "srcdoc" || key == "formaction" {
			continue
		}
		if (key == "href" || key == "src" || key == "action" || key == "background" || key == "xlink:href" || key == "poster") &&
			(strings.HasPrefix(value, "javascript:") || strings.HasPrefix(value, "vbscript:") || strings.HasPrefix(value, "data:")) {
			continue
		}
		if key == "style" && (strings.Contains(value, "expression(") || strings.Contains(value, "javascript:")) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// renderedMassEmail is one copy, ready to send.
type renderedMassEmail struct {
	Subject string
	HTML    string
	Text    string
}

func parseMassEmailBlocks(raw []byte) ([]massEmailBlock, error) {
	blocks := []massEmailBlock{}
	if len(raw) == 0 {
		return blocks, nil
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, fmt.Errorf("the email's content couldn't be read: %w", err)
	}
	return blocks, nil
}

// renderMassEmail draws one copy of an email for one person. The unsubscribe
// link is theirs alone.
func renderMassEmail(subject, preheader, headline string, blocks []massEmailBlock, p massEmailPerson, unsubscribeURL string) renderedMassEmail {
	subject = massEmailMerge(subject, p, false)
	title := strings.TrimSpace(massEmailMerge(headline, p, false))
	if title == "" {
		title = subject
	}
	var body, text strings.Builder
	for _, b := range blocks {
		switch b.Type {
		case "heading":
			content := massEmailMerge(b.Text, p, false)
			if strings.TrimSpace(content) == "" {
				continue
			}
			size, margin := "22px", "8px 0 12px"
			if b.Level == 2 {
				size, margin = "18px", "8px 0 10px"
			}
			fmt.Fprintf(&body, `<h2 style="margin:%s; font-size:%s; line-height:1.3; color:#111827; font-weight:700;">%s</h2>`,
				margin, size, utils.EscapeEmailHTML(content))
			text.WriteString(strings.ToUpper(content) + "\n\n")
		case "text":
			content := massEmailMerge(b.Text, p, false)
			body.WriteString(massEmailText(content))
			text.WriteString(massEmailPlain(content) + "\n\n")
		case "button":
			label := strings.TrimSpace(massEmailMerge(b.Label, p, false))
			target := strings.TrimSpace(b.URL)
			if label == "" || !isSafePartnerLink(target) {
				continue
			}
			fmt.Fprintf(&body, `<table role="presentation" cellpadding="0" cellspacing="0" style="margin:8px 0 20px;"><tr><td style="border-radius:10px; background:#eb6c6c;"><a href="%s" style="display:inline-block; padding:12px 22px; font-size:15px; font-weight:600; color:#ffffff; text-decoration:none; border-radius:10px;">%s</a></td></tr></table>`,
				utils.EscapeEmailHTML(target), utils.EscapeEmailHTML(label))
			text.WriteString(label + ": " + target + "\n\n")
		case "image":
			src := strings.TrimSpace(b.URL)
			if !isSafePartnerLink(src) {
				continue
			}
			img := fmt.Sprintf(`<img src="%s" alt="%s" style="display:block; width:100%%; max-width:504px; height:auto; border:0; border-radius:12px;" />`,
				utils.EscapeEmailHTML(src), utils.EscapeEmailHTML(b.Alt))
			if link := strings.TrimSpace(b.Link); isSafePartnerLink(link) {
				img = fmt.Sprintf(`<a href="%s" style="text-decoration:none;">%s</a>`, utils.EscapeEmailHTML(link), img)
			}
			fmt.Fprintf(&body, `<div style="margin:8px 0 20px;">%s</div>`, img)
			if alt := strings.TrimSpace(b.Alt); alt != "" {
				text.WriteString("[" + alt + "]\n\n")
			}
		case "divider":
			body.WriteString(`<hr style="border:none; border-top:1px solid #e5e7eb; margin:24px 0;" />`)
			text.WriteString("----------\n\n")
		case "html":
			cleaned := massEmailCleanHTML(massEmailMerge(b.HTML, p, true))
			body.WriteString(cleaned)
			if plain := htmlToPlain(cleaned); plain != "" {
				text.WriteString(plain + "\n\n")
			}
		}
	}

	footer := `You're receiving this because you're on an SFLuv email list.`
	if unsubscribeURL != "" {
		footer += fmt.Sprintf(` <a href="%s" style="color:#6b7280; text-decoration:underline;">Unsubscribe</a>`, utils.EscapeEmailHTML(unsubscribeURL))
	}
	if address := strings.TrimSpace(os.Getenv("MASS_EMAIL_POSTAL_ADDRESS")); address != "" {
		footer += "<br />" + utils.EscapeEmailHTML(address)
	}
	text.WriteString("--\nYou're receiving this because you're on an SFLuv email list.\n")
	if unsubscribeURL != "" {
		text.WriteString("Unsubscribe: " + unsubscribeURL + "\n")
	}
	if address := strings.TrimSpace(os.Getenv("MASS_EMAIL_POSTAL_ADDRESS")); address != "" {
		text.WriteString(address + "\n")
	}

	return renderedMassEmail{
		Subject: subject,
		HTML:    massEmailShell(title, massEmailMerge(preheader, p, false), body.String(), footer),
		Text:    strings.TrimSpace(text.String()),
	}
}

// massEmailShell is SFLuv's email frame: the coral header with the mark, the
// white card, the footer. It matches the app's other email. The preheader is
// the inbox's preview line, hidden in the email itself.
func massEmailShell(title, preheader, bodyHTML, footerHTML string) string {
	hidden := ""
	if strings.TrimSpace(preheader) != "" {
		hidden = fmt.Sprintf(`<div style="display:none; max-height:0; overflow:hidden; mso-hide:all; font-size:1px; line-height:1px; color:#f6f7fb; opacity:0;">%s%s</div>`,
			utils.EscapeEmailHTML(preheader), strings.Repeat("&#847; &zwnj; &nbsp; ", 30))
	}
	return `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>` + utils.EscapeEmailHTML(title) + `</title>
  </head>
  <body style="margin:0; padding:0; background-color:#f6f7fb; font-family:'Helvetica Neue', Arial, sans-serif; color:#111827;">
    ` + hidden + `
    <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color:#f6f7fb; padding:24px 12px;">
      <tr>
        <td align="center">
          <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:600px; background-color:#ffffff; border-radius:16px; overflow:hidden; box-shadow:0 10px 30px rgba(15, 23, 42, 0.08);">
            <tr>
              <td style="background: linear-gradient(120deg, #ff8a8a 0%, #eb6c6c 55%, #d55c5c 100%); background-color:#eb6c6c; padding:22px 28px; color:#ffffff;">
                <table role="presentation" width="100%" cellpadding="0" cellspacing="0">
                  <tr>
                    <td style="width:48px; padding-right:14px;">
                      <img src="https://app.sfluv.org/icon.png" alt="SFLuv" width="40" height="40" style="display:block; border-radius:10px; background:#ffffff; padding:4px;" />
                    </td>
                    <td>
                      <h1 style="margin:0; font-size:22px; line-height:1.3; letter-spacing:0.2px; color:#ffffff;">` + utils.EscapeEmailHTML(title) + `</h1>
                    </td>
                  </tr>
                </table>
              </td>
            </tr>
            <tr>
              <td style="padding:28px 28px 12px;">
                ` + bodyHTML + `
              </td>
            </tr>
          </table>
          <p style="max-width:600px; margin:16px auto 0; font-size:12px; line-height:1.6; color:#6b7280;">` + footerHTML + `</p>
        </td>
      </tr>
    </table>
  </body>
</html>`
}

var massEmailLinkPlain = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)\)`)

// massEmailPlain is a text block as plain text: markers dropped, links as
// "label (url)".
func massEmailPlain(text string) string {
	text = massEmailLinkPlain.ReplaceAllString(text, "$1 ($2)")
	text = strings.NewReplacer("**", "").Replace(text)
	text = massEmailItalicStar.ReplaceAllString(text, "$1")
	return strings.TrimSpace(text)
}

// htmlToPlain reads the text out of HTML for the plain-text part.
func htmlToPlain(markup string) string {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.DataAtom == atom.Style || n.DataAtom == atom.Script) {
			return
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.P, atom.Div, atom.Br, atom.Tr, atom.Li, atom.H1, atom.H2, atom.H3, atom.H4, atom.Table:
				b.WriteString("\n")
			}
		}
	}
	walk(doc)
	lines := []string{}
	for _, line := range strings.Split(b.String(), "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
