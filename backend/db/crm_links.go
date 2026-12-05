package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// SFLUV items attached to CRM records: a contact's user account, an
// organization's partner organization or merchant location, a deal's
// workflow or transaction.
//
// A link stores only the item's type and id (plus a label from when it was
// linked, for when the item is gone). The item is read live every time, so it
// is never stale. Its summary — name, type, status, a link into the app — is
// shown to anyone who can see the record; details that are restricted
// elsewhere in the app (W-9 status, payout totals, balances, form answers) are
// only filled in for people who already see them there.

// CRMItem is one SFLUV item as a record shows it.
type CRMItem struct {
	LinkId   int64             `json:"link_id,omitempty"`
	Type     string            `json:"type"`
	Ref      string            `json:"ref"`
	Title    string            `json:"title"`
	Subtitle string            `json:"subtitle,omitempty"`
	Status   string            `json:"status,omitempty"`
	Path     string            `json:"path,omitempty"`
	Details  map[string]string `json:"details,omitempty"`
	// Restricted says there is more the viewer can't see.
	Restricted bool               `json:"restricted,omitempty"`
	Missing    bool               `json:"missing,omitempty"`
	LinkedBy   *structs.CRMPerson `json:"linked_by,omitempty"`
	LinkedAt   *time.Time         `json:"linked_at,omitempty"`
}

// CRMItemTypes lists what can be attached, and to which kinds of record it
// usually goes (the screens offer those first; any type can go on any record).
var CRMItemTypes = []struct {
	Type   string   `json:"type"`
	Label  string   `json:"label"`
	Plural string   `json:"plural"`
	Kinds  []string `json:"kinds"`
	Hint   string   `json:"hint"`
}{
	{"user", "User account", "User accounts", []string{"contact"}, "Search by name or email"},
	{"organization", "Partner organization", "Partner organizations", []string{"company"}, "Search by name"},
	{"location", "Merchant location", "Merchant locations", []string{"company"}, "Search by name or city"},
	{"wallet", "Wallet", "Wallets", []string{"contact", "company"}, "Search by address or name"},
	{"transaction", "Transaction", "Transactions", []string{"deal"}, "Paste a transaction hash"},
	{"workflow", "Workflow", "Workflows", []string{"deal", "company"}, "Search by title"},
	{"event", "Volunteer event", "Volunteer events", []string{"company", "deal"}, "Search by title"},
	{"support_request", "Support request", "Support requests", []string{"contact"}, "Search by subject, name or email"},
	{"form_submission", "Form submission", "Form submissions", []string{"contact", "company"}, "Search by name or contact"},
}

// IsCRMItemType reports whether a type can be attached.
func IsCRMItemType(t string) bool {
	for _, it := range CRMItemTypes {
		if it.Type == t {
			return true
		}
	}
	return false
}

func crmItemLabel(t string) string {
	for _, it := range CRMItemTypes {
		if it.Type == t {
			return it.Label
		}
	}
	return t
}

func likeOf(q string) string { return "%" + strings.TrimSpace(q) + "%" }

func roleList(admin, merchant, improver, proposer, voter, issuer, supervisor, affiliate bool) string {
	roles := []string{}
	add := func(on bool, name string) {
		if on {
			roles = append(roles, name)
		}
	}
	add(admin, "admin")
	add(merchant, "merchant")
	add(improver, "improver")
	add(proposer, "proposer")
	add(voter, "voter")
	add(issuer, "issuer")
	add(supervisor, "supervisor")
	add(affiliate, "affiliate")
	return strings.Join(roles, ", ")
}

// crmItemQuery is one item type's search and lookup, against the app
// database. `where` filters by $1 (search text or the refs as an array).
type crmItemQuery struct {
	sql    string // SELECT ref, title, subtitle, status FROM … WHERE %s
	search string // condition on $1 (a LIKE pattern)
	byRef  string // condition on $1 (text[] of refs)
	order  string
}

var crmItemQueries = map[string]crmItemQuery{
	"user": {
		sql: `SELECT u.id, COALESCE(NULLIF(u.contact_name, ''), u.contact_email, u.id), COALESCE(u.contact_email, ''),
			concat_ws(', ', CASE WHEN u.is_admin THEN 'admin' END, CASE WHEN u.is_merchant THEN 'merchant' END,
				CASE WHEN u.is_improver THEN 'improver' END, CASE WHEN u.is_proposer THEN 'proposer' END,
				CASE WHEN u.is_voter THEN 'voter' END, CASE WHEN u.is_issuer THEN 'issuer' END,
				CASE WHEN u.is_supervisor THEN 'supervisor' END, CASE WHEN u.is_affiliate THEN 'affiliate' END)
			FROM users u WHERE u.active AND %s`,
		search: `(u.contact_name ILIKE $1 OR u.contact_email ILIKE $1 OR EXISTS (SELECT 1 FROM user_verified_emails e WHERE e.user_id = u.id AND e.email ILIKE $1))`,
		byRef:  `u.id = ANY($1)`,
		order:  `ORDER BY LOWER(COALESCE(u.contact_name, u.contact_email, u.id))`,
	},
	"organization": {
		sql: `SELECT o.id::text, o.name,
			COALESCE((SELECT string_agg(r.role_type, ', ' ORDER BY r.role_type) FROM organization_roles r WHERE r.organization_id = o.id AND r.status = 'approved'), ''),
			(SELECT COUNT(*) FROM organization_members m WHERE m.organization_id = o.id)::text || ' members'
			FROM organizations o WHERE NOT o.is_house AND %s`,
		search: `o.name ILIKE $1`,
		byRef:  `o.id::text = ANY($1)`,
		order:  `ORDER BY LOWER(o.name)`,
	},
	"location": {
		sql: `SELECT l.id::text, l.name, concat_ws(', ', NULLIF(l.street, ''), NULLIF(l.city, ''), NULLIF(l.state, '')),
			CASE WHEN NOT COALESCE(l.active, true) THEN 'inactive' WHEN l.approval THEN 'approved' ELSE 'pending' END
			FROM locations l WHERE %s`,
		search: `(l.name ILIKE $1 OR l.city ILIKE $1 OR l.email ILIKE $1 OR l.website ILIKE $1)`,
		byRef:  `l.id::text = ANY($1)`,
		order:  `ORDER BY LOWER(l.name)`,
	},
	"wallet": {
		sql: `SELECT w.id::text, COALESCE(NULLIF(w.smart_address, ''), w.eoa_address),
			concat_ws(' · ', NULLIF(w.name, ''), (SELECT COALESCE(NULLIF(u.contact_name, ''), u.contact_email) FROM users u WHERE u.id = w.owner)),
			CASE WHEN w.is_eoa THEN 'external wallet' ELSE 'smart wallet' END
			FROM wallets w WHERE COALESCE(w.active, true) AND %s`,
		search: `(w.smart_address ILIKE $1 OR w.eoa_address ILIKE $1 OR w.name ILIKE $1)`,
		byRef:  `w.id::text = ANY($1)`,
		order:  `ORDER BY w.id DESC`,
	},
	"workflow": {
		sql: `SELECT w.id, COALESCE(s.title, 'Workflow'), to_char(to_timestamp(w.start_at), 'Mon DD, YYYY'), w.status
			FROM workflows w LEFT JOIN workflow_states s ON s.id = w.workflow_state_id WHERE %s`,
		search: `s.title ILIKE $1`,
		byRef:  `w.id = ANY($1)`,
		order:  `ORDER BY w.start_at DESC`,
	},
	"support_request": {
		sql: `SELECT sr.id::text, COALESCE(NULLIF(sr.subject, ''), 'Support request'), concat_ws(' · ', NULLIF(sr.name, ''), sr.email),
			CASE WHEN sr.archived_at IS NOT NULL THEN 'archived' ELSE sr.status END
			FROM support_requests sr WHERE %s`,
		search: `(sr.subject ILIKE $1 OR sr.name ILIKE $1 OR sr.email ILIKE $1 OR sr.reference ILIKE $1)`,
		byRef:  `sr.id::text = ANY($1)`,
		order:  `ORDER BY sr.created_at DESC`,
	},
	"form_submission": {
		sql: `SELECT fs.id, COALESCE(NULLIF(fs.signer_name, ''), 'Submission'), concat_ws(' · ', f.slug, to_char(to_timestamp(fs.signed_at / 1000), 'Mon DD, YYYY')),
			CASE WHEN fs.withdrawn_at IS NOT NULL THEN 'withdrawn' ELSE 'submitted' END
			FROM site_form_signatures fs LEFT JOIN site_forms f ON f.id = fs.form_id WHERE %s`,
		search: `(fs.signer_name ILIKE $1 OR fs.contact ILIKE $1)`,
		byRef:  `fs.id = ANY($1)`,
		order:  `ORDER BY fs.signed_at DESC`,
	},
}

// crmItemPath is the admin screen an item is managed from.
func crmItemPath(t, ref string) string {
	switch t {
	case "user":
		return "/admin?tab=users"
	case "organization":
		return "/admin?tab=organizations"
	case "location":
		return "/admin?tab=merchants"
	case "workflow":
		return "/admin?tab=workflows"
	}
	return ""
}

func (a *AppDB) crmItemRows(ctx context.Context, t string, cond string, arg any, limit int) ([]CRMItem, error) {
	q, ok := crmItemQueries[t]
	if !ok {
		return nil, fmt.Errorf("no lookup for %s here", t)
	}
	rows, err := a.db.Query(ctx, fmt.Sprintf(q.sql, cond)+" "+q.order+fmt.Sprintf(" LIMIT %d;", limit), arg)
	if err != nil {
		return nil, fmt.Errorf("error reading %s items: %w", t, err)
	}
	defer rows.Close()
	out := []CRMItem{}
	for rows.Next() {
		it := CRMItem{Type: t}
		if err := rows.Scan(&it.Ref, &it.Title, &it.Subtitle, &it.Status); err != nil {
			return nil, err
		}
		it.Path = crmItemPath(t, it.Ref)
		out = append(out, it)
	}
	return out, rows.Err()
}

// CRMSearchItems finds app-database items of one type for the picker.
func (a *AppDB) CRMSearchItems(ctx context.Context, t, q string, limit int) ([]CRMItem, error) {
	qq, ok := crmItemQueries[t]
	if !ok {
		return nil, fmt.Errorf("no search for %s here", t)
	}
	return a.crmItemRows(ctx, t, qq.search, likeOf(q), limit)
}

// CRMExactItems looks an item up by an exact value only: a user by one of
// their email addresses, a wallet by its full address.
func (a *AppDB) CRMExactItems(ctx context.Context, t, value string) ([]CRMItem, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return []CRMItem{}, nil
	}
	switch t {
	case "user":
		if !strings.Contains(value, "@") {
			return []CRMItem{}, nil
		}
		return a.crmItemRows(ctx, "user", `(LOWER(u.contact_email) = $1 OR EXISTS (SELECT 1 FROM user_verified_emails e WHERE e.user_id = u.id AND e.email_normalized = $1))`, value, 3)
	case "wallet":
		if len(value) != 42 || !strings.HasPrefix(value, "0x") {
			return []CRMItem{}, nil
		}
		return a.crmItemRows(ctx, "wallet", `(LOWER(w.smart_address) = $1 OR LOWER(w.eoa_address) = $1)`, value, 3)
	}
	return []CRMItem{}, nil
}

// CRMResolveItems reads app-database items by ref.
func (a *AppDB) CRMResolveItems(ctx context.Context, t string, refs []string) (map[string]CRMItem, error) {
	out := map[string]CRMItem{}
	if len(refs) == 0 {
		return out, nil
	}
	qq, ok := crmItemQueries[t]
	if !ok {
		return out, nil
	}
	items, err := a.crmItemRows(ctx, t, qq.byRef, refs, len(refs)+1)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		out[it.Ref] = it
	}
	return out, nil
}

// CRMItemDetails fills the restricted details of one item, for viewers who
// see them elsewhere in the app.
func (a *AppDB) CRMItemDetails(ctx context.Context, it *CRMItem) error {
	it.Details = map[string]string{}
	switch it.Type {
	case "user":
		var w9 *string
		var wallet string
		var paid *float64
		var credentials *string
		if err := a.db.QueryRow(ctx, `
			SELECT
				(SELECT f.status FROM w9_filings f WHERE f.user_id = u.id AND f.tax_year = EXTRACT(YEAR FROM NOW())::int ORDER BY f.id DESC LIMIT 1),
				COALESCE(u.primary_wallet_address, ''),
				(SELECT SUM(p.amount_base) / 1e6 FROM payout_ledger p WHERE p.user_id = u.id AND p.state = 'paid' AND p.tax_year = EXTRACT(YEAR FROM NOW())::int),
				(SELECT string_agg(c.credential_type, ', ' ORDER BY c.credential_type) FROM user_credentials c WHERE c.user_id = u.id AND NOT c.is_revoked)
			FROM users u WHERE u.id = $1;
		`, it.Ref).Scan(&w9, &wallet, &paid, &credentials); err != nil {
			if err == pgx.ErrNoRows {
				return nil
			}
			return err
		}
		if w9 != nil {
			it.Details["W-9 this year"] = *w9
		} else {
			it.Details["W-9 this year"] = "not filed"
		}
		if paid != nil {
			it.Details["Paid this year"] = fmt.Sprintf("%.2f SFLUV", *paid)
		}
		if wallet != "" {
			it.Details["Primary wallet"] = wallet
		}
		if credentials != nil {
			it.Details["Credentials"] = *credentials
		}
	case "organization":
		var allocated, balance *int64
		_ = a.db.QueryRow(ctx, `SELECT SUM(allocation), SUM(balance) FROM organization_allocations WHERE organization_id::text = $1;`, it.Ref).Scan(&allocated, &balance)
		if allocated != nil {
			it.Details["Allocated"] = fmt.Sprintf("%d SFLUV", *allocated)
		}
		if balance != nil {
			it.Details["Balance"] = fmt.Sprintf("%d SFLUV", *balance)
		}
	case "location":
		var wallet, contact string
		_ = a.db.QueryRow(ctx, `
			SELECT COALESCE(payment_wallet_address, ''), concat_ws(' ', NULLIF(contact_firstname, ''), NULLIF(contact_lastname, ''), NULLIF(contact_phone, ''))
			FROM locations WHERE id::text = $1;
		`, it.Ref).Scan(&wallet, &contact)
		if wallet != "" {
			it.Details["Payment wallet"] = wallet
		}
		if contact != "" {
			it.Details["Contact"] = contact
		}
	case "workflow":
		var bounty *int64
		_ = a.db.QueryRow(ctx, `SELECT total_bounty FROM workflows WHERE id = $1;`, it.Ref).Scan(&bounty)
		if bounty != nil {
			it.Details["Total bounty"] = fmt.Sprintf("%d SFLUV", *bounty)
		}
	case "form_submission":
		var answers *string
		_ = a.db.QueryRow(ctx, `SELECT answers::text FROM site_form_signatures WHERE id = $1;`, it.Ref).Scan(&answers)
		if answers != nil && len(*answers) > 2 {
			it.Details["Answers"] = *answers
		}
	case "support_request":
		var message string
		_ = a.db.QueryRow(ctx, `SELECT COALESCE(message, '') FROM support_requests WHERE id::text = $1;`, it.Ref).Scan(&message)
		if message != "" {
			it.Details["Message"] = clip(message, 2000)
		}
	}
	return nil
}

// CRMItemHasDetails says which types keep something back from non-admins.
func CRMItemHasDetails(t string) bool {
	switch t {
	case "user", "organization", "location", "workflow", "form_submission", "support_request", "wallet":
		return true
	}
	return false
}

// ── Links ────────────────────────────────────────────────────────────────────

// CRMItemLink is one stored link.
type CRMItemLink struct {
	Id       int64
	Type     string
	Ref      string
	Label    string
	LinkedBy *structs.CRMPerson
	LinkedAt time.Time
}

// CRMItemLinks lists a record's links; the caller has checked it's visible.
func (a *AppDB) CRMItemLinks(ctx context.Context, kind string, id int64) ([]CRMItemLink, error) {
	rows, err := a.db.Query(ctx, `
		SELECT l.id, l.item_type, l.item_ref, l.label, l.linked_at,
			u.id, COALESCE(NULLIF(u.contact_name, ''), u.contact_email, u.id), COALESCE(u.contact_email, '')
		FROM crm_item_links l LEFT JOIN users u ON u.id = l.linked_by
		WHERE l.record_kind = $1 AND l.record_id = $2
		ORDER BY l.linked_at;
	`, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMItemLink{}
	for rows.Next() {
		var l CRMItemLink
		var uid, uname, uemail *string
		if err := rows.Scan(&l.Id, &l.Type, &l.Ref, &l.Label, &l.LinkedAt, &uid, &uname, &uemail); err != nil {
			return nil, err
		}
		l.LinkedBy = crmPersonOf(uid, uname, uemail)
		out = append(out, l)
	}
	return out, rows.Err()
}

// CRMLinkItem attaches an item to a record the caller can edit.
func (a *AppDB) CRMLinkItem(ctx context.Context, v CRMViewer, kind string, id int64, t, ref, label string) (int64, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	level, err := crmRecordLevel(ctx, tx, v, kind, id, false)
	if err != nil {
		return 0, err
	}
	if err := crmCheckLevel(level, structs.CRMLevelEdit); err != nil {
		return 0, err
	}
	var linkId int64
	err = tx.QueryRow(ctx, `
		INSERT INTO crm_item_links (organization_id, record_kind, record_id, item_type, item_ref, label, linked_by, acting_as_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))
		ON CONFLICT (record_kind, record_id, item_type, item_ref) DO NOTHING
		RETURNING id;
	`, v.OrgId, kind, id, t, ref, clip(label, 300), v.actor(), v.actingAs()).Scan(&linkId)
	if err == pgx.ErrNoRows {
		return 0, crmInvalid("ref", "that's already attached")
	}
	if err != nil {
		return 0, err
	}
	if err := crmEvent(ctx, tx, v, kind, id, "item_linked", map[string]string{"type": t, "label": crmItemLabel(t) + " " + label}); err != nil {
		return 0, err
	}
	return linkId, tx.Commit(ctx)
}

// CRMUnlinkItem removes an item from a record the caller can edit.
func (a *AppDB) CRMUnlinkItem(ctx context.Context, v CRMViewer, kind string, id, linkId int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	level, err := crmRecordLevel(ctx, tx, v, kind, id, false)
	if err != nil {
		return err
	}
	if err := crmCheckLevel(level, structs.CRMLevelEdit); err != nil {
		return err
	}
	var t, label string
	if err := tx.QueryRow(ctx, `
		DELETE FROM crm_item_links WHERE id = $1 AND record_kind = $2 AND record_id = $3 RETURNING item_type, label;
	`, linkId, kind, id).Scan(&t, &label); err != nil {
		if err == pgx.ErrNoRows {
			return ErrCRMNotFound
		}
		return err
	}
	if err := crmEvent(ctx, tx, v, kind, id, "item_unlinked", map[string]string{"type": t, "label": crmItemLabel(t) + " " + label}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CRMSuggestItems proposes items that look like this record: a contact's
// email on a user account, an organization's name or domain on a partner
// organization or merchant location.
func (a *AppDB) CRMSuggestItems(ctx context.Context, kind string, record structs.CRMRecord) ([]CRMItem, error) {
	out := []CRMItem{}
	switch kind {
	case structs.CRMKindContact:
		emails := []string{}
		if list, ok := record["emails"].([]any); ok {
			for _, e := range list {
				if s, ok := e.(string); ok {
					emails = append(emails, strings.ToLower(s))
				}
			}
		}
		if len(emails) == 0 {
			return out, nil
		}
		return a.crmItemRows(ctx, "user", `(LOWER(u.contact_email) = ANY($1) OR EXISTS (SELECT 1 FROM user_verified_emails e WHERE e.user_id = u.id AND e.email_normalized = ANY($1)))`, emails, 5)
	case structs.CRMKindCompany:
		name, _ := record["name"].(string)
		domain, _ := record["domain"].(string)
		name = strings.TrimSpace(name)
		domain = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), "www.")
		if name != "" {
			orgs, err := a.crmItemRows(ctx, "organization", `LOWER(o.name) = LOWER($1)`, name, 3)
			if err != nil {
				return nil, err
			}
			out = append(out, orgs...)
			locs, err := a.crmItemRows(ctx, "location", `LOWER(l.name) = LOWER($1)`, name, 3)
			if err != nil {
				return nil, err
			}
			out = append(out, locs...)
		}
		if domain != "" {
			locs, err := a.crmItemRows(ctx, "location", `(LOWER(l.website) LIKE $1 OR LOWER(l.email) LIKE $1)`, "%"+domain+"%", 3)
			if err != nil {
				return nil, err
			}
			out = append(out, locs...)
		}
	}
	return out, nil
}
