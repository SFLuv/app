# dependency-alerts

Lists every open Dependabot alert in the organization's repositories: a count
per repository, then the packages to update with the day each is due, soonest
first. Critical alerts are due 7 days after GitHub raises them, high ones 30,
the rest 90. Alerts that one update would close are shown as one line.

Read-only. Exits 1 when something is overdue. Needs the GitHub CLI, signed in as
an owner of the organization. The routine it belongs to is in
`docs/DEPENDENCIES.md`.

```
./scripts/dependency-alerts/dependency-alerts.sh            # the 15 due soonest
./scripts/dependency-alerts/dependency-alerts.sh --all      # every package
./scripts/dependency-alerts/dependency-alerts.sh mobile-app # one repository
```
