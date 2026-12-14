package db

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// The timeline: notes, meetings (calls included) and tasks people log on records, and
// the events the CRM records itself.
//
// An activity can sit on several records (a call with a contact about a deal
// shows on both). Seeing it takes being able to see one of them; logging one
// takes comment on every record it goes on.

// crmMentionRe finds @mentions as the composer writes them: @[Name](user:id).
var crmMentionRe = regexp.MustCompile(`@\[([^\]]{1,120})\]\(user:([A-Za-z0-9:._\-]{1,200})\)`)

// CRMMentions returns the user ids mentioned in a body.
func CRMMentions(body string) []string {
	ids := []string{}
	for _, m := range crmMentionRe.FindAllStringSubmatch(body, 50) {
		if !slices.Contains(ids, m[2]) {
			ids = append(ids, m[2])
		}
	}
	return ids
}

// CRMActivityInput is a note, meeting or task as its form sends it. A "call"
// is taken as a meeting, as calls and meetings were combined.
// On an update, nil fields are left as they are.
type CRMActivityInput struct {
	Kind            string     `json:"kind"`
	Title           *string    `json:"title"`
	Body            *string    `json:"body"`
	OccurredAt      *time.Time `json:"occurred_at"`
	Direction       *string    `json:"direction"`
	DurationMinutes *int       `json:"duration_minutes"`
	Outcome         *string    `json:"outcome"`
	EndsAt          *time.Time `json:"ends_at"`
	Location        *string    `json:"location"`
	AssigneeId      *string    `json:"assignee_id"`
	DueAt           *time.Time `json:"due_at"`
	Priority        *string    `json:"priority"`
	ReminderAt      *time.Time `json:"reminder_at"`
	Done            *bool      `json:"done"`
	// A meeting's agenda, which its guests see, and its guests.
	Agenda    *string                `json:"agenda"`
	Attendees *[]structs.CRMAttendee `json:"attendees"`
	// ClearDue and ClearReminder remove a task's due date or reminder, which
	// a nil can't say (nil means "leave it").
	ClearDue      bool                   `json:"clear_due"`
	ClearReminder bool                   `json:"clear_reminder"`
	Records       []structs.CRMRecordRef `json:"records"`
}

func crmTrim(s *string, field string, max int) (string, error) {
	if s == nil {
		return "", nil
	}
	t := strings.TrimSpace(*s)
	if len(t) > max {
		return "", crmInvalid(field, "is too long (at most %d characters)", max)
	}
	return t, nil
}

// crmCleanAttendees checks a meeting's guest list: real addresses, each
// once, at most a hundred.
func crmCleanAttendees(list []structs.CRMAttendee) ([]structs.CRMAttendee, error) {
	if len(list) > 100 {
		return nil, crmInvalid("attendees", "invite at most 100 people")
	}
	out := []structs.CRMAttendee{}
	seen := map[string]bool{}
	for _, a := range list {
		email := strings.ToLower(strings.TrimSpace(a.Email))
		if parsed, err := mail.ParseAddress(email); err != nil || parsed.Address != email || !strings.Contains(email[strings.LastIndex(email, "@")+1:], ".") {
			return nil, crmInvalid("attendees", "%q isn't an email address", a.Email)
		}
		if seen[email] {
			continue
		}
		seen[email] = true
		name := strings.TrimSpace(a.Name)
		if len(name) > 200 {
			name = name[:200]
		}
		kind := a.Kind
		switch kind {
		case "team", "contact", "guest":
		default:
			kind = "guest"
		}
		response := a.Response
		switch response {
		case "", "needsAction", "accepted", "declined", "tentative":
		default:
			response = ""
		}
		out = append(out, structs.CRMAttendee{Email: email, Name: name, Kind: kind, UserId: strings.TrimSpace(a.UserId), ContactId: a.ContactId, Response: response})
	}
	return out, nil
}

// CRMActivityWrite says who a new or changed activity should notify.
type CRMActivityWrite struct {
	Id int64
	// Mentioned are people newly mentioned who can see the record.
	Mentioned []string
	// Assigned is set when a task was just given to someone else.
	Assigned string
	Title    string
	Records  []structs.CRMRecordRef
}

// crmCanSee is whether a user who is not the viewer can see a record.
func crmCanSee(ctx context.Context, tx pgx.Tx, userId string, kind string, id int64) (bool, error) {
	var level int
	err := tx.QueryRow(ctx, fmt.Sprintf(`
		SELECT crm_level('%s', r.id, r.owner_id, $2, false) FROM %s r WHERE r.id = $1 AND r.deleted_at IS NULL;
	`, kind, structs.CRMTableFor(kind)), id, userId).Scan(&level)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	return level > 0, err
}

// CRMCreateActivity logs an activity on records the caller holds comment on.
func (a *AppDB) CRMCreateActivity(ctx context.Context, v CRMViewer, in CRMActivityInput) (*CRMActivityWrite, error) {
	// Calls and meetings are one thing now: a call is logged as a meeting.
	if in.Kind == "call" {
		in.Kind = "meeting"
		if in.Title == nil || strings.TrimSpace(*in.Title) == "" {
			call := "Call"
			in.Title = &call
		}
	}
	switch in.Kind {
	case "note", "meeting", "task":
	default:
		return nil, crmInvalid("kind", "log a note, meeting or task")
	}
	if len(in.Records) == 0 || len(in.Records) > 20 {
		return nil, crmInvalid("records", "log it on at least one record")
	}
	title, err := crmTrim(in.Title, "title", 300)
	if err != nil {
		return nil, err
	}
	body, err := crmTrim(in.Body, "body", 50000)
	if err != nil {
		return nil, err
	}
	if in.Kind == "task" && title == "" {
		return nil, crmInvalid("title", "a task needs a title")
	}
	if in.Kind == "note" && body == "" {
		return nil, crmInvalid("body", "a note needs some text")
	}
	direction, _ := crmTrim(in.Direction, "direction", 20)
	if direction != "" && direction != "inbound" && direction != "outbound" {
		return nil, crmInvalid("direction", "a call is inbound or outbound")
	}
	outcome, err := crmTrim(in.Outcome, "outcome", 200)
	if err != nil {
		return nil, err
	}
	location, err := crmTrim(in.Location, "location", 300)
	if err != nil {
		return nil, err
	}
	priority, _ := crmTrim(in.Priority, "priority", 10)
	if priority != "" && priority != "low" && priority != "medium" && priority != "high" {
		return nil, crmInvalid("priority", "low, medium or high")
	}
	if in.DurationMinutes != nil && (*in.DurationMinutes < 0 || *in.DurationMinutes > 24*60) {
		return nil, crmInvalid("duration_minutes", "is out of range")
	}
	agenda, err := crmTrim(in.Agenda, "agenda", 8000)
	if err != nil {
		return nil, err
	}
	attendees := []structs.CRMAttendee{}
	if in.Attendees != nil && in.Kind == "meeting" {
		if attendees, err = crmCleanAttendees(*in.Attendees); err != nil {
			return nil, err
		}
	}
	attendeesJSON, _ := json.Marshal(attendees)
	if in.EndsAt != nil && in.OccurredAt != nil && in.EndsAt.Before(*in.OccurredAt) {
		return nil, crmInvalid("ends_at", "ends before it starts")
	}
	occurred := time.Now()
	if in.OccurredAt != nil {
		occurred = *in.OccurredAt
	}
	assignee := ""
	if in.Kind == "task" {
		assignee = v.UserId
		if in.AssigneeId != nil && strings.TrimSpace(*in.AssigneeId) != "" {
			assignee = strings.TrimSpace(*in.AssigneeId)
		}
	}
	var doneAt *time.Time
	if in.Kind == "task" && in.Done != nil && *in.Done {
		now := time.Now()
		doneAt = &now
	}

	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	refs := []structs.CRMRecordRef{}
	for _, r := range in.Records {
		if !structs.IsCRMKind(r.Kind) {
			return nil, crmInvalid("records", "isn't a kind of record")
		}
		level, err := crmRecordLevel(ctx, tx, v, r.Kind, r.Id, false)
		if err != nil {
			return nil, err
		}
		if err := crmCheckLevel(level, structs.CRMLevelComment); err != nil {
			return nil, err
		}
		var title string
		if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT %s FROM %s r WHERE r.id = $1;`, CRMTitleSQL(r.Kind, "r"), structs.CRMTableFor(r.Kind)), r.Id).Scan(&title); err != nil {
			return nil, err
		}
		refs = append(refs, structs.CRMRecordRef{Kind: r.Kind, Id: r.Id, Title: title})
	}
	if assignee != "" && assignee != v.UserId {
		ok, err := crmCanSee(ctx, tx, assignee, refs[0].Kind, refs[0].Id)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, crmInvalid("assignee_id", "they can't see this record; share it with them first")
		}
	}

	mentions := CRMMentions(body)
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO crm_activities (organization_id, kind, author_id, acting_as_id, via, title, body, occurred_at,
			direction, duration_minutes, outcome, ends_at, location, assignee_id, due_at, priority, reminder_at, done_at, mentions,
			agenda, attendees)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7, $8, $9, $10, $11, $12, $13, NULLIF($14, ''), $15, $16, $17, $18, $19, $20, $21::jsonb)
		RETURNING id;
	`, v.OrgId, in.Kind, v.actor(), v.actingAs(), v.via(), title, body, occurred,
		direction, in.DurationMinutes, outcome, in.EndsAt, location, assignee, in.DueAt, priority, in.ReminderAt, doneAt, mentions,
		agenda, string(attendeesJSON)).Scan(&id); err != nil {
		return nil, fmt.Errorf("error logging CRM activity: %w", err)
	}
	for _, r := range refs {
		if _, err := tx.Exec(ctx, `INSERT INTO crm_activity_records (activity_id, record_kind, record_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;`, id, r.Kind, r.Id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET updated_at = NOW() WHERE id = $1;`, structs.CRMTableFor(r.Kind)), r.Id); err != nil {
			return nil, err
		}
	}

	out := &CRMActivityWrite{Id: id, Title: title, Records: refs}
	for _, m := range mentions {
		if m == v.UserId {
			continue
		}
		if ok, err := crmCanSee(ctx, tx, m, refs[0].Kind, refs[0].Id); err == nil && ok {
			out.Mentioned = append(out.Mentioned, m)
		}
	}
	if in.Kind == "task" && assignee != v.UserId {
		out.Assigned = assignee
	}
	return out, tx.Commit(ctx)
}

// crmActivityAccess is the caller's standing on one activity: whether they
// can see it (some record it's on), and whether they may change it (its
// author, its assignee for done, or someone who manages a record it's on).
func crmActivityAccess(ctx context.Context, tx pgx.Tx, v CRMViewer, id int64) (see bool, edit bool, assignee bool, kind string, err error) {
	var author, assigneeId *string
	if err = tx.QueryRow(ctx, `
		SELECT kind, author_id, assignee_id FROM crm_activities WHERE id = $1 AND organization_id = $2 AND deleted_at IS NULL FOR UPDATE;
	`, id, v.OrgId).Scan(&kind, &author, &assigneeId); err != nil {
		if err == pgx.ErrNoRows {
			return false, false, false, "", nil
		}
		return
	}
	rows, err := tx.Query(ctx, `SELECT record_kind, record_id FROM crm_activity_records WHERE activity_id = $1;`, id)
	if err != nil {
		return
	}
	type ref struct {
		kind string
		id   int64
	}
	refs := []ref{}
	for rows.Next() {
		var r ref
		if err = rows.Scan(&r.kind, &r.id); err != nil {
			rows.Close()
			return
		}
		refs = append(refs, r)
	}
	rows.Close()
	maxLevel := 0
	for _, r := range refs {
		level, lerr := crmRecordLevel(ctx, tx, v, r.kind, r.id, false)
		if lerr != nil {
			err = lerr
			return
		}
		if level > maxLevel {
			maxLevel = level
		}
	}
	isAuthor := author != nil && (*author == v.UserId || *author == v.actor())
	assignee = assigneeId != nil && *assigneeId == v.UserId
	see = maxLevel > 0 || assignee
	edit = (isAuthor && maxLevel >= structs.CRMLevelComment) || maxLevel >= structs.CRMLevelManage
	return
}

// CRMUpdateActivity changes an activity. Its assignee may only mark a task
// done or not done.
func (a *AppDB) CRMUpdateActivity(ctx context.Context, v CRMViewer, id int64, in CRMActivityInput) (*CRMActivityWrite, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	see, edit, isAssignee, kind, err := crmActivityAccess(ctx, tx, v, id)
	if err != nil {
		return nil, err
	}
	if !see {
		return nil, ErrCRMNotFound
	}
	onlyDone := in.Done != nil && in.Title == nil && in.Body == nil && in.OccurredAt == nil && in.Direction == nil &&
		in.DurationMinutes == nil && in.Outcome == nil && in.EndsAt == nil && in.Location == nil &&
		in.AssigneeId == nil && in.DueAt == nil && in.Priority == nil && in.ReminderAt == nil && !in.ClearDue && !in.ClearReminder &&
		in.Agenda == nil && in.Attendees == nil
	if !edit && !(isAssignee && onlyDone) {
		return nil, ErrCRMForbidden
	}

	sets := []string{"updated_at = NOW()"}
	args := []any{id}
	add := func(col string, value any) {
		args = append(args, value)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	out := &CRMActivityWrite{Id: id}
	if in.Title != nil {
		t, err := crmTrim(in.Title, "title", 300)
		if err != nil {
			return nil, err
		}
		if kind == "task" && t == "" {
			return nil, crmInvalid("title", "a task needs a title")
		}
		add("title", t)
		out.Title = t
	}
	if in.Body != nil {
		b, err := crmTrim(in.Body, "body", 50000)
		if err != nil {
			return nil, err
		}
		var before []string
		if err := tx.QueryRow(ctx, `SELECT mentions FROM crm_activities WHERE id = $1;`, id).Scan(&before); err != nil {
			return nil, err
		}
		mentions := CRMMentions(b)
		add("body", b)
		add("mentions", mentions)
		for _, m := range mentions {
			if !slices.Contains(before, m) && m != v.UserId {
				out.Mentioned = append(out.Mentioned, m)
			}
		}
	}
	if in.OccurredAt != nil {
		add("occurred_at", *in.OccurredAt)
	}
	if in.Direction != nil {
		d := strings.TrimSpace(*in.Direction)
		if d != "" && d != "inbound" && d != "outbound" {
			return nil, crmInvalid("direction", "a call is inbound or outbound")
		}
		add("direction", d)
	}
	if in.DurationMinutes != nil {
		if *in.DurationMinutes < 0 || *in.DurationMinutes > 24*60 {
			return nil, crmInvalid("duration_minutes", "is out of range")
		}
		add("duration_minutes", *in.DurationMinutes)
	}
	if in.Outcome != nil {
		o, err := crmTrim(in.Outcome, "outcome", 200)
		if err != nil {
			return nil, err
		}
		add("outcome", o)
	}
	if in.EndsAt != nil {
		add("ends_at", *in.EndsAt)
	}
	if in.Agenda != nil {
		g, err := crmTrim(in.Agenda, "agenda", 8000)
		if err != nil {
			return nil, err
		}
		add("agenda", g)
	}
	if in.Attendees != nil {
		list, err := crmCleanAttendees(*in.Attendees)
		if err != nil {
			return nil, err
		}
		encoded, _ := json.Marshal(list)
		args = append(args, string(encoded))
		sets = append(sets, fmt.Sprintf("attendees = $%d::jsonb", len(args)))
	}
	if in.Location != nil {
		l, err := crmTrim(in.Location, "location", 300)
		if err != nil {
			return nil, err
		}
		add("location", l)
	}
	if in.Priority != nil {
		p := strings.TrimSpace(*in.Priority)
		if p != "" && p != "low" && p != "medium" && p != "high" {
			return nil, crmInvalid("priority", "low, medium or high")
		}
		add("priority", p)
	}
	if in.DueAt != nil {
		add("due_at", *in.DueAt)
	}
	if in.ReminderAt != nil {
		add("reminder_at", *in.ReminderAt)
		sets = append(sets, "reminded_at = NULL")
	} else if in.ClearReminder {
		sets = append(sets, "reminder_at = NULL", "reminded_at = NULL")
	}
	if in.DueAt == nil && in.ClearDue {
		sets = append(sets, "due_at = NULL")
	}
	if in.AssigneeId != nil {
		assignee := strings.TrimSpace(*in.AssigneeId)
		if assignee != "" && assignee != v.UserId {
			var rk string
			var rid int64
			if err := tx.QueryRow(ctx, `SELECT record_kind, record_id FROM crm_activity_records WHERE activity_id = $1 LIMIT 1;`, id).Scan(&rk, &rid); err != nil {
				return nil, err
			}
			ok, err := crmCanSee(ctx, tx, assignee, rk, rid)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, crmInvalid("assignee_id", "they can't see this record; share it with them first")
			}
			out.Assigned = assignee
		}
		args = append(args, assignee)
		sets = append(sets, fmt.Sprintf("assignee_id = NULLIF($%d, '')", len(args)))
	}
	if in.Done != nil {
		if *in.Done {
			sets = append(sets, "done_at = COALESCE(done_at, NOW())")
		} else {
			sets = append(sets, "done_at = NULL")
		}
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE crm_activities SET %s WHERE id = $1;`, strings.Join(sets, ", ")), args...); err != nil {
		return nil, err
	}
	if v.actingAs() != "" {
		if err := insertCRMAudit(ctx, tx, CRMAuditEntry{OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
			Action: "activity.updated", SubjectKind: "activity", SubjectId: fmt.Sprint(id)}); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit(ctx)
}

// CRMDeleteActivity removes an activity its author or a record's manager
// no longer wants.
func (a *AppDB) CRMDeleteActivity(ctx context.Context, v CRMViewer, id int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	see, edit, _, _, err := crmActivityAccess(ctx, tx, v, id)
	if err != nil {
		return err
	}
	if !see {
		return ErrCRMNotFound
	}
	if !edit {
		return ErrCRMForbidden
	}
	if _, err := tx.Exec(ctx, `UPDATE crm_activities SET deleted_at = NOW() WHERE id = $1;`, id); err != nil {
		return err
	}
	if err := insertCRMAudit(ctx, tx, CRMAuditEntry{OrganizationId: v.OrgId, ActorId: v.actor(), ActingAsId: v.actingAs(), Via: v.via(),
		Action: "activity.deleted", SubjectKind: "activity", SubjectId: fmt.Sprint(id)}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// crmActivitySelect reads activities with their people; the caller adds the
// FROM's conditions. Columns match scanCRMActivity.
const crmActivitySelect = `
	SELECT a.id, a.kind, a.via, a.title, a.body, a.occurred_at, a.direction, a.duration_minutes, a.outcome,
		a.ends_at, a.location, a.due_at, a.priority, a.reminder_at, a.done_at, a.created_at, a.updated_at,
		au.id, COALESCE(NULLIF(au.contact_name, ''), au.contact_email, au.id), COALESCE(au.contact_email, ''),
		aa.id, COALESCE(NULLIF(aa.contact_name, ''), aa.contact_email, aa.id), COALESCE(aa.contact_email, ''),
		asg.id, COALESCE(NULLIF(asg.contact_name, ''), asg.contact_email, asg.id), COALESCE(asg.contact_email, ''),
		COALESCE((
			SELECT jsonb_agg(jsonb_build_object('kind', ar.record_kind, 'id', ar.record_id))
			FROM crm_activity_records ar WHERE ar.activity_id = a.id
		), '[]'::jsonb)::text,
		a.agenda, a.attendees::text, COALESCE(cal.email, ''), COALESCE(cal.user_id, ''), a.calendar_link, a.meet_link,
		a.calendar_status, a.calendar_error, a.calendar_synced_at
	FROM crm_activities a
	LEFT JOIN users au ON au.id = a.author_id
	LEFT JOIN users aa ON aa.id = a.acting_as_id
	LEFT JOIN users asg ON asg.id = a.assignee_id
	LEFT JOIN crm_mail_accounts cal ON cal.id = a.calendar_account_id`

func crmPersonOf(id, name, email *string) *structs.CRMPerson {
	if id == nil {
		return nil
	}
	return &structs.CRMPerson{Id: *id, Name: *name, Email: *email}
}

func scanCRMActivity(rows pgx.Rows) (*structs.CRMActivity, []structs.CRMRecordRef, error) {
	var act structs.CRMActivity
	var auId, auName, auEmail, aaId, aaName, aaEmail, asId, asName, asEmail *string
	var refsRaw, attendeesRaw, calEmail, calOwner, calLink, meetLink, calStatus, calError string
	var calSynced *time.Time
	if err := rows.Scan(&act.Id, &act.Kind, &act.Via, &act.Title, &act.Body, &act.OccurredAt, &act.Direction,
		&act.DurationMinutes, &act.Outcome, &act.EndsAt, &act.Location, &act.DueAt, &act.Priority, &act.ReminderAt,
		&act.DoneAt, &act.CreatedAt, &act.UpdatedAt,
		&auId, &auName, &auEmail, &aaId, &aaName, &aaEmail, &asId, &asName, &asEmail, &refsRaw,
		&act.Agenda, &attendeesRaw, &calEmail, &calOwner, &calLink, &meetLink, &calStatus, &calError, &calSynced); err != nil {
		return nil, nil, err
	}
	// A call logged before calls and meetings were combined reads as a meeting.
	if act.Kind == "call" {
		act.Kind = "meeting"
	}
	_ = json.Unmarshal([]byte(attendeesRaw), &act.Attendees)
	if calStatus != "" {
		act.Calendar = &structs.CRMActivityCalendar{AccountEmail: calEmail, EventLink: calLink, MeetLink: meetLink,
			Status: calStatus, Error: calError, SyncedAt: calSynced}
		act.CalendarOwner = calOwner
	}
	act.Author = crmPersonOf(auId, auName, auEmail)
	act.ActingAs = crmPersonOf(aaId, aaName, aaEmail)
	act.Assignee = crmPersonOf(asId, asName, asEmail)
	refs := []structs.CRMRecordRef{}
	_ = json.Unmarshal([]byte(refsRaw), &refs)
	return &act, refs, nil
}

// crmResolveRefs fills in titles for the refs the viewer can see and drops
// the rest, for a batch of activities.
func (a *AppDB) crmResolveRefs(ctx context.Context, v CRMViewer, lists [][]structs.CRMRecordRef) ([][]structs.CRMRecordRef, map[string]int, error) {
	byKind := map[string][]int64{}
	for _, list := range lists {
		for _, r := range list {
			byKind[r.Kind] = append(byKind[r.Kind], r.Id)
		}
	}
	titles := map[string]structs.CRMRecordRef{}
	levels := map[string]int{}
	for kind, ids := range byKind {
		refs, err := a.CRMRecordRefs(ctx, v, kind, ids)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range refs {
			titles[fmt.Sprintf("%s:%d", kind, r.Id)] = r
		}
		rows, err := a.db.Query(ctx, fmt.Sprintf(`
			SELECT r.id, crm_level('%s', r.id, r.owner_id, $2, $3) FROM %s r WHERE r.id = ANY($1);
		`, kind, structs.CRMTableFor(kind)), ids, v.UserId, v.CRMAdmin)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var id int64
			var level int
			if err := rows.Scan(&id, &level); err != nil {
				rows.Close()
				return nil, nil, err
			}
			levels[fmt.Sprintf("%s:%d", kind, id)] = v.Cap(level)
		}
		rows.Close()
	}
	out := make([][]structs.CRMRecordRef, len(lists))
	for i, list := range lists {
		out[i] = []structs.CRMRecordRef{}
		for _, r := range list {
			if t, ok := titles[fmt.Sprintf("%s:%d", r.Kind, r.Id)]; ok {
				out[i] = append(out[i], t)
			}
		}
	}
	return out, levels, nil
}

// crmFinishActivities attaches visible records and the viewer's edit right.
func (a *AppDB) crmFinishActivities(ctx context.Context, v CRMViewer, acts []*structs.CRMActivity, refs [][]structs.CRMRecordRef) error {
	resolved, levels, err := a.crmResolveRefs(ctx, v, refs)
	if err != nil {
		return err
	}
	for i, act := range acts {
		act.Records = resolved[i]
		maxLevel := 0
		for _, r := range refs[i] {
			if l := levels[fmt.Sprintf("%s:%d", r.Kind, r.Id)]; l > maxLevel {
				maxLevel = l
			}
		}
		isAuthor := act.Author != nil && (act.Author.Id == v.UserId || act.Author.Id == v.actor())
		act.CanEdit = (isAuthor && maxLevel >= structs.CRMLevelComment) || maxLevel >= structs.CRMLevelManage
		if act.Calendar != nil {
			// During a warp the calendar is never the viewer's: an admin can't
			// change someone's calendar by working as them.
			act.Calendar.Mine = act.CalendarOwner != "" && act.CalendarOwner == v.UserId && v.actingAs() == ""
		}
	}
	return nil
}

// CRMTimeline returns a record's timeline, newest first, before a time.
// `extra` adds entries from elsewhere (linked mail threads).
func (a *AppDB) CRMTimeline(ctx context.Context, v CRMViewer, kind string, id int64, before *time.Time, limit int, extra func(ctx context.Context, before *time.Time, limit int) ([]structs.CRMTimelineItem, error)) ([]structs.CRMTimelineItem, error) {
	if err := a.CRMRequireLevel(ctx, v, kind, id, structs.CRMLevelView); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	cutoff := time.Now().Add(24 * time.Hour * 3650)
	if before != nil {
		cutoff = *before
	}

	items := []structs.CRMTimelineItem{}

	rows, err := a.db.Query(ctx, crmActivitySelect+`
		JOIN crm_activity_records r ON r.activity_id = a.id AND r.record_kind = $1 AND r.record_id = $2
		WHERE a.deleted_at IS NULL AND a.occurred_at < $3
		ORDER BY a.occurred_at DESC
		LIMIT $4;
	`, kind, id, cutoff, limit)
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
	if err := a.crmFinishActivities(ctx, v, acts, refs); err != nil {
		return nil, err
	}
	for _, act := range acts {
		items = append(items, structs.CRMTimelineItem{Type: "activity", At: act.OccurredAt, Activity: act})
	}

	events, err := a.crmEvents(ctx, `e.record_kind = $1 AND e.record_id = $2 AND e.created_at < $3`, []any{kind, id, cutoff}, limit)
	if err != nil {
		return nil, err
	}
	if err := a.CRMNameLinkedRecords(ctx, v, events); err != nil {
		return nil, err
	}
	for _, e := range events {
		items = append(items, structs.CRMTimelineItem{Type: "event", At: e.CreatedAt, Event: e})
	}

	if extra != nil {
		more, err := extra(ctx, &cutoff, limit)
		if err != nil {
			return nil, err
		}
		items = append(items, more...)
	}

	sort.SliceStable(items, func(i, j int) bool { return items[i].At.After(items[j].At) })
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// CRMNameLinkedRecords fills in the other record's title on link events,
// for the reader: the title when they can see that record, otherwise
// "hidden" and no name.
func (a *AppDB) CRMNameLinkedRecords(ctx context.Context, v CRMViewer, events []*structs.CRMEvent) error {
	byKind := map[string][]int64{}
	for _, e := range events {
		if e.Kind != "linked" && e.Kind != "unlinked" {
			continue
		}
		kind, _ := e.Detail["kind"].(string)
		id, _ := e.Detail["id"].(float64)
		if structs.IsCRMKind(kind) && id > 0 {
			byKind[kind] = append(byKind[kind], int64(id))
		}
	}
	titles := map[string]string{}
	for kind, ids := range byKind {
		refs, err := a.CRMRecordRefs(ctx, v, kind, ids)
		if err != nil {
			return err
		}
		for _, r := range refs {
			titles[fmt.Sprintf("%s:%d", kind, r.Id)] = r.Title
		}
	}
	for _, e := range events {
		if e.Kind != "linked" && e.Kind != "unlinked" {
			continue
		}
		kind, _ := e.Detail["kind"].(string)
		id, _ := e.Detail["id"].(float64)
		if title, ok := titles[fmt.Sprintf("%s:%d", kind, int64(id))]; ok {
			e.Detail["title"] = title
		} else {
			delete(e.Detail, "title")
			e.Detail["hidden"] = true
		}
	}
	return nil
}

func (a *AppDB) crmEvents(ctx context.Context, where string, args []any, limit int) ([]*structs.CRMEvent, error) {
	args = append(args, limit)
	rows, err := a.db.Query(ctx, fmt.Sprintf(`
		SELECT e.id, e.kind, e.via, e.detail::text, e.record_kind, e.record_id, e.created_at,
			au.id, COALESCE(NULLIF(au.contact_name, ''), au.contact_email, au.id), COALESCE(au.contact_email, ''),
			aa.id, COALESCE(NULLIF(aa.contact_name, ''), aa.contact_email, aa.id), COALESCE(aa.contact_email, '')
		FROM crm_events e
		LEFT JOIN users au ON au.id = e.actor_id
		LEFT JOIN users aa ON aa.id = e.acting_as_id
		WHERE %s
		ORDER BY e.created_at DESC
		LIMIT $%d;
	`, where, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []*structs.CRMEvent{}
	for rows.Next() {
		var e structs.CRMEvent
		var detail string
		var auId, auName, auEmail, aaId, aaName, aaEmail *string
		if err := rows.Scan(&e.Id, &e.Kind, &e.Via, &detail, &e.Record.Kind, &e.Record.Id, &e.CreatedAt,
			&auId, &auName, &auEmail, &aaId, &aaName, &aaEmail); err != nil {
			return nil, err
		}
		e.Detail = map[string]any{}
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		e.Actor = crmPersonOf(auId, auName, auEmail)
		e.ActingAs = crmPersonOf(aaId, aaName, aaEmail)
		events = append(events, &e)
	}
	return events, rows.Err()
}

// CRMTaskQuery narrows the tasks list.
type CRMTaskQuery struct {
	// Scope: mine (assigned to me), created (by me for others), all (visible).
	Scope string
	// Status: open, done, all.
	Status string
	// Due: overdue, today, week, later, none, or empty for any.
	Due string
	// Record narrows to one record's tasks.
	RecordKind string
	RecordId   int64
	Limit      int
}

// CRMListTasks lists tasks the caller can see: on records they can see, or
// assigned to them.
func (a *AppDB) CRMListTasks(ctx context.Context, v CRMViewer, q CRMTaskQuery) ([]*structs.CRMActivity, error) {
	where := []string{"a.organization_id = $1", "a.kind = 'task'", "a.deleted_at IS NULL"}
	args := []any{v.OrgId, v.UserId, v.CRMAdmin}
	visible := `(a.assignee_id = $2 OR EXISTS (
		SELECT 1 FROM crm_activity_records ar
		LEFT JOIN crm_companies c ON ar.record_kind = 'company' AND c.id = ar.record_id AND c.deleted_at IS NULL
		LEFT JOIN crm_contacts p ON ar.record_kind = 'contact' AND p.id = ar.record_id AND p.deleted_at IS NULL
		LEFT JOIN crm_deals d ON ar.record_kind = 'deal' AND d.id = ar.record_id AND d.deleted_at IS NULL
		WHERE ar.activity_id = a.id AND (
			(c.id IS NOT NULL AND crm_level('company', c.id, c.owner_id, $2, $3) > 0) OR
			(p.id IS NOT NULL AND crm_level('contact', p.id, p.owner_id, $2, $3) > 0) OR
			(d.id IS NOT NULL AND crm_level('deal', d.id, d.owner_id, $2, $3) > 0)
		)
	))`
	where = append(where, visible)
	switch q.Scope {
	case "", "mine":
		where = append(where, "a.assignee_id = $2")
	case "created":
		where = append(where, "a.author_id = $2 AND a.assignee_id IS DISTINCT FROM $2")
	case "all":
	default:
		return nil, crmInvalid("scope", "mine, created or all")
	}
	switch q.Status {
	case "", "open":
		where = append(where, "a.done_at IS NULL")
	case "done":
		where = append(where, "a.done_at IS NOT NULL")
	case "all":
	}
	la := "(NOW() AT TIME ZONE 'America/Los_Angeles')::date"
	due := "(a.due_at AT TIME ZONE 'America/Los_Angeles')::date"
	switch q.Due {
	case "overdue":
		where = append(where, fmt.Sprintf("a.due_at IS NOT NULL AND %s < %s", due, la))
	case "today":
		where = append(where, fmt.Sprintf("%s = %s", due, la))
	case "week":
		where = append(where, fmt.Sprintf("%s BETWEEN %s AND %s + 7", due, la, la))
	case "later":
		where = append(where, fmt.Sprintf("%s > %s + 7", due, la))
	case "none":
		where = append(where, "a.due_at IS NULL")
	}
	if q.RecordKind != "" && q.RecordId > 0 {
		args = append(args, q.RecordKind, q.RecordId)
		where = append(where, fmt.Sprintf("EXISTS (SELECT 1 FROM crm_activity_records ar2 WHERE ar2.activity_id = a.id AND ar2.record_kind = $%d AND ar2.record_id = $%d)", len(args)-1, len(args)))
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	order := "a.done_at IS NOT NULL, a.due_at ASC NULLS LAST, a.created_at DESC"
	if q.Status == "done" {
		order = "a.done_at DESC"
	}
	rows, err := a.db.Query(ctx, fmt.Sprintf(`%s WHERE %s ORDER BY %s LIMIT %d;`, crmActivitySelect, strings.Join(where, " AND "), order, limit), args...)
	if err != nil {
		return nil, fmt.Errorf("error listing CRM tasks: %w", err)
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
	if err := a.crmFinishActivities(ctx, v, acts, refs); err != nil {
		return nil, err
	}
	return acts, nil
}

// CRMReminder is a task whose reminder is due.
type CRMReminder struct {
	ActivityId int64
	AssigneeId string
	Title      string
	DueAt      *time.Time
	RecordKind string
	RecordId   int64
}

// CRMClaimDueReminders marks due reminders as sent and returns them, so a
// reminder goes out once even if the job runs twice.
func (a *AppDB) CRMClaimDueReminders(ctx context.Context, limit int) ([]CRMReminder, error) {
	rows, err := a.db.Query(ctx, `
		UPDATE crm_activities a SET reminded_at = NOW()
		WHERE a.id IN (
			SELECT id FROM crm_activities
			WHERE kind = 'task' AND deleted_at IS NULL AND done_at IS NULL AND reminded_at IS NULL
				AND reminder_at IS NOT NULL AND reminder_at <= NOW() AND assignee_id IS NOT NULL
			ORDER BY reminder_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING a.id, a.assignee_id, a.title, a.due_at,
			COALESCE((SELECT record_kind FROM crm_activity_records WHERE activity_id = a.id LIMIT 1), ''),
			COALESCE((SELECT record_id FROM crm_activity_records WHERE activity_id = a.id LIMIT 1), 0);
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CRMReminder{}
	for rows.Next() {
		var r CRMReminder
		if err := rows.Scan(&r.ActivityId, &r.AssigneeId, &r.Title, &r.DueAt, &r.RecordKind, &r.RecordId); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ── The dashboard ────────────────────────────────────────────────────────────

// CRMStageTotal is one stage's open deals.
type CRMStageTotal struct {
	StageId     int64            `json:"stage_id"`
	Name        string           `json:"name"`
	Outcome     string           `json:"outcome"`
	Probability int              `json:"probability"`
	Count       int              `json:"count"`
	Amounts     map[string]int64 `json:"amounts"`
}

// CRMDashboard is the figures on the CRM's front page, all from records the
// caller can see.
type CRMDashboard struct {
	Counts struct {
		Contacts      int `json:"contacts"`
		Organizations int `json:"organizations"`
		OpenDeals     int `json:"open_deals"`
		SharedWithMe  int `json:"shared_with_me"`
		TasksOverdue  int `json:"tasks_overdue"`
		TasksToday    int `json:"tasks_today"`
	} `json:"counts"`
	PipelineId   int64                  `json:"pipeline_id"`
	PipelineName string                 `json:"pipeline_name"`
	Stages       []CRMStageTotal        `json:"stages"`
	WonThisMonth map[string]int64       `json:"won_this_month"`
	Closing      []structs.CRMRecord    `json:"closing"`
	Tasks        []*structs.CRMActivity `json:"tasks"`
	Recent       []*structs.CRMEvent    `json:"recent"`
}

// CRMBuildDashboard computes the dashboard for one pipeline (zero: the first).
func (a *AppDB) CRMBuildDashboard(ctx context.Context, v CRMViewer, pipelineId int64) (*CRMDashboard, error) {
	d := &CRMDashboard{Stages: []CRMStageTotal{}, WonThisMonth: map[string]int64{}}
	pipelines, err := a.CRMListPipelines(ctx, v.OrgId)
	if err != nil {
		return nil, err
	}
	var pipeline *structs.CRMPipeline
	for i := range pipelines {
		if pipelineId == 0 || pipelines[i].Id == pipelineId {
			pipeline = &pipelines[i]
			break
		}
	}

	if err := a.db.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM crm_contacts r WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND crm_level('contact', r.id, r.owner_id, $2, $3) > 0),
			(SELECT COUNT(*) FROM crm_companies r WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND crm_level('company', r.id, r.owner_id, $2, $3) > 0),
			(SELECT COUNT(*) FROM crm_deals r JOIN crm_stages s ON s.id = r.stage_id WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND s.outcome = 'open' AND crm_level('deal', r.id, r.owner_id, $2, $3) > 0),
			(SELECT COUNT(*) FROM (
				SELECT r.id FROM crm_contacts r WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND r.owner_id IS DISTINCT FROM $2 AND crm_level('contact', r.id, r.owner_id, $2, $3) > 0
				UNION ALL SELECT r.id FROM crm_companies r WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND r.owner_id IS DISTINCT FROM $2 AND crm_level('company', r.id, r.owner_id, $2, $3) > 0
				UNION ALL SELECT r.id FROM crm_deals r WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND r.owner_id IS DISTINCT FROM $2 AND crm_level('deal', r.id, r.owner_id, $2, $3) > 0
			) shared),
			(SELECT COUNT(*) FROM crm_activities a WHERE a.organization_id = $1 AND a.kind = 'task' AND a.deleted_at IS NULL AND a.done_at IS NULL AND a.assignee_id = $2
				AND (a.due_at AT TIME ZONE 'America/Los_Angeles')::date < (NOW() AT TIME ZONE 'America/Los_Angeles')::date),
			(SELECT COUNT(*) FROM crm_activities a WHERE a.organization_id = $1 AND a.kind = 'task' AND a.deleted_at IS NULL AND a.done_at IS NULL AND a.assignee_id = $2
				AND (a.due_at AT TIME ZONE 'America/Los_Angeles')::date = (NOW() AT TIME ZONE 'America/Los_Angeles')::date);
	`, v.OrgId, v.UserId, v.CRMAdmin).Scan(&d.Counts.Contacts, &d.Counts.Organizations, &d.Counts.OpenDeals,
		&d.Counts.SharedWithMe, &d.Counts.TasksOverdue, &d.Counts.TasksToday); err != nil {
		return nil, fmt.Errorf("error counting the CRM dashboard: %w", err)
	}

	if pipeline != nil {
		d.PipelineId, d.PipelineName = pipeline.Id, pipeline.Name
		totals := map[int64]*CRMStageTotal{}
		for _, s := range pipeline.Stages {
			t := &CRMStageTotal{StageId: s.Id, Name: s.Name, Outcome: s.Outcome, Probability: s.Probability, Amounts: map[string]int64{}}
			totals[s.Id] = t
		}
		rows, err := a.db.Query(ctx, `
			SELECT r.stage_id, r.currency, COUNT(*), COALESCE(SUM(r.amount_cents), 0)
			FROM crm_deals r
			JOIN crm_stages st ON st.id = r.stage_id
			WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND r.pipeline_id = $4
				-- Closed stages count the last 90 days, so a year of won
				-- deals doesn't dwarf what's open now.
				AND (st.outcome = 'open' OR r.closed_at > NOW() - INTERVAL '90 days')
				AND crm_level('deal', r.id, r.owner_id, $2, $3) > 0
			GROUP BY r.stage_id, r.currency;
		`, v.OrgId, v.UserId, v.CRMAdmin, pipeline.Id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var stage int64
			var currency string
			var count int
			var sum int64
			if err := rows.Scan(&stage, &currency, &count, &sum); err != nil {
				rows.Close()
				return nil, err
			}
			if t, ok := totals[stage]; ok {
				t.Count += count
				t.Amounts[currency] += sum
			}
		}
		rows.Close()
		for _, s := range pipeline.Stages {
			d.Stages = append(d.Stages, *totals[s.Id])
		}
	}

	rows, err := a.db.Query(ctx, `
		SELECT r.currency, COALESCE(SUM(r.amount_cents), 0)
		FROM crm_deals r JOIN crm_stages s ON s.id = r.stage_id
		WHERE r.organization_id = $1 AND r.deleted_at IS NULL AND s.outcome = 'won'
			AND r.closed_at >= date_trunc('month', NOW() AT TIME ZONE 'America/Los_Angeles') AT TIME ZONE 'America/Los_Angeles'
			AND crm_level('deal', r.id, r.owner_id, $2, $3) > 0
		GROUP BY r.currency;
	`, v.OrgId, v.UserId, v.CRMAdmin)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var currency string
		var sum int64
		if err := rows.Scan(&currency, &sum); err != nil {
			rows.Close()
			return nil, err
		}
		d.WonThisMonth[currency] = sum
	}
	rows.Close()

	now := time.Now().In(crmPacific())
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, crmPacific())
	closing, _, err := a.CRMListRecords(ctx, v, structs.CRMKindDeal, CRMListQuery{
		Filters: []CRMFilter{
			{Field: "close_date", Op: "on_or_after", Value: monthStart.Format("2006-01-02")},
			{Field: "close_date", Op: "before", Value: monthStart.AddDate(0, 1, 0).Format("2006-01-02")},
			{Field: "closed_at", Op: "empty"},
		},
		Sort: "close_date", PageSize: 8,
	})
	if err != nil {
		return nil, err
	}
	d.Closing = closing

	tasks, err := a.CRMListTasks(ctx, v, CRMTaskQuery{Scope: "mine", Status: "open", Limit: 6})
	if err != nil {
		return nil, err
	}
	d.Tasks = tasks

	recent, err := a.crmEvents(ctx, `e.organization_id = $1 AND (
		(e.record_kind = 'company' AND EXISTS (SELECT 1 FROM crm_companies r WHERE r.id = e.record_id AND r.deleted_at IS NULL AND crm_level('company', r.id, r.owner_id, $2, $3) > 0)) OR
		(e.record_kind = 'contact' AND EXISTS (SELECT 1 FROM crm_contacts r WHERE r.id = e.record_id AND r.deleted_at IS NULL AND crm_level('contact', r.id, r.owner_id, $2, $3) > 0)) OR
		(e.record_kind = 'deal' AND EXISTS (SELECT 1 FROM crm_deals r WHERE r.id = e.record_id AND r.deleted_at IS NULL AND crm_level('deal', r.id, r.owner_id, $2, $3) > 0))
	) AND e.created_at > NOW() - INTERVAL '30 days'`, []any{v.OrgId, v.UserId, v.CRMAdmin}, 15)
	if err != nil {
		return nil, err
	}
	byKind := map[string][]int64{}
	for _, e := range recent {
		byKind[e.Record.Kind] = append(byKind[e.Record.Kind], e.Record.Id)
	}
	titles := map[string]string{}
	for kind, ids := range byKind {
		refs, err := a.CRMRecordRefs(ctx, v, kind, ids)
		if err != nil {
			return nil, err
		}
		for _, r := range refs {
			titles[fmt.Sprintf("%s:%d", kind, r.Id)] = r.Title
		}
	}
	for _, e := range recent {
		e.Record.Title = titles[fmt.Sprintf("%s:%d", e.Record.Kind, e.Record.Id)]
	}
	if err := a.CRMNameLinkedRecords(ctx, v, recent); err != nil {
		return nil, err
	}
	d.Recent = recent
	return d, nil
}

func crmPacific() *time.Location {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return time.UTC
	}
	return loc
}
