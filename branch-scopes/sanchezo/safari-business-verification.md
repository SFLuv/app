# Branch scope: `sanchezo/safari-business-verification`

Jan 2 2027 · app (frontend) · **~0.1h active**

Hours are wall-clock time from this session's timestamps (from about 12:25 PM PST), not measured with the
`time-accounting` script.

## What this branch is

On Dec 30 a merchant on Safari pressed "Continue verification" ten times. The server returned a link every time,
but they reported seeing nothing open, while the card said "Verification opened in a new tab".

- The tab now opens on the click and goes to Bridge when the link arrives. Before, it opened after the request,
  when Safari may no longer count the click.
- The card only says a tab opened when one did. If the browser refused it, the card says so and shows an
  "Open verification" link. The link also stays as a fallback after a tab opens.
- If the request fails, the blank tab closes and the existing error shows.

| Item | Hours | Repo |
|---|---|---|
| Open the tab on the click, blocked-tab link | 0.1 | app |

Volume: 1 file (+ this scope file). 0 migrations, 0 routes.
