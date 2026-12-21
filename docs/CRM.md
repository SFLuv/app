# The CRM

A HubSpot-style CRM for SFLuv's own staff: contacts, organizations and deals, a timeline of everything that
happened with them, Gmail inside it, links into the rest of SFLUV, and read-only AI agent access. It belongs to
the house organization and nobody else can open it.

Deals are gifts moving through a donor pipeline (Identified, Cultivating, Ask made, Pledged, then Received or
Declined), and their amounts are US dollars. The stages are editable in CRM settings; "won" and "lost" in the
code and API are the Received and Declined outcomes.

```
person ──► CRM permissions (house organization only) ──► their own records + records shared with them
             crm.view … crm.admin                          crm_level(record, person) = 0 none · 1 view · 2 comment · 3 edit · 4 manage
```

## Who can do what

CRM permissions are a section of the organization's member settings, shown only for the house organization.
They're stored in `organization_member_permissions` under `role_type = 'crm'` and resolved by
`structs.ResolveCRMPermissions`.

| Permission | Allows |
| --- | --- |
| `crm.all` | Everything below except `crm.admin` |
| `crm.view` | Open the CRM; read records shared with you. Implied by any other CRM permission |
| `crm.edit` | Create records; edit what you can edit; log notes, calls, meetings and tasks |
| `crm.mail` | Connect sfluv.org Gmail accounts, use the inbox, send, link threads |
| `crm.delete` | Delete and merge records you manage |
| `crm.import` / `crm.export` | CSV in and out |
| `crm.settings` | Pipelines, custom fields, tags, shared email templates |
| `crm.agents` | Connect a read-only AI agent |
| `crm.mass_email` | Write, test and schedule mass email to email groups |
| `crm.admin` | View the CRM as someone else (warp); hold records nobody owns |

- Platform admins hold everything, through `HasOrgCapability`'s admin bypass.
- House admins and the superadmin hold all of it, `crm.admin` included, as they hold every administrative permission.
  Only the superadmin grants or removes a member's `crm.admin` (`SetOrganizationMemberCRM`), and only the superadmin
  makes an admin, by role change or by invite. Members hold only what's granted; nothing is inherited.
- Partner organizations' members hold nothing. CRM permissions are never carried on an invite.

## Records and sharing

- **Records.** Organizations (`crm_companies`: "company" in code, because every CRM table already has an
  `organization_id` naming the house organization), contacts (`crm_contacts`) and deals (`crm_deals`). Fields are
  described once in `structs.CRMFieldsFor`; custom fields (`crm_properties`) are stored in each row's `props`. Edits,
  filters, CSV and the screens all read that registry.
- **Personal by default.** A record is its owner's. Anyone else sees it only through `crm_shares`: to a person, a
  notification team, or everyone in the CRM, at view, comment, edit or manage (everyone stops at edit).
- **One access rule.** The SQL function `crm_level()` answers it, and every list, count, board, dashboard, export,
  search and agent call is built on it. The caller's permissions then cap the level: view only without `crm.edit`,
  and agents are always capped at view.
- **Leavers.** A record nobody owns, or whose owner can no longer open the CRM, is held by CRM admins until someone
  takes it over.
- **Shared deals.** Sharing a deal can cascade to its contacts and organizations, raising access only, never lowering it.
- **Timeline.** Logged activities (`crm_activities`, which can sit on several records), system events
  (`crm_events`) and linked email threads. Mentions are `@[Name](user:id)` tokens; mentioned people and task assignees
  get in-app notifications. A task can only go to someone who can see its record.
- **A record's page.** Its emails, meetings, tasks and notes each have their own tab next to the timeline, with an
  overview first (`GET /crm/records/{kind}/{id}/summary`, `…/activities?kind=`, `…/mail`). New ones are added from the
  "+" in the CRM's top bar, each in a dialog.
- **Meetings.** Calls and meetings are one kind, `meeting`; migration 1.99 turned every call into a meeting, and a
  call's direction, outcome and length still show on it. A meeting has guests (`attendees`: teammates, CRM contacts or
  any address), an agenda that guests see in the invitation, and notes (`body`) that stay in the CRM.

## Warp

A `crm.admin` can open the CRM as somebody else for up to an hour (`crm_warp_sessions`). The frontend sends the session
in `X-CRM-Warp`, and `RequireCRM` swaps in the person's own access and permissions.

- **What's off during a warp.** Mail, agents and warping are switched off, so an admin never reads someone's
  mailbox or sends as them.
- **How it's recorded.** Every change is stamped with both people (`actor_id`, `acting_as_id`) and shows on the
  timeline as an admin action. Every write made during a warp is also logged in `crm_audit`.
- **What the person sees.** They see a notice listing what changed the next time they open the CRM. There's no push
  notification.
- **Who can warp into whom.** Only the superadmin (or a platform admin) can warp into another CRM admin.

## Google: Gmail, Calendar and Contacts

- **Connecting.** Each person connects their own Workspace accounts (`crm_mail_accounts`). The tokens are sealed with
  `CONNECTORS_ENCRYPTION_KEY` (`crmmail.Seal`, AES-256-GCM, bound to their row and column). Sign-in uses PKCE and is
  limited to `CRM_MAIL_DOMAIN`, both by the Internal consent screen and by a check on the identity Google returns.
- **One sign-in for everything.** It asks for `gmail.modify`, `calendar.events`, `contacts`,
  `contacts.other.readonly` and `directory.readonly` (`crmmail.Scopes`), with `include_granted_scopes`. What a
  connection was given is kept in its `scopes` and reported as `services`. Gmail is required; the rest each switch on
  what needs them, and a call that needs a scope the connection lacks says to connect again.
- **Connecting again replaces the sign-in.** Signing in again with the same account overwrites the stored tokens. That
  is how a connection made for Gmail alone gains Calendar and Contacts: Settings → Google accounts shows what each
  connection has, with a button to add the rest.
- **Calendar.** A meeting can go on the person's own primary calendar (`crmmail.InsertEvent`). Google sends the
  invitations when asked (`sendUpdates=all`) and can add a Meet link. The event carries the activity's id in a private
  extended property.
  - **Edits.** Editing the meeting updates the event, but only for the person whose calendar it's on. Anyone else's
    edit stays in the CRM, and they're told so. An event deleted in Google is put back as a new one.
  - **Deleting.** Deleting the meeting cancels the event, and Google tells the guests.
  - **Following the event.** The ten-minute job reads events from yesterday to two months out. It brings back guests'
    replies, and moves or cancels a meeting that was moved or cancelled in Google Calendar.
  - **Failures.** A failed sync is kept on the meeting, which offers to try again.
- **Finding people.** Address fields (mail, meeting guests) and "find someone" on a new contact all search the same
  sources (`GET /crm/people/suggest`):
  - CRM contacts and teammates;
  - the person's Google contacts (`people:searchContacts`);
  - their organization's directory (`people:searchDirectoryPeople`);
  - everyone they've emailed (`otherContacts:search`).

  A whole address is looked up (`GET /crm/people/lookup`), the way Gmail does. The lookup finds the owner's name and
  photo even outside the CRM, and checks the domain's MX records, so an address whose domain takes no mail is flagged.
  Google's results are cached for five minutes. During a warp, nobody's Google data is searched.
- **Google Contacts sync.** This is opt-in, per connection, in Settings → Google Contacts.
  - **Copying in.** It copies the person's saved Google contacts into their own CRM as private records. A contact they
    can already edit with the same address is linked instead of duplicated.
  - **Keeping current.** Later changes come in through People API sync tokens on the ten-minute job.
  - **What gets overwritten.** Names and titles follow Google on contacts that came from Google. Otherwise only blanks
    are filled, and addresses and numbers are only ever added.
  - **Deletions and links.** A contact deleted in Google stays in the CRM. Links are in `crm_google_contact_links`.
  - **Saving to Google.** A CRM contact can be saved the other way, into Google Contacts, from its menu.
- **Shared threads.** Linking a thread to a record shares it whole, attachments included: anyone who can see the
  record can download them (`GET /crm/mail/threads/{id}/messages/{message}/attachments/{attachment}`). The server
  fetches them through the connection that linked the thread.
- **What's stored.** Mailboxes are read live with the person's own token and never stored. A thread is copied in
  (`crm_mail_threads`, `crm_mail_messages`) only when someone links it to a record. From then on, anyone who can see
  that record can read it.
- **Background jobs.** The leader's CRM jobs (`StartCRMJobs`) run every ten minutes. They add new replies to linked
  threads, and they link new mail with contacts for people who turned automatic linking on. The setting is off by
  default; otherwise the inbox suggests the contact and someone links it in one click.
- **Rendering.** Mail HTML is shown only through DOMPurify inside a sandboxed iframe without scripts, with remote
  images held back until asked for.
- **The inbox.**
  - **Accounts:** every account together by default, or one at a time from the inbox picker, with unread counts
    (`GET /crm/mail/overview`).
  - **Folders:** Inbox, Starred, Important, Sent, Drafts, Spam, Trash and All mail, plus the person's own Gmail labels,
    matched by name across accounts.
  - **Finding mail:** quick filters (unread, starred, attachments, linked, not linked, a contact to link) and Gmail
    search, with a form for people who don't know its operators.
  - **Actions:**
    - archive, spam and not spam, trash and restore, read and unread, star, important, labels;
    - one thread at a time or many at once (`POST /crm/mail/threads/modify`);
    - reply, reply all, forward, with the From address's Gmail signature;
    - drafts are finished or discarded here too.
  - **Shortcuts:** `?` lists the keyboard shortcuts.

## Testing without Google (the mock)

With `CRM_MAIL_PROVIDER=mock`, which dev-up sets by default, the backend serves Google sign-in and the Gmail API
itself, from `/dev/gmail` (`crmmail/mockgmail`, mounted by `router/dev_mock_gmail.go`), and points the Gmail client
at it (`crmmail.UseMock`). Everything else is the real code: the sign-in, sealing, the inbox, linking, sending and
the background jobs.

- **Production refuses it.** A server with `IN_PRODUCTION=true` ignores the setting; there the client only talks
  to Google.
- **Mailboxes.** Signing in as any address creates a seeded mailbox. It has conversations with a fictional cast,
  newsletters, attachments, spam, trash, drafts and labels, all on reserved `.example` domains.
  - Mail sent to one of the cast gets a reply about 45 seconds later, so following linked threads can be watched.
  - Mail sent between two mock mailboxes is delivered to both.
- **Controls** at `http://localhost:8080/dev/gmail/`:
  - deliver a new message;
  - revoke a mailbox's connections, so the CRM asks to reconnect;
  - rate-limit a mailbox;
  - reset a mailbox;
  - download the cast as a CSV for the CRM's import, so suggestions and auto-linking have contacts to match.
- **State.** The mock's mailboxes and connections persist in `tmp/mock-gmail.json`. The sealing key persists in
  `tmp/connectors.key`.
- **Calendar and Contacts.** The mock serves the Calendar and People APIs too.
  - **Sign-in.** Its sign-in page has a box per scope, so a Gmail-only connection, and then reconnecting to add the
    rest, can be tried. Reconnecting merges with what was given before, as Google does.
  - **Contacts.** The first six of the cast are a mailbox's saved contacts. The rest of the cast are people it has
    "emailed", and the domain's mailboxes are its directory.
  - **Guests.** Invited cast members reply to an invitation after the same delay as mail.
  - **Events.** Events and Meet links have their own pages under `/dev/gmail/`.
  - **Controls.** The control panel can add, change and delete a contact, and move or cancel an upcoming event, as if
    done in Google.
- **Real Gmail locally.** Use `CRM_MAIL_PROVIDER=google` with an OAuth client whose redirect URI is
  `https://localhost:3000/crm/mail/callback`.

## SFLUV items

Records can carry SFLUV items (`crm_item_links`, type and id only): user accounts, partner organizations, merchant
locations, wallets, transactions, workflows, volunteer events, support requests and form submissions. They're read
live every time. Summaries show to anyone who can see the record. Details the app keeps to admins (W-9 status, payout
totals, wallets, form answers) show only to platform admins.

## Email groups and mass email

**Email groups** are lists of addresses kept for mass email. They belong to the CRM as a whole, not to one person.

- **Groups that keep themselves up to date.** Three are read live from the rest of the app, every time:
  - **Approved email communications:** every active account that opted in to email, with its own address and the
    addresses it verified.
  - **SFLuv Team:** every member of the SFLuv organization.
  - **Volunteer email list:** confirmed volunteer-portal subscribers.

  They can't be edited by hand (409). Everything else is created, filled by hand or by CSV, exported and deleted
  (`crm_email_groups`, `crm_email_group_members`).
- **Consent.** Anyone can be added to any group. Whether an address receives mass email is worked out when it's
  needed (`db.CRMEmailConsent`), and it is **skipped** when any of these is true:
  - its SFLUV account answered the email question at sign-up and said no;
  - it unsubscribed (`crm_email_suppressions`);
  - it left the volunteer list;
  - it isn't an address.

  The screens show those people as "Won't receive", with the reason. A contact's profile shows their groups and
  whether they receive mass email.

**Mass email** (`crm.mass_email`, off during a warp) goes out through Mailgun from `SFLuv <no_reply@sfluv.org>`
(`MASS_EMAIL_FROM`, `MASS_EMAIL_FROM_NAME`).

- **Writing.** An email is built from blocks: heading, text, button, image, divider and imported HTML. Each is drawn
  in SFLuv's email style, and merge fields like `{{first_name | there}}` are filled per person. Imported HTML loses
  scripts, event handlers and `javascript:` links. Images are stored in `crm_email_images` and served publicly so
  inboxes can load them.
- **Testing.** A test goes to a chosen SFLuv team member and is identical except for "TEST: " before the subject.
- **Sending.** An email is a draft until it's scheduled; sending now is scheduling a few seconds ahead. The leader
  checks every 10 seconds (`StartCRMJobs`).
  - When an email's time comes it moves to "sending", its groups are read once into `crm_mass_email_recipients` (who,
    and what happened to them), and the copies go out four at a time.
  - Busy or unavailable responses from Mailgun are retried, up to three tries.
  - A restart resumes a send where it stopped.
  - Only drafts and scheduled emails can be edited.
- **Unsubscribing.**
  - **The link.** Every copy carries an unsubscribe link of its own and the `List-Unsubscribe` and
    `List-Unsubscribe-Post` headers that Gmail and Yahoo expect of bulk mail.
  - **One click either way.** A mail provider's own Unsubscribe button POSTs `List-Unsubscribe=One-Click` (RFC 8058)
    and that unsubscribes at once. The footer link opens `/mail/unsubscribe`, which unsubscribes as soon as it loads
    in a browser: a script on the page (allowed by a nonce) posts its form. Mail security scanners fetch every link
    but don't run the script, so they can't unsubscribe anyone. With scripts off, the page shows the button.
  - **What it does:** it adds the address to the suppression list, turns off the opt-in on any account with that
    address, and ends a volunteer-list subscription.
- **Locally.** Notification test mode writes one copy of each send to `test-notifications/` instead of sending.
- **Postal address.** US law (CAN-SPAM) asks commercial email to carry a postal address. Set
  `MASS_EMAIL_POSTAL_ADDRESS` and it's added to every footer.

## Data tools

- **Export.** CSV of exactly the visible, filtered list, with cells escaped against formula injection.
- **Import.** CSV with column mapping, duplicate handling (update, skip or create) and a batch tag.
- **Merge.** Fills blanks and moves links, timeline, shares, mail and items to the record kept.

## AI agents

`/mcp/crm` is a second MCP endpoint next to the admin `/mcp`. It shares the Privy-bridged OAuth server but has its own
scope (`sfluv.crm.read`), and each endpoint refuses the other's tokens. Tools (read-only):

- `crm_search`;
- `crm_get_contact`, `crm_get_organization` and `crm_get_deal`;
- `crm_list_deals`, `crm_list_activities` and `crm_list_my_tasks`;
- `crm_pipeline_summary`.

Each call runs as the signed-in person through `handlers.CRMAgent`, re-checks `crm.agents`, is rate-limited
(120 a minute) and is audited.

## Setting it up

1. Grant CRM permissions in the organization's member settings (house organization).
2. For Google:
    1. Create a Google Cloud project for the CRM under the sfluv.org Workspace organization and enable the **Gmail
       API**, the **Google Calendar API** and the **People API**. Keep it apart from the project that holds the Google
       Maps keys: a project has one consent screen, and the Maps keys are public in the web app while this client's
       secret guards everyone's mailbox.
    2. Set its OAuth consent screen to Internal, and add the scopes in `crmmail.Scopes`: `gmail.modify`,
       `calendar.events`, `contacts`, `contacts.other.readonly` and `directory.readonly`. Directory search also needs
       the Workspace's contact sharing on (Admin console → Directory → Directory settings → Sharing settings).
    3. Create a web OAuth client with the redirect URI `${APP_BASE_URL}/crm/mail/callback`. That's a CRM page in the web
       app, which finishes the sign-in with the person's own session. A sign-in started by one person can't connect a
       mailbox to anyone else.
    4. Set `CRM_GOOGLE_CLIENT_ID`, `CRM_GOOGLE_CLIENT_SECRET` and `CONNECTORS_ENCRYPTION_KEY` (`openssl rand -hex 32`).
3. Migrations 1.90–1.96 and 1.99 create everything; the default pipeline and the self-updating email groups are made on
   first use.

## Where things are

| | |
| --- | --- |
| Permissions | `structs/app_organization_permissions.go` (CRM group, resolution), `handlers/crm_access.go` (`RequireCRM`, warp header) |
| Records, sharing, timeline | `db/crm_records.go`, `db/crm_sharing.go`, `db/crm_activities.go`, `db/crm_settings.go`, `handlers/crm_records.go` |
| Warp | `db/crm_warp.go`, `handlers/crm_warp.go` |
| Gmail | `crmmail/`, `db/crm_mail.go`, `handlers/crm_mail.go`, `handlers/crm_jobs.go` |
| Calendar, Contacts, finding people, a record's sections | `crmmail/calendar.go`, `crmmail/people.go`, `db/crm_calendar.go`, `db/crm_google_contacts.go`, `handlers/crm_google.go` |
| The mock Google (local only) | `crmmail/mockgmail/` (`workspace.go` for Calendar and People), `router/dev_mock_gmail.go` |
| SFLUV items, CSV, merge | `db/crm_links*.go`, `db/crm_data.go`, `handlers/crm_links.go`, `handlers/crm_data.go` |
| Email groups, mass email | `db/crm_email_groups.go`, `db/crm_mass_email.go`, `handlers/crm_email_groups.go`, `handlers/crm_mass_email.go`, `handlers/crm_mass_email_render.go` |
| Agents | `handlers/crm_agent.go`, `mcp/crm_tools.go` |
| Routes | `router/crm_routes.go` |
| Schema | `bootstrap/crm_migration.go` |
| Web | `frontend/app/crm/`, `frontend/components/crm/`, `frontend/lib/crm/` |
