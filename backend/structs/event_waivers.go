package structs

// Event waivers: waivers attached to SFLuv-hosted volunteer events and signed
// as part of signing up. See docs/features/event-waivers.md.

// EventWaiver is a waiver as the signup flow shows it: the exact current text,
// plus whether the person asking has already signed it.
type EventWaiver struct {
	FormId  string         `json:"form_id"`
	Slug    string         `json:"slug"`
	Title   string         `json:"title"`
	Summary string         `json:"summary"`
	Version int            `json:"version"`
	Body    string         `json:"body"`
	Config  SiteFormConfig `json:"config"`
	// Only meaningful for a signed-in caller. An anonymous signup always signs.
	AlreadySigned bool `json:"already_signed"`

	// The oldest version whose signature still counts (the last material
	// change). Server-side only.
	MinVersion int `json:"-"`
}

// VolunteerEventWaiverRef names a waiver on an event payload. The full text
// comes from GET /volunteer-events/{id}/waivers, only when someone signs up.
type VolunteerEventWaiverRef struct {
	FormId string `json:"form_id"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
}

// EventWaiverSignature is one waiver signed inside a signup: the same fields
// as signing on the public Forms page, plus which form.
type EventWaiverSignature struct {
	FormId string `json:"form_id"`
	SiteSignRequest
}

// EventWaiversResponse is GET /volunteer-events/{id}/waivers.
type EventWaiversResponse struct {
	Waivers []*EventWaiver `json:"waivers"`
}

// SignupWaiversState is what a reminder link opens: the event, who the signup
// is for, and the waivers still to sign.
type SignupWaiversState struct {
	EventId    string         `json:"event_id"`
	EventTitle string         `json:"event_title"`
	StartAt    int64          `json:"start_at"`
	FirstName  string         `json:"first_name"`
	LastName   string         `json:"last_name"`
	Waivers    []*EventWaiver `json:"waivers"`
}

type SignupWaiversRequest struct {
	Token            string                 `json:"token"`
	WaiverSignatures []EventWaiverSignature `json:"waiver_signatures"`
}

// EventRosterWaiver is one required waiver's state for one signup.
type EventRosterWaiver struct {
	FormId      string  `json:"form_id"`
	Signed      bool    `json:"signed"`
	SignatureId *string `json:"signature_id,omitempty"`
	SignedAt    *int64  `json:"signed_at,omitempty"`
}

type EventRosterSignup struct {
	SignupId  string              `json:"signup_id"`
	FirstName string              `json:"first_name"`
	LastName  string              `json:"last_name"`
	Email     string              `json:"email"`
	Source    string              `json:"source"`
	SignedUp  int64               `json:"signed_up_at"`
	Confirmed bool                `json:"confirmed"`
	Waivers   []EventRosterWaiver `json:"waivers"`
	// True when every required waiver is signed.
	Complete bool `json:"complete"`
}

// EventRosterResponse is GET /admin/volunteer-events/{id}/signups.
type EventRosterResponse struct {
	Waivers []VolunteerEventWaiverRef `json:"waivers"`
	Signups []EventRosterSignup       `json:"signups"`
	// Signups missing at least one waiver: who a reminder would go to.
	MissingCount int `json:"missing_count"`
}

// SiteFormEventUse is an upcoming event that requires a form. Shown to editors
// so closing the form is never a surprise.
type SiteFormEventUse struct {
	Id      string `json:"id"`
	Title   string `json:"title"`
	StartAt int64  `json:"start_at"`
}
