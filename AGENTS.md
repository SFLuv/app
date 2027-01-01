# AGENTS.md

This file provides guidance to Codex (Codex.ai/code) when working with code in this repository.

## Project Overview

SFLUV is a local currency platform using a wrapped HONEY token on Berachain. This repo (`app`) is the main touchpoint for merchants, improvers (paid in the currency to do community projects), proposers (who suggest projects), voters, and issuers. It is a multi-role governance + workflow + commerce platform.

## Commands

### Backend (Go)
```bash
cd backend && go run ./cmd/init                     # Run DB init / migrations only
cd backend && go run ./cmd/server                   # Run the backend server
cd backend && go run ./cmd/mockdata                 # Fill empty local databases with mock data (dev-up does this)
```
Backend env: `backend/.env` — requires `DB_USER`, `DB_PASSWORD`, `DB_URL` (for app, bot, and ponder DBs), `PRIVY_APP_ID`, `PRIVY_VKEY`, `RPC_URL`, `MAILGUN_API_KEY`, `MAILGUN_DOMAIN`, `PONDER_SERVER_BASE_URL`, `PONDER_KEY`.

### Frontend (Next.js)
```bash
npm run dev    # Dev server (Turbo)
npm run build  # Production build
npm run lint   # ESLint
npx tsc --noEmit  # Type-check (many pre-existing errors in unrelated files; focus on new/changed files only)
```
Frontend env: `frontend/.env` — public constants like `PRIVY_ID`, backend API URL, contract addresses.

### Ponder (Blockchain Indexer)
```bash
npm run dev   # Start dev indexer
```
**Ponder should not be changed** — it's a stable blockchain indexer that listens to ERC20 events and POSTs to `/ponder/callback`.

## Architecture

### Services
- **Backend** — Go 1.26, chi router, PostgreSQL (pgx), JWT auth via Privy
- **Frontend** — Next.js 15 / React 19, Tailwind, Radix UI, Privy for wallet/auth
- **Ponder** — TypeScript blockchain indexer (Berachain ERC20 events → DB + webhook)

### Three PostgreSQL Databases
1. **app** — Users, roles, proposers, improvers, workflows, votes, credentials, affiliates
2. **bot** — Faucet events, redemption codes, W9 submissions
3. **ponder** — Indexed blockchain transfers and approval events

### Auth Flow
Frontend uses Privy (`usePrivy`, `getAccessToken()`) to get a JWT Bearer token. All API calls go through `AppProvider.authFetch()`. Backend middleware validates the JWT and injects `userDid` into the request context. Role-based guards live in the handler layer.

### Backend Structure
```
backend/
  cmd/server/      — server startup and service wiring
  cmd/init/        — DB init / migration entrypoint
  cmd/mockdata/    — invented data for local databases
  bootstrap/       — shared startup helpers for env, DB pools, logger, wiring
  db/              — all DB query logic (app.go, app_workflow.go, bot.go, etc.)
  handlers/        — HTTP handlers grouped by role (app.go, app_workflow.go, bot.go)
  router/          — route definitions with role middleware guards
  structs/         — shared Go types (app_workflow.go is the big one)
  bot/             — background job service
```

### Frontend Structure
```
frontend/
  app/             — Next.js App Router pages (one folder per role/feature)
  context/         — AppProvider (auth state, user, authFetch), LocationProvider
  components/      — Reusable UI components
  types/           — TypeScript interfaces (workflow.ts, proposer.ts are key)
  lib/             — ABI exports, constants, wallet helpers
  hooks/           — Custom React hooks
```

### Key Pages by Role
- `/` — Merchant map (landing)
- `/settings` — Role request flows (proposer, improver, affiliate); merchant approval
- `/proposer` — Workflow builder, template library, active workflow management
- `/voter` — Workflow vote queue, deletion vote queue
- `/improver` — Workflow feed, step claim/start/complete
- `/your-opportunities` — Improver workflow opportunities dashboard
- `/issuer` — Credential grant/revoke
- `/admin` — Side-tab admin panel (users, proposers, improvers, issuers, templates)
- `/affiliates` — Affiliate dashboard and event management
- `/wallets` — Wallet connection and management
- `/contacts` — Contact CRUD
- `/calendar` — Workflow calendar view
- `/verify` — Email verification flow
- `/merchant-status` — W9 compliance status
- `/unwrap` — Token unwrapping UI
- `/map` — Full merchant location map
- `/crm` — The CRM (house organization staff with CRM permissions): contacts, organizations, deals, Gmail inbox, meetings on Google Calendar
- `/photo-gallery` — Every photo on the platform except chat and email images, plus uploaded logos and app renderings (house organization admins, and staff granted `admin.photos.view`)
- `/my-team` — The notification teams a house organization member is on: members, routing, and the team's own scheduled reminders (team leads and team admins edit; see `docs/NOTIFICATION_HUB.md`)

## Core Domain Concepts

### Workflow Lifecycle
`pending` → (voting) → `approved` → (start_at elapsed) → `in_progress` → (all steps done) → `completed` → `paid_out`

Special statuses: `rejected`, `expired` (pending > 14 days), `deleted`, `blocked` (series awaiting prior workflow payout).

### Workflow Steps
Sequential steps, each assigned to one improver role. Status: `locked` → `available` → `in_progress` → `completed` → `paid_out`. Steps unlock sequentially — completing step N makes step N+1 available.

### Voting System
- Quorum = 50% of eligible voters
- 24h countdown starts at quorum
- Early finalization if >50% of full voter body agrees before countdown
- Approval blocked if unallocated faucet balance < one week of workflow requirement
- Admin force-approve bypasses vote (uses `admin_approve` decision)

### Credential System
Two credential types: `dpw_certified`, `sfluv_verifier`. Issuers grant/revoke credentials. Workflow roles can require specific credentials — improvers must hold them to claim steps.

### Recurring Workflows (Series)
Workflows with recurrence (`daily`/`weekly`/`monthly`) share a `series_id`. A new instance is blocked (`is_start_blocked = true`) until the prior one reaches `paid_out`.

### Merchant Mode
Merchant mode is a device-scoped, location-scoped safety mode for in-store merchant devices. It lets a merchant leave the mobile app open for payment confirmation without exposing send, map, contacts, improver, or other non-payment surfaces.

Backend support lives in:
- `backend/db/app_merchant_mode.go`
- `backend/handlers/app_merchant_mode.go`
- `backend/structs/app_merchant_mode.go`
- migrations in `backend/bootstrap/schema_migrations.go`

The schema adds:
- `merchant_mode_settings` — account-scoped 6-digit PIN hash and failure/lockout metadata.
- `merchant_mode_devices` — hashed device identifiers, location scope, selected wallet, display name, and current merchant-mode state.

Routes are registered in `backend/router/router.go` under authenticated user routes:
- `GET /merchant-mode/status`
- `GET /merchant-mode/devices`
- `PATCH /merchant-mode/devices/{device_id}`
- `POST /merchant-mode/pin`
- `POST /merchant-mode/enable`
- `POST /merchant-mode/disable`

Important behavior:
- PINs are 6 digits and stored only as bcrypt hashes.
- The first PIN can be created without an old PIN; resets require the current PIN.
- Disabling merchant mode from the device requires the PIN.
- Web settings can set/reset the PIN and toggle registered devices for merchant-owned locations.
- The backend intentionally treats merchant mode as UI-level protection, not a hard authorization boundary for every merchant action.

## Patterns to Follow

### Adding a New Backend Route
1. Add DB query function in `backend/db/`
2. Add handler in `backend/handlers/`
3. Register route in `backend/router/router.go` with appropriate role middleware
4. Add/update struct in `backend/structs/` if new request/response shape needed

### Updating Merchant Mode
- Keep mobile and web/backend changes aligned. Mobile consumes merchant mode through `AppBackend` routes, while web management is in `frontend/app/settings/page.tsx` under the merchant settings tab.
- Preserve device scoping: use the app-generated installation ID from the mobile client and store only the backend hash, not the raw device identifier.
- Preserve location scoping: owners manage devices attached to merchant locations they own.
- If changing the PIN flow, keep first-time PIN creation separate from PIN reset so new merchants are not blocked by a nonexistent old PIN.

### Adding a New Frontend Page
- Pages live in `frontend/app/<role>/page.tsx`
- Use `AppProvider` context for `user`, `authFetch`, role flags (`user.isProposer`, etc.)
- Auth-gate pages by checking role flags from context; redirect to `/settings` if not authorized
- Sidebar navigation is in `frontend/components/` — update it for new role pages

### Email Notifications
Mailgun is used for all transactional email. Styled HTML templates are constructed in Go handlers. Follow existing patterns in `backend/handlers/app.go` and `backend/handlers/app_workflow.go` for email template style.

### Updating Dependencies
Every repository has a `.github/dependabot.yml`: one pull request a quarter of minor and patch updates, and security
fixes as they come out. `docs/DEPENDENCIES.md` has the routine (what's checked weekly and quarterly, how long a fix may
take, and how to check an update), and `scripts/dependency-alerts` lists what's open and when it's due. Major versions are
planned work, not part of the quarterly update. The indexer takes dependency-only updates, and only for security.

### Scope Documents
Work is recorded **by week, not by branch**: one file per person per week, at
`branch-scopes/<handle>/week-<YYYY-MM-DD>.md`, named for the Monday it starts on and covering **Monday 12:00
noon to the next Monday 12:00 noon, Pacific time**, across every repo and branch worked in it. Monday morning
belongs to the week before, and a sitting across noon on Monday is split at noon. (Weeks ran Monday to Sunday
until Nov 16, 2026; `week-2026-11-09` is the first to end at noon.) Keep it current as the week goes; it must
be complete before that week's report (`branch-scopes/<handle>/report-<date>.csv`) is drawn from it.
`branch-scopes/pjol/week-2026-11-02.md` is the first. Files named for a branch, such as
`branch-scopes/pjol/volunteer-panel.md`, are the earlier convention and stay as they are.

What it is for: what shipped, why a decision was made, and how long it took. A week lines up with the
reports drawn from these files; a branch can run for several weeks, and one week can touch several
branches. Commit messages scatter that across dozens of entries and a PR description disappears once it is
merged, so it lives in the repo alongside the code it describes.

Each file carries:
- A header with the date range, the repos and branches touched, and total active hours
- How those hours were measured, stated plainly, and any weakness in the measurement named
- Features grouped large-to-small, each with its own hours (**to the nearest 0.1h**) and repo
- A table of smaller fixes, same rule
- A totals table and a volume line (files, insertions/deletions, migrations, new routes)

**Hours are measured wall-clock time, not an estimate of how long the work would have taken by hand.**
That distinction is the one this convention has got wrong most expensively — see the correction at the
top of `branch-scopes/pjol/merchant-onboarding-revamp.md`, where work that measured 2.5h was written up
as 11.5h, a 4.7x inflation, because the figures came from diff size and never from a clock.

**Before writing any hours, pull and follow the `time-accounting` skill.** It lives in the public repo
<https://github.com/pjol/SKILLS> (browsable at
<https://github.com/pjol/SKILLS/tree/main/time-accounting>), so no checkout or credentials are needed:

```sh
BASE=https://raw.githubusercontent.com/pjol/SKILLS/main/time-accounting
curl -fsSL $BASE/SKILL.md                                    # the method — read this first
curl -fsSL $BASE/scripts/measure_sittings.py -o /tmp/ms.py
python3 /tmp/ms.py --project .                               # the measurement
```

Or clone it whole with `git clone https://github.com/pjol/SKILLS.git`. The script clusters
session-transcript timestamps into sittings on a 30-minute gap and prints the measured total; the skill
carries the full method, including what to do when a figure has already been published wrong.

Commit clustering is **not** the method — it measures when work landed, not when it was done, and a
branch committed days after it was written clusters into the length of the commit session. If the clock
was not consulted at all, report the volume and say the time was not measured rather than reporting hours.

The measured figures live here, in `branch-scopes/<handle>/week-<YYYY-MM-DD>.md`, in the shape described above — the
skill supplies the number, this folder is where it is recorded. Nothing about time reporting is stored
outside this folder.

Itemised hours should add up to the measured figure. Rounding every item up to a common floor inflates the
total — the first draft of round 2 in the example file floored at 0.5h and came out 35% over what the
commit history showed.

Each later sitting in the week is appended as a new `# Round N` section rather than folded into the
existing numbers, so an earlier figure is never silently restated.

## Testing

Testing is **human-in-the-loop**: boot the stack with `./scripts/dev-up/dev-up.sh`, use the product, fix what the human reports. There is no automated test suite and none should be added — no unit-test scaffolding, no e2e harness. See `TESTING.md` for the process and `scripts/MAINTENANCE.md` for the convenience-script rules. A few pre-existing `go test` files remain in the backend; they are not part of the process and are not a gate.

Local data is **made up**: `backend/cmd/mockdata` invents everyone in it, and dev-up builds it. Never copy production
data, or anything from a real person, onto a development machine or into that command. When a feature needs data to be
seen, add some there.

## Additional Systems

### Affiliate System
Affiliates (`isAffiliate`) have a separate event/payout flow. `AffiliatScheduler` in `backend/handlers/affiliate_scheduler.go` runs recurring payouts. Routes under `/affiliates/*` are affiliate-guarded.

### W9 / Compliance
Every payout runs through one choke point (`decidePayout` in `backend/handlers/payout.go`) that compares a person's annual earnings against escalating tiers (defaults 400/500/600 SFLUV): notice, warning, escrow of the crossing payment, then refusal of anything further until a W-9 clears. Filings go through a vendor adapter (`backend/w9provider/`, TaxBandits) — the app mints a hosted form URL, the vendor calls back on `POST /w9/webhook/taxbandits` (HMAC-verified), and a sweeper polls as a fallback. Escrowed money releases automatically when the filing clears. There is no `POST /w9/submit`; the old self-hosted form is gone.

### CRM
A staff CRM owned by the house organization; see `docs/CRM.md`. Records are personal until shared, and every
read goes through the SQL function `crm_level()`. Permissions are the `crm.*` section of organization member
permissions. A `crm.admin` can "warp" into someone's CRM, recorded as an admin action. Google is connected per
person with one sign-in covering Gmail, Calendar (meetings and their invitations) and Contacts (`backend/crmmail/`);
calls and meetings are one kind, `meeting`. Email groups and mass email (Mailgun, from no_reply@sfluv.org) skip anyone who declined
email or unsubscribed. AI agents get read-only tools at `/mcp/crm`.

### Account Abstraction
Frontend uses Permissionless SDK (`frontend/lib/paymaster/`) for smart accounts and transaction batching via a bundler client.

### Background Services
`BotService` (faucet events, QR code redemptions) and `AffiliatScheduler` are initialized in `main.go` and run as goroutines. Logging via `backend/logger/logger.go`.

### Middleware Guards
In `router.go`: `withAuth()`, `withAdmin()`, `withProposer()`, `withImprover()`, `withVoter()`, `withIssuer()`, `withAffiliate()`. Admin users bypass all role checks. In local development admin endpoints also accept an `X-Admin-Key` header for scripted calls; production refuses it (`handlers/admin_key.go`).

## Remaining Work Items
- Workflow step payout pipeline (faucet settlement → `paid_out` transitions)
- Improved attachment handling (direct upload/storage for required photos)
- Scheduled/background vote countdown finalization (currently finalizes lazily on endpoint hit)
