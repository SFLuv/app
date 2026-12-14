package db

import (
	"context"
	"fmt"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Google Contacts sync: a person can have the contacts saved in their Google
// account copied into their own CRM, kept current as they change in Google.
// It's off until they turn it on, one connection at a time. What comes in is
// theirs and private, like anything else they create; a contact they can
// already edit with the same address is linked rather than duplicated.

// CRMContactSync is one connection's sync, as its owner sees it.
type CRMContactSync struct {
	AccountId    int64      `json:"account_id"`
	Email        string     `json:"email"`
	Enabled      bool       `json:"enabled"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	// Linked is how many CRM contacts are tied to Google contacts in this
	// account (synced in, or saved to Google from the CRM).
	Linked int `json:"linked"`
}

// CRMContactSyncs lists the sync on each of a person's connections.
func (a *AppDB) CRMContactSyncs(ctx context.Context, userId string) ([]CRMContactSync, error) {
	rows, err := a.db.Query(ctx, `
		SELECT m.id, m.email, COALESCE(s.enabled, false), s.last_synced_at, COALESCE(s.last_error, ''),
			(SELECT COUNT(*) FROM crm_google_contact_links l JOIN crm_contacts c ON c.id = l.contact_id AND c.deleted_at IS NULL
				WHERE l.account_id = m.id)
		FROM crm_mail_accounts m LEFT JOIN crm_google_contact_sync s ON s.account_id = m.id
		WHERE m.user_id = $1
		ORDER BY m.created_at;
	`, userId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMContactSync{}
	for rows.Next() {
		var s CRMContactSync
		if err := rows.Scan(&s.AccountId, &s.Email, &s.Enabled, &s.LastSyncedAt, &s.LastError, &s.Linked); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CRMSetContactSync turns a connection's sync on or off. Turning it on starts
// from the full list, so nothing added while it was off is missed.
func (a *AppDB) CRMSetContactSync(ctx context.Context, accountId int64, userId string, enabled bool) error {
	tag, err := a.db.Exec(ctx, `
		INSERT INTO crm_google_contact_sync (account_id, enabled)
		SELECT id, $3 FROM crm_mail_accounts WHERE id = $1 AND user_id = $2
		ON CONFLICT (account_id) DO UPDATE SET enabled = EXCLUDED.enabled,
			sync_token = CASE WHEN EXCLUDED.enabled AND NOT crm_google_contact_sync.enabled THEN '' ELSE crm_google_contact_sync.sync_token END,
			last_error = '', updated_at = NOW();
	`, accountId, userId, enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCRMNotFound
	}
	return nil
}

// CRMContactSyncAccounts lists working connections with sync on, least
// recently synced first.
func (a *AppDB) CRMContactSyncAccounts(ctx context.Context, limit int) ([]*CRMMailAccount, error) {
	rows, err := a.db.Query(ctx, `
		SELECT `+prefixCols("m.", crmMailAccountCols)+`
		FROM crm_mail_accounts m JOIN crm_google_contact_sync s ON s.account_id = m.id AND s.enabled
		WHERE m.status = 'active'
		ORDER BY s.last_synced_at NULLS FIRST
		LIMIT $1;
	`, limit)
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

// CRMContactSyncToken is where the last pass left off ("" for the start).
func (a *AppDB) CRMContactSyncToken(ctx context.Context, accountId int64) (string, error) {
	var token string
	err := a.db.QueryRow(ctx, `SELECT sync_token FROM crm_google_contact_sync WHERE account_id = $1;`, accountId).Scan(&token)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return token, err
}

// CRMContactSyncDone records a pass: the token to continue from (kept as it
// was when the pass failed), and what went wrong, if anything.
func (a *AppDB) CRMContactSyncDone(ctx context.Context, accountId int64, token string, added, linked int, failure string) error {
	_, err := a.db.Exec(ctx, `
		UPDATE crm_google_contact_sync SET
			sync_token = CASE WHEN $2 <> '' OR $5 = '' THEN $2 ELSE sync_token END,
			added = added + $3, linked = linked + $4, last_error = $5, last_synced_at = NOW(), updated_at = NOW()
		WHERE account_id = $1;
	`, accountId, token, added, linked, clip(failure, 500))
	return err
}

// CRMGoogleLink is a CRM contact tied to a Google contact.
type CRMGoogleLink struct {
	ContactId int64
	Etag      string
}

// CRMGoogleLinks reads the links for some Google contacts in one account.
func (a *AppDB) CRMGoogleLinks(ctx context.Context, accountId int64, resources []string) (map[string]CRMGoogleLink, error) {
	out := map[string]CRMGoogleLink{}
	if len(resources) == 0 {
		return out, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT resource_name, contact_id, etag FROM crm_google_contact_links WHERE account_id = $1 AND resource_name = ANY($2);
	`, accountId, resources)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r string
		var l CRMGoogleLink
		if err := rows.Scan(&r, &l.ContactId, &l.Etag); err != nil {
			return nil, err
		}
		out[r] = l
	}
	return out, rows.Err()
}

// CRMGoogleSetLink ties a CRM contact to a Google contact.
func (a *AppDB) CRMGoogleSetLink(ctx context.Context, accountId int64, resource string, contactId int64, etag string) error {
	_, err := a.db.Exec(ctx, `
		INSERT INTO crm_google_contact_links (account_id, resource_name, contact_id, etag) VALUES ($1, $2, $3, $4)
		ON CONFLICT (account_id, resource_name) DO UPDATE SET contact_id = EXCLUDED.contact_id, etag = EXCLUDED.etag, synced_at = NOW();
	`, accountId, resource, contactId, etag)
	return err
}

// CRMGoogleDropLink forgets a Google contact that was deleted in Google. The
// CRM contact stays: it's CRM data now.
func (a *AppDB) CRMGoogleDropLink(ctx context.Context, accountId int64, resource string) error {
	_, err := a.db.Exec(ctx, `DELETE FROM crm_google_contact_links WHERE account_id = $1 AND resource_name = $2;`, accountId, resource)
	return err
}

// CRMGoogleAccountsForContact lists which of a person's connections hold a
// CRM contact in their Google Contacts.
func (a *AppDB) CRMGoogleAccountsForContact(ctx context.Context, userId string, contactId int64) ([]int64, error) {
	rows, err := a.db.Query(ctx, `
		SELECT l.account_id FROM crm_google_contact_links l JOIN crm_mail_accounts m ON m.id = l.account_id
		WHERE m.user_id = $1 AND l.contact_id = $2;
	`, userId, contactId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CRMSyncContact is a CRM contact as a sync compares it with Google.
type CRMSyncContact struct {
	Id        int64
	FirstName string
	LastName  string
	Emails    []string
	Phones    []string
	JobTitle  string
	Level     int
	Deleted   bool
}

// CRMContactForSync reads a contact, with the viewer's level on it.
func (a *AppDB) CRMContactForSync(ctx context.Context, v CRMViewer, id int64) (*CRMSyncContact, error) {
	var c CRMSyncContact
	err := a.db.QueryRow(ctx, `
		SELECT r.id, r.first_name, r.last_name, r.emails, r.phones, r.job_title,
			crm_level('contact', r.id, r.owner_id, $3, $4), r.deleted_at IS NOT NULL
		FROM crm_contacts r WHERE r.id = $1 AND r.organization_id = $2;
	`, id, v.OrgId, v.UserId, v.CRMAdmin).Scan(&c.Id, &c.FirstName, &c.LastName, &c.Emails, &c.Phones, &c.JobTitle, &c.Level, &c.Deleted)
	if err == pgx.ErrNoRows {
		return nil, ErrCRMNotFound
	}
	if err != nil {
		return nil, err
	}
	c.Level = v.Cap(c.Level)
	return &c, nil
}

// CRMMarkCreatedFrom notes on a record's "created" event where it came from,
// so the timeline can say so.
func (a *AppDB) CRMMarkCreatedFrom(ctx context.Context, kind string, id int64, source string) error {
	if !structs.IsCRMKind(kind) {
		return fmt.Errorf("not a kind of record: %s", kind)
	}
	_, err := a.db.Exec(ctx, `
		UPDATE crm_events SET detail = COALESCE(detail, '{}'::jsonb) || jsonb_build_object('source', $3::text)
		WHERE record_kind = $1 AND record_id = $2 AND kind = 'created';
	`, kind, id, source)
	return err
}
