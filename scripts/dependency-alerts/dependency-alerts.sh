#!/usr/bin/env bash
# Lists every open Dependabot alert in the organization's repositories, with
# the day each one is due: 7 days for critical, 30 for high, 90 for the rest,
# counted from the day GitHub raised it. docs/DEPENDENCIES.md has the routine
# this is part of.
#
# Exits 1 when something is overdue, so it can be run on a schedule.
#
#   ./scripts/dependency-alerts/dependency-alerts.sh            # summary, then what's due soonest
#   ./scripts/dependency-alerts/dependency-alerts.sh --all      # every alert
#   ./scripts/dependency-alerts/dependency-alerts.sh mobile-app # one repository
#
# Needs the GitHub CLI, signed in as an owner of the organization: only owners
# can read alerts across it.
set -euo pipefail

ORG="${GITHUB_ORG:-SFLuv}"
SHOW_ALL=0 ONLY=""
for arg in "$@"; do
  case "$arg" in
    --all) SHOW_ALL=1 ;;
    -h|--help) awk 'NR > 1 && !/^#/ { exit } NR > 1 { sub(/^# ?/, ""); print }' "$0"; exit 0 ;;
    -*) echo "unknown option: $arg (try --help)" >&2; exit 2 ;;
    *) ONLY="$arg" ;;
  esac
done
command -v gh >/dev/null || { echo "missing the GitHub CLI: https://cli.github.com" >&2; exit 2; }
command -v python3 >/dev/null || { echo "missing python3" >&2; exit 2; }

endpoint="/orgs/$ORG/dependabot/alerts"
[[ -n "$ONLY" ]] && endpoint="/repos/$ORG/$ONLY/dependabot/alerts"

alerts="$(gh api --paginate "$endpoint?state=open&per_page=100" --jq '.[] | {
  repo: (.repository.name // ""), severity: .security_advisory.severity, raised: .created_at,
  package: .dependency.package.name, manifest: .dependency.manifest_path,
  fixed: (.security_vulnerability.first_patched_version.identifier // ""),
  advisory: .security_advisory.ghsa_id } | tojson')" \
  || { echo "could not read the alerts. Are you signed in to gh as an owner of $ORG?" >&2; exit 2; }

ALERTS="$alerts" ONLY="$ONLY" SHOW_ALL="$SHOW_ALL" python3 - <<'PY'
import json, os, sys
from collections import Counter, defaultdict
from datetime import datetime, timedelta, timezone

DAYS = {"critical": 7, "high": 30, "medium": 90, "low": 90}
now = datetime.now(timezone.utc)
alerts = [json.loads(line) for line in os.environ["ALERTS"].splitlines() if line.strip()]
if not alerts:
    print("No open alerts.")
    sys.exit(0)

# One fix usually closes several alerts, so they're grouped by what to update.
groups = defaultdict(list)
for a in alerts:
    a["repo"] = a["repo"] or os.environ["ONLY"]
    a["due"] = datetime.fromisoformat(a["raised"].replace("Z", "+00:00")) + timedelta(days=DAYS[a["severity"]])
    groups[(a["repo"], a["package"], a["manifest"])].append(a)

print(f"{len(alerts)} open alerts, {len(groups)} packages to update\n")
print(f"  {'':16}{'critical':>9}{'high':>7}{'medium':>8}{'low':>6}{'overdue':>9}")
for repo in sorted({a["repo"] for a in alerts}):
    mine = [a for a in alerts if a["repo"] == repo]
    n = Counter(a["severity"] for a in mine)
    late = sum(a["due"] < now for a in mine)
    print(f"  {repo:16}{n['critical']:>9}{n['high']:>7}{n['medium']:>8}{n['low']:>6}{late:>9}")

rows = sorted(groups.items(), key=lambda g: min(a["due"] for a in g[1]))
shown = rows if os.environ["SHOW_ALL"] == "1" else rows[:15]
print("\n  due         worst     package to update")
for (repo, package, manifest), items in shown:
    due = min(a["due"] for a in items)
    worst = min((a["severity"] for a in items), key=["critical", "high", "medium", "low"].index)
    fixed = [a["fixed"] for a in items if a["fixed"]]
    # Versions compare by their numbers; a suffix such as -rc.1 is ignored.
    number = lambda v: [int(p) if p.isdigit() else 0 for p in v.split("-")[0].split("+")[0].split(".")]
    to = f"to {max(fixed, key=number)}" if fixed else "no fix yet"
    more = f", {len(items) - len(fixed)} with no fix yet" if fixed and len(fixed) < len(items) else ""
    late = " OVERDUE" if due < now else ""
    print(f"  {due:%Y-%m-%d}  {worst:<9} {repo}/{manifest}: {package} {to} ({len(items)} alert{'s' * (len(items) > 1)}{more}){late}")
if len(shown) < len(rows):
    print(f"  … and {len(rows) - len(shown)} more; --all shows them")

sys.exit(1 if any(a["due"] < now for a in alerts) else 0)
PY
