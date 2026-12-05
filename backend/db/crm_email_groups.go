package db

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Email groups: lists of addresses the CRM keeps for mass email.
//
// They belong to the CRM as a whole, not to one person, unlike its records.
// Three fill themselves from the rest of the app and are read live every
// time, so they can never fall out of date; the rest are kept by hand.
//
// Anyone can be in any group. Whether they receive mass email is worked out
// separately (CRMEmailConsent), and someone who declined email or unsubscribed
// is shown as not receiving and skipped when mail goes out.

// The groups that keep themselves up to date.
const (
	CRMEmailGroupApproved  = "approved_email"
	CRMEmailGroupTeam      = "sfluv_team"
	CRMEmailGroupVolunteer = "volunteer_list"
)

var crmSystemEmailGroups = []struct{ key, name, description string }{
	{CRMEmailGroupApproved, "Approved email communications",
		"Everyone with an SFLUV account who agreed to email from SFLuv. It updates itself as people change their choice."},
	{CRMEmailGroupTeam, "SFLuv Team",
		"Every member of the SFLuv organization. It updates itself as members join and leave."},
	{CRMEmailGroupVolunteer, "Volunteer email list",
		"Everyone who joined the volunteer email list on the volunteer portal and confirmed their address. It updates itself."},
}

// ErrCRMEmailGroupSystem is a hand edit to a group that keeps itself up to date.
var ErrCRMEmailGroupSystem = errors.New("this group updates itself and can't be changed by hand")

// CRMEmailGroup is one group, without its counts.
type CRMEmailGroup struct {
	Id          int64              `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Kind        string             `json:"kind"`
	SystemKey   string             `json:"system_key,omitempty"`
	CreatedBy   *structs.CRMPerson `json:"created_by,omitempty"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
}

// CRMEmailMember is one address in a group as stored or as read live.
type CRMEmailMember struct {
	Email   string
	Name    string
	Source  string
	AddedAt *time.Time
	AddedBy *structs.CRMPerson
}

// CRMEnsureEmailGroups makes the self-updating groups exist in the house
// organization. Cheap and idempotent, so the screens call it as they open.
func (a *AppDB) CRMEnsureEmailGroups(ctx context.Context, orgId int64) error {
	for _, g := range crmSystemEmailGroups {
		if _, err := a.db.Exec(ctx, `
			INSERT INTO crm_email_groups (organization_id, name, description, system_key)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (organization_id, system_key) WHERE system_key IS NOT NULL DO NOTHING;
		`, orgId, g.name, g.description, g.key); err != nil {
			return fmt.Errorf("error creating the %s email group: %w", g.key, err)
		}
	}
	return nil
}

const crmEmailGroupSelect = `
	SELECT g.id, g.name, g.description, COALESCE(g.system_key, ''), g.created_at, g.updated_at,
		cu.id, COALESCE(NULLIF(cu.contact_name, ''), cu.contact_email, cu.id), COALESCE(cu.contact_email, '')
	FROM crm_email_groups g
	LEFT JOIN users cu ON cu.id = g.created_by`

func scanCRMEmailGroup(row pgx.Row) (*CRMEmailGroup, error) {
	var g CRMEmailGroup
	var byId, byName, byEmail *string
	if err := row.Scan(&g.Id, &g.Name, &g.Description, &g.SystemKey, &g.CreatedAt, &g.UpdatedAt, &byId, &byName, &byEmail); err != nil {
		return nil, err
	}
	g.Kind = "manual"
	if g.SystemKey != "" {
		g.Kind = "system"
	}
	g.CreatedBy = crmPersonOf(byId, byName, byEmail)
	return &g, nil
}

// CRMEmailGroups lists the groups, the self-updating ones first.
func (a *AppDB) CRMEmailGroups(ctx context.Context, orgId int64) ([]*CRMEmailGroup, error) {
	rows, err := a.db.Query(ctx, crmEmailGroupSelect+`
		WHERE g.organization_id = $1 AND g.deleted_at IS NULL
		ORDER BY g.system_key IS NULL, CASE g.system_key WHEN 'approved_email' THEN 0 WHEN 'sfluv_team' THEN 1 ELSE 2 END, LOWER(g.name);
	`, orgId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*CRMEmailGroup{}
	for rows.Next() {
		g, err := scanCRMEmailGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CRMEmailGroup reads one group.
func (a *AppDB) CRMEmailGroup(ctx context.Context, orgId, id int64) (*CRMEmailGroup, error) {
	g, err := scanCRMEmailGroup(a.db.QueryRow(ctx, crmEmailGroupSelect+`
		WHERE g.organization_id = $1 AND g.id = $2 AND g.deleted_at IS NULL;
	`, orgId, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCRMNotFound
	}
	return g, err
}

func crmEmailGroupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", crmInvalid("name", "give the group a name")
	}
	if len([]rune(name)) > 120 {
		return "", crmInvalid("name", "a group's name can be at most 120 characters")
	}
	for _, g := range crmSystemEmailGroups {
		if strings.EqualFold(g.name, name) {
			return "", crmInvalid("name", "%q is the name of a group that updates itself", g.name)
		}
	}
	return name, nil
}

// CRMCreateEmailGroup makes a group kept by hand.
func (a *AppDB) CRMCreateEmailGroup(ctx context.Context, orgId int64, actor, name, description string) (int64, error) {
	name, err := crmEmailGroupName(name)
	if err != nil {
		return 0, err
	}
	var id int64
	err = a.db.QueryRow(ctx, `
		INSERT INTO crm_email_groups (organization_id, name, description, created_by)
		VALUES ($1, $2, $3, NULLIF($4, ''))
		RETURNING id;
	`, orgId, name, clip(strings.TrimSpace(description), 1000), actor).Scan(&id)
	if isUniqueViolation(err) {
		return 0, crmInvalid("name", "there's already a group called %q", name)
	}
	return id, err
}

// CRMUpdateEmailGroup renames a group kept by hand.
func (a *AppDB) CRMUpdateEmailGroup(ctx context.Context, orgId, id int64, name, description string) error {
	g, err := a.CRMEmailGroup(ctx, orgId, id)
	if err != nil {
		return err
	}
	if g.SystemKey != "" {
		return ErrCRMEmailGroupSystem
	}
	if name, err = crmEmailGroupName(name); err != nil {
		return err
	}
	_, err = a.db.Exec(ctx, `
		UPDATE crm_email_groups SET name = $3, description = $4, updated_at = NOW()
		WHERE organization_id = $1 AND id = $2 AND deleted_at IS NULL;
	`, orgId, id, name, clip(strings.TrimSpace(description), 1000))
	if isUniqueViolation(err) {
		return crmInvalid("name", "there's already a group called %q", name)
	}
	return err
}

// CRMDeleteEmailGroup removes a group kept by hand. Mass emails that named it
// keep their record of who they went to.
func (a *AppDB) CRMDeleteEmailGroup(ctx context.Context, orgId, id int64) error {
	g, err := a.CRMEmailGroup(ctx, orgId, id)
	if err != nil {
		return err
	}
	if g.SystemKey != "" {
		return ErrCRMEmailGroupSystem
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE crm_email_groups SET deleted_at = NOW() WHERE id = $1;`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM crm_email_group_members WHERE group_id = $1;`, id); err != nil {
		return err
	}
	// A draft or scheduled email that named it stops naming it, rather than
	// going out to a group nobody can see any more.
	if _, err := tx.Exec(ctx, `
		UPDATE crm_mass_emails SET group_ids = array_remove(group_ids, $1), exclude_group_ids = array_remove(exclude_group_ids, $1)
		WHERE organization_id = $2 AND status IN ('draft', 'scheduled') AND ($1 = ANY(group_ids) OR $1 = ANY(exclude_group_ids));
	`, id, orgId); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// crmSystemGroupQuery is the live member list of a self-updating group:
// (email, name), one row per lowercased address.
func crmSystemGroupQuery(key string) (string, bool) {
	switch key {
	case CRMEmailGroupApproved:
		// The account's own address and every address it verified, as the
		// app's mailing list already counts them.
		return `
			SELECT DISTINCT ON (email) email, name FROM (
				SELECT LOWER(TRIM(u.contact_email)) AS email, COALESCE(TRIM(u.contact_name), '') AS name
				FROM users u
				WHERE u.active = TRUE AND u.mailing_list_opt_in = TRUE AND TRIM(COALESCE(u.contact_email, '')) <> ''
				UNION ALL
				SELECT LOWER(TRIM(ve.email)), COALESCE(TRIM(u.contact_name), '')
				FROM users u JOIN user_verified_emails ve ON ve.user_id = u.id
				WHERE u.active = TRUE AND u.mailing_list_opt_in = TRUE AND ve.verified_at IS NOT NULL
					AND TRIM(COALESCE(ve.email, '')) <> ''
			) x ORDER BY email, name DESC`, true
	case CRMEmailGroupTeam:
		return `
			SELECT DISTINCT ON (email) email, name FROM (
				SELECT LOWER(TRIM(u.contact_email)) AS email, COALESCE(TRIM(u.contact_name), '') AS name
				FROM organization_members om
				JOIN organizations o ON o.id = om.organization_id AND o.is_house
				JOIN users u ON u.id = om.user_id AND u.active = TRUE
				WHERE TRIM(COALESCE(u.contact_email, '')) <> ''
			) x ORDER BY email, name DESC`, true
	case CRMEmailGroupVolunteer:
		return `
			SELECT DISTINCT ON (email) email, name FROM (
				SELECT LOWER(TRIM(v.email)) AS email, TRIM(v.first_name || ' ' || v.last_name) AS name
				FROM volunteer_email_list v
				WHERE v.status = 'active' AND TRIM(v.email) <> ''
			) x ORDER BY email, name DESC`, true
	}
	return "", false
}

// CRMEmailGroupMembers is everyone in a group, sorted by address.
func (a *AppDB) CRMEmailGroupMembers(ctx context.Context, g *CRMEmailGroup) ([]CRMEmailMember, error) {
	if query, ok := crmSystemGroupQuery(g.SystemKey); ok {
		rows, err := a.db.Query(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []CRMEmailMember{}
		for rows.Next() {
			var m CRMEmailMember
			if err := rows.Scan(&m.Email, &m.Name); err != nil {
				return nil, err
			}
			m.Source = "system"
			out = append(out, m)
		}
		return out, rows.Err()
	}
	rows, err := a.db.Query(ctx, `
		SELECT m.email, m.name, m.source, m.added_at,
			au.id, COALESCE(NULLIF(au.contact_name, ''), au.contact_email, au.id), COALESCE(au.contact_email, '')
		FROM crm_email_group_members m
		LEFT JOIN users au ON au.id = m.added_by
		WHERE m.group_id = $1
		ORDER BY m.email;
	`, g.Id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMEmailMember{}
	for rows.Next() {
		var m CRMEmailMember
		var at time.Time
		var byId, byName, byEmail *string
		if err := rows.Scan(&m.Email, &m.Name, &m.Source, &at, &byId, &byName, &byEmail); err != nil {
			return nil, err
		}
		m.AddedAt = &at
		m.AddedBy = crmPersonOf(byId, byName, byEmail)
		out = append(out, m)
	}
	return out, rows.Err()
}

// CRMEmailInput is an address to add, with a name if known.
type CRMEmailInput struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

// CRMNormalizeEmail returns the bare, lowercased address, or "" when it isn't one.
func CRMNormalizeEmail(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 320 || strings.ContainsAny(raw, "\r\n") {
		return ""
	}
	parsed, err := mail.ParseAddress(raw)
	if err != nil {
		return ""
	}
	address := strings.ToLower(parsed.Address)
	at := strings.LastIndex(address, "@")
	if at <= 0 || !strings.Contains(address[at+1:], ".") {
		return ""
	}
	return address
}

// CRMAddEmailGroupMembers adds addresses to a group kept by hand. Addresses
// already there keep the name they had unless they had none.
func (a *AppDB) CRMAddEmailGroupMembers(ctx context.Context, g *CRMEmailGroup, actor, source string, members []CRMEmailInput) (added, already int, invalid []string, err error) {
	if g.SystemKey != "" {
		return 0, 0, nil, ErrCRMEmailGroupSystem
	}
	invalid = []string{}
	emails, names := []string{}, []string{}
	seen := map[string]bool{}
	for _, m := range members {
		email := CRMNormalizeEmail(m.Email)
		if email == "" {
			if strings.TrimSpace(m.Email) != "" {
				invalid = append(invalid, strings.TrimSpace(m.Email))
			}
			continue
		}
		if seen[email] {
			continue
		}
		seen[email] = true
		emails = append(emails, email)
		names = append(names, clip(strings.TrimSpace(m.Name), 200))
	}
	if len(emails) == 0 {
		return 0, 0, invalid, nil
	}
	if len(emails) > 20000 {
		return 0, 0, nil, crmInvalid("members", "add at most 20,000 addresses at a time")
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM crm_email_group_members WHERE group_id = $1 AND email = ANY($2);`, g.Id, emails).Scan(&already); err != nil {
		return 0, 0, nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO crm_email_group_members (group_id, email, name, source, added_by)
		SELECT $1, e.email, e.name, $4, NULLIF($5, '')
		FROM unnest($2::text[], $3::text[]) AS e(email, name)
		ON CONFLICT (group_id, email) DO UPDATE SET name = EXCLUDED.name
			WHERE crm_email_group_members.name = '' AND EXCLUDED.name <> '';
	`, g.Id, emails, names, source, actor); err != nil {
		return 0, 0, nil, err
	}
	added = len(emails) - already
	if _, err := tx.Exec(ctx, `UPDATE crm_email_groups SET updated_at = NOW() WHERE id = $1;`, g.Id); err != nil {
		return 0, 0, nil, err
	}
	return added, already, invalid, tx.Commit(ctx)
}

// CRMRemoveEmailGroupMembers takes addresses out of a group kept by hand.
func (a *AppDB) CRMRemoveEmailGroupMembers(ctx context.Context, g *CRMEmailGroup, emails []string) (int, error) {
	if g.SystemKey != "" {
		return 0, ErrCRMEmailGroupSystem
	}
	clean := []string{}
	for _, e := range emails {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			clean = append(clean, e)
		}
	}
	tag, err := a.db.Exec(ctx, `DELETE FROM crm_email_group_members WHERE group_id = $1 AND email = ANY($2);`, g.Id, clean)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		_, _ = a.db.Exec(ctx, `UPDATE crm_email_groups SET updated_at = NOW() WHERE id = $1;`, g.Id)
	}
	return int(tag.RowsAffected()), nil
}

// ── Consent ──────────────────────────────────────────────────────────────────

// Whether an address receives mass email.
const (
	CRMConsentOK           = "ok"
	CRMConsentDeclined     = "declined"
	CRMConsentUnsubscribed = "unsubscribed"
	CRMConsentInvalid      = "invalid"
)

// CRMEmailConsentInfo is whether one address receives mass email, and why not.
type CRMEmailConsentInfo struct {
	Consent string
	Note    string
	// UserId and UserName are the SFLUV account with this address, if any.
	UserId   string
	UserName string
}

// CRMEmailConsent works out, for each address, whether mass email may go to
// it. Anything other than "ok" is skipped when mail goes out:
//
//   - declined: an SFLUV account with this address answered the email
//     question at sign-up (accepting the privacy policy puts it) and said no;
//   - unsubscribed: it followed the unsubscribe link in a mass email, or left
//     the volunteer email list;
//   - invalid: it isn't an address.
//
// An address with no account and no unsubscribe is "ok": it was added by
// someone on the team, which is where its consent comes from.
func (a *AppDB) CRMEmailConsent(ctx context.Context, orgId int64, emails []string) (map[string]CRMEmailConsentInfo, error) {
	out := map[string]CRMEmailConsentInfo{}
	valid := []string{}
	for _, e := range emails {
		if _, done := out[e]; done {
			continue
		}
		if CRMNormalizeEmail(e) != e {
			out[e] = CRMEmailConsentInfo{Consent: CRMConsentInvalid, Note: "Not a usable email address"}
			continue
		}
		out[e] = CRMEmailConsentInfo{Consent: CRMConsentOK}
		valid = append(valid, e)
	}
	if len(valid) == 0 {
		return out, nil
	}
	rows, err := a.db.Query(ctx, `
		WITH e AS (SELECT DISTINCT unnest($2::text[]) AS email),
		acct AS (
			SELECT LOWER(TRIM(u.contact_email)) AS email, u.id,
				COALESCE(NULLIF(TRIM(u.contact_name), ''), u.contact_email) AS name,
				(u.accepted_privacy_policy AND NOT u.mailing_list_opt_in) AS declined
			FROM users u
			WHERE u.active = TRUE AND LOWER(TRIM(COALESCE(u.contact_email, ''))) IN (SELECT email FROM e)
			UNION ALL
			SELECT LOWER(TRIM(ve.email)), u.id,
				COALESCE(NULLIF(TRIM(u.contact_name), ''), u.contact_email),
				(u.accepted_privacy_policy AND NOT u.mailing_list_opt_in)
			FROM user_verified_emails ve JOIN users u ON u.id = ve.user_id AND u.active = TRUE
			WHERE ve.verified_at IS NOT NULL AND LOWER(TRIM(ve.email)) IN (SELECT email FROM e)
		),
		one AS (SELECT DISTINCT ON (email) email, id, name, declined FROM acct ORDER BY email, declined DESC)
		SELECT e.email, s.created_at, COALESCE(v.left_list, FALSE), v.unsubscribed_at, one.id, one.name, COALESCE(one.declined, FALSE)
		FROM e
		LEFT JOIN crm_email_suppressions s ON s.organization_id = $1 AND s.email = e.email
		LEFT JOIN LATERAL (
			SELECT TRUE AS left_list, vl.unsubscribed_at FROM volunteer_email_list vl
			WHERE LOWER(TRIM(vl.email)) = e.email AND vl.status = 'unsubscribed' LIMIT 1
		) v ON TRUE
		LEFT JOIN one ON one.email = e.email;
	`, orgId, valid)
	if err != nil {
		return nil, fmt.Errorf("error checking email consent: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var email string
		var suppressedAt *time.Time
		var leftList bool
		var volunteerAt *int64
		var userId, userName *string
		var declined bool
		if err := rows.Scan(&email, &suppressedAt, &leftList, &volunteerAt, &userId, &userName, &declined); err != nil {
			return nil, err
		}
		info := CRMEmailConsentInfo{Consent: CRMConsentOK}
		if userId != nil {
			info.UserId = *userId
			if userName != nil {
				info.UserName = *userName
			}
		}
		switch {
		case suppressedAt != nil:
			info.Consent = CRMConsentUnsubscribed
			info.Note = "Unsubscribed from SFLuv mass email on " + suppressedAt.Format("Jan 2, 2006")
		case leftList:
			info.Consent = CRMConsentUnsubscribed
			info.Note = "Left the volunteer email list"
			if volunteerAt != nil {
				info.Note += " on " + time.Unix(*volunteerAt, 0).Format("Jan 2, 2006")
			}
		case declined:
			info.Consent = CRMConsentDeclined
			info.Note = "Said no to email from SFLuv on their SFLUV account"
		}
		out[email] = info
	}
	return out, rows.Err()
}

// CRMSuppressEmail stops all mass email to an address, as its unsubscribe
// link does. The account with that address, if any, is taken off the app's
// mailing list too, and a volunteer-list subscription is ended, so every
// place the app sends from agrees.
func (a *AppDB) CRMSuppressEmail(ctx context.Context, orgId int64, email, reason string, massEmailId int64) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO crm_email_suppressions (organization_id, email, reason, mass_email_id)
		VALUES ($1, $2, $3, NULLIF($4, 0))
		ON CONFLICT (organization_id, email) DO NOTHING;
	`, orgId, email, reason, massEmailId); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE users SET mailing_list_opt_in = FALSE, mailing_list_opt_in_at = NULL, mailing_list_policy_version = ''
		WHERE mailing_list_opt_in = TRUE AND (
			LOWER(TRIM(COALESCE(contact_email, ''))) = $1
			OR id IN (SELECT user_id FROM user_verified_emails WHERE LOWER(TRIM(email)) = $1 AND verified_at IS NOT NULL)
		);
	`, email); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE volunteer_email_list SET status = 'unsubscribed', unsubscribed_at = unix_now()
		WHERE LOWER(TRIM(email)) = $1 AND status <> 'unsubscribed';
	`, email); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CRMContactsForEmails finds, for each address, a CRM contact with it that the
// viewer can see.
func (a *AppDB) CRMContactsForEmails(ctx context.Context, v CRMViewer, emails []string) (map[string]structs.CRMRecordRef, error) {
	out := map[string]structs.CRMRecordRef{}
	if len(emails) == 0 {
		return out, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT DISTINCT ON (em) em, c.id,
			COALESCE(NULLIF(TRIM(c.first_name || ' ' || c.last_name), ''), em)
		FROM crm_contacts c, unnest(c.emails) AS em
		WHERE c.organization_id = $1 AND c.deleted_at IS NULL AND em = ANY($2)
			AND crm_level('contact', c.id, c.owner_id, $3, $4) > 0
		ORDER BY em, c.id;
	`, v.OrgId, emails, v.UserId, v.CRMAdmin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var email, title string
		var id int64
		if err := rows.Scan(&email, &id, &title); err != nil {
			return nil, err
		}
		out[email] = structs.CRMRecordRef{Kind: structs.CRMKindContact, Id: id, Title: title}
	}
	return out, rows.Err()
}

// CRMContactEmailList is a contact's name and addresses, if the viewer can see it.
func (a *AppDB) CRMContactEmailList(ctx context.Context, v CRMViewer, contactId int64) (string, []string, error) {
	var name string
	var emails []string
	err := a.db.QueryRow(ctx, `
		SELECT TRIM(c.first_name || ' ' || c.last_name), c.emails FROM crm_contacts c
		WHERE c.organization_id = $1 AND c.id = $2 AND c.deleted_at IS NULL
			AND crm_level('contact', c.id, c.owner_id, $3, $4) > 0;
	`, v.OrgId, contactId, v.UserId, v.CRMAdmin).Scan(&name, &emails)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrCRMNotFound
	}
	if emails == nil {
		emails = []string{}
	}
	return name, emails, err
}

// CRMEmailGroupsWith is, for each group, which of these addresses it holds:
// stored members for groups kept by hand, and a live check for the others.
func (a *AppDB) CRMEmailGroupsWith(ctx context.Context, orgId int64, emails []string) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(emails) == 0 {
		return out, nil
	}
	groups, err := a.CRMEmailGroups(ctx, orgId)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		var found []string
		if query, ok := crmSystemGroupQuery(g.SystemKey); ok {
			err = a.db.QueryRow(ctx, `SELECT COALESCE(ARRAY_AGG(email ORDER BY email), '{}') FROM (`+query+`) m WHERE email = ANY($1);`, emails).Scan(&found)
		} else {
			err = a.db.QueryRow(ctx, `SELECT COALESCE(ARRAY_AGG(email ORDER BY email), '{}') FROM crm_email_group_members WHERE group_id = $1 AND email = ANY($2);`, g.Id, emails).Scan(&found)
		}
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			out[g.Id] = found
		}
	}
	return out, nil
}

// CRMHouseTeam is the SFLuv organization's members with an address, for the
// test-send picker.
func (a *AppDB) CRMHouseTeam(ctx context.Context, orgId int64) ([]structs.CRMPerson, error) {
	rows, err := a.db.Query(ctx, `
		SELECT u.id, COALESCE(NULLIF(TRIM(u.contact_name), ''), u.contact_email), LOWER(TRIM(u.contact_email))
		FROM organization_members om
		JOIN users u ON u.id = om.user_id AND u.active = TRUE
		WHERE om.organization_id = $1 AND TRIM(COALESCE(u.contact_email, '')) <> ''
		ORDER BY LOWER(COALESCE(NULLIF(TRIM(u.contact_name), ''), u.contact_email));
	`, orgId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []structs.CRMPerson{}
	for rows.Next() {
		var p structs.CRMPerson
		if err := rows.Scan(&p.Id, &p.Name, &p.Email); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SortEmails sorts and dedupes addresses in place.
func SortEmails(list []string) []string {
	sort.Strings(list)
	out := list[:0]
	for i, e := range list {
		if i == 0 || e != list[i-1] {
			out = append(out, e)
		}
	}
	return out
}
