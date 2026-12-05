package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Mass email: one email to every address in some email groups, sent through
// Mailgun from SFLuv's no_reply address.
//
// It's a draft until scheduled, and only drafts and scheduled emails can
// change. Sending starts when the scheduled time comes (CRMClaimDueMassEmail):
// the groups are read once, at that moment, into one row per recipient, and
// each row records what happened to that person.

// ErrCRMMassEmailLocked is a change to a mass email that has started sending
// or finished.
var ErrCRMMassEmailLocked = errors.New("this email has started sending, so it can't be changed")

// CRMMassEmailCounts says how a send went.
type CRMMassEmailCounts struct {
	Recipients int `json:"recipients"`
	Sent       int `json:"sent"`
	Skipped    int `json:"skipped"`
	Failed     int `json:"failed"`
}

// CRMMassEmail is one mass email. Blocks are kept as the screens send them
// and checked when rendered.
type CRMMassEmail struct {
	Id              int64              `json:"id"`
	OrganizationId  int64              `json:"-"`
	Subject         string             `json:"subject"`
	Preheader       string             `json:"preheader"`
	Headline        string             `json:"headline"`
	Blocks          json.RawMessage    `json:"blocks"`
	GroupIds        []int64            `json:"group_ids"`
	ExcludeGroupIds []int64            `json:"exclude_group_ids"`
	ReplyTo         string             `json:"reply_to"`
	Status          string             `json:"status"`
	ScheduledAt     *time.Time         `json:"scheduled_at,omitempty"`
	StartedAt       *time.Time         `json:"started_at,omitempty"`
	FinishedAt      *time.Time         `json:"finished_at,omitempty"`
	Counts          CRMMassEmailCounts `json:"counts"`
	LastError       string             `json:"last_error,omitempty"`
	CreatedBy       *structs.CRMPerson `json:"created_by,omitempty"`
	UpdatedBy       *structs.CRMPerson `json:"updated_by,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
}

// CRMMassEmailDraft is the part of a mass email people edit.
type CRMMassEmailDraft struct {
	Subject         string          `json:"subject"`
	Preheader       string          `json:"preheader"`
	Headline        string          `json:"headline"`
	Blocks          json.RawMessage `json:"blocks"`
	GroupIds        []int64         `json:"group_ids"`
	ExcludeGroupIds []int64         `json:"exclude_group_ids"`
	ReplyTo         string          `json:"reply_to"`
}

const crmMassEmailSelect = `
	SELECT m.id, m.organization_id, m.subject, m.preheader, m.headline, m.blocks, m.group_ids, m.exclude_group_ids,
		m.reply_to, m.status, m.scheduled_at, m.started_at, m.finished_at, m.last_error, m.created_at, m.updated_at,
		cu.id, COALESCE(NULLIF(cu.contact_name, ''), cu.contact_email, cu.id), COALESCE(cu.contact_email, ''),
		uu.id, COALESCE(NULLIF(uu.contact_name, ''), uu.contact_email, uu.id), COALESCE(uu.contact_email, ''),
		COALESCE(r.total, 0), COALESCE(r.sent, 0), COALESCE(r.skipped, 0), COALESCE(r.failed, 0)
	FROM crm_mass_emails m
	LEFT JOIN users cu ON cu.id = m.created_by
	LEFT JOIN users uu ON uu.id = m.updated_by
	LEFT JOIN LATERAL (
		SELECT COUNT(*) AS total,
			COUNT(*) FILTER (WHERE status = 'sent') AS sent,
			COUNT(*) FILTER (WHERE status LIKE 'skipped_%') AS skipped,
			COUNT(*) FILTER (WHERE status = 'failed') AS failed
		FROM crm_mass_email_recipients WHERE mass_email_id = m.id
	) r ON TRUE`

func scanCRMMassEmail(row pgx.Row) (*CRMMassEmail, error) {
	var m CRMMassEmail
	var cId, cName, cEmail, uId, uName, uEmail *string
	var blocks []byte
	if err := row.Scan(&m.Id, &m.OrganizationId, &m.Subject, &m.Preheader, &m.Headline, &blocks, &m.GroupIds, &m.ExcludeGroupIds,
		&m.ReplyTo, &m.Status, &m.ScheduledAt, &m.StartedAt, &m.FinishedAt, &m.LastError, &m.CreatedAt, &m.UpdatedAt,
		&cId, &cName, &cEmail, &uId, &uName, &uEmail,
		&m.Counts.Recipients, &m.Counts.Sent, &m.Counts.Skipped, &m.Counts.Failed); err != nil {
		return nil, err
	}
	m.Blocks = blocks
	if len(m.Blocks) == 0 {
		m.Blocks = json.RawMessage("[]")
	}
	if m.GroupIds == nil {
		m.GroupIds = []int64{}
	}
	if m.ExcludeGroupIds == nil {
		m.ExcludeGroupIds = []int64{}
	}
	m.CreatedBy = crmPersonOf(cId, cName, cEmail)
	m.UpdatedBy = crmPersonOf(uId, uName, uEmail)
	return &m, nil
}

// CRMListMassEmails lists the house organization's mass emails, newest change first.
func (a *AppDB) CRMListMassEmails(ctx context.Context, orgId int64) ([]*CRMMassEmail, error) {
	rows, err := a.db.Query(ctx, crmMassEmailSelect+`
		WHERE m.organization_id = $1 AND m.deleted_at IS NULL
		ORDER BY m.updated_at DESC
		LIMIT 500;
	`, orgId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*CRMMassEmail{}
	for rows.Next() {
		m, err := scanCRMMassEmail(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CRMGetMassEmail reads one mass email.
func (a *AppDB) CRMGetMassEmail(ctx context.Context, orgId, id int64) (*CRMMassEmail, error) {
	m, err := scanCRMMassEmail(a.db.QueryRow(ctx, crmMassEmailSelect+`
		WHERE m.organization_id = $1 AND m.id = $2 AND m.deleted_at IS NULL;
	`, orgId, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCRMNotFound
	}
	return m, err
}

func crmCleanGroupIds(ids []int64) []int64 {
	out := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// crmCheckDraft trims a draft and checks what can be checked before sending
// is asked for. Sending checks more (CRMScheduleMassEmail).
func (a *AppDB) crmCheckDraft(ctx context.Context, orgId int64, d *CRMMassEmailDraft) error {
	d.Subject = strings.TrimSpace(d.Subject)
	d.Preheader = strings.TrimSpace(d.Preheader)
	d.Headline = strings.TrimSpace(d.Headline)
	d.ReplyTo = strings.TrimSpace(d.ReplyTo)
	if strings.ContainsAny(d.Subject+d.Preheader+d.Headline, "\r\n") {
		return crmInvalid("subject", "the subject, preheader and headline must each be one line")
	}
	if len([]rune(d.Subject)) > 300 {
		return crmInvalid("subject", "the subject can be at most 300 characters")
	}
	if len([]rune(d.Preheader)) > 300 || len([]rune(d.Headline)) > 300 {
		return crmInvalid("preheader", "the preheader and headline can be at most 300 characters each")
	}
	if d.ReplyTo != "" {
		if CRMNormalizeEmail(d.ReplyTo) == "" {
			return crmInvalid("reply_to", "%q isn't an email address", d.ReplyTo)
		}
		d.ReplyTo = CRMNormalizeEmail(d.ReplyTo)
	}
	if len(d.Blocks) == 0 || string(d.Blocks) == "null" {
		d.Blocks = json.RawMessage("[]")
	}
	if len(d.Blocks) > 2<<20 {
		return crmInvalid("blocks", "the email is too large (2 MB at most)")
	}
	var probe []map[string]any
	if err := json.Unmarshal(d.Blocks, &probe); err != nil {
		return crmInvalid("blocks", "the email's content couldn't be read")
	}
	if len(probe) > 200 {
		return crmInvalid("blocks", "an email can have at most 200 blocks")
	}
	d.GroupIds = crmCleanGroupIds(d.GroupIds)
	d.ExcludeGroupIds = crmCleanGroupIds(d.ExcludeGroupIds)
	all := append(append([]int64{}, d.GroupIds...), d.ExcludeGroupIds...)
	if len(all) > 0 {
		var found int
		if err := a.db.QueryRow(ctx, `
			SELECT COUNT(*) FROM crm_email_groups WHERE organization_id = $1 AND deleted_at IS NULL AND id = ANY($2);
		`, orgId, all).Scan(&found); err != nil {
			return err
		}
		distinct := crmCleanGroupIds(all)
		if found != len(distinct) {
			return crmInvalid("group_ids", "one of those email groups doesn't exist any more")
		}
	}
	return nil
}

// CRMCreateMassEmail saves a new draft.
func (a *AppDB) CRMCreateMassEmail(ctx context.Context, orgId int64, actor string, d CRMMassEmailDraft) (int64, error) {
	if err := a.crmCheckDraft(ctx, orgId, &d); err != nil {
		return 0, err
	}
	var id int64
	err := a.db.QueryRow(ctx, `
		INSERT INTO crm_mass_emails (organization_id, subject, preheader, headline, blocks, group_ids, exclude_group_ids, reply_to, created_by, updated_by)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8, NULLIF($9, ''), NULLIF($9, ''))
		RETURNING id;
	`, orgId, d.Subject, d.Preheader, d.Headline, string(d.Blocks), d.GroupIds, d.ExcludeGroupIds, d.ReplyTo, actor).Scan(&id)
	return id, err
}

// CRMUpdateMassEmail saves a draft or a scheduled email. A scheduled email
// keeps its time. Anything that has started sending is refused, decided in
// the same statement the sender claims it with, so the two can't cross.
func (a *AppDB) CRMUpdateMassEmail(ctx context.Context, orgId, id int64, actor string, d CRMMassEmailDraft) error {
	if err := a.crmCheckDraft(ctx, orgId, &d); err != nil {
		return err
	}
	tag, err := a.db.Exec(ctx, `
		UPDATE crm_mass_emails SET subject = $3, preheader = $4, headline = $5, blocks = $6::jsonb,
			group_ids = $7, exclude_group_ids = $8, reply_to = $9, updated_by = NULLIF($10, ''), updated_at = NOW()
		WHERE organization_id = $1 AND id = $2 AND deleted_at IS NULL AND status IN ('draft', 'scheduled');
	`, orgId, id, d.Subject, d.Preheader, d.Headline, string(d.Blocks), d.GroupIds, d.ExcludeGroupIds, d.ReplyTo, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return a.crmMassEmailWhyNot(ctx, orgId, id)
	}
	return nil
}

func (a *AppDB) crmMassEmailWhyNot(ctx context.Context, orgId, id int64) error {
	if _, err := a.CRMGetMassEmail(ctx, orgId, id); err != nil {
		return err
	}
	return ErrCRMMassEmailLocked
}

// CRMDeleteMassEmail removes one that isn't mid-send. A sent email's record of
// who it went to is kept, so an unsubscribe link in it still works.
func (a *AppDB) CRMDeleteMassEmail(ctx context.Context, orgId, id int64, actor string) error {
	tag, err := a.db.Exec(ctx, `
		UPDATE crm_mass_emails SET deleted_at = NOW(), updated_by = NULLIF($3, ''),
			status = CASE WHEN status = 'scheduled' THEN 'cancelled' ELSE status END
		WHERE organization_id = $1 AND id = $2 AND deleted_at IS NULL AND status <> 'sending';
	`, orgId, id, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := a.CRMGetMassEmail(ctx, orgId, id); err != nil {
			return err
		}
		return crmInvalid("status", "it's sending right now; it can be deleted once it finishes")
	}
	return nil
}

// CRMScheduleMassEmail sets a draft (or a scheduled email) to go out at a time.
func (a *AppDB) CRMScheduleMassEmail(ctx context.Context, orgId, id int64, actor string, at time.Time) error {
	tag, err := a.db.Exec(ctx, `
		UPDATE crm_mass_emails SET status = 'scheduled', scheduled_at = $3, updated_by = NULLIF($4, ''), updated_at = NOW(), last_error = ''
		WHERE organization_id = $1 AND id = $2 AND deleted_at IS NULL AND status IN ('draft', 'scheduled');
	`, orgId, id, at, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return a.crmMassEmailWhyNot(ctx, orgId, id)
	}
	return nil
}

// CRMUnscheduleMassEmail puts a scheduled email back to a draft.
func (a *AppDB) CRMUnscheduleMassEmail(ctx context.Context, orgId, id int64, actor string) error {
	tag, err := a.db.Exec(ctx, `
		UPDATE crm_mass_emails SET status = 'draft', scheduled_at = NULL, updated_by = NULLIF($3, ''), updated_at = NOW()
		WHERE organization_id = $1 AND id = $2 AND deleted_at IS NULL AND status = 'scheduled';
	`, orgId, id, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		m, err := a.CRMGetMassEmail(ctx, orgId, id)
		if err != nil {
			return err
		}
		if m.Status == "draft" {
			return nil
		}
		return ErrCRMMassEmailLocked
	}
	return nil
}

// CRMClaimDueMassEmail takes the next email to work on: one whose send was cut
// short (the server stopped mid-send), or else one whose time has come, which
// moves to "sending". Nil when there's nothing to do.
func (a *AppDB) CRMClaimDueMassEmail(ctx context.Context) (*CRMMassEmail, error) {
	var id, orgId int64
	err := a.db.QueryRow(ctx, `
		SELECT id, organization_id FROM crm_mass_emails
		WHERE deleted_at IS NULL AND status = 'sending'
		ORDER BY started_at LIMIT 1;
	`).Scan(&id, &orgId)
	if errors.Is(err, pgx.ErrNoRows) {
		err = a.db.QueryRow(ctx, `
			UPDATE crm_mass_emails SET status = 'sending', started_at = NOW(), updated_at = NOW()
			WHERE id = (
				SELECT id FROM crm_mass_emails
				WHERE deleted_at IS NULL AND status = 'scheduled' AND scheduled_at <= NOW()
				ORDER BY scheduled_at LIMIT 1
				FOR UPDATE SKIP LOCKED
			)
			RETURNING id, organization_id;
		`).Scan(&id, &orgId)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return a.CRMGetMassEmail(ctx, orgId, id)
}

// CRMMassEmailRecipient is one person a mass email went, or goes, to.
type CRMMassEmailRecipient struct {
	Email            string     `json:"email"`
	Name             string     `json:"name"`
	Status           string     `json:"status"`
	Error            string     `json:"error,omitempty"`
	SentAt           *time.Time `json:"sent_at,omitempty"`
	UnsubscribeToken string     `json:"-"`
	Attempts         int        `json:"-"`
}

// CRMRecipientsTaken reports whether an email's recipients have been read
// from its groups yet.
func (a *AppDB) CRMRecipientsTaken(ctx context.Context, id int64) (bool, error) {
	var taken bool
	err := a.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_mass_email_recipients WHERE mass_email_id = $1);`, id).Scan(&taken)
	return taken, err
}

// NewCRMToken is a random, URL-safe token.
func NewCRMToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// CRMTakeRecipients records everyone an email goes to, each with what will
// happen to them ("queued", or the reason they're skipped).
func (a *AppDB) CRMTakeRecipients(ctx context.Context, id int64, rows []CRMMassEmailRecipient) error {
	emails, names, statuses, tokens := []string{}, []string{}, []string{}, []string{}
	for _, r := range rows {
		token, err := NewCRMToken()
		if err != nil {
			return err
		}
		emails = append(emails, r.Email)
		names = append(names, clip(r.Name, 200))
		statuses = append(statuses, r.Status)
		tokens = append(tokens, token)
	}
	_, err := a.db.Exec(ctx, `
		INSERT INTO crm_mass_email_recipients (mass_email_id, email, name, status, unsubscribe_token)
		SELECT $1, r.email, r.name, r.status, r.token
		FROM unnest($2::text[], $3::text[], $4::text[], $5::text[]) AS r(email, name, status, token)
		ON CONFLICT (mass_email_id, email) DO NOTHING;
	`, id, emails, names, statuses, tokens)
	return err
}

// CRMQueuedRecipients is the next batch still to send.
func (a *AppDB) CRMQueuedRecipients(ctx context.Context, id int64, limit int) ([]CRMMassEmailRecipient, error) {
	rows, err := a.db.Query(ctx, `
		SELECT email, name, unsubscribe_token, attempts FROM crm_mass_email_recipients
		WHERE mass_email_id = $1 AND status = 'queued'
		ORDER BY email LIMIT $2;
	`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMMassEmailRecipient{}
	for rows.Next() {
		var r CRMMassEmailRecipient
		if err := rows.Scan(&r.Email, &r.Name, &r.UnsubscribeToken, &r.Attempts); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CRMMarkRecipient records how one send went. A failure that may pass (Mailgun
// busy) stays queued for another try, up to three.
func (a *AppDB) CRMMarkRecipient(ctx context.Context, id int64, email, status, providerId, errText string, retry bool) error {
	if retry {
		_, err := a.db.Exec(ctx, `
			UPDATE crm_mass_email_recipients SET attempts = attempts + 1, error = $3,
				status = CASE WHEN attempts + 1 >= 3 THEN 'failed' ELSE 'queued' END
			WHERE mass_email_id = $1 AND email = $2;
		`, id, email, clip(errText, 500))
		return err
	}
	_, err := a.db.Exec(ctx, `
		UPDATE crm_mass_email_recipients SET status = $3, provider_id = $4, error = $5, attempts = attempts + 1,
			sent_at = CASE WHEN $3 = 'sent' THEN NOW() ELSE sent_at END
		WHERE mass_email_id = $1 AND email = $2;
	`, id, email, status, providerId, clip(errText, 500))
	return err
}

// CRMFinishMassEmail closes a send: "sent", or "failed" with why.
func (a *AppDB) CRMFinishMassEmail(ctx context.Context, id int64, status, lastError string) error {
	_, err := a.db.Exec(ctx, `
		UPDATE crm_mass_emails SET status = $2, finished_at = NOW(), last_error = $3, updated_at = NOW()
		WHERE id = $1 AND status = 'sending';
	`, id, status, clip(lastError, 1000))
	return err
}

// CRMMassEmailRecipients is one page of an email's recipients.
func (a *AppDB) CRMMassEmailRecipients(ctx context.Context, id int64, status string, page, per int) ([]CRMMassEmailRecipient, int, error) {
	where := "mass_email_id = $1"
	args := []any{id}
	switch status {
	case "", "all":
	case "skipped":
		where += " AND status LIKE 'skipped_%'"
	default:
		where += " AND status = $2"
		args = append(args, status)
	}
	var total int
	if err := a.db.QueryRow(ctx, `SELECT COUNT(*) FROM crm_mass_email_recipients WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, per, (page-1)*per)
	rows, err := a.db.Query(ctx, fmt.Sprintf(`
		SELECT email, name, status, error, sent_at FROM crm_mass_email_recipients
		WHERE %s ORDER BY email LIMIT $%d OFFSET $%d;
	`, where, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []CRMMassEmailRecipient{}
	for rows.Next() {
		var r CRMMassEmailRecipient
		if err := rows.Scan(&r.Email, &r.Name, &r.Status, &r.Error, &r.SentAt); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// CRMRecipientByToken finds whose unsubscribe link this is.
func (a *AppDB) CRMRecipientByToken(ctx context.Context, token string) (orgId, massEmailId int64, email string, err error) {
	err = a.db.QueryRow(ctx, `
		SELECT m.organization_id, r.mass_email_id, r.email
		FROM crm_mass_email_recipients r JOIN crm_mass_emails m ON m.id = r.mass_email_id
		WHERE r.unsubscribe_token = $1;
	`, token).Scan(&orgId, &massEmailId, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, "", ErrCRMNotFound
	}
	return orgId, massEmailId, email, err
}

// CRMEmailSuppressed reports whether an address has unsubscribed.
func (a *AppDB) CRMEmailSuppressed(ctx context.Context, orgId int64, email string) (bool, error) {
	var yes bool
	err := a.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_email_suppressions WHERE organization_id = $1 AND email = $2);`, orgId, email).Scan(&yes)
	return yes, err
}

// ── Images ───────────────────────────────────────────────────────────────────

// CRMAddEmailImage stores an image for mass email and returns its id.
func (a *AppDB) CRMAddEmailImage(ctx context.Context, orgId int64, actor string, data []byte, contentType string) (string, error) {
	id, err := NewCRMToken()
	if err != nil {
		return "", err
	}
	_, err = a.db.Exec(ctx, `
		INSERT INTO crm_email_images (id, organization_id, content_type, data, size_bytes, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''));
	`, id, orgId, contentType, data, len(data), actor)
	return id, err
}

// CRMEmailImage reads one image.
func (a *AppDB) CRMEmailImage(ctx context.Context, id string) ([]byte, string, error) {
	var data []byte
	var contentType string
	err := a.db.QueryRow(ctx, `SELECT data, content_type FROM crm_email_images WHERE id = $1;`, id).Scan(&data, &contentType)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrCRMNotFound
	}
	return data, contentType, err
}
