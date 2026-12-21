# dev-up

Boots the entire local dev stack — the lynchpin of the testing process. One
command brings up: an anvil fork of Celo (chain id 42220), local databases full
of mock data, the Go backend, the Next.js frontend, the public marketing site,
the Ponder indexer, and the Expo dev server with the iOS simulator. After boot
it drops into an interactive menu: open the simulator, make your account an
admin, set/clear user pranks (act as another user), tail logs, quit.

Configuration comes from `.dev.env` at the repo root (auto-created from
`.dev.env.example`). Logs live in `tmp/logs/`. Ctrl-C stops everything.

```
./scripts/dev-up/dev-up.sh                  # boot everything, then the menu
./scripts/dev-up/dev-up.sh --no-mobile      # skip Expo and the simulator
./scripts/dev-up/dev-up.sh --fresh-db       # rebuild the mock data from scratch
./scripts/dev-up/dev-up.sh menu             # just the utilities menu, boots nothing
```

Other flags: `--no-frontend`, `--no-webpage`, `--no-backend`, `--no-ponder`,
`--mobile-branch <b>`.

## The data is made up

Nothing here reads production. `backend/cmd/mockdata` builds the schema and
fills it: about two dozen invented people, five organizations, shops on the
map, events past and upcoming, workflows in every state, earnings at each W-9
tier, bulletin posts, chats, support requests, a CRM and partners. Emails are
at example.com, phone numbers are 555-01xx, pictures are drawn by the code, and
nobody holds a key to any of the wallets. The faucet starts with 250,000 SFLUV
on the local chain and pays some of them, so wallets open on a balance and a
history.

1. **It stays between boots.** What you change is still there next time.
   `--fresh-db` rebuilds it; do that when the dates have gone stale, since
   they're counted from the day it was built.
2. **To get in as yourself**, sign in at https://localhost:3000, then choose
   "make an account you signed in with an admin" in the menu. It also puts you
   in the house organization, which opens the CRM.
3. **To see the app as somebody else**, set a prank and search for "mock".
   Mina Okafor runs SFLuv, Rosa Delgado runs a community garden, June Park owns
   two shops, Ada Nwosu is an improver, Hana Sato volunteers.
4. **To add to it**, edit `backend/cmd/mockdata`. It goes through the same
   database functions the app does, so it has to follow the app's rules. Bump
   `Marker` in `main.go` and everyone's databases rebuild on their next boot.
   Never paste in real people's details.

dev-up used to clone production. The first boot after that changed finds the
old copies (databases and `tmp/dumps`), asks, and deletes them. It also says so
if `.dev.env` still has a production login in it (`PROD_DB_*`): delete those
lines.

## The frontend is served from a production build

`npm run build` is kicked off first, before the chain, the databases and the
backend, and compiles alongside them; step 8 collects it and runs `next start`.
By then the build is usually finished, so the frontend is ready as soon as the
rest of the stack is.

This replaced `next dev`, which started sooner and then charged for it on every
first click — a cold `/map` compile was over two minutes, which is why the
script used to curl twenty routes on boot purely to warm them. That warm-up is
gone; a production build has already compiled every route.

`next start` has no HTTPS option (`--experimental-https` is dev-only), and the
whole stack depends on the frontend being at `https://localhost:3000` — Privy's
registered redirect URLs, the backend's `APP_BASE_URL`, every `wait_for` in the
script. So the production server listens on `:3100` and a small Node TLS proxy,
written to `tmp/` at boot, publishes it on `:3000` using the certificate
`next dev --experimental-https` generates in `frontend/certificates/`.

Two fallbacks, both landing on a working stack rather than a broken one:

- **No certificate yet** (fresh clone — the directory is gitignored): the dev
  server runs this once, which mints it. The next boot serves the build.
- **Build fails**: the dev server runs instead, and the failure is in
  `tmp/logs/frontend-build.log`.

Editing the frontend now needs a rebuild to show up. Run `--no-frontend` and
`cd frontend && npm run dev` by hand when working on it.

## The CRM's Gmail is a mock

The backend runs with `CRM_MAIL_PROVIDER=mock`. It serves Google sign-in and the Gmail API itself, at
`http://localhost:8080/dev/gmail/`, so the CRM inbox works with no Google account.

1. **Connect.** Connecting Gmail in the CRM opens a mock sign-in page. Pick or type any address; a sfluv.org one is
   accepted, and others are refused as in production.
2. **The mailbox.** It's seeded with conversations, attachments, spam, drafts and labels. Mail sent to the mock's
   correspondents gets a reply about 45 seconds later.
3. **Controls.** The page at that address (menu option 5) delivers new mail, revokes a connection so the CRM asks to
   reconnect, rate-limits a mailbox, or resets it.
4. **Contacts.** The same page offers the correspondents as a CSV. Import it in the CRM so the inbox has contacts to
   suggest and link.

Mailboxes and connections persist in `tmp/mock-gmail.json`. The key that seals connections is minted once into
`tmp/connectors.key`. Set `CRM_MAIL_PROVIDER=google` and `CRM_GOOGLE_CLIENT_ID`/`CRM_GOOGLE_CLIENT_SECRET` in `.dev.env`
to use real Gmail instead.

