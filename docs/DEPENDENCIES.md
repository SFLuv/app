# Keeping dependencies up to date

How every SFLuv repository stays current. Security problems are
dealt with right away. Everything else waits for one review a quarter, so packages don't change at random through the year
and a malicious release has less chance of reaching us.

## What happens by itself

Every active repository has a `.github/dependabot.yml`. From it, Dependabot opens:

- **One pull request a quarter** with every patch and minor update, on the first day of January, April, July and October. Releases less than a week
  old are left out, so a bad or hijacked release has time to be pulled first.
- **A security pull request** when one of our dependencies gets a fix for a known problem, at any time. These skip the
  one-week wait.

Major versions are never proposed. They're planned work.

## Who does what

**Every week** (Monday, five minutes). The dev lead, or whoever they name, runs:

```sh
./scripts/dependency-alerts/dependency-alerts.sh
```

It lists what's open in every repository. **Work on a security fix starts as soon as it's flagged; it never waits for the
quarterly review.** If a package has no fix, or keeps having problems, replace it with a better one. These are the latest
dates, not targets:

| Severity | Merged within |
|---|---|
| Critical | 7 days |
| High | 30 days |
| Medium, low | 90 days |

**Every quarter.** Review the quarterly pull requests together and merge them, one repository at a time. Then look at what
the routine leaves out:

- Major versions of the things we build on: Next.js, React, Expo, Privy, viem, chi, pgx.
- The Go and Node versions. Move before one stops getting fixes. The `go` line in `backend/go.mod` is the exact version
  production is built with, so raise it for each Go patch release too. The hosting settings name Node's.
- Every dismissed alert: is the reason still true?
- Repositories nobody has touched in a year. Archive them, so they stop needing this.

## Merging an update

1. Read what moved. For anything but a patch, skim the release notes.
2. Check it builds: the pull request's Vercel preview covers the frontend and the website. For the backend, run
   `go build ./... && go vet ./...`.
3. Boot the stack with `./scripts/dev-up/dev-up.sh` and use the parts the update touches. A new Next.js: sign in, the map,
   an event page, an upload. A new wallet or Privy version: sign in and send a payment. A new pgx: anything that saves.
4. Merge, then check the live site.

By repository:

| Repository | Worth knowing |
|---|---|
| `app` frontend | pnpm. Vercel builds every pull request |
| `app` backend | Go. Railway deploys when `main` changes |
| `app` indexer | Frozen: dependency updates only, and only for security. Its code, schema and config don't change |
| `mobile-app` | JavaScript-only updates can go out over the air at the same app version. Anything with native code waits for the next build in the app stores, on its own branch |
| `webpage` | pnpm, on Vercel |

## When there's no fix, or it doesn't apply

Dismiss the alert on GitHub with a reason somebody else can check: what the vulnerable code does, and why it can't be
reached in our use. "Low risk" isn't a reason. If it can be reached and there's no fix, turn the feature off or replace the
package.

Forcing a newer version of something we don't depend on directly (`overrides` in `package.json` or
`pnpm-workspace.yaml`) is fine when the version that needs it allows it. Say in the pull request which package needs it,
and remove the override once that package has moved on.

## Adding a dependency

- Prefer none. Then prefer one that's widely used and still maintained.
- Name a version or a range, never `latest`.
- Commit the lockfile with it.

## Adding a repository

1. Settings → Advanced Security: turn on Dependabot alerts and Dependabot security updates.
2. Copy `.github/dependabot.yml` from a repository that uses the same languages, and fix the directories.
