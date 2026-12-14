package structs

// Event surveys: a short feedback survey on a volunteer event. Someone who has
// redeemed the event's QR code scans it again and gets the survey; answering
// pays a bonus once per person per event. See docs/features/event-surveys.md.

const (
	SurveyQuestionRating = "rating" // 1 to ScaleMax (default 5)
	SurveyQuestionChoice = "choice" // one of Options
	SurveyQuestionText   = "text"   // short free text
	// SurveyQuestionMulti is "pick all that apply": any number of Options.
	// Apps from before it existed show it as a text box; see
	// validateSurveyAnswers for how their answers are kept.
	SurveyQuestionMulti = "multi"
)

// Payout states of a survey response's bonus.
const (
	SurveyPayoutNone     = "none" // no bonus on this survey
	SurveyPayoutPending  = "pending"
	SurveyPayoutPaid     = "paid"
	SurveyPayoutEscrowed = "escrowed"
	SurveyPayoutBlocked  = "blocked"
	SurveyPayoutFailed   = "failed"
)

type EventSurveyQuestion struct {
	Id       string   `json:"id"`
	Kind     string   `json:"kind"`
	Prompt   string   `json:"prompt"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required"`
	// ScaleMax is a rating question's top score: the scale runs 1 to ScaleMax.
	// Zero means 5, which every survey saved before the scale was choosable
	// used. Glide asked for 1 to 4.
	ScaleMax int `json:"scale_max,omitempty"`
}

const (
	SurveyRatingDefaultMax = 5
	SurveyRatingMinMax     = 2
	SurveyRatingMaxMax     = 10
)

// RatingMax is the top of a rating question's scale.
func (q *EventSurveyQuestion) RatingMax() int {
	if q.ScaleMax == 0 {
		return SurveyRatingDefaultMax
	}
	return q.ScaleMax
}

type EventSurvey struct {
	EventId string `json:"event_id"`
	// The library survey it comes from (v1.1); empty for a v1 per-event survey.
	SurveyId   string                 `json:"survey_id,omitempty"`
	Title      string                 `json:"title,omitempty"`
	Intro      string                 `json:"intro"`
	Questions  []*EventSurveyQuestion `json:"questions"`
	BonusSfluv uint64                 `json:"bonus_sfluv"`
	UpdatedBy  string                 `json:"updated_by,omitempty"`
	UpdatedAt  int64                  `json:"updated_at,omitempty"`
}

// EventSurveyRequest sets or replaces an event's survey.
type EventSurveyRequest struct {
	Intro      string                 `json:"intro"`
	Questions  []*EventSurveyQuestion `json:"questions"`
	BonusSfluv uint64                 `json:"bonus_sfluv"`
	// ApplyToSeries also sets it on every later occurrence of a recurring
	// event. Defaults to true on the admin form.
	ApplyToSeries bool `json:"apply_to_series"`
}

type EventSurveyAnswer struct {
	QuestionId string `json:"question_id"`
	Rating     *int   `json:"rating,omitempty"`
	Choice     string `json:"choice,omitempty"`
	// Choices answers a multi question, in the survey's option order.
	Choices []string `json:"choices,omitempty"`
	Text    string   `json:"text,omitempty"`
}

type EventSurveyResponseRequest struct {
	Answers []*EventSurveyAnswer `json:"answers"`
}

// EventSurveyView is what a participant sees: the survey and where they stand.
type EventSurveyView struct {
	EventId    string                 `json:"event_id"`
	EventTitle string                 `json:"event_title"`
	StartAt    int64                  `json:"start_at"`
	Intro      string                 `json:"intro"`
	Questions  []*EventSurveyQuestion `json:"questions"`
	BonusSfluv uint64                 `json:"bonus_sfluv"`
	ClosesAt   int64                  `json:"closes_at"`
	// open | answered | closed
	Status string `json:"status"`
	// Set once answered: what happened to the bonus.
	PayoutState string `json:"payout_state,omitempty"`
}

// EventSurveySubmitResponse answers a submit.
type EventSurveySubmitResponse struct {
	// paid | escrowed | blocked | pending | none
	PayoutState string `json:"payout_state"`
	BonusSfluv  uint64 `json:"bonus_sfluv"`
	TaxYear     int    `json:"tax_year,omitempty"`
	Message     string `json:"message"`
	// The wallet the bonus goes to (the one that redeemed the code), so the
	// client can take the person there to see it arrive.
	WalletAddress string `json:"wallet_address,omitempty"`
}

type EventSurveyResponse struct {
	Id          int64                  `json:"id"`
	EventId     string                 `json:"event_id"`
	UserId      string                 `json:"user_id"`
	Name        string                 `json:"name,omitempty"`
	Email       string                 `json:"email,omitempty"`
	Address     string                 `json:"address"`
	Questions   []*EventSurveyQuestion `json:"questions"`
	Answers     []*EventSurveyAnswer   `json:"answers"`
	BonusSfluv  uint64                 `json:"bonus_sfluv"`
	PayoutState string                 `json:"payout_state"`
	SubmittedAt int64                  `json:"submitted_at"`
}

// Survey is a library survey (v1.1): its own record, attachable to many
// events. OrganizationId nil means SFLuv's own.
type Survey struct {
	Id               string                 `json:"id"`
	OrganizationId   *int64                 `json:"organization_id"`
	OrganizationName string                 `json:"organization_name,omitempty"`
	Owner            string                 `json:"owner,omitempty"`
	Title            string                 `json:"title"`
	Intro            string                 `json:"intro"`
	Questions        []*EventSurveyQuestion `json:"questions"`
	BonusSfluv       uint64                 `json:"bonus_sfluv"`
	Archived         bool                   `json:"archived"`
	// Shared: an SFLuv survey every affiliate can attach to its own events.
	Shared bool `json:"shared"`
	// A bonus raise an affiliate asked for, waiting on an admin.
	PendingBonusSfluv *uint64 `json:"pending_bonus_sfluv,omitempty"`
	CreatedAt         int64   `json:"created_at"`
	UpdatedAt         int64   `json:"updated_at"`
	EventCount        int     `json:"event_count"`
	ResponseCount     int     `json:"response_count"`
}

type SurveyRequest struct {
	Title      string                 `json:"title"`
	Intro      string                 `json:"intro"`
	Questions  []*EventSurveyQuestion `json:"questions"`
	BonusSfluv uint64                 `json:"bonus_sfluv"`
	// Admin only: which organization the survey belongs to. Nil = SFLuv.
	OrganizationId *int64 `json:"organization_id,omitempty"`
	// Admin only, SFLuv's own surveys only: offer it to every affiliate.
	// Nil leaves it as it is.
	Shared *bool `json:"shared,omitempty"`
}

// SurveyEventUse is an event a survey is attached to.
type SurveyEventUse struct {
	EventId       string `json:"event_id"`
	Title         string `json:"title"`
	StartAt       int64  `json:"start_at"`
	ResponseCount int    `json:"response_count"`
}

// AttachSurveyRequest attaches a library survey to an event (nil detaches).
type AttachSurveyRequest struct {
	SurveyId      *string `json:"survey_id"`
	ApplyToSeries bool    `json:"apply_to_series"`
}
