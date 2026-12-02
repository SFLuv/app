package utils

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	netmail "net/mail"
	"os"
	"strings"
	"time"

	"github.com/mailgun/mailgun-go/v4"
)

type EmailSender struct {
	mg mailgun.Mailgun
}

type EmailAttachment struct {
	Filename string
	Data     []byte
}

func NotificationFromEmail() string {
	if domain := strings.TrimSpace(os.Getenv("MAILGUN_DOMAIN")); domain != "" {
		return "no_reply@" + domain
	}
	return "no_reply@mail.sfluv.org"
}

// SupportInboxEmail is the shared inbox every way of contacting us ends up in.
func SupportInboxEmail() string {
	if to := strings.TrimSpace(os.Getenv("SUPPORT_INBOX_EMAIL")); to != "" {
		return to
	}
	return "support@sfluv.org"
}

func NewEmailSender() *EmailSender {
	if NotificationTestModeEnabled() {
		return &EmailSender{}
	}

	domain := os.Getenv("MAILGUN_DOMAIN")
	apiKey := os.Getenv("MAILGUN_API_KEY")
	if domain == "" || apiKey == "" {
		fmt.Println("MAILGUN_DOMAIN or MAILGUN_API_KEY environment variable is not set")
		return nil
	}
	mg := mailgun.NewMailgun(domain, apiKey)
	return &EmailSender{mg: mg}
}

func (es *EmailSender) SendEmail(toEmail, toName, subject, htmlContent string, fromEmail, fromName string) error {
	return es.SendEmailWithReplyTo(toEmail, toName, subject, htmlContent, fromEmail, fromName, "")
}

// SendEmailWithReplyTo is SendEmail with somewhere for a reply to go other than
// the From address. An empty replyTo leaves the header off.
func (es *EmailSender) SendEmailWithReplyTo(toEmail, toName, subject, htmlContent string, fromEmail, fromName, replyTo string) error {
	if NotificationTestModeEnabled() {
		_, err := WriteTestEmailNotification(toEmail, toName, subject, htmlContent, fromEmail, fromName, nil)
		return err
	}
	if es == nil || es.mg == nil {
		return fmt.Errorf("email sender is not configured")
	}

	m := mailgun.NewMessage(
		fmt.Sprintf("%s <%s>", fromName, fromEmail),
		subject,
		"",
		toEmail,
	)
	m.SetHTML(htmlContent)
	if replyTo = strings.TrimSpace(replyTo); replyTo != "" {
		m.SetReplyTo(replyTo)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second*30)
	defer cancel()

	_, _, err := es.mg.Send(ctx, m)
	return err
}

func (es *EmailSender) SendEmailWithAttachments(
	toEmail string,
	toName string,
	subject string,
	htmlContent string,
	fromEmail string,
	fromName string,
	attachments []EmailAttachment,
) error {
	if NotificationTestModeEnabled() {
		_, err := WriteTestEmailNotification(toEmail, toName, subject, htmlContent, fromEmail, fromName, attachments)
		return err
	}
	if es == nil || es.mg == nil {
		return fmt.Errorf("email sender is not configured")
	}

	m := mailgun.NewMessage(
		fmt.Sprintf("%s <%s>", fromName, fromEmail),
		subject,
		"",
		toEmail,
	)
	m.SetHTML(htmlContent)
	for _, attachment := range attachments {
		filename := strings.TrimSpace(attachment.Filename)
		if filename == "" || len(attachment.Data) == 0 {
			continue
		}
		m.AddBufferAttachment(filename, attachment.Data)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second*30)
	defer cancel()

	_, _, err := es.mg.Send(ctx, m)
	return err
}

// MassMessage is one copy of a mass email, for one recipient.
type MassMessage struct {
	To        string
	ToName    string
	Subject   string
	HTML      string
	Text      string
	FromEmail string
	FromName  string
	ReplyTo   string
	// Headers are added as they are, e.g. List-Unsubscribe.
	Headers map[string]string
	Tags    []string
}

// MassEmailFrom is the address mass email is sent from.
func MassEmailFrom() (email, name string) {
	email = strings.TrimSpace(os.Getenv("MASS_EMAIL_FROM"))
	if email == "" {
		email = "no_reply@sfluv.org"
	}
	name = strings.TrimSpace(os.Getenv("MASS_EMAIL_FROM_NAME"))
	if name == "" {
		name = "SFLuv"
	}
	return email, name
}

// SendMass sends one copy of a mass email and returns Mailgun's id for it. In
// notification test mode it's written to a file instead, like every other
// email the app sends.
func (es *EmailSender) SendMass(ctx context.Context, m MassMessage) (string, error) {
	if NotificationTestModeEnabled() {
		path, err := WriteTestEmailNotification(m.To, m.ToName, m.Subject, m.HTML, m.FromEmail, m.FromName, nil)
		return "test-mode", errorWithPath(err, path)
	}
	if es == nil || es.mg == nil {
		return "", fmt.Errorf("email sender is not configured")
	}
	to := m.To
	if strings.TrimSpace(m.ToName) != "" {
		to = (&netmail.Address{Name: m.ToName, Address: m.To}).String()
	}
	msg := mailgun.NewMessage((&netmail.Address{Name: m.FromName, Address: m.FromEmail}).String(), m.Subject, m.Text, to)
	msg.SetHTML(m.HTML)
	if reply := strings.TrimSpace(m.ReplyTo); reply != "" {
		msg.SetReplyTo(reply)
	}
	for k, v := range m.Headers {
		msg.AddHeader(k, v)
	}
	if len(m.Tags) > 0 {
		_ = msg.AddTag(m.Tags...)
	}
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, id, err := es.mg.Send(sendCtx, msg)
	return id, err
}

func errorWithPath(err error, path string) error {
	if err != nil {
		return fmt.Errorf("writing the test email to %s: %w", path, err)
	}
	return nil
}

// MassSendRetryable reports whether a failed send is worth trying again:
// Mailgun was busy or briefly unavailable, rather than refusing the message.
func MassSendRetryable(err error) bool {
	var unexpected *mailgun.UnexpectedResponseError
	if errors.As(err, &unexpected) {
		return unexpected.Actual == 429 || unexpected.Actual >= 500
	}
	// No response at all (a timeout, a dropped connection) is worth a retry.
	return err != nil
}

func BuildStyledEmail(title, subtitle, contentHTML string) string {
	return BuildStyledEmailWithFooter(title, subtitle, contentHTML, "SFLuv · Notifications")
}

func BuildStyledEmailWithFooter(title, subtitle, contentHTML string, footerText string) string {
	sectionsHTML := fmt.Sprintf(`<tr>
              <td style="padding:24px 28px 24px;">
                %s
              </td>
            </tr>`, contentHTML)
	return BuildStyledEmailWithSections(title, subtitle, sectionsHTML, footerText)
}

func BuildStyledEmailWithSections(title, subtitle, sectionsHTML string, footerText string) string {
	template := `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>{{TITLE}}</title>
  </head>
  <body style="margin:0; padding:0; background-color:#f6f7fb; font-family: 'Helvetica Neue', Arial, sans-serif; color:#111827;">
    <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color:#f6f7fb; padding:24px 0;">
      <tr>
        <td align="center">
          <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px; background-color:#ffffff; border-radius:16px; overflow:hidden; box-shadow:0 10px 30px rgba(15, 23, 42, 0.08);">
            <tr>
              <td style="background: linear-gradient(120deg, #ff8a8a 0%, #eb6c6c 55%, #d55c5c 100%); padding:20px 28px; color:#ffffff;">
                <table role="presentation" width="100%" cellpadding="0" cellspacing="0">
                  <tr>
                    <td style="width:48px; padding-right:12px;">
                      <img
                        src="https://app.sfluv.org/icon.png"
                        alt="SFLuv"
                        width="40"
                        height="40"
                        style="display:block; border-radius:10px; background:#ffffff; padding:4px;"
                      />
                    </td>
                    <td>
                      <h1 style="margin:0 0 6px; font-size:20px; letter-spacing:0.4px;">{{TITLE}}</h1>
                      <p style="margin:0; font-size:14px; opacity:0.9;">{{SUBTITLE}}</p>
                    </td>
                  </tr>
                </table>
              </td>
            </tr>
            {{SECTIONS}}
          </table>
          <p style="margin:16px 0 0; font-size:11px; color:#9ca3af;">{{FOOTER}}</p>
        </td>
      </tr>
    </table>
  </body>
</html>`

	escapedTitle := html.EscapeString(title)
	escapedSubtitle := html.EscapeString(subtitle)
	escapedFooter := html.EscapeString(footerText)

	replacer := strings.NewReplacer(
		"{{TITLE}}", escapedTitle,
		"{{SUBTITLE}}", escapedSubtitle,
		"{{SECTIONS}}", sectionsHTML,
		"{{FOOTER}}", escapedFooter,
	)
	return replacer.Replace(template)
}

func EscapeEmailHTML(value string) string {
	return html.EscapeString(value)
}

func (es *EmailSender) AddAuthorizedRecipient(toEmail string) error {
	req, _ := http.NewRequest("POST",
		"https://api.mailgun.net/v5/sandbox/auth_recipients?email="+toEmail, nil)
	req.SetBasicAuth("api", os.Getenv("MAILGUN_API_KEY"))

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	fmt.Println("Status:", resp.Status)
	return nil
}
