# Event waivers

When SFLuv hosts a volunteer event, an admin can attach waivers from Website →
Forms & waivers to it. A volunteer signs every attached waiver they haven't
already signed as part of signing up, and can't sign up without them.

Status: built on `sanchezo/event-waivers` (this repo), with matching branches in
SFLuv/webpage and SFLuv/mobile-app. Not merged. Decisions by Sanchez, 2026-12-02.

## Decisions

| Question | Decision |
|---|---|
| Which events | SFLuv-hosted (no organization, or the house organization) with sign-ups managed in SFLuv (`signup_mode = internal`). Admins only attach. |
| Which waivers | Only waivers that are **open on the public Forms page**. There is no "events only" state: every event waiver is also publicly readable. |
| Closing a waiver | Closing one that upcoming events require shows the events and needs a second confirmation (`POST …/close?confirm=true`). Once closed it is no longer required by any event. It stays attached, so reopening it brings the requirement back. |
| Re-signing | Once per person. A new version only asks past signers again when the editor ticks "This is a material change" (`site_form_versions.requires_resign`). No expiry. |
| Who skips | Signed-in volunteers (the app) skip waivers their account already signed. Anonymous sfluv.org signups always sign: a typed email proves nothing about who is typing. |
| Attaching late | Allowed. The event's Sign-ups list shows who is missing which waiver, and "Email them a link to sign" sends each a link to sign just what they owe. |
| Signed-up app users who owe a waiver | A to-do in their notification bell ("Sign the waiver for …"), created as soon as they owe one (waiver attached, material change, reopened) and pushed once. It stays in **New** however often it's seen, until they sign, the waiver stops being required, they cancel, or the event ends/is cancelled. Tapping it opens the event, which shows a "This event now asks you to sign …" banner with **Sign now**. One signature clears every event that waiver covers. |
| Series | Attaching on an occurrence applies to the rest of the series; each new occurrence copies its predecessor's waivers. |
| QR redemption | Not gated. |
| Emails and alerts | One per signup. The signup email (confirm email on sfluv.org, "you're signed up" in the app) carries a copy of each waiver signed; the signup alert lists them. No separate "Signed:" alert or "your signed copy" email. |
| Old apps | A client that sends no signatures gets 400 `waivers_required` saying to update the app or sign up at sfluv.org. |
| Translations | Later. |

## Data (migration 1.89)

- bot `event_waivers(event_id, form_id, position)`: what an event requires. `form_id` points into the app database, so it is not a foreign key.
- bot `event_signups.waiver_token`: the reminder link, made on the first reminder.
- app `site_form_signatures` + `user_id`, `signer_email`, `event_id`, `signup_id`. `signer_email` is backfilled from `contact` where it is an email.
- app `site_form_versions.requires_resign`.
- app `user_notifications.task_key` + `task_resolved_at`: to-do notifications (one live per user and key, `event_waivers:<event id>`); feed, badge count and history treat them as active until resolved.

A signature still counts for form F when it is not withdrawn and its version is
at least the latest version marked `requires_resign` (or 1).

## API

| Route | What |
|---|---|
| `GET /volunteer-events[/{id}]` | each event carries `waivers: [{form_id, slug, title}]`; a signed-in viewer gets `viewer.waivers_outstanding` |
| `GET /volunteer-events/{id}/waivers` | full text of the required waivers; `already_signed` per waiver for a signed-in caller |
| `POST /volunteer-events/{id}/signup` | new `waiver_signatures: [{form_id, version, signer_name, …same fields as signing a form}]`. Errors: 400 `waivers_required` (+ `missing_waivers`), 409 `waiver_updated`, 400 `waiver_invalid` |
| `POST /volunteer-events/{id}/waivers/sign` | signed-in, already signed up: sign what the event now asks for |
| `GET/POST /volunteer-events/signup/waivers?token=` | the reminder link: what this signup still owes; sign it |
| `GET /admin/volunteer-events/{id}/signups` | roster with per-waiver status |
| `POST /admin/volunteer-events/{id}/waivers/remind` | email everyone still missing one |
| `POST/PUT /admin/volunteer-events[/{id}]` | `waiver_form_ids` (omit to leave unchanged, `[]` to remove) |

## Order of writes

Events and forms live in different databases, so nothing is one transaction.
A signup validates every signature first, takes the spot, then stores the
signatures with the signup's id. If storing fails the signup is deleted, so
nobody ends up signed up without the waivers they signed.

## Manual check (no automated tests in this repo)

1. Create a waiver, open it, attach it to a new SFLuv event with internal signup.
2. Sign up on sfluv.org: the waiver shows inline; submit without signing → refused; sign → one confirm email with the copy.
3. Sign up in the app while signed in: sign once; a second event with the same waiver doesn't ask again.
4. Edit the waiver and tick "material change": the app asks again on the next event.
5. Withdraw the signature in Forms → Signatures: asked again.
6. Attach a second waiver after people signed up: the roster shows Missing; send the reminder; the link signs just that one and the roster updates.
7. Close the waiver: the warning names the event; confirm; signup no longer asks.
8. Try to attach to an affiliate event or an external-signup event → refused.
