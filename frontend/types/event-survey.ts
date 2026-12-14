// Event surveys: see backend/structs/event_survey.go and docs/features/event-surveys.md.

/** multi = "pick all that apply": any number of options. */
export type SurveyQuestionKind = "rating" | "choice" | "multi" | "text"

export interface EventSurveyQuestion {
  id: string
  kind: SurveyQuestionKind
  prompt: string
  options?: string[]
  /** A rating question's top score (1 to scale_max); missing means 5. */
  scale_max?: number
  required: boolean
}

export const ratingMax = (q: EventSurveyQuestion): number => q.scale_max || 5

export interface EventSurvey {
  event_id: string
  intro: string
  questions: EventSurveyQuestion[]
  bonus_sfluv: number
  updated_by?: string
  updated_at?: number
}

export type SurveyPayoutState = "none" | "pending" | "paid" | "escrowed" | "blocked" | "failed"

export interface EventSurveyView {
  event_id: string
  event_title: string
  start_at: number
  intro: string
  questions: EventSurveyQuestion[]
  bonus_sfluv: number
  closes_at: number
  status: "open" | "answered" | "closed"
  payout_state?: SurveyPayoutState
}

export interface EventSurveyAnswer {
  question_id: string
  rating?: number
  choice?: string
  /** A multi question's picks, in the survey's option order. */
  choices?: string[]
  text?: string
}

export interface EventSurveySubmitResponse {
  payout_state: SurveyPayoutState
  bonus_sfluv: number
  tax_year?: number
  message: string
  /** The wallet the bonus went to: the one that redeemed the code. */
  wallet_address?: string
}

export interface EventSurveyResponse {
  id: number
  event_id: string
  user_id: string
  name?: string
  email?: string
  address: string
  questions: EventSurveyQuestion[]
  answers: EventSurveyAnswer[]
  bonus_sfluv: number
  payout_state: SurveyPayoutState
  submitted_at: number
}

// Whether a survey still has something for this person to do: answer it, or
// claim a bonus that was refused or failed to send.
export const surveyNeedsAction = (view: EventSurveyView): boolean =>
  view.status === "open" ||
  (view.status === "answered" && (view.payout_state === "blocked" || view.payout_state === "failed"))

// The survey library (v1.1).
export interface LibrarySurvey {
  id: string
  organization_id: number | null
  organization_name?: string
  owner?: string
  title: string
  intro: string
  questions: EventSurveyQuestion[]
  bonus_sfluv: number
  archived: boolean
  /** An SFLuv survey every affiliate can attach to its own events (read only for them). */
  shared: boolean
  /** A bonus raise an affiliate asked for, waiting on an admin. */
  pending_bonus_sfluv?: number | null
  created_at: number
  updated_at: number
  event_count: number
  response_count: number
}

export interface SurveyEventUse {
  event_id: string
  title: string
  start_at: number
  response_count: number
}
