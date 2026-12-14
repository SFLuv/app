package structs

import "time"

// The CRM's record model.
//
// Organizations ("company" in code: every CRM table already carries an
// organization_id naming the house organization, and two meanings of that
// column would invite bugs), contacts and deals share one shape: a fixed set
// of fields described by CRMFieldsFor, plus custom fields stored in props.
// Edits, list filters, CSV import and export, and the screens' property panels
// all read the same registry, so a field is defined once.

// Record kinds.
const (
	CRMKindCompany = "company"
	CRMKindContact = "contact"
	CRMKindDeal    = "deal"
)

// CRMKinds lists every record kind.
var CRMKinds = []string{CRMKindCompany, CRMKindContact, CRMKindDeal}

// IsCRMKind reports whether a string names a record kind.
func IsCRMKind(kind string) bool {
	return kind == CRMKindCompany || kind == CRMKindContact || kind == CRMKindDeal
}

// Access levels on one record. The owner holds manage.
const (
	CRMLevelNone    = 0
	CRMLevelView    = 1
	CRMLevelComment = 2
	CRMLevelEdit    = 3
	CRMLevelManage  = 4
)

// CRMLevelName names a level for screens and the audit trail.
func CRMLevelName(level int) string {
	switch level {
	case CRMLevelView:
		return "view"
	case CRMLevelComment:
		return "comment"
	case CRMLevelEdit:
		return "edit"
	case CRMLevelManage:
		return "manage"
	}
	return "none"
}

// CRMLevelFromName parses a level name.
func CRMLevelFromName(name string) int {
	switch name {
	case "view":
		return CRMLevelView
	case "comment":
		return CRMLevelComment
	case "edit":
		return CRMLevelEdit
	case "manage":
		return CRMLevelManage
	}
	return CRMLevelNone
}

// Field types.
const (
	CRMFieldText     = "text"
	CRMFieldTextarea = "textarea"
	CRMFieldEmail    = "email"
	CRMFieldPhone    = "phone"
	CRMFieldURL      = "url"
	CRMFieldSelect   = "select"
	CRMFieldNumber   = "number"
	CRMFieldMoney    = "money"
	CRMFieldDate     = "date"
	CRMFieldCheckbox = "checkbox"
	CRMFieldTags     = "tags"
	CRMFieldEmails   = "emails"
	CRMFieldPhones   = "phones"
	CRMFieldOwner    = "owner"
	CRMFieldStage    = "stage"
	CRMFieldPipeline = "pipeline"
	CRMFieldDateTime = "datetime"
)

// CRMOption is one choice of a select field.
type CRMOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// CRMField describes one field of a record kind.
type CRMField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type"`
	// Column is the SQL column. Empty for custom fields, which live in props.
	Column   string      `json:"-"`
	Options  []CRMOption `json:"options,omitempty"`
	Required bool        `json:"required,omitempty"`
	// Editable fields can be set on create and changed afterwards.
	Editable bool `json:"editable"`
	Sortable bool `json:"sortable"`
	// Custom marks a field defined in CRM settings, stored in props.
	Custom bool `json:"custom,omitempty"`
	// Search marks the fields free-text search looks in.
	Search bool `json:"-"`
	// MaxLen bounds text.
	MaxLen int `json:"-"`
}

// CRMLifecycleStages are the lifecycle choices shared by contacts and
// organizations.
var CRMLifecycleStages = []CRMOption{
	{Value: "lead", Label: "Lead"},
	{Value: "qualified", Label: "Qualified"},
	{Value: "opportunity", Label: "Opportunity"},
	{Value: "customer", Label: "Customer"},
	{Value: "partner", Label: "Partner"},
	{Value: "inactive", Label: "Inactive"},
	{Value: "other", Label: "Other"},
}

// CRMLeadStatuses are a contact's lead status choices.
var CRMLeadStatuses = []CRMOption{
	{Value: "new", Label: "New"},
	{Value: "attempted", Label: "Attempted to contact"},
	{Value: "connected", Label: "Connected"},
	{Value: "in_progress", Label: "In progress"},
	{Value: "unqualified", Label: "Unqualified"},
	{Value: "bad_timing", Label: "Bad timing"},
}

func crmMeta() []CRMField {
	return []CRMField{
		{Key: "owner_id", Label: "Owner", Type: CRMFieldOwner, Column: "owner_id", Editable: true, Sortable: true},
		{Key: "tags", Label: "Tags", Type: CRMFieldTags, Column: "tags", Editable: true},
		{Key: "created_at", Label: "Created", Type: CRMFieldDateTime, Column: "created_at", Sortable: true},
		{Key: "updated_at", Label: "Last updated", Type: CRMFieldDateTime, Column: "updated_at", Sortable: true},
	}
}

// CRMFieldsFor returns a kind's built-in fields, in the order screens show
// them. Custom fields are appended by the caller from crm_properties.
func CRMFieldsFor(kind string) []CRMField {
	var fields []CRMField
	switch kind {
	case CRMKindCompany:
		fields = []CRMField{
			{Key: "name", Label: "Name", Type: CRMFieldText, Column: "name", Required: true, Editable: true, Sortable: true, Search: true, MaxLen: 300},
			{Key: "domain", Label: "Domain", Type: CRMFieldText, Column: "domain", Editable: true, Sortable: true, Search: true, MaxLen: 255},
			{Key: "website", Label: "Website", Type: CRMFieldURL, Column: "website", Editable: true, MaxLen: 500},
			{Key: "email", Label: "Email", Type: CRMFieldEmail, Column: "email", Editable: true, Search: true, MaxLen: 320},
			{Key: "phone", Label: "Phone", Type: CRMFieldPhone, Column: "phone", Editable: true, Search: true, MaxLen: 60},
			{Key: "industry", Label: "Industry", Type: CRMFieldText, Column: "industry", Editable: true, Sortable: true, MaxLen: 200},
			{Key: "lifecycle_stage", Label: "Lifecycle stage", Type: CRMFieldSelect, Column: "lifecycle_stage", Options: CRMLifecycleStages, Editable: true, Sortable: true},
			{Key: "address", Label: "Street address", Type: CRMFieldText, Column: "address", Editable: true, MaxLen: 500},
			{Key: "city", Label: "City", Type: CRMFieldText, Column: "city", Editable: true, Sortable: true, MaxLen: 200},
			{Key: "region", Label: "State or region", Type: CRMFieldText, Column: "region", Editable: true, Sortable: true, MaxLen: 200},
			{Key: "postal_code", Label: "Postal code", Type: CRMFieldText, Column: "postal_code", Editable: true, MaxLen: 40},
			{Key: "country", Label: "Country", Type: CRMFieldText, Column: "country", Editable: true, Sortable: true, MaxLen: 200},
			{Key: "description", Label: "Description", Type: CRMFieldTextarea, Column: "description", Editable: true, MaxLen: 20000},
		}
	case CRMKindContact:
		fields = []CRMField{
			{Key: "first_name", Label: "First name", Type: CRMFieldText, Column: "first_name", Editable: true, Sortable: true, Search: true, MaxLen: 200},
			{Key: "last_name", Label: "Last name", Type: CRMFieldText, Column: "last_name", Editable: true, Sortable: true, Search: true, MaxLen: 200},
			{Key: "emails", Label: "Email", Type: CRMFieldEmails, Column: "emails", Editable: true, Search: true},
			{Key: "phones", Label: "Phone", Type: CRMFieldPhones, Column: "phones", Editable: true, Search: true},
			{Key: "job_title", Label: "Job title", Type: CRMFieldText, Column: "job_title", Editable: true, Sortable: true, Search: true, MaxLen: 200},
			{Key: "lifecycle_stage", Label: "Lifecycle stage", Type: CRMFieldSelect, Column: "lifecycle_stage", Options: CRMLifecycleStages, Editable: true, Sortable: true},
			{Key: "lead_status", Label: "Lead status", Type: CRMFieldSelect, Column: "lead_status", Options: CRMLeadStatuses, Editable: true, Sortable: true},
			{Key: "city", Label: "City", Type: CRMFieldText, Column: "city", Editable: true, Sortable: true, MaxLen: 200},
			{Key: "region", Label: "State or region", Type: CRMFieldText, Column: "region", Editable: true, Sortable: true, MaxLen: 200},
			{Key: "country", Label: "Country", Type: CRMFieldText, Column: "country", Editable: true, Sortable: true, MaxLen: 200},
			{Key: "description", Label: "Notes about them", Type: CRMFieldTextarea, Column: "description", Editable: true, MaxLen: 20000},
		}
	case CRMKindDeal:
		fields = []CRMField{
			{Key: "name", Label: "Deal name", Type: CRMFieldText, Column: "name", Required: true, Editable: true, Sortable: true, Search: true, MaxLen: 300},
			{Key: "amount_cents", Label: "Amount", Type: CRMFieldMoney, Column: "amount_cents", Editable: true, Sortable: true},
			{Key: "pipeline_id", Label: "Pipeline", Type: CRMFieldPipeline, Column: "pipeline_id", Editable: true},
			{Key: "stage_id", Label: "Stage", Type: CRMFieldStage, Column: "stage_id", Editable: true, Sortable: true},
			{Key: "close_date", Label: "Expected gift date", Type: CRMFieldDate, Column: "close_date", Editable: true, Sortable: true},
			{Key: "description", Label: "Description", Type: CRMFieldTextarea, Column: "description", Editable: true, MaxLen: 20000},
			{Key: "stage_entered_at", Label: "In stage since", Type: CRMFieldDateTime, Column: "stage_entered_at", Sortable: true},
			{Key: "closed_at", Label: "Closed", Type: CRMFieldDateTime, Column: "closed_at", Sortable: true},
		}
	default:
		return nil
	}
	return append(fields, crmMeta()...)
}

// CRMTableFor is a kind's table.
func CRMTableFor(kind string) string {
	switch kind {
	case CRMKindCompany:
		return "crm_companies"
	case CRMKindContact:
		return "crm_contacts"
	case CRMKindDeal:
		return "crm_deals"
	}
	return ""
}

// CRMKindLabel names a kind for people.
func CRMKindLabel(kind string, plural bool) string {
	switch kind {
	case CRMKindCompany:
		if plural {
			return "organizations"
		}
		return "organization"
	case CRMKindContact:
		if plural {
			return "contacts"
		}
		return "contact"
	case CRMKindDeal:
		if plural {
			return "deals"
		}
		return "deal"
	}
	return kind
}

// CRMPerson is a CRM user as other screens show them.
type CRMPerson struct {
	Id    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// CRMTeam is a notification team, as a share target.
type CRMTeam struct {
	Id      int64  `json:"id"`
	Name    string `json:"name"`
	Members int    `json:"members"`
}

// CRMRecordRef points at a record, with what a list needs to show it.
type CRMRecordRef struct {
	Kind     string `json:"kind"`
	Id       int64  `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
}

// CRMRecord is one record as the API returns it: its fields by key, flattened
// into the object, beside what every record carries.
type CRMRecord map[string]any

// CRMShare is one share on a record.
type CRMShare struct {
	Id          int64      `json:"id"`
	SubjectKind string     `json:"subject_kind"`
	User        *CRMPerson `json:"user,omitempty"`
	Team        *CRMTeam   `json:"team,omitempty"`
	Level       string     `json:"level"`
	SharedBy    *CRMPerson `json:"shared_by,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// CRMStage is one stage of a pipeline.
type CRMStage struct {
	Id          int64  `json:"id"`
	PipelineId  int64  `json:"pipeline_id"`
	Name        string `json:"name"`
	Position    int    `json:"position"`
	Probability int    `json:"probability"`
	Outcome     string `json:"outcome"`
}

// CRMPipeline is a deal pipeline and its stages.
type CRMPipeline struct {
	Id       int64      `json:"id"`
	Name     string     `json:"name"`
	Position int        `json:"position"`
	Stages   []CRMStage `json:"stages"`
}

// CRMProperty is a custom field definition.
type CRMProperty struct {
	Id         int64       `json:"id"`
	ObjectKind string      `json:"object_kind"`
	Key        string      `json:"key"`
	Label      string      `json:"label"`
	FieldType  string      `json:"field_type"`
	Options    []CRMOption `json:"options"`
	Position   int         `json:"position"`
}

// CRMTag is a tag and its color.
type CRMTag struct {
	Id    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Uses  int    `json:"uses"`
}

// CRMView is a saved list view.
type CRMView struct {
	Id         int64          `json:"id"`
	ObjectKind string         `json:"object_kind"`
	Name       string         `json:"name"`
	Config     map[string]any `json:"config"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

// CRMActivity is one logged note, call, meeting or task.
type CRMActivity struct {
	Id              int64          `json:"id"`
	Kind            string         `json:"kind"`
	Author          *CRMPerson     `json:"author,omitempty"`
	ActingAs        *CRMPerson     `json:"acting_as,omitempty"`
	Via             string         `json:"via"`
	Title           string         `json:"title"`
	Body            string         `json:"body"`
	OccurredAt      time.Time      `json:"occurred_at"`
	Direction       string         `json:"direction,omitempty"`
	DurationMinutes *int           `json:"duration_minutes,omitempty"`
	Outcome         string         `json:"outcome,omitempty"`
	EndsAt          *time.Time     `json:"ends_at,omitempty"`
	Location        string         `json:"location,omitempty"`
	Assignee        *CRMPerson     `json:"assignee,omitempty"`
	DueAt           *time.Time     `json:"due_at,omitempty"`
	Priority        string         `json:"priority,omitempty"`
	ReminderAt      *time.Time     `json:"reminder_at,omitempty"`
	DoneAt          *time.Time     `json:"done_at,omitempty"`
	Records         []CRMRecordRef `json:"records"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	// CanEdit is whether the viewer may change or delete it.
	CanEdit bool `json:"can_edit"`
	// A meeting's agenda (what its guests see; the body is the CRM's own
	// notes), its guests, and the calendar event it's on, if any.
	Agenda    string               `json:"agenda,omitempty"`
	Attendees []CRMAttendee        `json:"attendees,omitempty"`
	Calendar  *CRMActivityCalendar `json:"calendar,omitempty"`
	// CalendarOwner is whose connection the event is on.
	CalendarOwner string `json:"-"`
}

// CRMAttendee is someone invited to a meeting: a teammate, a CRM contact or
// any other address, with their reply once the calendar has one.
type CRMAttendee struct {
	Email     string `json:"email"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind"` // team | contact | guest
	UserId    string `json:"user_id,omitempty"`
	ContactId int64  `json:"contact_id,omitempty"`
	// Response is Google's: needsAction, accepted, declined or tentative.
	Response string `json:"response,omitempty"`
}

// CRMActivityCalendar is the calendar event a meeting was put on.
type CRMActivityCalendar struct {
	// AccountEmail is the calendar it's on.
	AccountEmail string `json:"account_email,omitempty"`
	// Mine is whether that's one of the viewer's own connections, which is
	// what lets their changes reach it.
	Mine      bool       `json:"mine"`
	EventLink string     `json:"event_link,omitempty"`
	MeetLink  string     `json:"meet_link,omitempty"`
	Status    string     `json:"status"` // synced | error | cancelled
	Error     string     `json:"error,omitempty"`
	SyncedAt  *time.Time `json:"synced_at,omitempty"`
}

// CRMEvent is something that happened to a record.
type CRMEvent struct {
	Id        int64          `json:"id"`
	Kind      string         `json:"kind"`
	Actor     *CRMPerson     `json:"actor,omitempty"`
	ActingAs  *CRMPerson     `json:"acting_as,omitempty"`
	Via       string         `json:"via"`
	Detail    map[string]any `json:"detail"`
	Record    CRMRecordRef   `json:"record"`
	CreatedAt time.Time      `json:"created_at"`
}

// CRMTimelineItem is one entry on a record's timeline.
type CRMTimelineItem struct {
	Type     string       `json:"type"` // activity | event | mail
	At       time.Time    `json:"at"`
	Activity *CRMActivity `json:"activity,omitempty"`
	Event    *CRMEvent    `json:"event,omitempty"`
	Mail     any          `json:"mail,omitempty"`
}
