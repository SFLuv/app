package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// A record's sections (its notes, meetings, tasks and email, each on its
// own), who on the team can be invited to its meetings, and the calendar
// events meetings are put on.

// CRMRecordActivities lists one kind of activity on a record: notes and
// meetings newest first, tasks open first by due date. Calls logged before
// calls and meetings were combined are meetings.
func (a *AppDB) CRMRecordActivities(ctx context.Context, v CRMViewer, kind string, id int64, activityKind string, limit int) ([]*structs.CRMActivity, error) {
	if err := a.CRMRequireLevel(ctx, v, kind, id, structs.CRMLevelView); err != nil {
		return nil, err
	}
	kinds := []string{}
	order := "a.occurred_at DESC"
	switch activityKind {
	case "note":
		kinds = []string{"note"}
	case "meeting":
		kinds = []string{"meeting", "call"}
	case "task":
		kinds = []string{"task"}
		order = "a.done_at IS NOT NULL, a.done_at DESC NULLS FIRST, a.due_at ASC NULLS LAST, a.created_at DESC"
	default:
		return nil, crmInvalid("kind", "note, meeting or task")
	}
	if limit <= 0 || limit > 300 {
		limit = 300
	}
	rows, err := a.db.Query(ctx, crmActivitySelect+fmt.Sprintf(`
		JOIN crm_activity_records r ON r.activity_id = a.id AND r.record_kind = $1 AND r.record_id = $2
		WHERE a.deleted_at IS NULL AND a.kind = ANY($3)
		ORDER BY %s
		LIMIT $4;
	`, order), kind, id, kinds, limit)
	if err != nil {
		return nil, err
	}
	acts := []*structs.CRMActivity{}
	refs := [][]structs.CRMRecordRef{}
	for rows.Next() {
		act, r, err := scanCRMActivity(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		acts = append(acts, act)
		refs = append(refs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := a.crmFinishActivities(ctx, v, acts, refs); err != nil {
		return nil, err
	}
	return acts, nil
}

// CRMRecordSummary counts what's in each of a record's sections.
type CRMRecordSummary struct {
	Emails           int `json:"emails"`
	Notes            int `json:"notes"`
	Meetings         int `json:"meetings"`
	UpcomingMeetings int `json:"upcoming_meetings"`
	Tasks            int `json:"tasks"`
	OpenTasks        int `json:"open_tasks"`
}

// CRMSummarize counts a record's sections.
func (a *AppDB) CRMSummarize(ctx context.Context, v CRMViewer, kind string, id int64) (*CRMRecordSummary, error) {
	if err := a.CRMRequireLevel(ctx, v, kind, id, structs.CRMLevelView); err != nil {
		return nil, err
	}
	var s CRMRecordSummary
	err := a.db.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM crm_mail_thread_links l JOIN crm_mail_threads t ON t.id = l.thread_id
				WHERE l.record_kind = $1 AND l.record_id = $2 AND t.organization_id = $3),
			COUNT(*) FILTER (WHERE a.kind = 'note'),
			COUNT(*) FILTER (WHERE a.kind IN ('meeting', 'call')),
			COUNT(*) FILTER (WHERE a.kind IN ('meeting', 'call') AND COALESCE(a.ends_at, a.occurred_at) >= NOW()
				AND a.calendar_status IS DISTINCT FROM 'cancelled'),
			COUNT(*) FILTER (WHERE a.kind = 'task'),
			COUNT(*) FILTER (WHERE a.kind = 'task' AND a.done_at IS NULL)
		FROM crm_activity_records r
		JOIN crm_activities a ON a.id = r.activity_id AND a.deleted_at IS NULL
		WHERE r.record_kind = $1 AND r.record_id = $2;
	`, kind, id, v.OrgId).Scan(&s.Emails, &s.Notes, &s.Meetings, &s.UpcomingMeetings, &s.Tasks, &s.OpenTasks)
	if err != nil {
		return nil, fmt.Errorf("error counting a CRM record's sections: %w", err)
	}
	return &s, nil
}

// CRMTeamMember is someone in the CRM who can see a record, as a meeting
// guest. Email is their connected Google account when they have one (that's
// the calendar an invitation should land on), else their account's address.
type CRMTeamMember struct {
	Id    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Level int    `json:"level"`
}

// CRMRecordTeam lists the CRM's people who can see a record: its owner and
// everyone it's shared with, directly, through a team or with everyone.
func (a *AppDB) CRMRecordTeam(ctx context.Context, v CRMViewer, kind string, id int64) ([]CRMTeamMember, error) {
	if err := a.CRMRequireLevel(ctx, v, kind, id, structs.CRMLevelView); err != nil {
		return nil, err
	}
	people, err := a.CRMPeople(ctx, v.OrgId)
	if err != nil {
		return nil, err
	}
	if len(people) == 0 {
		return []CRMTeamMember{}, nil
	}
	ids := make([]string, 0, len(people))
	for _, p := range people {
		ids = append(ids, p.Id)
	}
	rows, err := a.db.Query(ctx, fmt.Sprintf(`
		SELECT p.id, crm_level('%s', r.id, r.owner_id, p.id, false),
			COALESCE((SELECT m.email FROM crm_mail_accounts m WHERE m.user_id = p.id AND m.status = 'active' ORDER BY m.created_at LIMIT 1), '')
		FROM %s r CROSS JOIN unnest($2::text[]) p(id)
		WHERE r.id = $1 AND r.deleted_at IS NULL;
	`, kind, structs.CRMTableFor(kind)), id, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	levels := map[string]int{}
	google := map[string]string{}
	for rows.Next() {
		var pid, email string
		var level int
		if err := rows.Scan(&pid, &level, &email); err != nil {
			return nil, err
		}
		levels[pid] = level
		google[pid] = email
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []CRMTeamMember{}
	for _, p := range people {
		if levels[p.Id] <= 0 {
			continue
		}
		email := google[p.Id]
		if email == "" {
			email = p.Email
		}
		out = append(out, CRMTeamMember{Id: p.Id, Name: p.Name, Email: email, Level: levels[p.Id]})
	}
	return out, nil
}

// CRMTeamEmails is every CRM person's addresses (their own and their
// connected Google accounts'), for address suggestions.
func (a *AppDB) CRMTeamEmails(ctx context.Context, orgId int64) (map[string][]string, error) {
	people, err := a.CRMPeople(ctx, orgId)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	ids := []string{}
	for _, p := range people {
		ids = append(ids, p.Id)
		if p.Email != "" {
			out[p.Id] = append(out[p.Id], strings.ToLower(p.Email))
		}
	}
	rows, err := a.db.Query(ctx, `SELECT user_id, email FROM crm_mail_accounts WHERE user_id = ANY($1) AND status = 'active' ORDER BY created_at;`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid, email string
		if err := rows.Scan(&uid, &email); err != nil {
			return nil, err
		}
		email = strings.ToLower(email)
		dup := false
		for _, e := range out[uid] {
			dup = dup || e == email
		}
		if !dup {
			// The Workspace account first: it's the one that has the calendar.
			out[uid] = append([]string{email}, out[uid]...)
		}
	}
	return out, rows.Err()
}

// CRMContactSuggestion is a CRM contact offered while typing an address.
type CRMContactSuggestion struct {
	Id       int64    `json:"id"`
	Name     string   `json:"name"`
	Emails   []string `json:"emails"`
	JobTitle string   `json:"job_title,omitempty"`
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// CRMSuggestContacts finds visible contacts with an address whose name or
// address starts with what's typed.
func (a *AppDB) CRMSuggestContacts(ctx context.Context, v CRMViewer, q string, limit int) ([]CRMContactSuggestion, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return []CRMContactSuggestion{}, nil
	}
	pattern := likeEscape(q)
	rows, err := a.db.Query(ctx, fmt.Sprintf(`
		SELECT r.id, %s, r.emails, r.job_title
		FROM crm_contacts r
		WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND cardinality(r.emails) > 0
			AND crm_level('contact', r.id, r.owner_id, $2, $3) > 0
			AND (
				EXISTS (SELECT 1 FROM unnest(r.emails) e(addr) WHERE e.addr LIKE $4 || '%%' ESCAPE '\')
				OR LOWER(r.first_name) LIKE $4 || '%%' ESCAPE '\'
				OR LOWER(r.last_name) LIKE $4 || '%%' ESCAPE '\'
				OR LOWER(r.first_name || ' ' || r.last_name) LIKE $4 || '%%' ESCAPE '\'
			)
		ORDER BY r.updated_at DESC
		LIMIT $5;
	`, CRMTitleSQL(structs.CRMKindContact, "r")), v.OrgId, v.UserId, v.CRMAdmin, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMContactSuggestion{}
	for rows.Next() {
		var s CRMContactSuggestion
		if err := rows.Scan(&s.Id, &s.Name, &s.Emails, &s.JobTitle); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CRMContactsByEmail finds visible contacts holding an exact address.
func (a *AppDB) CRMContactsByEmail(ctx context.Context, v CRMViewer, email string) ([]CRMContactSuggestion, error) {
	rows, err := a.db.Query(ctx, fmt.Sprintf(`
		SELECT r.id, %s, r.emails, r.job_title
		FROM crm_contacts r
		WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND $4 = ANY(r.emails)
			AND crm_level('contact', r.id, r.owner_id, $2, $3) > 0
		ORDER BY r.updated_at DESC LIMIT 5;
	`, CRMTitleSQL(structs.CRMKindContact, "r")), v.OrgId, v.UserId, v.CRMAdmin, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMContactSuggestion{}
	for rows.Next() {
		var s CRMContactSuggestion
		if err := rows.Scan(&s.Id, &s.Name, &s.Emails, &s.JobTitle); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ── Calendar events ──────────────────────────────────────────────────────────

// CRMCalendarActivity is a meeting as its calendar event is written from it.
type CRMCalendarActivity struct {
	Id            int64
	Kind          string
	Title         string
	Agenda        string
	Location      string
	OccurredAt    time.Time
	EndsAt        *time.Time
	Attendees     []structs.CRMAttendee
	AccountId     *int64
	AccountUserId string
	AccountEmail  string
	EventId       string
	MeetLink      string
	Status        string
	Deleted       bool
}

const crmCalendarActivityCols = `a.id, a.kind, a.title, a.agenda, a.location, a.occurred_at, a.ends_at, a.attendees::text,
	a.calendar_account_id, COALESCE(m.user_id, ''), COALESCE(m.email, ''), a.calendar_event_id, a.meet_link, a.calendar_status,
	a.deleted_at IS NOT NULL`

func scanCalendarActivity(row pgx.Row) (*CRMCalendarActivity, error) {
	var c CRMCalendarActivity
	var attendees string
	if err := row.Scan(&c.Id, &c.Kind, &c.Title, &c.Agenda, &c.Location, &c.OccurredAt, &c.EndsAt, &attendees,
		&c.AccountId, &c.AccountUserId, &c.AccountEmail, &c.EventId, &c.MeetLink, &c.Status, &c.Deleted); err != nil {
		if err == pgx.ErrNoRows {
			return nil, ErrCRMNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(attendees), &c.Attendees)
	return &c, nil
}

// CRMActivityForCalendar reads a meeting for its calendar event, deleted or
// not (a deleted one's event is cancelled).
func (a *AppDB) CRMActivityForCalendar(ctx context.Context, orgId, id int64) (*CRMCalendarActivity, error) {
	return scanCalendarActivity(a.db.QueryRow(ctx, `
		SELECT `+crmCalendarActivityCols+`
		FROM crm_activities a LEFT JOIN crm_mail_accounts m ON m.id = a.calendar_account_id
		WHERE a.id = $1 AND a.organization_id = $2;
	`, id, orgId))
}

// CRMCalendarResult is what writing a meeting to a calendar came to.
type CRMCalendarResult struct {
	AccountId int64
	EventId   string
	Link      string
	MeetLink  string
	// Status is synced, error or cancelled.
	Status string
	Error  string
	// Attendees, when set, replaces the guest list (with Google's replies).
	Attendees []structs.CRMAttendee
}

// CRMSetActivityCalendar records a meeting's calendar event. A failure keeps
// the event it already had, so a later edit can try again.
func (a *AppDB) CRMSetActivityCalendar(ctx context.Context, id int64, res CRMCalendarResult) error {
	var attendees *string
	if res.Attendees != nil {
		encoded, _ := json.Marshal(res.Attendees)
		s := string(encoded)
		attendees = &s
	}
	_, err := a.db.Exec(ctx, `
		UPDATE crm_activities SET
			calendar_account_id = CASE WHEN $2 > 0 THEN $2 ELSE calendar_account_id END,
			calendar_event_id = CASE WHEN $3 <> '' THEN $3 ELSE calendar_event_id END,
			calendar_link = CASE WHEN $4 <> '' THEN $4 ELSE calendar_link END,
			meet_link = CASE WHEN $5 <> '' THEN $5 ELSE meet_link END,
			calendar_status = $6, calendar_error = $7, calendar_synced_at = NOW(),
			attendees = COALESCE($8::jsonb, attendees)
		WHERE id = $1;
	`, id, res.AccountId, res.EventId, res.Link, res.MeetLink, res.Status, clip(res.Error, 500), attendees)
	return err
}

// CRMCalendarToFollow lists meetings on calendars whose events may have
// changed in Google: replies come in, and an organizer can move or cancel the
// event from Google Calendar. From yesterday to two months out, least
// recently checked first, on connections that work.
func (a *AppDB) CRMCalendarToFollow(ctx context.Context, limit int) ([]*CRMCalendarActivity, error) {
	rows, err := a.db.Query(ctx, `
		SELECT `+crmCalendarActivityCols+`
		FROM crm_activities a JOIN crm_mail_accounts m ON m.id = a.calendar_account_id AND m.status = 'active'
		WHERE a.deleted_at IS NULL AND a.calendar_event_id <> '' AND a.calendar_status = 'synced'
			AND a.occurred_at > NOW() - INTERVAL '1 day' AND a.occurred_at < NOW() + INTERVAL '60 days'
		ORDER BY a.calendar_synced_at NULLS FIRST
		LIMIT $1;
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*CRMCalendarActivity{}
	for rows.Next() {
		c, err := scanCalendarActivity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CRMCalendarFollowed saves what Google says a meeting's event is now: its
// time and place when the organizer moved it there, its guests' replies, or
// that it was cancelled.
func (a *AppDB) CRMCalendarFollowed(ctx context.Context, id int64, start time.Time, end *time.Time, location string, attendees []structs.CRMAttendee, cancelled bool) error {
	encoded, _ := json.Marshal(attendees)
	status := "synced"
	if cancelled {
		status = "cancelled"
	}
	_, err := a.db.Exec(ctx, `
		UPDATE crm_activities SET occurred_at = $2, ends_at = $3, location = $4, attendees = $5::jsonb,
			calendar_status = $6, calendar_error = '', calendar_synced_at = NOW(),
			updated_at = CASE WHEN occurred_at IS DISTINCT FROM $2 OR ends_at IS DISTINCT FROM $3 OR location IS DISTINCT FROM $4
				OR calendar_status IS DISTINCT FROM $6 THEN NOW() ELSE updated_at END
		WHERE id = $1 AND deleted_at IS NULL;
	`, id, start, end, clip(location, 300), string(encoded), status)
	return err
}

// CRMCalendarTouched marks a meeting checked without changing it.
func (a *AppDB) CRMCalendarTouched(ctx context.Context, id int64) error {
	_, err := a.db.Exec(ctx, `UPDATE crm_activities SET calendar_synced_at = NOW() WHERE id = $1;`, id)
	return err
}
