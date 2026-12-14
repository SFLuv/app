package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/crmmail"
	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// CRM mail: connected accounts, and the threads someone linked to a record.
// Mailboxes themselves are never stored; the handlers read them live.

// CRMMailAccount is a connected Gmail account, without its tokens.
type CRMMailAccount struct {
	Id           int64      `json:"id"`
	UserId       string     `json:"-"`
	Email        string     `json:"email"`
	Status       string     `json:"status"`
	LastError    string     `json:"last_error,omitempty"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	// Sealed tokens, for the owner's requests only.
	GoogleSub       string     `json:"-"`
	RefreshSealed   string     `json:"-"`
	AccessSealed    string     `json:"-"`
	AccessExpiresAt *time.Time `json:"-"`
	// Scopes is what Google granted; Services says it for people.
	Scopes   string            `json:"-"`
	Services CRMGoogleServices `json:"services"`
}

// CRMGoogleServices is what one Google connection can be used for. A
// connection made before Calendar and Contacts were asked for has only mail
// until it's connected again.
type CRMGoogleServices struct {
	Mail      bool `json:"mail"`
	Calendar  bool `json:"calendar"`
	Contacts  bool `json:"contacts"`
	Other     bool `json:"other_contacts"`
	Directory bool `json:"directory"`
}

// GoogleServices reads a grant.
func GoogleServices(scopes string) CRMGoogleServices {
	return CRMGoogleServices{
		Mail:      crmmail.HasScope(scopes, crmmail.ScopeGmail),
		Calendar:  crmmail.HasScope(scopes, crmmail.ScopeCalendar),
		Contacts:  crmmail.HasScope(scopes, crmmail.ScopeContacts),
		Other:     crmmail.HasScope(scopes, crmmail.ScopeOtherContacts),
		Directory: crmmail.HasScope(scopes, crmmail.ScopeDirectory),
	}
}

// CRMMailAAD names one sealed column of one account, so a token can't be
// moved between accounts or columns.
func CRMMailAAD(userId, sub, column string) string {
	return "crm_mail_accounts:" + column + ":" + userId + ":" + sub
}

// CRMMailCreateState stores a sign-in in progress.
func (a *AppDB) CRMMailCreateState(ctx context.Context, hash, userId, verifierSealed, returnTo string) error {
	if _, err := a.db.Exec(ctx, `DELETE FROM crm_mail_oauth_states WHERE expires_at < NOW();`); err != nil {
		return err
	}
	_, err := a.db.Exec(ctx, `
		INSERT INTO crm_mail_oauth_states (state_hash, user_id, verifier_sealed, return_to, expires_at)
		VALUES ($1, $2, $3, $4, NOW() + INTERVAL '10 minutes');
	`, hash, userId, verifierSealed, returnTo)
	return err
}

// CRMMailTakeState consumes a sign-in state: it works once, within ten minutes.
func (a *AppDB) CRMMailTakeState(ctx context.Context, hash string) (userId, verifierSealed, returnTo string, err error) {
	err = a.db.QueryRow(ctx, `
		DELETE FROM crm_mail_oauth_states WHERE state_hash = $1 AND expires_at > NOW()
		RETURNING user_id, verifier_sealed, return_to;
	`, hash).Scan(&userId, &verifierSealed, &returnTo)
	if err == pgx.ErrNoRows {
		return "", "", "", ErrCRMNotFound
	}
	return
}

// CRMMailUpsertAccount saves a connected account, replacing its tokens when
// it was connected before.
func (a *AppDB) CRMMailUpsertAccount(ctx context.Context, orgId int64, userId, email, sub, refreshSealed, accessSealed string, expires time.Time, scopes string) (int64, error) {
	var id int64
	err := a.db.QueryRow(ctx, `
		INSERT INTO crm_mail_accounts (organization_id, user_id, email, google_sub, refresh_token_sealed, access_token_sealed, access_expires_at, scopes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (user_id, google_sub) DO UPDATE SET
			email = EXCLUDED.email, refresh_token_sealed = EXCLUDED.refresh_token_sealed,
			access_token_sealed = EXCLUDED.access_token_sealed, access_expires_at = EXCLUDED.access_expires_at,
			scopes = EXCLUDED.scopes, status = 'active', last_error = '', updated_at = NOW()
		RETURNING id;
	`, orgId, userId, email, sub, refreshSealed, accessSealed, expires, scopes).Scan(&id)
	return id, err
}

const crmMailAccountCols = `id, user_id, email, status, last_error, last_synced_at, created_at, google_sub, refresh_token_sealed, access_token_sealed, access_expires_at, scopes`

func scanMailAccount(row pgx.Row) (*CRMMailAccount, error) {
	var m CRMMailAccount
	err := row.Scan(&m.Id, &m.UserId, &m.Email, &m.Status, &m.LastError, &m.LastSyncedAt, &m.CreatedAt, &m.GoogleSub, &m.RefreshSealed, &m.AccessSealed, &m.AccessExpiresAt, &m.Scopes)
	if err == pgx.ErrNoRows {
		return nil, ErrCRMNotFound
	}
	m.Services = GoogleServices(m.Scopes)
	return &m, err
}

// CRMMailAccounts lists one person's accounts.
func (a *AppDB) CRMMailAccounts(ctx context.Context, userId string) ([]*CRMMailAccount, error) {
	rows, err := a.db.Query(ctx, `SELECT `+crmMailAccountCols+` FROM crm_mail_accounts WHERE user_id = $1 ORDER BY created_at;`, userId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*CRMMailAccount{}
	for rows.Next() {
		m, err := scanMailAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CRMMailAccount reads one account; with userId set, only if it's theirs.
func (a *AppDB) CRMMailAccount(ctx context.Context, id int64, userId string) (*CRMMailAccount, error) {
	return scanMailAccount(a.db.QueryRow(ctx, `SELECT `+crmMailAccountCols+` FROM crm_mail_accounts WHERE id = $1 AND ($2 = '' OR user_id = $2);`, id, userId))
}

// CRMMailSaveAccess stores a refreshed access token.
func (a *AppDB) CRMMailSaveAccess(ctx context.Context, id int64, accessSealed string, expires time.Time) error {
	_, err := a.db.Exec(ctx, `
		UPDATE crm_mail_accounts SET access_token_sealed = $2, access_expires_at = $3, status = 'active', last_error = '', updated_at = NOW()
		WHERE id = $1;
	`, id, accessSealed, expires)
	return err
}

// CRMMailSetStatus records that an account needs connecting again, or works.
func (a *AppDB) CRMMailSetStatus(ctx context.Context, id int64, status, lastError string) error {
	_, err := a.db.Exec(ctx, `UPDATE crm_mail_accounts SET status = $2, last_error = $3, updated_at = NOW() WHERE id = $1;`, id, status, lastError)
	return err
}

// CRMMailDeleteAccount removes an account and returns it, so the caller can
// revoke its grant. Threads linked from it stay, no longer following replies.
func (a *AppDB) CRMMailDeleteAccount(ctx context.Context, id int64, userId string) (*CRMMailAccount, error) {
	return scanMailAccount(a.db.QueryRow(ctx, `DELETE FROM crm_mail_accounts WHERE id = $1 AND user_id = $2 RETURNING `+crmMailAccountCols+`;`, id, userId))
}

// ── Linked threads ───────────────────────────────────────────────────────────

// CRMMailMessageInput is one message saved with a linked thread.
type CRMMailMessageInput struct {
	GmailId     string
	From        string
	To          []string
	Cc          []string
	Subject     string
	Snippet     string
	Text        string
	HTML        string
	SentAt      time.Time
	Direction   string
	Attachments any
}

// CRMMailThreadInput is a thread to link, read from Gmail just before.
type CRMMailThreadInput struct {
	AccountId     int64
	OwnerId       string
	GmailThreadId string
	Subject       string
	Participants  []string
	LastMessageAt time.Time
	Messages      []CRMMailMessageInput
}

const crmMailBodyLimit = 512 << 10

// nonNil makes a missing list an empty one: pgx sends a nil slice as NULL,
// which the NOT NULL array columns refuse.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func crmMailSaveMessagesTx(ctx context.Context, tx pgx.Tx, threadId int64, messages []CRMMailMessageInput) (int, error) {
	added := 0
	for _, m := range messages {
		attachments, _ := json.Marshal(m.Attachments)
		if m.Attachments == nil {
			attachments = []byte("[]")
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO crm_mail_messages (thread_id, gmail_message_id, from_addr, to_addrs, cc_addrs, subject, snippet, body_text, body_html, sent_at, direction, attachments)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb)
			ON CONFLICT (thread_id, gmail_message_id) DO NOTHING;
		`, threadId, m.GmailId, clip(m.From, 500), nonNil(m.To), nonNil(m.Cc), clip(m.Subject, 1000), clip(m.Snippet, 1000),
			clip(m.Text, crmMailBodyLimit), clip(m.HTML, crmMailBodyLimit), m.SentAt, m.Direction, string(attachments))
		if err != nil {
			return 0, err
		}
		added += int(tag.RowsAffected())
	}
	if _, err := tx.Exec(ctx, `
		UPDATE crm_mail_threads t SET
			message_count = (SELECT COUNT(*) FROM crm_mail_messages m WHERE m.thread_id = t.id),
			last_message_at = COALESCE((SELECT MAX(sent_at) FROM crm_mail_messages m WHERE m.thread_id = t.id), t.last_message_at),
			updated_at = NOW()
		WHERE t.id = $1;
	`, threadId); err != nil {
		return 0, err
	}
	return added, nil
}

// CRMMailLinkThread saves a thread (or refreshes it) and links it to records
// the caller can edit. Records it's already on are left as they are. Returns
// the thread's id and the records newly linked.
func (a *AppDB) CRMMailLinkThread(ctx context.Context, v CRMViewer, in CRMMailThreadInput, records []structs.CRMRecordRef) (int64, []structs.CRMRecordRef, error) {
	if len(records) == 0 || len(records) > 20 {
		return 0, nil, crmInvalid("records", "pick between 1 and 20 records to link it to")
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback(ctx)
	for _, r := range records {
		if !structs.IsCRMKind(r.Kind) {
			return 0, nil, crmInvalid("records", "isn't a kind of record")
		}
		level, err := crmRecordLevel(ctx, tx, v, r.Kind, r.Id, false)
		if err != nil {
			return 0, nil, err
		}
		if err := crmCheckLevel(level, structs.CRMLevelEdit); err != nil {
			return 0, nil, err
		}
	}
	var threadId int64
	err = tx.QueryRow(ctx, `
		INSERT INTO crm_mail_threads (organization_id, account_id, owner_id, gmail_thread_id, subject, participants, last_message_at, linked_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (account_id, gmail_thread_id) WHERE account_id IS NOT NULL
		DO UPDATE SET subject = EXCLUDED.subject, participants = EXCLUDED.participants, updated_at = NOW()
		RETURNING id;
	`, v.OrgId, in.AccountId, in.OwnerId, in.GmailThreadId, clip(in.Subject, 1000), nonNil(in.Participants), in.LastMessageAt, v.actor()).Scan(&threadId)
	if err != nil {
		return 0, nil, fmt.Errorf("error saving a linked thread: %w", err)
	}
	if _, err := crmMailSaveMessagesTx(ctx, tx, threadId, in.Messages); err != nil {
		return 0, nil, err
	}
	added := []structs.CRMRecordRef{}
	for _, r := range records {
		tag, err := tx.Exec(ctx, `
			INSERT INTO crm_mail_thread_links (thread_id, record_kind, record_id, linked_by, acting_as_id)
			VALUES ($1, $2, $3, $4, NULLIF($5, '')) ON CONFLICT DO NOTHING;
		`, threadId, r.Kind, r.Id, v.actor(), v.actingAs())
		if err != nil {
			return 0, nil, err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		added = append(added, r)
		if err := crmEvent(ctx, tx, v, r.Kind, r.Id, "mail_linked", map[string]any{"subject": in.Subject, "thread_id": threadId}); err != nil {
			return 0, nil, err
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET updated_at = NOW() WHERE id = $1;`, structs.CRMTableFor(r.Kind)), r.Id); err != nil {
			return 0, nil, err
		}
	}
	return threadId, added, tx.Commit(ctx)
}

// CRMMailUnlinkThread takes a thread off a record: edit on the record. When
// no record holds it any more, its saved copy is deleted.
func (a *AppDB) CRMMailUnlinkThread(ctx context.Context, v CRMViewer, threadId int64, kind string, recordId int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	level, err := crmRecordLevel(ctx, tx, v, kind, recordId, false)
	if err != nil {
		return err
	}
	if err := crmCheckLevel(level, structs.CRMLevelEdit); err != nil {
		return err
	}
	var subject string
	if err := tx.QueryRow(ctx, `
		DELETE FROM crm_mail_thread_links l USING crm_mail_threads t
		WHERE l.thread_id = $1 AND l.record_kind = $2 AND l.record_id = $3 AND t.id = l.thread_id AND t.organization_id = $4
		RETURNING t.subject;
	`, threadId, kind, recordId, v.OrgId).Scan(&subject); err != nil {
		if err == pgx.ErrNoRows {
			return ErrCRMNotFound
		}
		return err
	}
	if err := crmEvent(ctx, tx, v, kind, recordId, "mail_unlinked", map[string]any{"subject": subject}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO crm_mail_link_dismissals (account_id, gmail_thread_id, record_kind, record_id)
		SELECT account_id, gmail_thread_id, $2, $3 FROM crm_mail_threads WHERE id = $1 AND account_id IS NOT NULL
		ON CONFLICT DO NOTHING;
	`, threadId, kind, recordId); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM crm_mail_threads t WHERE t.id = $1 AND NOT EXISTS (SELECT 1 FROM crm_mail_thread_links l WHERE l.thread_id = t.id);
	`, threadId); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CRMMailMessage is a saved message as the timeline shows it.
type CRMMailMessage struct {
	Id          int64     `json:"id"`
	From        string    `json:"from"`
	To          []string  `json:"to"`
	Cc          []string  `json:"cc"`
	Subject     string    `json:"subject"`
	Snippet     string    `json:"snippet"`
	BodyText    string    `json:"body_text"`
	BodyHTML    string    `json:"body_html"`
	SentAt      time.Time `json:"sent_at"`
	Direction   string    `json:"direction"`
	Attachments any       `json:"attachments"`
}

// CRMMailThread is a linked thread as the timeline shows it.
type CRMMailThread struct {
	Id            int64              `json:"id"`
	Subject       string             `json:"subject"`
	Participants  []string           `json:"participants"`
	LastMessageAt time.Time          `json:"last_message_at"`
	MessageCount  int                `json:"message_count"`
	LinkedBy      *structs.CRMPerson `json:"linked_by,omitempty"`
	Messages      []CRMMailMessage   `json:"messages"`
	CanUnlink     bool               `json:"can_unlink"`
}

// CRMMailThreadsForRecord returns the threads linked to a record, for its
// timeline. The caller has checked the record is visible.
func (a *AppDB) CRMMailThreadsForRecord(ctx context.Context, v CRMViewer, kind string, id int64, before time.Time, limit int) ([]*CRMMailThread, error) {
	level, err := a.CRMRecordLevel(ctx, v, kind, id)
	if err != nil {
		return nil, err
	}
	rows, err := a.db.Query(ctx, `
		SELECT t.id, t.subject, t.participants, t.last_message_at, t.message_count,
			u.id, COALESCE(NULLIF(u.contact_name, ''), u.contact_email, u.id), COALESCE(u.contact_email, '')
		FROM crm_mail_thread_links l
		JOIN crm_mail_threads t ON t.id = l.thread_id
		LEFT JOIN users u ON u.id = l.linked_by
		WHERE l.record_kind = $1 AND l.record_id = $2 AND t.organization_id = $3 AND t.last_message_at < $4
		ORDER BY t.last_message_at DESC
		LIMIT $5;
	`, kind, id, v.OrgId, before, limit)
	if err != nil {
		return nil, err
	}
	threads := []*CRMMailThread{}
	byId := map[int64]*CRMMailThread{}
	ids := []int64{}
	for rows.Next() {
		var t CRMMailThread
		var uid, uname, uemail *string
		if err := rows.Scan(&t.Id, &t.Subject, &t.Participants, &t.LastMessageAt, &t.MessageCount, &uid, &uname, &uemail); err != nil {
			rows.Close()
			return nil, err
		}
		t.LinkedBy = crmPersonOf(uid, uname, uemail)
		t.Messages = []CRMMailMessage{}
		t.CanUnlink = level >= structs.CRMLevelEdit
		threads = append(threads, &t)
		byId[t.Id] = &t
		ids = append(ids, t.Id)
	}
	rows.Close()
	if len(ids) == 0 {
		return threads, nil
	}
	mrows, err := a.db.Query(ctx, `
		SELECT thread_id, id, from_addr, to_addrs, cc_addrs, subject, snippet, body_text, body_html, sent_at, direction, attachments::text
		FROM crm_mail_messages WHERE thread_id = ANY($1) ORDER BY sent_at;
	`, ids)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var tid int64
		var m CRMMailMessage
		var attachments string
		if err := mrows.Scan(&tid, &m.Id, &m.From, &m.To, &m.Cc, &m.Subject, &m.Snippet, &m.BodyText, &m.BodyHTML, &m.SentAt, &m.Direction, &attachments); err != nil {
			return nil, err
		}
		var list []map[string]any
		_ = json.Unmarshal([]byte(attachments), &list)
		if list == nil {
			list = []map[string]any{}
		}
		m.Attachments = list
		if t := byId[tid]; t != nil {
			t.Messages = append(t.Messages, m)
		}
	}
	return threads, mrows.Err()
}

// CRMMailLinksFor returns, for Gmail threads in one account, the records each
// is linked to that the caller can see.
func (a *AppDB) CRMMailLinksFor(ctx context.Context, v CRMViewer, accountId int64, gmailThreadIds []string) (map[string][]structs.CRMRecordRef, map[string]int64, error) {
	out := map[string][]structs.CRMRecordRef{}
	threadIds := map[string]int64{}
	if len(gmailThreadIds) == 0 {
		return out, threadIds, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT t.gmail_thread_id, t.id, l.record_kind, l.record_id
		FROM crm_mail_threads t
		JOIN crm_mail_thread_links l ON l.thread_id = t.id
		WHERE t.account_id = $1 AND t.gmail_thread_id = ANY($2);
	`, accountId, gmailThreadIds)
	if err != nil {
		return nil, nil, err
	}
	type link struct {
		gmail string
		kind  string
		id    int64
	}
	links := []link{}
	byKind := map[string][]int64{}
	for rows.Next() {
		var l link
		var tid int64
		if err := rows.Scan(&l.gmail, &tid, &l.kind, &l.id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		threadIds[l.gmail] = tid
		links = append(links, l)
		byKind[l.kind] = append(byKind[l.kind], l.id)
	}
	rows.Close()
	visible := map[string]structs.CRMRecordRef{}
	for kind, ids := range byKind {
		refs, err := a.CRMRecordRefs(ctx, v, kind, ids)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range refs {
			visible[fmt.Sprintf("%s:%d", kind, r.Id)] = r
		}
	}
	for _, l := range links {
		if r, ok := visible[fmt.Sprintf("%s:%d", l.kind, l.id)]; ok {
			out[l.gmail] = append(out[l.gmail], r)
		}
	}
	return out, threadIds, nil
}

// CRMMailDismissed returns, per Gmail thread, the contacts someone unlinked
// it from, so automatic linking doesn't put it back.
func (a *AppDB) CRMMailDismissed(ctx context.Context, accountId int64, gmailThreadIds []string) (map[string]map[int64]bool, error) {
	out := map[string]map[int64]bool{}
	if len(gmailThreadIds) == 0 {
		return out, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT gmail_thread_id, record_id FROM crm_mail_link_dismissals
		WHERE account_id = $1 AND gmail_thread_id = ANY($2) AND record_kind = 'contact';
	`, accountId, gmailThreadIds)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		var id int64
		if err := rows.Scan(&t, &id); err != nil {
			return nil, err
		}
		if out[t] == nil {
			out[t] = map[int64]bool{}
		}
		out[t][id] = true
	}
	return out, rows.Err()
}

// CRMMailContactsFor returns contacts the caller can see with any of these
// addresses, by address, for "Suggested: …" on a thread.
func (a *AppDB) CRMMailContactsFor(ctx context.Context, v CRMViewer, emails []string, minLevel int) (map[string][]structs.CRMRecordRef, error) {
	out := map[string][]structs.CRMRecordRef{}
	if len(emails) == 0 {
		return out, nil
	}
	lower := make([]string, 0, len(emails))
	for _, e := range emails {
		lower = append(lower, strings.ToLower(e))
	}
	rows, err := a.db.Query(ctx, fmt.Sprintf(`
		SELECT r.id, %s, e.email
		FROM crm_contacts r
		CROSS JOIN LATERAL unnest(r.emails) e(email)
		WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND e.email = ANY($4)
			AND crm_level('contact', r.id, r.owner_id, $2, $3) >= $5
		LIMIT 200;
	`, CRMTitleSQL(structs.CRMKindContact, "r")), v.OrgId, v.UserId, v.CRMAdmin, lower, minLevel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref structs.CRMRecordRef
		var email string
		ref.Kind = structs.CRMKindContact
		if err := rows.Scan(&ref.Id, &ref.Title, &email); err != nil {
			return nil, err
		}
		ref.Subtitle = email
		out[email] = append(out[email], ref)
	}
	return out, rows.Err()
}

// CRMMailFollowed is a linked thread the sync job keeps current.
type CRMMailFollowed struct {
	ThreadId      int64
	AccountId     int64
	OwnerId       string
	GmailThreadId string
	Known         map[string]bool
}

// CRMMailThreadsToFollow lists linked threads active in the last 60 days, on
// accounts that work, oldest-synced first.
func (a *AppDB) CRMMailThreadsToFollow(ctx context.Context, limit int) ([]*CRMMailFollowed, error) {
	rows, err := a.db.Query(ctx, `
		SELECT t.id, t.account_id, a.user_id, t.gmail_thread_id,
			COALESCE((SELECT array_agg(m.gmail_message_id) FROM crm_mail_messages m WHERE m.thread_id = t.id), '{}')
		FROM crm_mail_threads t
		JOIN crm_mail_accounts a ON a.id = t.account_id AND a.status = 'active'
		WHERE t.last_message_at > NOW() - INTERVAL '60 days'
		ORDER BY t.updated_at
		LIMIT $1;
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*CRMMailFollowed{}
	for rows.Next() {
		var f CRMMailFollowed
		var known []string
		if err := rows.Scan(&f.ThreadId, &f.AccountId, &f.OwnerId, &f.GmailThreadId, &known); err != nil {
			return nil, err
		}
		f.Known = map[string]bool{}
		for _, k := range known {
			f.Known[k] = true
		}
		out = append(out, &f)
	}
	return out, rows.Err()
}

// CRMMailAddMessages saves new messages on a linked thread and marks it
// synced. Returns how many were new.
func (a *AppDB) CRMMailAddMessages(ctx context.Context, threadId int64, participants []string, messages []CRMMailMessageInput) (int, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	added, err := crmMailSaveMessagesTx(ctx, tx, threadId, messages)
	if err != nil {
		return 0, err
	}
	if len(participants) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE crm_mail_threads SET participants = $2 WHERE id = $1;`, threadId, participants); err != nil {
			return 0, err
		}
	} else if _, err := tx.Exec(ctx, `UPDATE crm_mail_threads SET updated_at = NOW() WHERE id = $1;`, threadId); err != nil {
		return 0, err
	}
	return added, tx.Commit(ctx)
}

// ── Settings and templates ───────────────────────────────────────────────────

// CRMMailSettings are one person's mail preferences.
type CRMMailSettings struct {
	AutoLink bool `json:"auto_link"`
}

// CRMGetMailSettings reads one person's preferences.
func (a *AppDB) CRMGetMailSettings(ctx context.Context, userId string) (CRMMailSettings, error) {
	var s CRMMailSettings
	err := a.db.QueryRow(ctx, `SELECT auto_link_mail FROM crm_user_settings WHERE user_id = $1;`, userId).Scan(&s.AutoLink)
	if err == pgx.ErrNoRows {
		return s, nil
	}
	return s, err
}

// CRMSetMailSettings saves one person's preferences.
func (a *AppDB) CRMSetMailSettings(ctx context.Context, orgId int64, userId string, s CRMMailSettings) error {
	_, err := a.db.Exec(ctx, `
		INSERT INTO crm_user_settings (user_id, organization_id, auto_link_mail) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET auto_link_mail = EXCLUDED.auto_link_mail, updated_at = NOW();
	`, userId, orgId, s.AutoLink)
	return err
}

// CRMAutoLinkAccounts lists working accounts whose owners turned automatic
// linking on.
func (a *AppDB) CRMAutoLinkAccounts(ctx context.Context) ([]*CRMMailAccount, error) {
	rows, err := a.db.Query(ctx, `
		SELECT `+prefixCols("a.", crmMailAccountCols)+`
		FROM crm_mail_accounts a JOIN crm_user_settings s ON s.user_id = a.user_id AND s.auto_link_mail
		WHERE a.status = 'active'
		ORDER BY a.last_synced_at NULLS FIRST
		LIMIT 50;
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*CRMMailAccount{}
	for rows.Next() {
		m, err := scanMailAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func prefixCols(prefix, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = prefix + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

// CRMMailMarkSynced records an account's last automatic pass.
func (a *AppDB) CRMMailMarkSynced(ctx context.Context, id int64) error {
	_, err := a.db.Exec(ctx, `UPDATE crm_mail_accounts SET last_synced_at = NOW() WHERE id = $1;`, id)
	return err
}

// CRMMailTemplate is an email template.
type CRMMailTemplate struct {
	Id        int64              `json:"id"`
	Name      string             `json:"name"`
	Subject   string             `json:"subject"`
	Body      string             `json:"body"`
	Shared    bool               `json:"shared"`
	Owner     *structs.CRMPerson `json:"owner,omitempty"`
	Mine      bool               `json:"mine"`
	UpdatedAt time.Time          `json:"updated_at"`
}

// CRMListTemplates is the caller's own templates and every shared one.
func (a *AppDB) CRMListTemplates(ctx context.Context, v CRMViewer) ([]CRMMailTemplate, error) {
	rows, err := a.db.Query(ctx, `
		SELECT t.id, t.name, t.subject, t.body, t.shared, t.updated_at,
			u.id, COALESCE(NULLIF(u.contact_name, ''), u.contact_email, u.id), COALESCE(u.contact_email, '')
		FROM crm_mail_templates t LEFT JOIN users u ON u.id = t.owner_id
		WHERE t.organization_id = $1 AND (t.shared OR t.owner_id = $2)
		ORDER BY LOWER(t.name);
	`, v.OrgId, v.UserId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMMailTemplate{}
	for rows.Next() {
		var t CRMMailTemplate
		var uid, uname, uemail *string
		if err := rows.Scan(&t.Id, &t.Name, &t.Subject, &t.Body, &t.Shared, &t.UpdatedAt, &uid, &uname, &uemail); err != nil {
			return nil, err
		}
		t.Owner = crmPersonOf(uid, uname, uemail)
		t.Mine = uid != nil && *uid == v.UserId
		out = append(out, t)
	}
	return out, rows.Err()
}

// CRMSaveTemplate creates (id zero) or changes a template: the owner's, or a
// shared one when canManageShared.
func (a *AppDB) CRMSaveTemplate(ctx context.Context, v CRMViewer, id int64, t CRMMailTemplate, canManageShared bool) (int64, error) {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || len(t.Name) > 120 {
		return 0, crmInvalid("name", "a template needs a name (at most 120 characters)")
	}
	if len(t.Subject) > 500 || len(t.Body) > 50000 {
		return 0, crmInvalid("body", "is too long")
	}
	if t.Shared && !canManageShared {
		// Keeping one's own already-shared template shared is fine; making
		// one shared needs settings access.
		var wasShared bool
		if id > 0 {
			_ = a.db.QueryRow(ctx, `SELECT shared FROM crm_mail_templates WHERE id = $1 AND organization_id = $2 AND owner_id = $3;`, id, v.OrgId, v.UserId).Scan(&wasShared)
		}
		if !wasShared {
			return 0, crmInvalid("shared", "only people with CRM settings access can share templates")
		}
	}
	if id == 0 {
		err := a.db.QueryRow(ctx, `
			INSERT INTO crm_mail_templates (organization_id, owner_id, shared, name, subject, body) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id;
		`, v.OrgId, v.UserId, t.Shared, t.Name, t.Subject, t.Body).Scan(&id)
		return id, err
	}
	tag, err := a.db.Exec(ctx, `
		UPDATE crm_mail_templates SET name = $4, subject = $5, body = $6, shared = $7, updated_at = NOW()
		WHERE id = $1 AND organization_id = $2 AND (owner_id = $3 OR (shared AND $8));
	`, id, v.OrgId, v.UserId, t.Name, t.Subject, t.Body, t.Shared, canManageShared)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrCRMNotFound
	}
	return id, nil
}

// CRMDeleteTemplate removes a template the caller may change.
func (a *AppDB) CRMDeleteTemplate(ctx context.Context, v CRMViewer, id int64, canManageShared bool) error {
	tag, err := a.db.Exec(ctx, `
		DELETE FROM crm_mail_templates WHERE id = $1 AND organization_id = $2 AND (owner_id = $3 OR (shared AND $4));
	`, id, v.OrgId, v.UserId, canManageShared)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCRMNotFound
	}
	return nil
}

// CRMLinkedAttachmentSource finds a saved message for someone who can see a
// record its thread is linked to: the connection it was linked from, its
// Gmail id, and its attachments as saved. Reading an attachment goes through
// that connection, since only the thread's text is kept in the CRM.
func (a *AppDB) CRMLinkedAttachmentSource(ctx context.Context, v CRMViewer, threadId, messageId int64) (int64, string, string, error) {
	var accountId int64
	var gmailId, attachments string
	err := a.db.QueryRow(ctx, `
		SELECT COALESCE(t.account_id, 0), m.gmail_message_id, m.attachments::text
		FROM crm_mail_messages m JOIN crm_mail_threads t ON t.id = m.thread_id
		WHERE m.id = $2 AND t.id = $1 AND t.organization_id = $3
			AND EXISTS (
				SELECT 1 FROM crm_mail_thread_links l
				LEFT JOIN crm_companies c ON l.record_kind = 'company' AND c.id = l.record_id AND c.deleted_at IS NULL
				LEFT JOIN crm_contacts p ON l.record_kind = 'contact' AND p.id = l.record_id AND p.deleted_at IS NULL
				LEFT JOIN crm_deals d ON l.record_kind = 'deal' AND d.id = l.record_id AND d.deleted_at IS NULL
				WHERE l.thread_id = t.id AND (
					(c.id IS NOT NULL AND crm_level('company', c.id, c.owner_id, $4, $5) > 0) OR
					(p.id IS NOT NULL AND crm_level('contact', p.id, p.owner_id, $4, $5) > 0) OR
					(d.id IS NOT NULL AND crm_level('deal', d.id, d.owner_id, $4, $5) > 0)
				)
			);
	`, threadId, messageId, v.OrgId, v.UserId, v.CRMAdmin).Scan(&accountId, &gmailId, &attachments)
	if err == pgx.ErrNoRows {
		return 0, "", "", ErrCRMNotFound
	}
	return accountId, gmailId, attachments, err
}
