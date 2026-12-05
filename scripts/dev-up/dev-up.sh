#!/usr/bin/env bash
#
# Boots the whole SFLUV stack for local development:
#   - chain:    anvil forking Celo (chain id preserved: 42220)
#   - engine:   Citizen Wallet engine (pulled into ./tmp) against the fork,
#               with a localized clone of the SFLUV Celo community config
#   - sponsor:  generates + funds a local paymaster payer key, whitelists it
#               on the forked paymaster (impersonated owner updateSponsor),
#               and seeds the engine's encrypted sponsor row
#   - data:     clones the production databases into local postgres — the ONLY
#               step that touches production, and it is read-only (pg_dump)
#   - ponder:   indexes the local fork into the cloned ponder db
#   - backend:  Go API on :8080 (local community config, no external sends)
#   - frontend: Next.js on :3000
#   - webpage:  public marketing site (a sibling ../webpage checkout when you
#               have one, else pulled into ./tmp from git), on the first free
#               port from :3002 up,
#               pointed at the local backend
#   - mobile:   Expo (pulled into ./tmp, branch via MOBILE_APP_BRANCH, or a
#               local checkout via MOBILE_APP_DIR; background — use the
#               post-boot menu to open the iOS simulator)
#
# The webpage uses a sibling ../webpage checkout when one exists, so local edits
# are what you see; the mobile app is pulled from git. Either falls back to git
# so a fresh machine needs no manual checkouts. Setting WEBPAGE_DIR /
# MOBILE_APP_DIR switches that
# project to a local path, which wins whenever both are configured.
#
# After boot, an interactive menu takes the foreground: open the iOS simulator,
# set admin by email, set/clear user pranks, tail logs, quit.
#
# Usage:
#   ./scripts/dev-up/dev-up.sh                       # boot everything, then the post-boot menu
#   ./scripts/dev-up/dev-up.sh --no-mobile           # skip Expo (menu still runs, minus simulator)
#   ./scripts/dev-up/dev-up.sh --no-frontend         # skip the web app
#   ./scripts/dev-up/dev-up.sh --no-webpage          # skip the public marketing site
#   ./scripts/dev-up/dev-up.sh --no-backend          # skip the backend API
#   ./scripts/dev-up/dev-up.sh --no-ponder           # skip the indexer
#   ./scripts/dev-up/dev-up.sh --skip-db-clone       # reuse previously cloned local databases
#   ./scripts/dev-up/dev-up.sh --mobile-branch <b>   # pull the mobile app from branch <b>
#                                     # (overrides MOBILE_APP_BRANCH in .dev.env)
#   ./scripts/dev-up/dev-up.sh menu                  # dev utilities (set admin, trigger a
#                                                    # notification of any kind, set/clear user
#                                     # pranks) against the local db; boots nothing
#
# Configuration comes from ./.dev.env (auto-created from .dev.env.example).
# Logs live in tmp/logs/. Ctrl-C stops everything.

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"
TMP_DIR="$ROOT/tmp"
LOG_DIR="$TMP_DIR/logs"
DUMP_DIR="$TMP_DIR/dumps"
mkdir -p "$TMP_DIR" "$LOG_DIR" "$DUMP_DIR"

# Flags are parsed BEFORE .dev.env is sourced, so flag values are captured in
# override variables and applied after the source (otherwise the env file's
# values would silently clobber them).
RUN_BACKEND=1 RUN_PONDER=1 RUN_FRONTEND=1 RUN_MOBILE=1 RUN_WEBPAGE=1
SKIP_DB_CLONE_FLAG=""
MOBILE_BRANCH_OVERRIDE=""
MENU_MODE=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    menu|--menu)    MENU_MODE=1 ;;
    --no-mobile)    RUN_MOBILE=0 ;;
    --no-frontend)  RUN_FRONTEND=0 ;;
    --no-webpage)   RUN_WEBPAGE=0 ;;
    --no-backend)   RUN_BACKEND=0 ;;
    --no-ponder)    RUN_PONDER=0 ;;
    --skip-db-clone) SKIP_DB_CLONE_FLAG=1 ;;
    --mobile-branch)
      [[ $# -ge 2 && -n "$2" ]] || { echo "--mobile-branch requires a branch name"; exit 1; }
      MOBILE_BRANCH_OVERRIDE="$2"
      shift ;;
    --mobile-branch=*) MOBILE_BRANCH_OVERRIDE="${1#--mobile-branch=}" ;;
    -h|--help)      awk 'NR > 1 && !/^#/ { exit } NR > 1 { sub(/^# ?/, ""); print }' "$0"; exit 0 ;;
    *) echo "unknown arg: $1 (try --help)"; exit 1 ;;
  esac
  shift
done

c_blue()  { printf "\033[1;34m%s\033[0m\n" "$1"; }
c_green() { printf "\033[1;32m%s\033[0m\n" "$1"; }
c_yellow(){ printf "\033[1;33m%s\033[0m\n" "$1"; }
c_red()   { printf "\033[1;31m%s\033[0m\n" "$1"; }
die()     { c_red "$1"; exit 1; }

# Install node dependencies when they are missing OR stale. Testing only for a
# missing node_modules meant a pull that added a package left the old tree in
# place, and the service came up and then failed at request time with
# "Module not found: Can't resolve '<pkg>'" — which reads as a broken build
# rather than a stale checkout. Comparing against package.json catches that.
#
# The manager is chosen by the lockfile actually in the project, not by hand: a
# pnpm-lock.yaml resolves differently under npm, so npm both ignores the pinned
# tree and — on frontend/, which has no package-lock.json at all — fails outright
# with "Cannot read properties of null (reading 'edgesOut')". Neither symptom
# points at the lockfile, so detecting it here is what keeps the two in step.
ensure_deps() {
  local dir="$1" label="$2" logfile="$3"
  [[ -f "$dir/package.json" ]] || return 0

  # Staleness detection lives in deps_stale/stamp_deps, further down; this adds
  # the choice of package manager. It is not cosmetic: frontend/ ships only a
  # pnpm-lock.yaml, and npm there does not merely ignore the lockfile, it fails
  # outright with "Cannot read properties of null (reading 'edgesOut')" — which
  # surfaces much later as a missing module rather than a failed install.
  deps_stale "$dir" || return 0

  c_yellow "  installing $label deps…"
  if [[ -f "$dir/pnpm-lock.yaml" ]] && command -v pnpm >/dev/null 2>&1; then
    ( cd "$dir" && pnpm install --prefer-offline >"$logfile" 2>&1 )
  else
    ( cd "$dir" && npm install --no-audit --no-fund >"$logfile" 2>&1 )
  fi || { c_yellow "  $label dep install failed — see $logfile"; return 1; }

  stamp_deps "$dir"
  return 0
}

# ----------------------------------------------------------------------------
# Dev utilities menu (./scripts/dev-up/dev-up.sh menu) — does not boot any services. Operates
# on the local (cloned) app database only. All writes are gated behind explicit
# confirmation. The "prank" feature works with the backend's prank-forwarding
# middleware, which is compiled in only when IN_PRODUCTION!=true.
# ----------------------------------------------------------------------------

# pranks_active: succeeds when the pranks table exists AND holds at least one
# row. Existence is checked first so we never query a non-existent table.
pranks_active() {
  local exists count
  exists="$("${PSQL[@]}" -d "$APP_DB" -tAc "SELECT to_regclass('public.pranks') IS NOT NULL;" 2>/dev/null)"
  [[ "$exists" == "t" ]] || return 1
  count="$("${PSQL[@]}" -d "$APP_DB" -tAc "SELECT count(*) FROM pranks;" 2>/dev/null)"
  [[ "${count:-0}" =~ ^[0-9]+$ && "${count:-0}" -gt 0 ]]
}

# pick_user: searchable user chooser. $1 = label, $2 = initial search term.
# Emails can collide, so every row shows the user id; the caller selects the
# exact account. Result lands in PICKED_USER_ID / PICKED_USER_EMAIL.
PICKED_USER_ID=""
PICKED_USER_EMAIL=""
pick_user() {
  local label="$1" term="${2:-}"
  PICKED_USER_ID="" PICKED_USER_EMAIL=""
  while true; do
    if [[ -z "$term" ]]; then
      printf "  %s — search by email or user id (blank to cancel): " "$label"
      read -r term
      [[ -z "$term" ]] && return 1
    fi
    # Fed via stdin (not -c) so psql interpolates the :'q' variable; -v quoting
    # keeps the user-supplied search term injection-safe.
    local rows
    rows="$("${PSQL[@]}" -d "$APP_DB" -F $'\t' -v q="$term" <<'SQL' 2>/dev/null
SELECT id, COALESCE(NULLIF(TRIM(contact_email), ''), '(no email)')
  FROM users
 WHERE contact_email ILIKE '%' || :'q' || '%' OR id = :'q'
 ORDER BY LOWER(COALESCE(contact_email, '')), id
 LIMIT 50;
SQL
)"
    local ids=() emails=() id email
    while IFS=$'\t' read -r id email; do
      [[ -z "$id" ]] && continue
      ids+=("$id"); emails+=("$email")
    done <<< "$rows"
    if [[ ${#ids[@]} -eq 0 ]]; then
      c_yellow "    no users match \"$term\" — try again"
      term=""; continue
    fi
    echo
    local i
    for i in "${!ids[@]}"; do
      printf "    [%2d] %-32s %s\n" "$((i + 1))" "${emails[$i]}" "${ids[$i]}"
    done
    printf "  select 1-%d, 's' to search again (blank to cancel): " "${#ids[@]}"
    local choice; read -r choice
    [[ -z "$choice" ]] && return 1
    [[ "$choice" == "s" ]] && { term=""; continue; }
    if [[ "$choice" =~ ^[0-9]+$ && "$choice" -ge 1 && "$choice" -le ${#ids[@]} ]]; then
      PICKED_USER_ID="${ids[$((choice - 1))]}"
      PICKED_USER_EMAIL="${emails[$((choice - 1))]}"
      return 0
    fi
    c_yellow "    invalid selection"
  done
}

# ── Notification preview ─────────────────────────────────────────────────────
#
# Writes a notification straight into the local app database, so every kind the
# app can render can be looked at without waiting for the thing that normally
# produces it. There is no backend call here: the menu already works this way,
# and a dev-only HTTP endpoint would be a production surface to secure in
# exchange for nothing this cannot do.
#
# Three mechanisms, and the menu keeps them apart because acknowledging them is
# not the same operation:
#
#   ordinary   one user_notifications row. Looking at the screen is the ack,
#              which stamps seen_at.
#   internal   an internal_notifications row plus a delivered copy per
#              subscriber. Looking at it does NOT ack it — the alert is a
#              condition, and it ends by being acted on or going away. Ack here
#              means resolved_at + resolution, which clears it for EVERY
#              recipient at once, not just the one picked.
#   tier       not stored as a notification. The feed derives the "a W-9 is
#              coming up" prompt from a w9_tier_notices row, so previewing one
#              means writing that row. Acking stamps acknowledged_at, which
#              stops the modal and leaves the bell entry — a W-9 prompt is
#              answered by filing, not by being looked at.
#   escrow     also derived, but from a DIFFERENT table: "rewards are waiting"
#              comes from payout_ledger rows in state 'escrowed', not from a
#              tier row. Worth separating, because a tier row with an escrow
#              tier produces the tier prompt and not this one — the feed
#              suppresses the tier prompt entirely once anything is escrowed.
#
# Deliberately not offered: bulletin_message. Chat pushes are the one kind the
# backend decides NOT to record (the thread and the Messages tab already count
# them), so a history row for one would preview a state the app never produces.
#
# Not offered either: workflow_payout_pending, which is derived from a workflow
# mid-payout. Faking that means a workflow, its steps and a payout row, which is
# a fixture rather than a preview.

NOTIF_KINDS=(
  "transaction|ordinary|SFLuv received to Main wallet|25.00 SFLUV"
  "bulletin_moderation|ordinary|SFLuv Bulletin|A moderator removed your post."
  "volunteer_event_reminder|ordinary|Volunteer event reminder|Tenderloin Clean-up starts in two hours."
  "volunteer_event_blast|ordinary|Message from the organizer|Bring gloves — we are short this week."
  "internal_funding|internal|Faucet is low on CELO|0.4100 CELO, floor is 1.0000"
  "internal_uptime|internal|Backend is failing its health check|No response for 4 minutes."
  "internal_role_request|internal|Improver request|Sam Rivera is waiting on a decision."
  "internal_support_request|internal|Support request: Technical support|My redemption code will not scan."
  "w9_required|tier|A W-9 is coming up|notice_400"
  "w9_escrow_held|escrow|Rewards are waiting|500000000"
)

# notif_house_org: the organization internal alerts belong to. Matched on
# is_house for the same reason the backend does — a rename must not move them.
notif_house_org() {
  "${PSQL[@]}" -d "$APP_DB" -tAc "SELECT id FROM organizations WHERE is_house ORDER BY id LIMIT 1;" 2>/dev/null
}

notif_show_state() {
  local user_id="$1"
  echo
  c_blue "  current notification state for ${user_id}"
  "${PSQL[@]}" -d "$APP_DB" -v u="$user_id" <<'SQL' 2>/dev/null
\pset border 2
SELECT n.id,
       n.kind,
       left(n.title, 34) AS title,
       CASE WHEN n.seen_at IS NULL THEN 'unseen' ELSE 'seen' END AS state,
       COALESCE(i.resolution, '-')                               AS resolution,
       COALESCE(left(i.outcome, 26), '-')                        AS outcome
  FROM user_notifications n
  LEFT JOIN internal_notifications i ON i.id = n.internal_notification_id
 WHERE n.user_id = :'u'
 ORDER BY n.created_at DESC, n.id DESC
 LIMIT 12;
SQL
  local tiers
  tiers="$("${PSQL[@]}" -d "$APP_DB" -tAc "SELECT count(*) FROM w9_tier_notices WHERE user_id = '$user_id' AND acknowledged_at IS NULL;" 2>/dev/null)"
  [[ "${tiers:-0}" != "0" ]] && c_yellow "  ${tiers} outstanding W-9 tier notice(s) — these are derived, so they show in the feed with no row above"
  return 0
}

# notif_send: writes one notification. $1 = kind, $2 = mechanism, $3 = title,
# $4 = body/tier. Leaves NOTIF_LAST_* set for the ack step.
NOTIF_LAST_KIND=""
NOTIF_LAST_MECH=""
NOTIF_LAST_ID=""
notif_send() {
  local kind="$1" mech="$2" title="$3" body="$4" user_id="$5"
  NOTIF_LAST_KIND="$kind" NOTIF_LAST_MECH="$mech" NOTIF_LAST_ID=""

  case "$mech" in
    ordinary)
      NOTIF_LAST_ID="$("${PSQL[@]}" -d "$APP_DB" -tAc \
        "INSERT INTO user_notifications(user_id, kind, title, body, data)
         VALUES ('$user_id', '$kind', '$title', '$body',
                 jsonb_build_object('type', '$kind', 'preview', 'true'))
         RETURNING id;" 2>&1)" || { c_red "  insert failed: $NOTIF_LAST_ID"; return 1; }
      c_green "  wrote user_notifications #${NOTIF_LAST_ID} (${kind}) — unseen"
      ;;
    internal)
      local org alert_set alert_kind
      org="$(notif_house_org)"
      [[ -z "$org" ]] && { c_red "  no house organization in this database — internal alerts have nowhere to live"; return 1; }
      alert_kind="${kind#internal_}"
      case "$alert_kind" in
        funding|uptime) alert_set="dev" ;;
        support_request) alert_set="support" ;;
        *) alert_set="admin" ;;
      esac
      # A unique alert_key per preview, because the live-key index allows only
      # one unresolved alert per condition — reusing a key would update the
      # previous preview instead of making a new one.
      local key="preview:${alert_kind}:$(date +%s)"
      NOTIF_LAST_ID="$("${PSQL[@]}" -d "$APP_DB" -tAc \
        "INSERT INTO internal_notifications(organization_id, notification_set, alert_key, kind, title, body, fields, payload, urgent)
         VALUES ($org, '$alert_set', '$key', '$alert_kind', '$title', '$body',
                 jsonb_build_array(jsonb_build_object('label','Source','value','dev preview')),
                 jsonb_build_object('preview','true'), $( [[ "$alert_kind" == "uptime" ]] && echo true || echo false ))
         RETURNING id;" 2>&1)" || { c_red "  insert failed: $NOTIF_LAST_ID"; return 1; }
      # Delivered to the picked user whether or not they subscribe to the set,
      # which is the point of a preview: you are looking at the rendering, not
      # testing the subscription rules.
      "${PSQL[@]}" -d "$APP_DB" -q -c \
        "INSERT INTO user_notifications(user_id, kind, title, body, data, internal_notification_id)
         VALUES ('$user_id', '$alert_kind', '$title', '$body',
                 jsonb_build_object('type', 'internal_$alert_kind', 'notification_set', '$alert_set'), $NOTIF_LAST_ID);" >/dev/null 2>&1
      c_green "  wrote internal_notifications #${NOTIF_LAST_ID} (${alert_kind}, set '${alert_set}') and delivered it"
      ;;
    tier)
      local tier="$body" year
      year="$(date +%Y)"
      "${PSQL[@]}" -d "$APP_DB" -q -c \
        "INSERT INTO w9_tier_notices(user_id, tax_year, tier)
         VALUES ('$user_id', $year, '$tier')
         ON CONFLICT (user_id, tax_year, tier) DO UPDATE SET notified_at = NOW(), acknowledged_at = NULL;" >/dev/null 2>&1 \
        || { c_red "  insert failed"; return 1; }
      NOTIF_LAST_ID="$tier"
      c_green "  wrote w9_tier_notices (${tier}, ${year}) — the feed derives the prompt from it"
      c_yellow "  no history row: this kind is computed from live state and stays in the feed until a W-9 clears."
      ;;
    escrow)
      local amount="$body" year wallet
      year="$(date +%Y)"
      # The ledger is keyed on a recipient address, so the preview needs one.
      # The user's primary wallet if they have it, a filler if not — the feed
      # groups by user_id and tax year, so the address only has to exist.
      wallet="$("${PSQL[@]}" -d "$APP_DB" -tAc "SELECT COALESCE(NULLIF(TRIM(primary_wallet_address), ''), '0x0000000000000000000000000000000000000001') FROM users WHERE id = '$user_id';" 2>/dev/null)"
      NOTIF_LAST_ID="$("${PSQL[@]}" -d "$APP_DB" -tAc \
        "INSERT INTO payout_ledger(idempotency_key, user_id, recipient_address, tax_year, source, source_ref, amount_base, state, escrowed_at)
         VALUES ('dev-preview-' || gen_random_uuid()::text, '$user_id', '$wallet', $year, 'dev_preview', 'notification preview', $amount, 'escrowed', NOW())
         RETURNING id;" 2>&1)" || { c_red "  insert failed: $NOTIF_LAST_ID"; return 1; }
      c_green "  wrote payout_ledger #${NOTIF_LAST_ID} in state 'escrowed'"
      c_yellow "  this also SUPPRESSES the tier prompt — the feed shows the stricter 'rewards waiting' entry instead of 'a W-9 is coming up', which is the rule worth seeing."
      c_yellow "  it counts toward the faucet's allocated total while it exists. 'a' releases it."
      ;;
  esac
  return 0
}

notif_ack() {
  local user_id="$1"
  [[ -z "$NOTIF_LAST_KIND" ]] && { c_yellow "  nothing triggered yet"; return; }
  case "$NOTIF_LAST_MECH" in
    ordinary)
      "${PSQL[@]}" -d "$APP_DB" -q -c \
        "UPDATE user_notifications SET seen_at = NOW() WHERE id = $NOTIF_LAST_ID;" >/dev/null 2>&1
      c_green "  #${NOTIF_LAST_ID} marked seen — this is exactly what opening the screen does"
      ;;
    internal)
      "${PSQL[@]}" -d "$APP_DB" -q -c \
        "UPDATE internal_notifications
            SET resolved_at = NOW(), resolved_by = '$user_id', resolution = 'acked',
                outcome = 'Acknowledged from the dev menu'
          WHERE id = $NOTIF_LAST_ID;" >/dev/null 2>&1
      c_green "  alert #${NOTIF_LAST_ID} resolved as 'acked'"
      c_yellow "  it has left the active list for EVERY recipient, not just this user — that is what resolving an alert means."
      ;;
    tier)
      # NOTIF_LAST_ID carries the tier here — there is no row id to carry,
      # because the notification is not a row.
      "${PSQL[@]}" -d "$APP_DB" -q -c \
        "UPDATE w9_tier_notices SET acknowledged_at = NOW()
          WHERE user_id = '$user_id' AND tier = '$NOTIF_LAST_ID';" >/dev/null 2>&1
      c_green "  tier notice '${NOTIF_LAST_ID}' acknowledged"
      c_yellow "  the modal stops reappearing, but the bell entry does not: a W-9 prompt is answered by filing, not by being looked at."
      ;;
    escrow)
      "${PSQL[@]}" -d "$APP_DB" -q -c \
        "UPDATE payout_ledger SET state = 'released', released_at = NOW()
          WHERE id = $NOTIF_LAST_ID;" >/dev/null 2>&1
      c_green "  payout_ledger #${NOTIF_LAST_ID} released"
      c_yellow "  the feed entry goes with it, and the tier prompt comes back if one is outstanding — which is the escrow rule running in reverse."
      ;;
  esac
}

menu_trigger_notification() {
  pick_user "user to notify" || { c_yellow "  cancelled"; return; }
  local user_id="$PICKED_USER_ID" user_email="$PICKED_USER_EMAIL"
  c_blue "  notifying ${user_email} (${user_id})"

  while true; do
    echo
    local i entry kind mech title
    for i in "${!NOTIF_KINDS[@]}"; do
      entry="${NOTIF_KINDS[$i]}"
      IFS='|' read -r kind mech title _ <<< "$entry"
      printf "    [%2d] %-26s %-9s %s\n" "$((i + 1))" "$kind" "($mech)" "$title"
    done
    echo "    [ a] acknowledge the last one"
    echo "    [ s] show this user's notification state"
    printf "  select 1-%d, a, s (blank to finish): " "${#NOTIF_KINDS[@]}"
    local sel; read -r sel
    case "$sel" in
      "") return ;;
      a|A) notif_ack "$user_id" ;;
      s|S) notif_show_state "$user_id" ;;
      *)
        if [[ "$sel" =~ ^[0-9]+$ && "$sel" -ge 1 && "$sel" -le ${#NOTIF_KINDS[@]} ]]; then
          IFS='|' read -r kind mech title body <<< "${NOTIF_KINDS[$((sel - 1))]}"
          if notif_send "$kind" "$mech" "$title" "$body" "$user_id"; then
            notif_show_state "$user_id"
            c_blue "  open the app as this user to see it, then 'a' to acknowledge and 's' to compare"
          fi
        else
          c_yellow "    invalid selection"
        fi
        ;;
    esac
  done
}

menu_set_admin() {
  local email
  printf "  email to grant admin: "; read -r email
  email="$(printf '%s' "$email" | tr -d '[:space:]')"
  [[ -z "$email" ]] && { c_yellow "  cancelled"; return; }

  local matches
  matches="$("${PSQL[@]}" -d "$APP_DB" -F $'\t' -v e="$email" <<'SQL' 2>/dev/null
SELECT id, COALESCE(NULLIF(TRIM(contact_email), ''), '(no email)'), is_admin
  FROM users
 WHERE LOWER(TRIM(COALESCE(contact_email, ''))) = LOWER(:'e')
    OR id IN (SELECT user_id FROM user_verified_emails
               WHERE LOWER(TRIM(email_normalized)) = LOWER(:'e') AND active = TRUE)
 ORDER BY id;
SQL
)"
  if [[ -z "$matches" ]]; then c_yellow "  no accounts with email $email"; return; fi
  echo "  accounts matching $email:"
  while IFS=$'\t' read -r id em adm; do
    [[ -z "$id" ]] && continue
    printf "    %-32s %s   admin=%s\n" "$em" "$id" "$adm"
  done <<< "$matches"
  printf "  set ALL of the above to admin? [y/N]: "; local ok; read -r ok
  [[ "$ok" =~ ^[Yy]$ ]] || { c_yellow "  cancelled"; return; }

  local updated
  updated="$("${PSQL[@]}" -d "$APP_DB" -v e="$email" <<'SQL' 2>/dev/null
WITH upd AS (
  UPDATE users SET is_admin = true
   WHERE (LOWER(TRIM(COALESCE(contact_email, ''))) = LOWER(:'e')
      OR id IN (SELECT user_id FROM user_verified_emails
                 WHERE LOWER(TRIM(email_normalized)) = LOWER(:'e') AND active = TRUE))
     AND is_admin = false
   RETURNING id
)
SELECT count(*) FROM upd;
SQL
)"
  c_green "  granted admin to ${updated:-0} account(s) (already-admin accounts left unchanged)."
}

menu_set_prank() {
  echo "  PRANKER — the logged-in developer account whose requests get forwarded:"
  local pranker_email
  printf "  pranker email: "; read -r pranker_email
  pranker_email="$(printf '%s' "$pranker_email" | tr -d '[:space:]')"
  [[ -z "$pranker_email" ]] && { c_yellow "  cancelled"; return; }
  pick_user "pranker" "$pranker_email" || { c_yellow "  cancelled"; return; }
  local pranker_id="$PICKED_USER_ID" pranker_disp="$PICKED_USER_EMAIL"

  echo "  PRANKEE — the account to impersonate (see exactly what they see):"
  pick_user "prankee" "" || { c_yellow "  cancelled"; return; }
  local prankee_id="$PICKED_USER_ID" prankee_disp="$PICKED_USER_EMAIL"

  if [[ "$pranker_id" == "$prankee_id" ]]; then
    c_yellow "  pranker and prankee are the same user — nothing to do."; return
  fi

  if "${PSQL[@]}" -d "$APP_DB" -v pr="$pranker_id" -v pe="$prankee_id" >/dev/null 2>&1 <<'SQL'
CREATE TABLE IF NOT EXISTS pranks(
  pranker_user_id TEXT PRIMARY KEY,
  prankee_user_id TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO pranks(pranker_user_id, prankee_user_id)
VALUES (:'pr', :'pe')
ON CONFLICT (pranker_user_id)
DO UPDATE SET prankee_user_id = EXCLUDED.prankee_user_id, created_at = NOW();
SQL
  then
    c_green "  prank set: $pranker_disp  →  $prankee_disp"
    echo "    ($pranker_id  →  $prankee_id)"
    c_yellow "  the running backend picks this up on the next request — no restart needed."
  else
    c_red "  failed to set prank"
  fi
}

menu_clear_pranks() {
  pranks_active || { c_yellow "  no active pranks to clear."; return; }
  echo "  current pranks:"
  "${PSQL[@]}" -d "$APP_DB" -tAc \
    "SELECT '    ' || pranker_user_id || '  ->  ' || prankee_user_id FROM pranks;" 2>/dev/null
  printf "  drop the pranks table and clear ALL pranks? [y/N]: "; local ok; read -r ok
  [[ "$ok" =~ ^[Yy]$ ]] || { c_yellow "  cancelled"; return; }
  if "${PSQL[@]}" -d "$APP_DB" -c "DROP TABLE IF EXISTS pranks;" >/dev/null 2>&1; then
    c_green "  pranks cleared."
  else
    c_red "  failed to drop pranks table."
  fi
}

# The mock Gmail's control panel, served by the backend. It lists the mock
# mailboxes and can deliver a new message, revoke a connection (the CRM then
# asks to reconnect), rate-limit a mailbox, or reset it, and offers its
# correspondents as a CSV for the CRM's import so suggestions have contacts
# to match.
menu_mock_gmail() {
  local url="http://localhost:${BACKEND_PORT}/dev/gmail/"
  if ! curl -fsS -o /dev/null "$url" 2>/dev/null; then
    c_yellow "  the mock isn't answering at $url — is the backend up with CRM_MAIL_PROVIDER=mock?"
    return
  fi
  echo "  $url"
  command -v open >/dev/null 2>&1 && open "$url"
}

run_menu() {
  APP_DB="${APP_DB_NAME:-app}"
  "${PSQL[@]}" -d "$APP_DB" -c "SELECT 1" >/dev/null 2>&1 \
    || die "local app database '$APP_DB' not reachable — run ./scripts/dev-up/dev-up.sh first to clone it"
  while true; do
    echo
    c_blue "SFLUV dev utilities"
    echo "  1) Set admin by email"
    echo "  2) Set user prank"
    if pranks_active; then
      echo "  3) Clear pranks"
    fi
    echo "  4) Trigger a notification (preview any kind, then acknowledge it)"
    echo "  5) Open the mock Gmail controls (deliver mail, revoke, rate-limit)"
    echo "  q) Quit"
    printf "select: "; local sel; read -r sel
    case "$sel" in
      1) menu_set_admin ;;
      2) menu_set_prank ;;
      3) if pranks_active; then menu_clear_pranks; else c_yellow "  no active pranks."; fi ;;
      4) menu_trigger_notification ;;
      5) menu_mock_gmail ;;
      q|Q|"") break ;;
      *) c_yellow "  unknown selection" ;;
    esac
  done
}

ANVIL_PORT=8545
ANVIL_RPC="http://127.0.0.1:$ANVIL_PORT"
ENGINE_PORT=3001
ENGINE_URL="http://localhost:$ENGINE_PORT"
BACKEND_PORT=8080
PONDER_PORT=42069
FRONTEND_PORT=3000
# The webpage has no fixed-port requirement, so this is only where the search
# starts — the actual port is resolved at boot by pick_free_port. Starts above
# the frontend (:3000) and the engine (:3001).
WEBPAGE_PORT_BASE="${WEBPAGE_PORT_BASE:-3002}"
WEBPAGE_PORT=""
# A sibling checkout wins, then WEBPAGE_DIR, then git.
#
# The git default exists so a fresh machine needs no manual checkout, and that
# still holds — a machine without ../webpage clones as before. But on a machine
# that HAS the repo checked out next door, cloning was the wrong answer: the
# clone is reset --hard to origin, so uncommitted and unpushed webpage work was
# silently ignored and dev-up served main while you edited something else.
# Preferring the sibling is what "run my local changes" should mean.
#
# WEBPAGE_DIR still overrides, and WEBPAGE_DIR=git forces the clone when you
# want to check the webpage as deployed rather than as edited.
WEBPAGE_REPO="${WEBPAGE_REPO:-https://github.com/SFLuv/webpage.git}"
WEBPAGE_BRANCH="${WEBPAGE_BRANCH:-main}"
WEBPAGE_SIBLING="$(cd "$ROOT/.." 2>/dev/null && pwd)/webpage"
if [[ -z "${WEBPAGE_DIR:-}" && -d "$WEBPAGE_SIBLING" ]]; then
  WEBPAGE_DIR="$WEBPAGE_SIBLING"
elif [[ "${WEBPAGE_DIR:-}" == "git" ]]; then
  WEBPAGE_DIR=""
fi
WEBPAGE_DIR="${WEBPAGE_DIR:-}"
WEBPAGE_CHECKOUT="$TMP_DIR/webpage"
CELO_CHAIN_ID=42220

# From backend/celo-community-config.json (accounts["42220:..."]).
PAYMASTER_ADDRESS="0x825b77eE3e3AB05c3a342EEE37223494b6c97a55"
LOCAL_CONFIG_FILE="$TMP_DIR/local-community-config.json"

PIDS=()
CLEANED=0
STARTED=0   # set once we begin launching things; gates the cleanup port sweep

# kill_tree <SIG> <pid> — signal a process and all of its descendants, leaves
# first. This is what actually reaches the compiled binaries that `go run`,
# `next dev`, and expo spawn as grandchildren (a plain kill of the tracked pid
# leaves those orphaned and still holding their ports).
kill_tree() {
  local sig="$1" pid="$2" child
  for child in $(pgrep -P "$pid" 2>/dev/null); do
    kill_tree "$sig" "$child"
  done
  kill -"$sig" "$pid" 2>/dev/null || true
}

cleanup() {
  [[ "$CLEANED" -eq 1 ]] && return   # idempotent
  CLEANED=1
  trap - INT TERM EXIT               # disarm so we never re-enter
  [[ "$STARTED" -eq 0 ]] && exit 0   # nothing was launched — nothing to stop
  echo
  c_yellow "Shutting down…"
  # Polite TERM to every tracked subtree.
  for pid in ${PIDS[@]+"${PIDS[@]}"}; do
    kill_tree TERM "$pid"
  done
  # Give services a few seconds to exit gracefully (backend shuts down cleanly).
  for _ in 1 2 3; do
    local alive=0 pid
    for pid in ${PIDS[@]+"${PIDS[@]}"}; do
      kill -0 "$pid" 2>/dev/null && alive=1
    done
    [[ "$alive" -eq 0 ]] && break
    sleep 1
  done
  # Force-KILL anything still up, then free the known ports as a backstop.
  for pid in ${PIDS[@]+"${PIDS[@]}"}; do
    kill_tree KILL "$pid"
  done
  local p pids
  for p in "$ANVIL_PORT" "$ENGINE_PORT" "$PONDER_PORT" "$BACKEND_PORT" "$FRONTEND_PORT" ${FRONTEND_INTERNAL_PORT:+"$FRONTEND_INTERNAL_PORT"} ${WEBPAGE_PORT:+"$WEBPAGE_PORT"} 8081; do
    pids=$(lsof -ti tcp:"$p" 2>/dev/null || true)
    [[ -n "$pids" ]] && kill -9 $pids 2>/dev/null || true
  done
  c_green "Done. (tmp/ preserved — cloned DBs, payer key, and logs survive reruns)"
  exit 0
}
trap cleanup INT TERM EXIT

wait_for() { # wait_for <url> <name> <tries> [pid] [logfile] — up = HTTP responds.
  # When <pid> is given, stop early the moment that process exits instead of
  # polling a dead process for the full timeout.
  local url="$1" name="$2" tries="${3:-40}" pid="${4:-}" logfile="${5:-}"
  local i
  for ((i = 0; i < tries; i++)); do
    if curl -sk -o /dev/null "$url" 2>/dev/null; then
      c_green "  $name is up ($url)"
      return 0
    fi
    if [[ -n "$pid" ]] && ! kill -0 "$pid" 2>/dev/null; then
      c_red "  $name exited before becoming ready"
      [[ -n "$logfile" && -f "$logfile" ]] && tail -n 20 "$logfile"
      return 2
    fi
    sleep 1
  done
  c_red "  $name did not become ready at $url"
  [[ -n "$logfile" && -f "$logfile" ]] && tail -n 20 "$logfile"
  return 1
}

free_port() { # free_port <port> <name> — force-free a port, then WAIT until it
              # is actually released so the new bind can't race a dying process.
  local port="$1" name="$2" pids i announced=0
  for i in $(seq 1 20); do
    pids=$(lsof -ti tcp:"$port" 2>/dev/null || true)
    [[ -z "$pids" ]] && return 0
    if [[ "$announced" -eq 0 ]]; then
      c_yellow "  port $port in use — stopping existing $name"
      announced=1
    fi
    kill -9 $pids 2>/dev/null || true
    sleep 0.25
  done
  pids=$(lsof -ti tcp:"$port" 2>/dev/null || true)
  [[ -n "$pids" ]] && c_red "  could not free port $port (still held by: $pids)"
  return 0
}

pick_free_port() { # pick_free_port <start> [max_tries] — echo the first unused port.
  # Deliberately different from free_port(): that one CLAIMS a fixed port by
  # killing whoever holds it, which is right for services with a well-known
  # port (the frontend on :3000 is baked into Privy redirect URLs). The webpage
  # has no such constraint, so it takes whatever is free instead of killing a
  # process a developer may be relying on.
  local port="$1" tries="${2:-40}" i
  for ((i = 0; i < tries; i++)); do
    if [[ -z "$(lsof -ti tcp:"$port" 2>/dev/null || true)" ]]; then
      echo "$port"
      return 0
    fi
    port=$((port + 1))
  done
  return 1
}

# resolve_repo_dir <label> <local_dir> <repo_url> <branch> <checkout_dir>
#
# Resolves a sibling project to a working directory, echoing the path.
#
# Git is the default source so a fresh machine needs no manual checkouts. A
# local path is opt-in and WINS when set, which is what makes it possible to
# develop against uncommitted changes in a sibling repo. A local path that is
# set but missing falls back to git with a warning rather than silently
# skipping — a typo in a path should not look like "feature disabled".
resolve_repo_dir() {
  local label="$1" local_dir="$2" repo_url="$3" branch="$4" checkout_dir="$5"

  if [[ -n "$local_dir" ]]; then
    if [[ -d "$local_dir" ]]; then
      c_yellow "  $label: using local path $local_dir" >&2
      printf '%s\n' "$local_dir"
      return 0
    fi
    c_yellow "  $label: ${local_dir} not found — falling back to git" >&2
  fi

  if [[ -d "$checkout_dir/.git" ]]; then
    ( git -C "$checkout_dir" fetch origin "$branch" \
        && git -C "$checkout_dir" checkout "$branch" \
        && git -C "$checkout_dir" reset --hard "origin/$branch" ) >/dev/null 2>&1 \
      || { c_red "  $label: failed to update checkout in ${checkout_dir#"$ROOT"/}" >&2; return 1; }
  else
    git clone --branch "$branch" "$repo_url" "$checkout_dir" >/dev/null 2>&1 \
      || { c_red "  $label: failed to clone $repo_url" >&2; return 1; }
  fi

  printf '%s\n' "$checkout_dir"
  return 0
}

deps_stale() { # deps_stale <dir> — true when node_modules is missing or out of date.
  local dir="$1" manifest

  [[ -d "$dir/node_modules" ]] || return 0

  # A boot that only checked for the directory would silently run yesterday's
  # dependencies: every service here is pulled or pinned from git, so a commit
  # that adds a package leaves an existing node_modules in place and the build
  # fails on an unresolvable import. Comparing against the manifests catches
  # that, and costs one stat per file.
  for manifest in package.json package-lock.json pnpm-lock.yaml; do
    [[ -f "$dir/$manifest" && "$dir/$manifest" -nt "$dir/node_modules" ]] && return 0
  done

  return 1
}

stamp_deps() { # stamp_deps <dir> — mark node_modules as current for deps_stale.
  # npm leaves node_modules' mtime alone when an install changes nothing, so
  # without this a manifest newer than the tree would reinstall on every boot.
  [[ -d "$1/node_modules" ]] && touch "$1/node_modules"
}

start_bg() { # start_bg <name> <workdir> <logfile> <cmd...> — tracked background service.
  local name="$1" workdir="$2" logfile="$3"
  shift 3
  [[ -d "$workdir" ]] || die "  cannot start $name: missing directory $workdir"
  # </dev/null so no background service ever competes with the post-boot menu
  # for the terminal's stdin (Expo especially would otherwise grab keystrokes).
  ( cd "$workdir" && "$@" >"$logfile" 2>&1 </dev/null ) &
  PIDS+=($!)
  c_yellow "  $name logs: ${logfile#"$ROOT"/}"
}

export FOUNDRY_DISABLE_NIGHTLY_WARNING=1

# The menu subcommand only touches local psql, so it needs far less than a full
# boot: just psql (proven by the reachability probe below). A full boot needs
# the whole toolchain. Gating this here — before the .dev.env requirement — lets
# `./scripts/dev-up/dev-up.sh menu` run on a machine without foundry/go/node and without the
# hand-set PROD_DB_*/Privy config it never reads.
if [[ "$MENU_MODE" -eq 1 ]]; then
  command -v psql >/dev/null || die "missing required tool: psql"
else
  for tool in git go node npm psql createdb dropdb pg_dump pg_restore anvil cast python3 curl lsof pgrep; do
    command -v "$tool" >/dev/null || die "missing required tool: $tool"
  done
fi

# ----------------------------------------------------------------------------
# 0. Boot config (.dev.env — auto-created; prod DB creds + Privy are hand-set)
# ----------------------------------------------------------------------------
# The menu reads only LOCAL_DB_* (all defaulted below), so a missing .dev.env is
# fine there; a full boot needs the hand-set PROD_DB_*/Privy values, so it stops
# to have them filled in first.
if [[ -f "$ROOT/.dev.env" ]]; then
  set -a
  # shellcheck disable=SC1091
  source "$ROOT/.dev.env"
  set +a
elif [[ "$MENU_MODE" -ne 1 ]]; then
  cp "$ROOT/.dev.env.example" "$ROOT/.dev.env"
  c_yellow "created .dev.env from .dev.env.example — fill in PROD_DB_* and Privy values, then re-run"
  exit 1
fi

# CLI flags outrank .dev.env.
[[ -n "$SKIP_DB_CLONE_FLAG" ]] && SKIP_DB_CLONE=1
[[ -n "$MOBILE_BRANCH_OVERRIDE" ]] && MOBILE_APP_BRANCH="$MOBILE_BRANCH_OVERRIDE"

LOCAL_DB_HOST_PORT="${LOCAL_DB_HOST_PORT:-localhost:5432}"
LOCAL_DB_HOST="${LOCAL_DB_HOST_PORT%%:*}"
LOCAL_DB_PORT="${LOCAL_DB_HOST_PORT##*:}"

# Pick the local superuser role.
#
# The conventional default is "postgres", but Homebrew's postgresql formula
# creates a superuser named after the OS user and no "postgres" role at all.
# On such a machine `psql postgres` succeeds — it connects over a Unix socket
# as the OS user to the DATABASE named postgres — while `-U postgres` fails
# with `role "postgres" does not exist`, which reads like a connectivity
# problem and is not. So when LOCAL_DB_USER is not set explicitly, probe for a
# role that actually works instead of assuming one. An explicit setting in
# .dev.env is always respected.
if [[ -z "${LOCAL_DB_USER:-}" ]]; then
  for _db_user_candidate in postgres "$(whoami)"; do
    if PGPASSWORD="${LOCAL_DB_PASSWORD:-}" psql -h "$LOCAL_DB_HOST" -p "$LOCAL_DB_PORT" \
        -U "$_db_user_candidate" -d postgres -qAt -c "SELECT 1" >/dev/null 2>&1; then
      LOCAL_DB_USER="$_db_user_candidate"
      break
    fi
  done
  # Nothing worked: keep the conventional default so the probe below reports
  # the real psql error rather than a confusing fallback.
  LOCAL_DB_USER="${LOCAL_DB_USER:-postgres}"
fi

PSQL=(psql -h "$LOCAL_DB_HOST" -p "$LOCAL_DB_PORT" -U "$LOCAL_DB_USER" -v ON_ERROR_STOP=1 -qAt)

# Local database names, taken straight from PROD_DB_NAMES so that list is the
# single place a database is named. Entries are positional — app, bot, ponder —
# matching the default "app bot ponder", so renaming one on prod (e.g. the Celo
# indexer living in migration_celo_ponder) needs no second variable.
read -r _prod_app _prod_bot _prod_ponder _ <<< "${PROD_DB_NAMES:-app bot ponder}"
APP_DB_NAME="${APP_DB_NAME:-${_prod_app:-app}}"
BOT_DB_NAME="${BOT_DB_NAME:-${_prod_bot:-bot}}"
PONDER_DB_NAME="${PONDER_DB_NAME:-${_prod_ponder:-ponder}}"
ENGINE_DB_NAME="${ENGINE_DB_NAME:-cw_engine}"
unset _prod_app _prod_bot _prod_ponder

# pg_dump refuses to dump from a server newer than itself, and Homebrew's
# postgresql@15 shadows any newer client on PATH. Prefer an explicit override,
# then the highest-versioned client Homebrew has, then whatever is on PATH.
# Major version of a postgres client binary, or 0 if it cannot be determined.
# Output varies by build — "pg_dump (PostgreSQL) 17.5" but also
# "pg_dump (PostgreSQL) 15.13 (Homebrew)" — so take the first field that is
# version-shaped rather than the last field, and never emit a non-number (an
# arithmetic comparison against one aborts the caller under `set -u`).
pg_client_major() {
  local raw
  raw="$("$1" --version 2>/dev/null |
    awk '{ for (i = 1; i <= NF; i++) if ($i ~ /^[0-9]+(\.[0-9]+)*$/) { print $i; exit } }' |
    cut -d. -f1)"
  case "$raw" in
    ''|*[!0-9]*) printf '0\n' ;;
    *)           printf '%s\n' "$raw" ;;
  esac
}

resolve_pg_client() {
  local binary="$1" override="$2" candidate best best_version version
  if [[ -n "$override" ]]; then
    printf '%s\n' "$override"
    return
  fi
  best="$(command -v "$binary" 2>/dev/null || true)"
  if [[ -n "$best" ]]; then
    best_version="$(pg_client_major "$best")"
  else
    best_version=0
  fi
  for candidate in /opt/homebrew/opt/libpq*/bin/"$binary" \
                   /opt/homebrew/opt/postgresql@*/bin/"$binary" \
                   /usr/local/opt/libpq*/bin/"$binary" \
                   /usr/local/opt/postgresql@*/bin/"$binary"; do
    [[ -x "$candidate" ]] || continue
    version="$(pg_client_major "$candidate")"
    if [[ "$version" -gt "$best_version" ]]; then
      best="$candidate"
      best_version="$version"
    fi
  done
  printf '%s\n' "${best:-$binary}"
}

PG_DUMP_BIN="$(resolve_pg_client pg_dump "${PG_DUMP_BIN:-}")"
PG_RESTORE_BIN="$(resolve_pg_client pg_restore "${PG_RESTORE_BIN:-}")"

# Surface psql's own error. "cannot reach" alone sends people to check whether
# postgres is running, when the usual cause on a fresh Mac is a missing role,
# not a missing server.
if ! PSQL_PROBE_ERR="$("${PSQL[@]}" -d postgres -c "SELECT 1" 2>&1 >/dev/null)"; then
  c_red "cannot connect to local postgres at $LOCAL_DB_HOST_PORT as user '$LOCAL_DB_USER'"
  [[ -n "$PSQL_PROBE_ERR" ]] && printf '  psql: %s\n' "$(printf '%s' "$PSQL_PROBE_ERR" | head -n 3)"
  if printf '%s' "$PSQL_PROBE_ERR" | grep -qi 'role .* does not exist'; then
    c_yellow "  Homebrew's postgres creates a superuser named after your OS user, not 'postgres'."
    c_yellow "  Note that \`psql postgres\` connecting is not evidence this will: that opens the"
    c_yellow "  DATABASE named postgres over a socket as '$(whoami)', not the ROLE '$LOCAL_DB_USER' over TCP."
    c_yellow "  Fix with either:"
    c_yellow "    echo 'LOCAL_DB_USER=$(whoami)' >> .dev.env"
    c_yellow "    createuser -s postgres"
  fi
  exit 1
fi

# Dev utilities menu: operates on the already-cloned local database only. It
# boots nothing and never installs the shutdown trap, so it returns cleanly
# without tearing down a running stack.
if [[ "$MENU_MODE" -eq 1 ]]; then
  run_menu
  exit 0
fi

# All three Privy app ids must refer to the SAME Privy app: the backend
# rejects any token whose aud differs from PRIVY_APP_ID, so a mismatched
# mobile/web id means every authed request 403s.
for pair in "NEXT_PUBLIC_PRIVY_APP_ID:${NEXT_PUBLIC_PRIVY_APP_ID:-}" "EXPO_PUBLIC_PRIVY_APP_ID:${EXPO_PUBLIC_PRIVY_APP_ID:-}"; do
  pname="${pair%%:*}"; pval="${pair#*:}"
  if [[ -n "$pval" && -n "${PRIVY_APP_ID:-}" && "$pval" != "$PRIVY_APP_ID" ]]; then
    c_red "WARNING: $pname ($pval) != PRIVY_APP_ID (${PRIVY_APP_ID:-}) — that client's logins will 403 against this backend. Use ONE Privy app across .dev.env."
  fi
done

STARTED=1

# ----------------------------------------------------------------------------
# 1. Citizen Wallet engine source (into gitignored ./tmp)
# ----------------------------------------------------------------------------
ENGINE_REPO="${ENGINE_REPO:-https://github.com/citizenwallet/engine.git}"
ENGINE_BRANCH="${ENGINE_BRANCH:-main}"
ENGINE_DIR="$TMP_DIR/engine"

# ----------------------------------------------------------------------------
# 0b. Frontend build, started first and left to run alongside everything else
# ----------------------------------------------------------------------------
# The frontend is served from a production build now, not `next dev`. A dev
# server is quick to start and then pays for it on every first click — a cold
# /map compile was over two minutes, which is why this script used to curl
# twenty routes just to warm them. A production build front-loads all of that
# into one compile.
#
# It is kicked off here, before the chain, the databases and the backend, so it
# compiles while those boot. By the time step 8 is reached it is usually done
# and the server starts immediately; if not, step 8 waits for it.
FRONTEND_INTERNAL_PORT=3100
FRONTEND_BUILD_PID=""
if [[ "$RUN_FRONTEND" -eq 1 ]]; then
  c_blue "[0b/10] Frontend build (background)"
  ensure_deps "$ROOT/frontend" frontend "$LOG_DIR/frontend-install.log"
  ( cd "$ROOT/frontend" && npm run build >"$LOG_DIR/frontend-build.log" 2>&1 </dev/null ) &
  FRONTEND_BUILD_PID=$!
  c_yellow "  building while the rest boots: ${LOG_DIR#"$ROOT"/}/frontend-build.log"
fi

c_blue "[1/10] Citizen Wallet engine source ($ENGINE_BRANCH)"
if [[ -d "$ENGINE_DIR/.git" ]]; then
  ( git -C "$ENGINE_DIR" fetch origin "$ENGINE_BRANCH" \
      && git -C "$ENGINE_DIR" checkout "$ENGINE_BRANCH" \
      && git -C "$ENGINE_DIR" reset --hard "origin/$ENGINE_BRANCH" ) >/dev/null 2>&1 \
    || die "  failed to update engine checkout in tmp/engine"
  c_green "  engine updated (tmp/engine @ $ENGINE_BRANCH)"
else
  git clone --depth 1 --branch "$ENGINE_BRANCH" "$ENGINE_REPO" "$ENGINE_DIR" >/dev/null 2>&1 \
    || die "  failed to clone $ENGINE_REPO"
  c_green "  engine cloned (tmp/engine @ $ENGINE_BRANCH)"
fi

# ----------------------------------------------------------------------------
# 2. Databases (clone production — READ-ONLY against prod)
#
# Cloned BEFORE the chain is forked, deliberately. The dump can run for twenty
# minutes; if anvil forked first, Celo would advance past the fork while the
# dump ran and the cloned ponder index would claim coverage of blocks the fork
# has never seen (ponder_sync.intervals), which makes ponder abort on startup.
# Cloning first means the fork's "latest" is always at or past the index head.
# ----------------------------------------------------------------------------
if [[ "${SKIP_DB_CLONE:-0}" == "1" ]]; then
  c_blue "[2/10] Databases (skipped — reusing existing local clones)"
else
  c_blue "[2/10] Databases (cloning production: ${PROD_DB_NAMES:-app bot ponder})"
  [[ -n "${PROD_DB_HOST_PORT:-}" && -n "${PROD_DB_USER:-}" ]] \
    || die "  PROD_DB_HOST_PORT / PROD_DB_USER must be set in .dev.env (or use --skip-db-clone)"
  PROD_HOST="${PROD_DB_HOST_PORT%%:*}"
  PROD_PORT="${PROD_DB_HOST_PORT##*:}"
  # Entries are "prod_name" or "prod_name:local_name". The mapping form exists
  # because the prod database is not always named what the services read: e.g.
  # PROD_DB_NAMES="app bot migration_celo_ponder:ponder" clones the Celo ponder
  # database and restores it locally as `ponder`. Without the mapping the clone
  # lands in a database nothing is configured to read, and the stale local
  # `ponder` silently stays in use.
  for db_entry in ${PROD_DB_NAMES:-app bot ponder}; do
    prod_db="${db_entry%%:*}"
    local_db="${db_entry#*:}"
    [[ "$local_db" == "$db_entry" ]] && local_db="$prod_db"

    if [[ "$prod_db" == "$local_db" ]]; then
      c_yellow "  cloning ${prod_db}…"
    else
      c_yellow "  cloning ${prod_db} → local ${local_db}…"
    fi

    PGPASSWORD="${PROD_DB_PASSWORD:-}" "$PG_DUMP_BIN" -h "$PROD_HOST" -p "$PROD_PORT" -U "$PROD_DB_USER" \
      -d "$prod_db" -Fc --no-owner --no-acl -f "$DUMP_DIR/$local_db.dump" \
      || die "  pg_dump of $prod_db failed"
    dropdb  -h "$LOCAL_DB_HOST" -p "$LOCAL_DB_PORT" -U "$LOCAL_DB_USER" --if-exists "$local_db"
    createdb -h "$LOCAL_DB_HOST" -p "$LOCAL_DB_PORT" -U "$LOCAL_DB_USER" "$local_db"
    "$PG_RESTORE_BIN" -h "$LOCAL_DB_HOST" -p "$LOCAL_DB_PORT" -U "$LOCAL_DB_USER" \
      -d "$local_db" --no-owner --no-acl "$DUMP_DIR/$local_db.dump" 2>/dev/null \
      || c_yellow "  pg_restore for $local_db reported errors (often ignorable ownership noise)"
    c_green "  $local_db cloned"
  done
fi

# Sanitize cloned data that references production: the ponder_hooks table holds
# production callback URLs which local ponder would POST to during backfill.
if "${PSQL[@]}" -d "$PONDER_DB_NAME" -c "SELECT 1 FROM pg_tables WHERE tablename = 'ponder_hooks'" 2>/dev/null | grep -q 1; then
  "${PSQL[@]}" -d "$PONDER_DB_NAME" -c "UPDATE ponder_hooks SET url = 'http://localhost:$BACKEND_PORT/ponder/callback'" >/dev/null
  c_green "  ponder_hooks repointed at the local backend (no prod callbacks)"
fi

# ----------------------------------------------------------------------------
# 3. Chain (anvil fork of Celo, chain id preserved)
# ----------------------------------------------------------------------------
c_blue "[3/10] Chain (anvil fork of Celo, :$ANVIL_PORT)"
free_port "$ANVIL_PORT" anvil

# Left to itself anvil forks at whatever "latest" returns the instant it starts,
# and that block is too new to be safe: forno is load balanced, and the backend
# that answers the next call may not have it yet. The fork then dies on its
# first state read with
#   -32019 "block is out of range"
# which surfaces two steps later as "failed to fund payer" — the chain is up and
# healthy-looking, so it reads as a paymaster problem rather than a fork one.
#
# Backing off a small number of blocks puts the fork on something every backend
# has already seen. Still far ahead of the cloned ponder index, so the guard in
# the ponder step is unaffected. Set ANVIL_FORK_BLOCK to pin a specific block
# instead; set ANVIL_FORK_LAG to change the back-off.
if [[ -z "${ANVIL_FORK_BLOCK:-}" ]]; then
  _fork_lag="${ANVIL_FORK_LAG:-100}"
  _fork_head="$(curl -s -m 15 -X POST "${CELO_FORK_RPC_URL:-https://forno.celo.org}" \
    -H 'content-type: application/json' \
    -d '{"jsonrpc":"2.0","id":1,"method":"eth_blockNumber","params":[]}' 2>/dev/null \
    | python3 -c 'import sys,json; print(int(json.load(sys.stdin)["result"], 16))' 2>/dev/null || true)"
  if [[ "${_fork_head:-}" =~ ^[0-9]+$ && "$_fork_head" -gt "$_fork_lag" ]]; then
    ANVIL_FORK_BLOCK=$((_fork_head - _fork_lag))
    c_yellow "  forking at $ANVIL_FORK_BLOCK ($_fork_lag behind head $_fork_head, so every backend has it)"
  else
    c_yellow "  could not read the fork head — letting anvil pick, which may fail on its first state read"
  fi
  unset _fork_lag _fork_head
fi

ANVIL_ARGS=(--fork-url "${CELO_FORK_RPC_URL:-https://forno.celo.org}" --chain-id "$CELO_CHAIN_ID" --host 127.0.0.1 --port "$ANVIL_PORT")
[[ -n "${ANVIL_FORK_BLOCK:-}" ]] && ANVIL_ARGS+=(--fork-block-number "$ANVIL_FORK_BLOCK")
anvil "${ANVIL_ARGS[@]}" >"$LOG_DIR/anvil.log" 2>&1 &
PIDS+=($!)
c_yellow "  anvil logs: tmp/logs/anvil.log"
for ((i = 0; i < 120; i++)); do
  cast block-number --rpc-url "$ANVIL_RPC" >/dev/null 2>&1 && break
  [[ $i -eq 119 ]] && { c_red "  anvil did not come up"; tail -n 20 "$LOG_DIR/anvil.log"; exit 1; }
  sleep 1
done
c_green "  chain is up ($ANVIL_RPC, chain id $CELO_CHAIN_ID, forked from Celo)"

# The fork inherits the forked block's timestamp, so the chain starts however
# far back the fork does — and then stays there, because anvil only advances
# time when it mines. Account abstraction is what notices: the paymaster signs
# a user operation whose validity window is real wall-clock time, the chain
# evaluates it in the past, and the bundler rejects it as
#   AA32 expired or not due
# The visible symptom is nothing to do with clocks — a smart wallet that never
# finishes deploying and a wallets page stuck loading. Sync once here, and mine
# a block so the new time is what the next validation actually sees.
if cast rpc anvil_setTime "$(date +%s)" --rpc-url "$ANVIL_RPC" >/dev/null 2>&1; then
  cast rpc anvil_mine --rpc-url "$ANVIL_RPC" >/dev/null 2>&1 || true
  c_green "  chain clock synced to wall time (account abstraction rejects a stale one)"
else
  c_yellow "  could not sync the chain clock — smart wallet deployment may fail with AA32"
fi

# ----------------------------------------------------------------------------
# 4. Community config + engine service
# ----------------------------------------------------------------------------
c_blue "[4/10] Community config + engine (:$ENGINE_PORT)"
ENGINE_URL_LOCAL="$ENGINE_URL" ENGINE_WS_LOCAL="ws://localhost:$ENGINE_PORT" ANVIL_RPC_LOCAL="$ANVIL_RPC" \
python3 - "$ROOT/backend/celo-community-config.json" "$LOCAL_CONFIG_FILE" <<'PYEOF' || die "  failed to localize community config"
import json, os, sys

src, dst = sys.argv[1], sys.argv[2]
with open(src) as f:
    envelope = json.load(f)

cfg = envelope.get("json", envelope)
engine = os.environ["ENGINE_URL_LOCAL"]
engine_ws = os.environ["ENGINE_WS_LOCAL"]
anvil = os.environ["ANVIL_RPC_LOCAL"]

# Point every chain node at the local engine; add the anvil read RPC as the
# extras.rpc_url the backend/frontend prefer for read methods.
for chain in cfg.get("chains", {}).values():
    node = chain.setdefault("node", {})
    node["url"] = engine
    node["ws_url"] = engine_ws
extras = cfg.setdefault("extras", {})
extras["rpc_url"] = anvil

with open(dst, "w") as f:
    json.dump(envelope, f, indent=2)
PYEOF
c_green "  localized config → tmp/local-community-config.json (chains → engine, extras.rpc_url → anvil)"

if ! "${PSQL[@]}" -d postgres -c "SELECT 1 FROM pg_database WHERE datname = '$ENGINE_DB_NAME'" 2>/dev/null | grep -q 1; then
  createdb -h "$LOCAL_DB_HOST" -p "$LOCAL_DB_PORT" -U "$LOCAL_DB_USER" "$ENGINE_DB_NAME" \
    || die "  failed to create $ENGINE_DB_NAME database"
  c_green "  created local engine database ($ENGINE_DB_NAME)"
fi

# Persist a DB secret across reruns (encrypts sponsor private keys at rest).
# The engine parses it with crypto.HexToECDSA, so it MUST be 64 hex chars.
ENGINE_SECRET_FILE="$TMP_DIR/engine-db-secret"
if [[ ! -f "$ENGINE_SECRET_FILE" ]] || [[ "$(tr -d '[:space:]' < "$ENGINE_SECRET_FILE" | wc -c | tr -d ' ')" != "64" ]]; then
  python3 -c "import secrets; print(secrets.token_hex(32))" > "$ENGINE_SECRET_FILE"
fi
ENGINE_DB_SECRET="$(tr -d '[:space:]' < "$ENGINE_SECRET_FILE")"

# The engine loads its -env file with godotenv, which NEVER overrides variables
# already present in the process environment — an inherited DB_NAME/DB_USER from
# the caller's shell would silently redirect it to the wrong database. So the
# config is passed as explicit process env (which always wins); the file is kept
# as a reference and for running engine-bin by hand.
# DB_PASSWORD must be NON-EMPTY: the engine builds a keyword/value DSN
# ("user=... password= dbname=...") and an empty password= derails the
# dbname token, silently landing the connection in the default `postgres`
# database (verified empirically). Trust-auth local postgres ignores the
# password value, so a placeholder is fine; set LOCAL_DB_PASSWORD in
# .dev.env if your postgres actually requires one.
ENGINE_ENV=(
  "CHAIN_NAME=celo"
  "RPC_URL=$ANVIL_RPC"
  "RPC_WS_URL=ws://127.0.0.1:$ANVIL_PORT"
  "DB_USER=$LOCAL_DB_USER"
  "DB_PASSWORD=${LOCAL_DB_PASSWORD:-devpassword}"
  "DB_NAME=$ENGINE_DB_NAME"
  "DB_HOST=$LOCAL_DB_HOST"
  "DB_READER_HOST=$LOCAL_DB_HOST"
  "DB_PORT=$LOCAL_DB_PORT"
  "DB_SECRET=$ENGINE_DB_SECRET"
)
ENGINE_ENV_FILE="$TMP_DIR/engine.env"
printf '%s\n' "${ENGINE_ENV[@]}" > "$ENGINE_ENV_FILE"

( cd "$ENGINE_DIR" && go build -o "$TMP_DIR/engine-bin" ./cmd ) >"$LOG_DIR/engine-build.log" 2>&1 \
  || { c_red "  engine build failed:"; tail -n 20 "$LOG_DIR/engine-build.log"; exit 1; }
free_port "$ENGINE_PORT" engine
# shellcheck disable=SC2086
start_bg engine "$ENGINE_DIR" "$LOG_DIR/engine.log" env "${ENGINE_ENV[@]}" "$TMP_DIR/engine-bin" -env "$ENGINE_ENV_FILE" -port "$ENGINE_PORT" ${ENGINE_EXTRA_FLAGS:-}
wait_for "$ENGINE_URL/v1/rpc" "engine" 30 "${PIDS[${#PIDS[@]}-1]}" "$LOG_DIR/engine.log" || exit 1

# ----------------------------------------------------------------------------
# 5. Paymaster sponsor (local payer key: fund, whitelist, seed)
# ----------------------------------------------------------------------------
c_blue "[5/10] Paymaster sponsor (prank + whitelist)"

# Persist the payer key across reruns.
PAYER_KEY_FILE="$TMP_DIR/payer.key"
if [[ ! -f "$PAYER_KEY_FILE" ]]; then
  OUT="$(cast wallet new)"
  PAYER_ADDRESS="$(printf '%s' "$OUT" | grep -oE '0x[a-fA-F0-9]{40}' | head -1)"
  PAYER_PK="$(printf '%s' "$OUT" | grep -oE '0x[a-fA-F0-9]{64}' | head -1)"
  printf '%s\n%s\n' "$PAYER_ADDRESS" "$PAYER_PK" > "$PAYER_KEY_FILE"
fi
PAYER_ADDRESS="$(sed -n 1p "$PAYER_KEY_FILE")"
PAYER_PK="$(sed -n 2p "$PAYER_KEY_FILE")"
[[ "$PAYER_ADDRESS" =~ ^0x[a-fA-F0-9]{40}$ ]] || die "  could not derive payer address (see tmp/payer.key)"

# Fund the payer with native CELO for gas (1000 ether).
FUND_WEI="0x3635C9ADC5DEA00000"
cast rpc anvil_setBalance "$PAYER_ADDRESS" "$FUND_WEI" --rpc-url "$ANVIL_RPC" >/dev/null \
  || die "  failed to fund payer"
c_green "  payer $PAYER_ADDRESS funded (1000 CELO)"

# Whitelist: impersonate the paymaster owner and call updateSponsor(payer).
PM_OWNER="$(cast call "$PAYMASTER_ADDRESS" 'owner()(address)' --rpc-url "$ANVIL_RPC")" \
  || die "  failed to read paymaster owner"
cast rpc anvil_impersonateAccount "$PM_OWNER" --rpc-url "$ANVIL_RPC" >/dev/null
cast rpc anvil_setBalance "$PM_OWNER" "$FUND_WEI" --rpc-url "$ANVIL_RPC" >/dev/null
cast send "$PAYMASTER_ADDRESS" 'updateSponsor(address)' "$PAYER_ADDRESS" \
  --from "$PM_OWNER" --unlocked --rpc-url "$ANVIL_RPC" >/dev/null \
  || die "  updateSponsor reverted (owner: $PM_OWNER)"
NEW_SPONSOR="$(cast call "$PAYMASTER_ADDRESS" 'sponsor()(address)' --rpc-url "$ANVIL_RPC")"
[[ "$(printf '%s' "$NEW_SPONSOR" | tr '[:upper:]' '[:lower:]')" == "$(printf '%s' "$PAYER_ADDRESS" | tr '[:upper:]' '[:lower:]')" ]] \
  || die "  paymaster sponsor() is $NEW_SPONSOR, expected $PAYER_ADDRESS"
c_green "  paymaster sponsor updated on-chain (owner $PM_OWNER impersonated)"

# Seed the engine's sponsor table. The engine's key parser rejects a 0x prefix,
# and cmd/encrypt logs its result to stderr as "key: <value>".
PAYER_PK_NOPREFIX="${PAYER_PK#0x}"
ENC_PK="$(cd "$ENGINE_DIR" && go run ./cmd/encrypt -s "$ENGINE_DB_SECRET" -v "$PAYER_PK_NOPREFIX" 2>&1 | sed -n 's/.*key: //p' | tail -1 | tr -d '[:space:]')"
[[ -n "$ENC_PK" ]] || die "  engine cmd/encrypt produced no output"

# The engine names its tables by chain id (t_sponsors_<chainId>), created in
# DB_NAME at startup.
SPONSOR_TABLE="t_sponsors_$CELO_CHAIN_ID"
FOUND_SPONSOR_TABLE=""
for _ in $(seq 1 15); do
  FOUND_SPONSOR_TABLE="$("${PSQL[@]}" -d "$ENGINE_DB_NAME" -c "SELECT tablename FROM pg_tables WHERE tablename = '$SPONSOR_TABLE' LIMIT 1" 2>/dev/null || true)"
  [[ -n "$FOUND_SPONSOR_TABLE" ]] && break
  sleep 2
done
[[ -n "$FOUND_SPONSOR_TABLE" ]] || die "  $SPONSOR_TABLE never appeared in $ENGINE_DB_NAME — see tmp/logs/engine.log (did the engine connect to the right database?)"
"${PSQL[@]}" -d "$ENGINE_DB_NAME" -c "DELETE FROM $SPONSOR_TABLE WHERE lower(contract) = lower('$PAYMASTER_ADDRESS')" >/dev/null
"${PSQL[@]}" -d "$ENGINE_DB_NAME" -c "INSERT INTO $SPONSOR_TABLE (contract, pk, created_at, updated_at) VALUES ('$PAYMASTER_ADDRESS', '$ENC_PK', now(), now())" >/dev/null \
  || die "  failed to seed sponsor row"
c_green "  engine sponsor row seeded ($SPONSOR_TABLE)"

# ----------------------------------------------------------------------------
# 5b. Faucet (local bot key: generate, fund with gas, clone production balance)
# ----------------------------------------------------------------------------
# The backend's faucet ("bot") signs every reward payout and its balance gates
# event creation and workflow approval. Without a signer the balance reads as
# the zero address and every value check fails — which surfaced as "Error
# getting unallocated faucet balance" and blocked event creation entirely.
#
# Production keys must never come near a dev boot, so the signer here is always
# generated locally with `cast wallet new`. The only thing taken from
# backend/.env is BOT_ADDRESS, which is a public address used to find a starting
# balance to clone off the fork — never a key.
c_blue "[5b/10] Faucet (local bot key + cloned balance)"

FAUCET_KEY_FILE="$TMP_DIR/faucet.key"
if [[ ! -f "$FAUCET_KEY_FILE" ]]; then
  OUT="$(cast wallet new)"
  FAUCET_ADDRESS_LOCAL="$(printf '%s' "$OUT" | grep -oE '0x[a-fA-F0-9]{40}' | head -1)"
  FAUCET_PK="$(printf '%s' "$OUT" | grep -oE '0x[a-fA-F0-9]{64}' | head -1)"
  printf '%s\n%s\n' "$FAUCET_ADDRESS_LOCAL" "$FAUCET_PK" > "$FAUCET_KEY_FILE"
fi
FAUCET_ADDRESS_LOCAL="$(sed -n 1p "$FAUCET_KEY_FILE")"
FAUCET_PK="$(sed -n 2p "$FAUCET_KEY_FILE")"
[[ "$FAUCET_ADDRESS_LOCAL" =~ ^0x[a-fA-F0-9]{40}$ ]] || die "  could not derive faucet address (see tmp/faucet.key)"

# Gas for payouts.
cast rpc anvil_setBalance "$FAUCET_ADDRESS_LOCAL" "$FUND_WEI" --rpc-url "$ANVIL_RPC" >/dev/null \
  || die "  failed to fund faucet with gas"

# Token multiplier the backend applies to whole-SFLUV amounts. Derived from the
# community config rather than hard-coded: the token has 6 decimals, and the
# stale 1e18 in .env.example would inflate every amount by a factor of a
# trillion.
TOKEN_ADDRESS="$(python3 -c "
import json
d = json.load(open('$LOCAL_CONFIG_FILE'))['json']
print(d['community']['primary_token']['address'])
" 2>/dev/null || true)"
TOKEN_DECIMAL_PLACES="$(python3 -c "
import json
d = json.load(open('$LOCAL_CONFIG_FILE'))['json']
addr = d['community']['primary_token']['address']
chain = d['community']['primary_token']['chain_id']
print(d['tokens'][f'{chain}:{addr}']['decimals'])
" 2>/dev/null || echo 6)"
TOKEN_MULTIPLIER="1$(printf '0%.0s' $(seq 1 "$TOKEN_DECIMAL_PLACES"))"

# Clone the production faucet's token balance onto the local one. anvil forks
# mainnet, so the fork already holds production state — impersonating the real
# faucet and transferring costs nothing and touches no live system.
PROD_FAUCET_ADDRESS="${PROD_FAUCET_ADDRESS:-}"
if [[ -z "$PROD_FAUCET_ADDRESS" && -f "$ROOT/backend/.env" ]]; then
  PROD_FAUCET_ADDRESS="$(grep -E '^BOT_ADDRESS=' "$ROOT/backend/.env" | head -1 | cut -d= -f2- | tr -d '"' | tr -d "'" | tr -d '[:space:]')"
fi

FAUCET_TOKENS="0"
if [[ "$PROD_FAUCET_ADDRESS" =~ ^0x[a-fA-F0-9]{40}$ && -n "$TOKEN_ADDRESS" ]]; then
  PROD_BAL="$(cast call "$TOKEN_ADDRESS" 'balanceOf(address)(uint256)' "$PROD_FAUCET_ADDRESS" --rpc-url "$ANVIL_RPC" 2>/dev/null | awk '{print $1}')"
  if [[ "$PROD_BAL" =~ ^[0-9]+$ && "$PROD_BAL" != "0" ]]; then
    cast rpc anvil_impersonateAccount "$PROD_FAUCET_ADDRESS" --rpc-url "$ANVIL_RPC" >/dev/null
    cast rpc anvil_setBalance "$PROD_FAUCET_ADDRESS" "$FUND_WEI" --rpc-url "$ANVIL_RPC" >/dev/null
    if cast send "$TOKEN_ADDRESS" 'transfer(address,uint256)' "$FAUCET_ADDRESS_LOCAL" "$PROD_BAL" \
        --from "$PROD_FAUCET_ADDRESS" --unlocked --rpc-url "$ANVIL_RPC" >/dev/null 2>&1; then
      FAUCET_TOKENS="$((PROD_BAL / TOKEN_MULTIPLIER))"
      c_green "  cloned production faucet balance: $FAUCET_TOKENS SFLUV"
    else
      c_yellow "  could not transfer the cloned balance; faucet starts empty"
    fi
    cast rpc anvil_stopImpersonatingAccount "$PROD_FAUCET_ADDRESS" --rpc-url "$ANVIL_RPC" >/dev/null 2>&1 || true
  else
    c_yellow "  production faucet $PROD_FAUCET_ADDRESS holds no $TOKEN_ADDRESS balance on the fork"
  fi
else
  c_yellow "  PROD_FAUCET_ADDRESS not set and none found in backend/.env — faucet starts empty"
  c_yellow "  set PROD_FAUCET_ADDRESS in .dev.env to clone a starting balance"
fi
c_green "  faucet $FAUCET_ADDRESS_LOCAL ready (gas funded, ${TOKEN_DECIMAL_PLACES}-decimal token)"

# ----------------------------------------------------------------------------
# 6. Ponder (indexes the fork into the cloned db)
# ----------------------------------------------------------------------------
if [[ "$RUN_PONDER" -eq 1 ]]; then
  c_blue "[6/10] Ponder (:$PONDER_PORT)"
  free_port "$PONDER_PORT" ponder

  # A cloned ponder index that reaches past the block the fork is pinned to
  # makes ponder abort with "Finalized block for chain <id> cannot move
  # backwards". Cloning before the fork (step 2) makes that impossible, but
  # --skip-db-clone can pair a fresh fork with a clone from an earlier session.
  #
  # Warn rather than repair. Rewinding the watermark looks like the fix and is
  # not: ponder_sync.intervals still claims the higher range, so ponder
  # re-indexes blocks whose rows already exist and dies on primary-key conflicts
  # instead ("Failed to write cached database rows"). The real remedies are
  # re-cloning or pinning ANVIL_FORK_BLOCK, both of which are the operator's call.
  if "${PSQL[@]}" -d "$PONDER_DB_NAME" -tAc \
      "SELECT to_regclass('ponder_sync.intervals') IS NOT NULL;" 2>/dev/null | grep -q '^t$'; then
    IDX_HEAD="$("${PSQL[@]}" -d "$PONDER_DB_NAME" -tAc \
      "SELECT COALESCE(MAX(UPPER(r)), 0) FROM ponder_sync.intervals i, UNNEST(i.blocks) r WHERE i.chain_id = $CELO_CHAIN_ID;" 2>/dev/null | tr -d '[:space:]')"
    FORK_HEAD="$(cast block-number --rpc-url "$ANVIL_RPC" 2>/dev/null || true)"
    if [[ "${IDX_HEAD:-0}" =~ ^[0-9]+$ && "${FORK_HEAD:-}" =~ ^[0-9]+$ && "$IDX_HEAD" -gt "$FORK_HEAD" ]]; then
      c_yellow "  cloned ponder index reaches block $IDX_HEAD but the fork is pinned at $FORK_HEAD"
      c_yellow "  ponder will refuse to start — re-clone (drop --skip-db-clone), or set ANVIL_FORK_BLOCK=$IDX_HEAD"
    fi
  fi
  ensure_deps "$ROOT/ponder" ponder "$LOG_DIR/ponder-install.log"
  PONDER_ENV=(
    "DATABASE_URL=postgresql://$LOCAL_DB_USER:@$LOCAL_DB_HOST_PORT/$PONDER_DB_NAME"
    "PONDER_RPC_URL_1=$ANVIL_RPC"
    "ADMIN_KEY=${DEV_PONDER_KEY:-local-dev-ponder-key}"
    # `ponder dev` defaults this to "public"; `ponder start` requires it stated.
    "DATABASE_SCHEMA=${PONDER_DATABASE_SCHEMA:-public}"
  )
  [[ -n "${PONDER_START_BLOCK:-}" ]] && PONDER_ENV+=("PONDER_START_BLOCK=$PONDER_START_BLOCK")
  # npx ponder directly, NOT `npm run dev`: the npm script shell-sources
  # ./ponder/.env, which would override the explicit local env above (ponder's
  # own dotenv loading respects process-env precedence, so this stays local).
  #
  # `start`, not `dev`. The local ponder database is a clone of production, and
  # its tables hold Berachain history that was backfilled rather than indexed —
  # nothing can regenerate those rows. Ponder refuses to reuse a populated
  # schema when the command is `dev`, unconditionally, because dev mode drops
  # and recreates tables on every reload; that would destroy the backfill.
  # `start` instead compares build ids, and the build id is a hash of
  # {ordering, contracts, accounts, blocks} — `chains` is excluded, so pointing
  # ponder at the anvil fork does not change it. A matching build id lets ponder
  # attach to the existing tables and append.
  start_bg ponder "$ROOT/ponder" "$LOG_DIR/ponder.log" env "${PONDER_ENV[@]}" npx ponder start
  c_yellow "  note: ponder's chain id is hardcoded to $CELO_CHAIN_ID (anvil matches); it attaches to the cloned schema and indexes forward from the configured start block"
else
  c_blue "[6/10] Ponder (skipped)"
fi

# Resolve the webpage source and port BEFORE the backend starts: the backend
# needs the portal URL to build signup-confirmation links, and the webpage
# itself does not boot until step 9.
if [[ "$RUN_WEBPAGE" -eq 1 ]]; then
  if WEBPAGE_RESOLVED="$(resolve_repo_dir webpage "$WEBPAGE_DIR" "$WEBPAGE_REPO" "$WEBPAGE_BRANCH" "$WEBPAGE_CHECKOUT")"; then
    WEBPAGE_DIR="$WEBPAGE_RESOLVED"
    WEBPAGE_PORT="$(pick_free_port "$WEBPAGE_PORT_BASE")" \
      || { c_yellow "  no free port found from $WEBPAGE_PORT_BASE up — skipping webpage"; RUN_WEBPAGE=0; }
  else
    c_yellow "  webpage source unavailable — skipping"
    RUN_WEBPAGE=0
  fi
fi

# ----------------------------------------------------------------------------
# 7. Backend (local community config; no external sends)
# ----------------------------------------------------------------------------
if [[ "$RUN_BACKEND" -eq 1 ]]; then
  c_blue "[7/10] Backend (:$BACKEND_PORT)"
  free_port "$BACKEND_PORT" backend
  # Passed as explicit process env (wins over any dotenv file); ENV_FILE points
  # at /dev/null so godotenv can never fall back to backend/.env, which may
  # carry production values. tmp/backend.dev.env is a reference copy only.
  BACKEND_ENV=(
    "PORT=$BACKEND_PORT"
    "IN_PRODUCTION=false"
    # https, not http: the dev frontend is served over TLS, so http://…:3000
    # refuses the connection outright. The backend builds outbound links from
    # this — email CTAs, and the SFLuv organiser avatar the marketing site shows
    # on every event card — so getting the scheme wrong renders as a broken
    # image and dead links rather than anything that names the cause.
    "APP_BASE_URL=https://localhost:$FRONTEND_PORT"
    "DB_USER=$LOCAL_DB_USER"
    "DB_PASSWORD="
    "DB_BASE_URL=$LOCAL_DB_HOST_PORT"
    "DB_URL=$LOCAL_DB_HOST_PORT"
    "APP_DB_NAME=$APP_DB_NAME"
    "BOT_DB_NAME=$BOT_DB_NAME"
    "PONDER_DB_NAME=$PONDER_DB_NAME"
    "CLIENT_CONFIG_LOCAL_ONLY=true"
    "CLIENT_CONFIG_FALLBACK_PATH=$LOCAL_CONFIG_FILE"
    "RPC_URL=$ANVIL_RPC"
    "ENGINE_RPC_URL=$ENGINE_URL"
    "ENGINE_WS_URL=ws://localhost:$ENGINE_PORT"
    "PRIVY_APP_ID=${PRIVY_APP_ID:-}"
    "PRIVY_VKEY=${PRIVY_VKEY:-}"
    # Server-side Google Places verification for merchant locations. Falls back
    # to the browser key, which works as long as it is not referrer-restricted.
    # Empty is safe: verification is skipped and local validation still applies.
    "GOOGLE_MAPS_SERVER_API_KEY=${GOOGLE_MAPS_SERVER_API_KEY:-${NEXT_PUBLIC_GOOGLE_MAPS_API_KEY:-}}"
    "ADMIN_KEY=${DEV_ADMIN_KEY:-local-dev-admin-key}"
    "PONDER_SERVER_BASE_URL=http://localhost:$PONDER_PORT"
    "PONDER_KEY=${DEV_PONDER_KEY:-local-dev-ponder-key}"
    "PONDER_CALLBACK_URL=http://localhost:$BACKEND_PORT/ponder/callback"
    "NOTIFICATION_TEST_MODE=true"
    # W-9 collection and payout escrow.
    #
    # The fake provider serves a stub tax form from the backend. Submitting it
    # records signed_at and nothing else; the backend finds out on its next
    # maintenance sweep, which is exactly how production works — this vendor
    # publishes no webhooks, so polling is the only completion path. The stub
    # never asks for a tax identification number, and must not: keeping an SSN
    # out of our systems is the entire reason for using a vendor.
    "W9_PROVIDER=${W9_PROVIDER:-fake}"
    # Only defaulted for the stub, which serves its form from this backend and
    # so genuinely does live at localhost. For a real provider the same variable
    # means the vendor's API root, and defaulting it here pointed the adapter at
    # us: every form request came back 404 from our own router, which reads as
    # the vendor rejecting it. That used to be a comment telling you to clear
    # it; a comment is a poor substitute for not setting it.
    "W9_PROVIDER_BASE_URL=${W9_PROVIDER_BASE_URL:-$([[ "${W9_PROVIDER:-fake}" == "fake" ]] && printf 'http://localhost:%s' "$BACKEND_PORT")}"
    # TaxBandits. Export these before running to point the local stack at the
    # sandbox instead of the stub. Leaving the base URL unset lets the adapter
    # pick its own sandbox or production host from W9_PROVIDER_ENV.
    # None of these are secrets in this file; they are read from the shell and
    # left empty so nothing sensitive is ever written to disk here.
    "W9_PROVIDER_CLIENT_ID=${W9_PROVIDER_CLIENT_ID:-}"
    "W9_PROVIDER_CLIENT_SECRET=${W9_PROVIDER_CLIENT_SECRET:-}"
    "W9_PROVIDER_USER_TOKEN=${W9_PROVIDER_USER_TOKEN:-}"
    # The payer GUID from Business/Create. Nothing can be requested until it
    # exists, and a missing value is a hard error rather than a silent disable.
    "W9_PROVIDER_BUSINESS_ID=${W9_PROVIDER_BUSINESS_ID:-}"
    "W9_PROVIDER_API_VERSION=${W9_PROVIDER_API_VERSION:-v1.7.3}"
    # Sandbox unless explicitly told otherwise. Defaulting the other way would
    # let a misconfigured run file real tax forms.
    "W9_PROVIDER_ENV=${W9_PROVIDER_ENV:-sandbox}"
    # Track1099, retained only as the fallback if TaxBandits Go Live stalls.
    "W9_PROVIDER_TEAM_ID=${W9_PROVIDER_TEAM_ID:-}"
    # true locally so held rewards and the tax card are actually visible.
    # Leave it false in production until the vendor is live, so the decision is
    # computed and logged but everything is still paid.
    "W9_ENFORCEMENT=${W9_ENFORCEMENT:-true}"
    "W9_THRESHOLD_SFLUV=${W9_THRESHOLD_SFLUV:-600}"
    "W9_ESCROW_WINDOW_DAYS=${W9_ESCROW_WINDOW_DAYS:-7}"
    # Faucet identity. Without these the bot reads the zero address and every
    # balance-gated action (event creation, workflow approval) fails.
    # Without the 0x. anvil prints keys prefixed and the key file stores them
    # that way, but go-ethereum's crypto.HexToECDSA rejects the prefix — the
    # faucet then fails to sign anything at all, and every payout dies with
    # "invalid hex character 'x' in private key".
    "BOT_KEY=${FAUCET_PK#0x}"
    "BOT_ADDRESS=$FAUCET_ADDRESS_LOCAL"
    "FAUCET_ADDRESS=$FAUCET_ADDRESS_LOCAL"
    # Multiplier from whole SFLUV to base units, derived from the token's real
    # decimals rather than hard-coded.
    "TOKEN_DECIMALS=$TOKEN_MULTIPLIER"
    # Externally reachable origin of this backend. Without it, volunteer event
    # photo and organizer logo URLs come back root-relative, which renders blank
    # in React Native and 404s against sfluv.org in a browser.
    "PUBLIC_BACKEND_URL=http://localhost:$BACKEND_PORT"
    # Volunteer portal is on in local dev so the mobile tab and the marketing
    # site's /volunteers page are exercisable without extra setup.
    "VOLUNTEER_EVENTS_ENABLED=${VOLUNTEER_EVENTS_ENABLED:-true}"
    # Shared secret with the webpage signup proxy; empty locally means forwarded
    # client IPs are ignored and signups share one rate-limit bucket, which is
    # the intended fallback.
    "VOLUNTEER_PROXY_KEY=${VOLUNTEER_PROXY_KEY:-}"
    # Where signup-confirmation emails point. The webpage may be skipped, so
    # fall back to the port the search would have started from.
    "VOLUNTEER_PORTAL_BASE_URL=http://localhost:${WEBPAGE_PORT:-$WEBPAGE_PORT_BASE}"
    "WORKFLOW_MAINTENANCE_INTERVAL=${WORKFLOW_MAINTENANCE_INTERVAL:-}"
    "ENV_FILE=/dev/null"
  )
  # CRM Gmail. The mock is the default: the backend serves Google sign-in and
  # the Gmail API itself from /dev/gmail, with seeded mailboxes, so the inbox,
  # linking, sending and the background mail jobs all run with no Google
  # account. Its mailboxes and connections persist in tmp/, across restarts.
  # CRM_MAIL_PROVIDER=google with CRM_GOOGLE_CLIENT_ID/SECRET from a real OAuth
  # client (redirect https://localhost:3000/crm/mail/callback) talks to Gmail.
  #
  # Connections are sealed with CONNECTORS_ENCRYPTION_KEY. A throwaway one is
  # minted into tmp/ once and kept, because a new key on every boot would
  # orphan every connection made before it.
  CONNECTORS_KEY_FILE="$TMP_DIR/connectors.key"
  if [[ -z "${CONNECTORS_ENCRYPTION_KEY:-}" ]]; then
    if [[ ! -s "$CONNECTORS_KEY_FILE" ]]; then
      (umask 077; openssl rand -hex 32 > "$CONNECTORS_KEY_FILE")
    fi
    CONNECTORS_ENCRYPTION_KEY="$(tr -d '[:space:]' < "$CONNECTORS_KEY_FILE")"
  fi
  CRM_MAIL_PROVIDER="${CRM_MAIL_PROVIDER:-mock}"
  BACKEND_ENV+=(
    "CRM_MAIL_PROVIDER=$CRM_MAIL_PROVIDER"
    "CRM_MAIL_MOCK_STATE=$TMP_DIR/mock-gmail.json"
    "CRM_MAIL_DOMAIN=${CRM_MAIL_DOMAIN:-sfluv.org}"
    "CONNECTORS_ENCRYPTION_KEY=$CONNECTORS_ENCRYPTION_KEY"
    "CRM_GOOGLE_CLIENT_ID=${CRM_GOOGLE_CLIENT_ID:-}"
    "CRM_GOOGLE_CLIENT_SECRET=${CRM_GOOGLE_CLIENT_SECRET:-}"
  )
  printf '%s\n' "${BACKEND_ENV[@]}" | grep -v '^CONNECTORS_ENCRYPTION_KEY=' > "$TMP_DIR/backend.dev.env"
  start_bg backend "$ROOT/backend" "$LOG_DIR/backend.log" env "${BACKEND_ENV[@]}" go run ./cmd/server
  wait_for "http://localhost:$BACKEND_PORT/config" "backend" 180 "${PIDS[${#PIDS[@]}-1]}" "$LOG_DIR/backend.log" || exit 1
else
  c_blue "[7/10] Backend (skipped)"
fi

# ----------------------------------------------------------------------------
# 8. Frontend
# ----------------------------------------------------------------------------
if [[ "$RUN_FRONTEND" -eq 1 ]]; then
  c_blue "[8/10] Frontend (:$FRONTEND_PORT)"
  free_port "$FRONTEND_PORT" frontend
  free_port "$FRONTEND_INTERNAL_PORT" "frontend (internal)"
  # Dependencies were installed at step 0b, before the build.
  FRONTEND_ENV=(
    "IN_PRODUCTION=false"
    "NEXT_PUBLIC_BACKEND_URL=http://localhost:$BACKEND_PORT"
    "NEXT_PUBLIC_FRONTEND_URL=https://localhost:$FRONTEND_PORT"
    "NEXT_PUBLIC_CHAIN_RPC_URL=$ANVIL_RPC"
    "NEXT_PUBLIC_FAUCET_ADDRESS=$FAUCET_ADDRESS_LOCAL"
    "NEXT_PUBLIC_ENGINE_URL=$ENGINE_URL"
    "NEXT_PUBLIC_PRIVY_APP_ID=${NEXT_PUBLIC_PRIVY_APP_ID:-}"
    "NEXT_PUBLIC_GOOGLE_MAPS_API_KEY=${NEXT_PUBLIC_GOOGLE_MAPS_API_KEY:-}"
    "NEXT_PUBLIC_MAP_ID=${NEXT_PUBLIC_MAP_ID:-}"
    # Event photos are served by the backend over http, while the dev frontend
    # runs over https. The CSP allows img-src 'self' blob: data: https: — so in
    # production, where both are https, the photo loads; locally it is blocked
    # and the thumbnail renders as a broken image with no clue why. This is the
    # escape hatch middleware.ts already provides, pointed at the local backend
    # only. Production sets nothing here and keeps the stricter policy.
    # The local marketing site is http too, and the Website tools preview its
    # images (slides and documents that ship with the site), so allow it as well.
    "NEXT_PUBLIC_CSP_EXTRA_IMG_SRC=http://localhost:$BACKEND_PORT${WEBPAGE_PORT:+,http://localhost:$WEBPAGE_PORT}"
    # Links and previews in the Website tools point at the local site, not sfluv.org.
    ${WEBPAGE_PORT:+"NEXT_PUBLIC_WEBSITE_URL=http://localhost:$WEBPAGE_PORT"}
  )
  # Collect the build started at step 0b. Usually finished by now; if not, this
  # is the only place the boot waits on it.
  if [[ -n "$FRONTEND_BUILD_PID" ]]; then
    if kill -0 "$FRONTEND_BUILD_PID" 2>/dev/null; then
      c_yellow "  waiting for the frontend build to finish..."
    fi
    if ! wait "$FRONTEND_BUILD_PID"; then
      c_yellow "  frontend build FAILED — see tmp/logs/frontend-build.log"
      c_yellow "  falling back to a dev server so the rest of the stack is still usable"
      start_bg frontend "$ROOT/frontend" "$LOG_DIR/frontend.log" env "${FRONTEND_ENV[@]}" npm run dev
      wait_for "https://localhost:$FRONTEND_PORT" "frontend" 90 "${PIDS[${#PIDS[@]}-1]}" "$LOG_DIR/frontend.log" \
        || c_yellow "  frontend still starting — check tmp/logs/frontend.log"
      FRONTEND_BUILD_PID=""
    else
      FRONTEND_BUILD_PID=""
      # `next start` has no HTTPS option — that is a dev-only flag — so the
      # production server listens on an internal http port and a tiny built-in
      # TLS proxy publishes it on :3000. Everything downstream depends on that
      # exact origin: Privy's registered redirect URLs, the backend's
      # APP_BASE_URL, and every wait_for below. Serving plain http here would
      # break sign-in with no obvious cause.
      FRONTEND_CERT="$ROOT/frontend/certificates/localhost.pem"
      FRONTEND_KEY="$ROOT/frontend/certificates/localhost-key.pem"
      # Written out at boot rather than kept as a second file in this folder:
      # scripts/MAINTENANCE.md holds each subfolder to one script and one
      # markdown, and this is generated plumbing, not a script anyone runs.
      FRONTEND_TLS_PROXY="$ROOT/tmp/frontend-tls-proxy.mjs"
      cat >"$FRONTEND_TLS_PROXY" <<'TLSPROXY'
// Terminates TLS in front of `next start`, which has no HTTPS option of its own
// (--experimental-https is dev-only). Node built-ins only: the boot script must
// not need an install step for its own plumbing.
import { createServer } from "node:https"
import { request } from "node:http"
import { readFileSync } from "node:fs"
import { connect } from "node:net"

const [, , certPath, keyPath, listenPort, targetPort] = process.argv
const UPSTREAM = { host: "127.0.0.1", port: Number(targetPort) }

const server = createServer(
  { cert: readFileSync(certPath), key: readFileSync(keyPath) },
  (req, res) => {
    const upstream = request(
      { ...UPSTREAM, path: req.url, method: req.method, headers: req.headers },
      (upstreamRes) => {
        res.writeHead(upstreamRes.statusCode ?? 502, upstreamRes.headers)
        upstreamRes.pipe(res)
      },
    )
    // A momentary refusal must not take the proxy down with it; the browser
    // gets a 502 and a reload works.
    upstream.on("error", () => {
      if (!res.headersSent) res.writeHead(502, { "content-type": "text/plain" })
      res.end("upstream unavailable")
    })
    req.pipe(upstream)
  },
)

server.on("upgrade", (req, socket, head) => {
  const upstream = connect(UPSTREAM.port, UPSTREAM.host, () => {
    upstream.write(
      `${req.method} ${req.url} HTTP/1.1\r\n` +
        Object.entries(req.headers).map(([k, v]) => `${k}: ${v}\r\n`).join("") +
        "\r\n",
    )
    if (head?.length) upstream.write(head)
    upstream.pipe(socket)
    socket.pipe(upstream)
  })
  upstream.on("error", () => socket.destroy())
  socket.on("error", () => upstream.destroy())
})

server.listen(Number(listenPort), () => {
  console.log(`tls proxy: https://localhost:${listenPort} -> http://127.0.0.1:${targetPort}`)
})
TLSPROXY
      if [[ -f "$FRONTEND_CERT" && -f "$FRONTEND_KEY" ]]; then
        start_bg frontend "$ROOT/frontend" "$LOG_DIR/frontend.log" \
          env "${FRONTEND_ENV[@]}" npx next start -p "$FRONTEND_INTERNAL_PORT"
        wait_for "http://localhost:$FRONTEND_INTERNAL_PORT" "frontend (internal)" 60 \
          "${PIDS[${#PIDS[@]}-1]}" "$LOG_DIR/frontend.log" \
          || c_yellow "  frontend still starting — check tmp/logs/frontend.log"
        start_bg frontend-tls "$ROOT" "$LOG_DIR/frontend-tls.log" \
          node "$FRONTEND_TLS_PROXY" \
          "$FRONTEND_CERT" "$FRONTEND_KEY" "$FRONTEND_PORT" "$FRONTEND_INTERNAL_PORT"
        wait_for "https://localhost:$FRONTEND_PORT" "frontend" 30 "${PIDS[${#PIDS[@]}-1]}" \
          "$LOG_DIR/frontend-tls.log" \
          || c_yellow "  frontend still starting — check tmp/logs/frontend-tls.log"
      else
        # The certificates are generated by `next dev --experimental-https` and
        # are gitignored, so a fresh clone has none. Rather than silently move
        # the app to http and break Privy, run the dev server once — which mints
        # them — and the next boot serves the production build over TLS.
        c_yellow "  no local TLS certificate yet (frontend/certificates/)"
        c_yellow "  running the dev server this once to mint it; re-run for the built frontend"
        start_bg frontend "$ROOT/frontend" "$LOG_DIR/frontend.log" env "${FRONTEND_ENV[@]}" npm run dev
        wait_for "https://localhost:$FRONTEND_PORT" "frontend" 90 "${PIDS[${#PIDS[@]}-1]}" "$LOG_DIR/frontend.log" \
          || c_yellow "  frontend still starting — check tmp/logs/frontend.log"
      fi
    fi
  fi

  # No route warm-up: a production build has already compiled every route, which
  # is the whole reason for building. The twenty curls this replaced existed only
  # to hide the dev compiler's cold start.
else
  c_blue "[8/10] Frontend (skipped)"
fi

# ----------------------------------------------------------------------------
# 9. Webpage (public marketing site, ../webpage)
# ----------------------------------------------------------------------------
if [[ "$RUN_WEBPAGE" -eq 1 && -n "$WEBPAGE_PORT" ]]; then
  c_blue "[9/10] Webpage (:$WEBPAGE_PORT)"
  ensure_deps "$WEBPAGE_DIR" webpage "$LOG_DIR/webpage-install.log"

  # SFLUV_API_BASE_URL is the variable the webpage reads for the API. Unset, it falls
  # back to built-in fixtures; pointed at the local backend it renders live
  # volunteer events. Set it here so a dev boot always exercises the real API.
  WEBPAGE_ENV=(
    "NODE_ENV=development"
    "PORT=$WEBPAGE_PORT"
    "SFLUV_API_BASE_URL=http://localhost:$BACKEND_PORT"
    # The merchant map. Same two variables the frontend reads, so one pair of
    # values in .dev.env configures every surface that draws a map. Unset, the
    # map section renders nothing and the rest of the page is unaffected.
    "NEXT_PUBLIC_GOOGLE_MAPS_API_KEY=${NEXT_PUBLIC_GOOGLE_MAPS_API_KEY:-}"
    "NEXT_PUBLIC_MAP_ID=${NEXT_PUBLIC_MAP_ID:-}"
  )
  # Forwarded only when configured, so the signup proxy can present the shared
  # secret exactly as it will in production (see VOLUNTEER_PROXY_KEY in the
  # backend env). Harmless to omit.
  # Name must match what the webpage actually reads (SFLUV_VOLUNTEER_PROXY_KEY);
  # it is omitted entirely when unset so the backend takes its "no key ⇒ never
  # trust the forwarded IP" path rather than comparing against an empty string.
  [[ -n "${VOLUNTEER_PROXY_KEY:-}" ]] && WEBPAGE_ENV+=("SFLUV_VOLUNTEER_PROXY_KEY=$VOLUNTEER_PROXY_KEY")
  # Explicit fixture opt-in. The webpage deliberately no longer falls back to
  # sample data implicitly, because an unconfigured deploy would then serve fake
  # events as real; set this to exercise them on purpose.
  [[ -n "${SFLUV_USE_FIXTURES:-}" ]] && WEBPAGE_ENV+=("SFLUV_USE_FIXTURES=$SFLUV_USE_FIXTURES")

  if [[ "$RUN_BACKEND" -ne 1 ]]; then
    c_yellow "  backend is not running — the webpage will show fixture data for volunteer events"
  fi

  start_bg webpage "$WEBPAGE_DIR" "$LOG_DIR/webpage.log" \
    env "${WEBPAGE_ENV[@]}" npm run dev -- --port "$WEBPAGE_PORT"
  wait_for "http://localhost:$WEBPAGE_PORT" "webpage" 90 "${PIDS[${#PIDS[@]}-1]}" "$LOG_DIR/webpage.log" \
    || c_yellow "  webpage still starting — check tmp/logs/webpage.log"
else
  c_blue "[9/10] Webpage (skipped)"
fi

echo
c_green "Stack is up:"
echo "  Chain      $ANVIL_RPC (chain id $CELO_CHAIN_ID, Celo fork)"
echo "  Engine     $ENGINE_URL"
echo "  Paymaster  $PAYMASTER_ADDRESS (sponsor: $PAYER_ADDRESS)"
[[ "$RUN_PONDER" -eq 1 ]]   && echo "  Ponder     http://localhost:$PONDER_PORT"
[[ "$RUN_BACKEND" -eq 1 ]]  && echo "  Backend    http://localhost:$BACKEND_PORT"
[[ "$RUN_BACKEND" -eq 1 && "${CRM_MAIL_PROVIDER:-mock}" == "mock" ]] \
  && echo "  Mock Gmail http://localhost:$BACKEND_PORT/dev/gmail/  (the CRM inbox; nothing reaches Google)"
[[ "$RUN_FRONTEND" -eq 1 ]] && echo "  Frontend   https://localhost:$FRONTEND_PORT"
[[ "$RUN_WEBPAGE" -eq 1 ]]  && echo "  Webpage    http://localhost:$WEBPAGE_PORT  (volunteers: /volunteers)"
echo "  Config     tmp/local-community-config.json"
echo "  Logs       tmp/logs/"
echo

# ----------------------------------------------------------------------------
# 9. Mobile (interactive) — foreground so Expo's menu/QR shows.
# ----------------------------------------------------------------------------
EXPO_URL="exp://${DEV_LAN_IP:-127.0.0.1}:8081"

if [[ "$RUN_MOBILE" -eq 1 ]]; then
  MOBILE_APP_REPO="${MOBILE_APP_REPO:-https://github.com/SFLuv/mobile-app.git}"
  MOBILE_APP_BRANCH="${MOBILE_APP_BRANCH:-main}"
  # Same rule as the webpage: git by default, MOBILE_APP_DIR opts into a local
  # checkout and wins when both are set.
  MOBILE_APP_DIR="${MOBILE_APP_DIR:-}"

  c_blue "[10/10] Mobile (Expo @ $MOBILE_APP_BRANCH, background)"
  MOBILE_DIR="$(resolve_repo_dir mobile "$MOBILE_APP_DIR" "$MOBILE_APP_REPO" "$MOBILE_APP_BRANCH" "$TMP_DIR/mobile-app")" \
    || die "  mobile app source unavailable"

  MOBILE_BACKEND_HOST="${DEV_LAN_IP:-localhost}"
  # This overwrites mobile/.env. Harmless for the tmp/ checkout, but when
  # MOBILE_APP_DIR points at a developer's own repo it would silently clobber
  # their file, so keep a one-time backup they can restore from.
  if [[ -n "$MOBILE_APP_DIR" && -f "$MOBILE_DIR/mobile/.env" && ! -f "$MOBILE_DIR/mobile/.env.dev-up-backup" ]]; then
    cp "$MOBILE_DIR/mobile/.env" "$MOBILE_DIR/mobile/.env.dev-up-backup"
    c_yellow "  saved your existing mobile/.env to mobile/.env.dev-up-backup"
  fi
  cat > "$MOBILE_DIR/mobile/.env" <<EOF
# Generated by dev-up.sh — local dev only.
EXPO_PUBLIC_APP_BACKEND_URL=http://$MOBILE_BACKEND_HOST:$BACKEND_PORT
EXPO_PUBLIC_APP_ORIGIN=http://localhost:$FRONTEND_PORT
EXPO_PUBLIC_PRIVY_APP_ID=${EXPO_PUBLIC_PRIVY_APP_ID:-}
EXPO_PUBLIC_PRIVY_CLIENT_ID=${EXPO_PUBLIC_PRIVY_CLIENT_ID:-}
EXPO_PUBLIC_GOOGLE_MAPS_API_KEY=${EXPO_PUBLIC_GOOGLE_MAPS_API_KEY:-}
EXPO_PUBLIC_MAP_ID=${EXPO_PUBLIC_MAP_ID:-}
EXPO_PUBLIC_EAS_PROJECT_ID=${EXPO_PUBLIC_EAS_PROJECT_ID:-}
EOF
  ensure_deps "$MOBILE_DIR/mobile" mobile "$LOG_DIR/mobile-install.log"
  # Simulators can't reliably open the LAN URL (exp://<lan-ip>:8081 times out,
  # typically because the macOS firewall blocks Metro on the LAN interface), so
  # default to localhost mode. Setting DEV_LAN_IP in .dev.env switches to LAN
  # mode for testing on a physical device.
  if [[ -n "${DEV_LAN_IP:-}" ]]; then
    c_yellow "  DEV_LAN_IP set — Expo in LAN mode ($EXPO_URL; allow node through the macOS firewall if devices time out)"
    start_bg mobile "$MOBILE_DIR/mobile" "$LOG_DIR/expo.log" npm run start
  else
    c_yellow "  Expo in localhost mode for simulators (set DEV_LAN_IP in .dev.env for physical devices)"
    start_bg mobile "$MOBILE_DIR/mobile" "$LOG_DIR/expo.log" npm run start -- --host localhost
  fi
else
  c_blue "[10/10] Running (no mobile)."
fi

TAIL_LOGS=()
[[ "$RUN_BACKEND" -eq 1 ]]  && TAIL_LOGS+=("$LOG_DIR/backend.log")
[[ "$RUN_PONDER" -eq 1 ]]   && TAIL_LOGS+=("$LOG_DIR/ponder.log")
[[ "$RUN_FRONTEND" -eq 1 ]] && TAIL_LOGS+=("$LOG_DIR/frontend.log")
[[ "$RUN_WEBPAGE" -eq 1 ]]  && TAIL_LOGS+=("$LOG_DIR/webpage.log")
[[ "$RUN_MOBILE" -eq 1 ]]   && TAIL_LOGS+=("$LOG_DIR/expo.log")
TAIL_LOGS+=("$LOG_DIR/engine.log")

# open_ios_simulator: what Expo's interactive "i" key does, without needing
# Expo to own the terminal — boot a simulator, ensure Expo Go is installed
# (Expo caches the .app under ~/.expo), then deep-link the dev-server URL.
open_ios_simulator() {
  command -v xcrun >/dev/null || { c_red "  xcrun not found — install Xcode"; return; }
  open -a Simulator 2>/dev/null
  local waited=0
  until xcrun simctl list devices booted 2>/dev/null | grep -q "(Booted)"; do
    waited=$((waited + 1))
    [[ "$waited" -gt 60 ]] && { c_red "  no simulator booted after 60s — boot one in Simulator.app and retry"; return; }
    sleep 1
  done
  if ! xcrun simctl listapps booted 2>/dev/null | grep -q "host.exp.Exponent"; then
    local cached
    cached="$(ls -td "$HOME/.expo/ios-simulator-app-cache/"*.app 2>/dev/null | head -1)"
    if [[ -n "$cached" ]]; then
      c_yellow "  installing Expo Go from cache…"
      xcrun simctl install booted "$cached" >/dev/null 2>&1 || true
    else
      c_red "  Expo Go is not installed on this simulator and no cached copy exists."
      c_red "  One-time setup: cd tmp/mobile-app/mobile && npx expo start --ios (then re-run ./scripts/dev-up/dev-up.sh)"
      return
    fi
  fi
  # Simulators always reach the host via loopback regardless of Expo's host mode.
  local url="exp://127.0.0.1:8081"
  if xcrun simctl openurl booted "$url" 2>/dev/null; then
    c_green "  opened $url in the iOS simulator"
  else
    c_red "  failed to open $url — is the simulator finished booting? (retry in a few seconds)"
  fi
}

# Post-boot menu — the resident foreground. Ctrl-C anywhere still tears the
# whole stack down via the trap; "tail logs" shields itself so Ctrl-C there
# returns to the menu instead.
APP_DB="$APP_DB_NAME"
c_green "All services up."
while true; do
  echo
  c_blue "SFLUV dev — running (Ctrl-C or q shuts everything down)"
  [[ "$RUN_FRONTEND" -eq 1 ]] && echo "  web    https://localhost:$FRONTEND_PORT"
  [[ "$RUN_BACKEND" -eq 1 ]]  && echo "  api    http://localhost:$BACKEND_PORT"
  [[ "$RUN_MOBILE" -eq 1 ]]   && echo "  expo   $EXPO_URL   (QR + logs: tmp/logs/expo.log)"
  echo
  [[ "$RUN_MOBILE" -eq 1 ]] && echo "  i) Open iOS simulator"
  echo "  a) Set admin by email"
  echo "  p) Set user prank"
  if pranks_active; then
    echo "  c) Clear pranks"
  fi
  echo "  n) Trigger a notification (preview any kind, then acknowledge it)"
  echo "  l) Tail service logs (Ctrl-C returns here)"
  echo "  q) Quit (shut everything down)"
  printf "select: "
  MENU_SEL=""
  read -r MENU_SEL || MENU_SEL="q"
  case "$MENU_SEL" in
    i|I) if [[ "$RUN_MOBILE" -eq 1 ]]; then open_ios_simulator; else c_yellow "  mobile not running (--no-mobile)"; fi ;;
    a|A) menu_set_admin ;;
    p|P) menu_set_prank ;;
    c|C) if pranks_active; then menu_clear_pranks; else c_yellow "  no active pranks."; fi ;;
    n|N) menu_trigger_notification ;;
    l|L)
      c_yellow "  tailing ${#TAIL_LOGS[@]} logs — Ctrl-C to return to the menu"
      # A no-op INT *handler* (not '' ignore — ignores are inherited by
      # children, handlers are not): Ctrl-C hits the whole foreground process
      # group, killing tail (default disposition) while the script just runs
      # the no-op and returns to the menu.
      trap ':' INT
      tail -f ${TAIL_LOGS[@]+"${TAIL_LOGS[@]}"} || true
      trap cleanup INT
      ;;
    q|Q) exit 0 ;;
    "") ;;
    *) c_yellow "  unknown selection" ;;
  esac
done
