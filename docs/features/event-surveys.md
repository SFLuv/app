# Event surveys

Status: built on branch `sanchezo/crm-event-surveys` (app, on top of PJ's CRM branch) and `sanchezo/event-surveys` (mobile-app). Not merged, not deployed.

Asked for by Beth and GLIDE (2026-12-03): quick participant feedback after a volunteer
shift, paid with a small SFLUV bonus. First use: the GLIDE breakfast shifts.

## The three scans

An event's QR codes are single-use, one per person. The same printed code does three things:

1. **No SFLuv account:** the web redeem page shows the app download links (unchanged).
2. **Signed in, code not used:** it redeems the event's reward (unchanged). If the event has a
   survey, the success screen now offers it ("Take the survey, +5 SFLUV").
3. **Signed in, already redeemed for this event:** `/redeem` still answers `code redeemed` or
   `user redeemed`, and the client then asks `GET /event-surveys/by-code/{code}`. If the person
   redeemed for that code's event and the survey still has something for them, they get the survey
   instead of the error. Someone scanning another person's spent code (and who never redeemed for the
   event) gets the old error.

`/redeem` itself is untouched: it is unauthenticated, and released apps read its plain-text answers.

## Rules

- Only volunteer events (bot `events.is_volunteer`). Only admins attach a survey.
- A survey is matched to a person by their own wallets (signed in, Privy), never by an address the
  client sends. The bonus goes to the wallet that redeemed the code.
- One response per person per event (`UNIQUE(event_id, user_id)`). Answers can't be changed.
- Open until the event's QR codes expire (`COALESCE(qr_expires_at, expiration)`), closed if cancelled.
- The bonus is paid from the faucet through `PayoutService.Pay` with source `event_survey`, so W-9
  tiers, escrow and refusal apply as for any reward. It is **not** reserved up front and not charged to
  an affiliate's allocation (superseded, see Funding below).
- A bonus refused for want of a W-9, or that failed to send, is claimed by scanning again (the client
  resubmits; the stored answers are kept). Each attempt uses a new idempotency key
  (`survey:<event>:<user>:<attempt>`), because a refused ledger row would otherwise answer every retry
  with the same refusal. A payout the confirmation sweep proves never landed reopens the response.
- Recurring events: saving with "apply to later occurrences" writes the survey to every later
  occurrence, and the series generator copies it forward.

## Data (migration 1.97, bot DB)

- `event_surveys(event_id PK → events, intro, questions JSONB, bonus_sfluv, updated_by, …)`
- `event_survey_responses(id, event_id → events, user_id, address, questions JSONB (snapshot),
  answers JSONB, bonus_sfluv, payout_state, payout_attempt, payout_ledger_id, submitted_at, …)`

Question kinds: `rating` (1 to `scale_max`, 2–10, default 5; changing the scale gives the question a new id, like a type change), `choice` (one of 2–8 options), `text` (≤1000 chars). Up to 12 questions.

## Routes

Signed in:
- `GET /event-surveys/by-code/{code}`: the survey view for the code's event, or 404.
- `GET /event-surveys/{event_id}`: the survey view, or 404.
- `POST /event-surveys/{event_id}/responses` `{answers: [{question_id, rating|choice|text}]}`:
  saves and pays; returns `{payout_state, bonus_sfluv, message}`.

View `status`: `open` | `answered` (with `payout_state`) | `closed`.

Admin:
- `GET|PUT|DELETE /admin/volunteer-events/{id}/survey` (PUT takes `apply_to_series`; DELETE takes
  `?series=true`)
- `GET /admin/volunteer-events/{id}/survey/responses` and `.../responses.csv`

## Clients

- Web: `frontend/app/faucet/redeem/page.tsx` (scan 3 + offer after redeem),
  `frontend/app/survey/[eventId]/page.tsx` (the survey), admin "Survey" button in the event view
  (`components/events/event-survey-modal.tsx`).
- Mobile: a native survey screen (JS only, OTA-able on 2.5). The in-app browser would make people
  sign in again.

## Manual checklist (no automated tests in this repo)

1. Attach a survey to a local volunteer event; edit it; check a recurring event's later occurrences.
2. Redeem a code → success screen offers the survey → answer → bonus paid.
3. Scan the same code again → "already answered".
4. New account, redeem a second code, then scan it again → survey opens (scan 3).
5. Someone who never redeemed scans a spent code → old "already redeemed" error.
6. W-9 blocked account → answers saved, bonus "not sent"; clear W-9 → rescan → bonus paid.
7. Expired event → survey closed. Responses + CSV in admin.

## The Surveys library

Surveys become their own records. An event links to one survey, and one survey can sit on many events.

- **Migration 1.98 (bot DB):** a `surveys` table (`organization_id` NULL = SFLuv's own), plus `event_surveys.survey_id` and `event_survey_responses.survey_id`. the first per-event surveys are grouped (per series, identical content) into library surveys, keeping their question ids so old responses still line up. The per-event columns stay as a read fallback for one release.
- **Who:** admins see and manage every survey (`/admin/surveys*`). An affiliate sees and manages only its organization's (`/affiliates/surveys*`) and attaches them only to its own events. An organization's survey can't go on another organization's event.
- **Shared surveys:** an admin can mark one of SFLuv's own surveys "Share with all affiliates". Every affiliate then sees it (labelled "From SFLuv") and can attach it to its own events, but can't edit or archive it; each affiliate sees only the events and responses from its own organization, and SFLuv sees all of them. An affiliate's own survey can't be shared.
- **Attaching:** `PUT {admin|affiliates}/volunteer-events/{id}/survey {survey_id|null, apply_to_series}`, from the event form's "Attach survey" dropdown (with "+ New survey") or the event's Survey button. `GET` on the same path returns the linked survey.
- **Responses:** per event or across all of a survey's events, as JSON or CSV (`/surveys/{id}/responses[.csv]?event_id=`).
- **UI:** one shared `SurveysManager` behind an Events / Surveys switch, in admin Events and on the affiliate page. The shared editor, picker and responses components live in `frontend/components/surveys/`.
- **Funding (decided 2026-12-03, details pending):** affiliate bonuses must be covered at approval; admin (SFLuv) bonuses are faucet-paid. Note that the per-affiliate allocation no longer exists: approval checks the faucet's unallocated balance. Until the rule is settled, an affiliate can't attach a paid survey to an already-approved event, and can't raise the bonus on a survey that's already on events.
