package structs

// Event surveys: a short feedback survey on a volunteer event. Someone who has
// redeemed the event's QR code scans it again and gets the survey; answering
// pays a bonus once per person per event. See docs/features/event-surveys.md.

const (
	SurveyQuestionRating = "rating" // 1 to 5
	SurveyQuestionChoice = "choice" // one of Options
	SurveyQuestionText   = "text"   // short free text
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
}

type EventSurvey struct {
	EventId    string                 `json:"event_id"`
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
	Text       string `json:"text,omitempty"`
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
