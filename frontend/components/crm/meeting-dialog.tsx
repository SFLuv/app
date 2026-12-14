"use client"

import { useEffect, useMemo, useState, type ReactNode } from "react"
import {
  AlertTriangle,
  CalendarCheck2,
  CalendarDays,
  CalendarX2,
  Check,
  CircleHelp,
  ExternalLink,
  Loader2,
  Plus,
  RotateCw,
  Video,
  X,
} from "lucide-react"

import { badgeVariants } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/hooks/use-toast"
import { useCrmCan } from "@/components/crm/crm-shell"
import { addMinutes, fromTokens, localNow, mentionedIn, MentionTextarea, toISO, toLocalInput, toTokens } from "@/components/crm/activity-fields"
import { useConnectGmail } from "@/components/crm/inbox-shared"
import { crmErrorMessage } from "@/components/crm/parts"
import { PeopleField, type PersonEntry } from "@/components/crm/people-field"
import {
  formatDateTime,
  useCrmMeta,
  useCrmRecordTeam,
  useCrmWrite,
  type CrmActivity,
  type CrmAttendee,
  type CrmKind,
  type CrmPerson,
  type CrmRecord,
  type CrmRecordRef,
} from "@/lib/crm/api"
import { useCrmMailAccounts, type CrmMailAccount } from "@/lib/crm/mail"
import { cn } from "@/lib/utils"

/**
 * Meetings, which calls were folded into: when, where, who, an agenda the
 * guests see and notes that stay in the CRM. A meeting can go on the
 * person's Google Calendar, which sends the invitations and adds a Meet link;
 * guests' replies come back onto the meeting.
 */

/** What the server says happened to a meeting's calendar event. */
export interface CalendarOutcome {
  status: "synced" | "error" | "skipped"
  error?: string
  event_link?: string
  meet_link?: string
}

/** The record a meeting is logged on, with what's needed to suggest its guests. */
export interface MeetingRecord {
  kind: CrmKind
  id: number
  title: string
  level: number
  /** A contact's own addresses, or the contacts linked to an organization or deal. */
  contacts: { id: number; name: string; email: string }[]
}

function contactEmails(r: CrmRecord) {
  return ((r.emails as string[] | undefined) ?? []).filter(Boolean)
}

/** Who on a record a meeting could invite: the contact itself, or its linked contacts. */
export function meetingContacts(record: CrmRecord & { linked?: Record<CrmKind, { items: CrmRecord[] }> }) {
  if (record.kind === "contact") {
    const email = contactEmails(record)[0]
    return email ? [{ id: record.id, name: record.title, email }] : []
  }
  return (record.linked?.contact?.items ?? [])
    .map((c) => ({ id: c.id, name: c.title, email: contactEmails(c)[0] ?? "" }))
    .filter((c) => c.email)
}

const RESPONSE: Record<string, { label: string; icon: typeof Check; className: string }> = {
  accepted: { label: "Going", icon: Check, className: "text-emerald-600" },
  declined: { label: "Not going", icon: X, className: "text-red-600" },
  tentative: { label: "Maybe", icon: CircleHelp, className: "text-amber-600" },
}

export function ResponseIcon({ response }: { response?: string }) {
  const r = response ? RESPONSE[response] : undefined
  if (!r) return null
  return <r.icon className={cn("h-3 w-3 shrink-0", r.className)} aria-label={r.label} />
}

/** Tells someone how saving a meeting went with Google Calendar. */
export function useCalendarToast() {
  const { toast } = useToast()
  return (outcome: CalendarOutcome | undefined, guests: number, notify: boolean, verb: "added" | "updated" | "cancelled") => {
    if (!outcome) return
    if (outcome.status === "synced") {
      const told = guests > 0 && notify ? (verb === "added" ? " Invitations were sent." : " Guests were told.") : ""
      toast({ title: `Meeting ${verb} on Google Calendar`, description: `${told}${outcome.meet_link && verb === "added" ? " It has a Meet link." : ""}`.trim() || undefined })
    } else if (outcome.status === "skipped") {
      toast({ title: "Saved in the CRM", description: outcome.error })
    } else {
      toast({ title: "Saved in the CRM, but not on Google Calendar", description: outcome.error, variant: "destructive" })
    }
  }
}

/** A meeting's guests, links and calendar state, for its card. */
export function MeetingDetails({ meeting }: { meeting: CrmActivity }) {
  const attendees = meeting.attendees ?? []
  const cal = meeting.calendar
  const accounts = useCrmMailAccounts(Boolean(cal?.mine && cal.status === "error"))
  const retry = useCrmWrite((crm, accountId: number) =>
    crm.patch<{ calendar?: CalendarOutcome }>(`/crm/activities/${meeting.id}`, { title: meeting.title, calendar: { account_id: accountId, meet: false, notify: true } }),
  )
  const say = useCalendarToast()
  const { toast } = useToast()
  const retryAccount = accounts.data?.accounts.find((a) => a.email === cal?.account_email)

  return (
    <div className="mt-2 space-y-2">
      {attendees.length > 0 && (
        <ul className="flex flex-wrap gap-1.5" aria-label="Guests">
          {attendees.map((a) => (
            <li
              key={a.email}
              title={`${a.name ? `${a.name} <${a.email}>` : a.email}${a.response && RESPONSE[a.response] ? ` · ${RESPONSE[a.response].label}` : a.response === "needsAction" ? " · No reply yet" : ""}`}
              className={cn(badgeVariants({ variant: "outline" }), "max-w-full gap-1 font-normal")}
            >
              <span className="truncate">{a.name || a.email}</span>
              <ResponseIcon response={a.response} />
            </li>
          ))}
        </ul>
      )}
      {cal && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
          {cal.meet_link && cal.status !== "cancelled" && (
            <a href={cal.meet_link} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 font-medium text-primary hover:underline">
              <Video className="h-3.5 w-3.5" /> Join with Google Meet
            </a>
          )}
          {cal.status === "synced" && (
            <span className="inline-flex items-center gap-1 text-muted-foreground">
              <CalendarCheck2 className="h-3.5 w-3.5" />
              {cal.event_link ? (
                <a href={cal.event_link} target="_blank" rel="noreferrer noopener" className="hover:underline">
                  On {cal.mine ? "your" : `${cal.account_email}'s`} Google Calendar
                </a>
              ) : (
                <>On {cal.mine ? "your" : `${cal.account_email}'s`} Google Calendar</>
              )}
            </span>
          )}
          {cal.status === "cancelled" && (
            <span className="inline-flex items-center gap-1 text-muted-foreground">
              <CalendarX2 className="h-3.5 w-3.5" /> Cancelled in Google Calendar
            </span>
          )}
          {cal.status === "error" && (
            <span className="inline-flex flex-wrap items-center gap-1 text-red-600">
              <AlertTriangle className="h-3.5 w-3.5" /> {cal.error || "Google Calendar couldn't be updated."}
              {cal.mine && retryAccount && (
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  className="h-auto gap-1 p-0 text-xs"
                  disabled={retry.isPending}
                  onClick={() =>
                    void retry
                      .mutateAsync(retryAccount.id)
                      .then((res) => say(res?.calendar, attendees.length, true, "updated"))
                      .catch((err) => toast({ title: "Couldn't retry", description: crmErrorMessage(err), variant: "destructive" }))
                  }
                >
                  {retry.isPending ? <Loader2 className="h-3 w-3 animate-spin" /> : <RotateCw className="h-3 w-3" />} Try again
                </Button>
              )}
            </span>
          )}
        </div>
      )}
      {meeting.agenda && (
        <div className="rounded-md bg-muted/50 px-2.5 py-1.5">
          <p className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground">Agenda</p>
          <p className="whitespace-pre-wrap break-words text-sm">{meeting.agenda}</p>
        </div>
      )}
    </div>
  )
}

function toAttendee(p: PersonEntry): CrmAttendee {
  return { email: p.email, name: p.name || undefined, kind: p.kind ?? "guest", user_id: p.user_id, contact_id: p.contact_id, response: p.response }
}

function fromAttendee(a: CrmAttendee): PersonEntry {
  return { email: a.email, name: a.name ?? "", kind: a.kind, user_id: a.user_id, contact_id: a.contact_id, response: a.response }
}

/** Accounts a meeting can go on: connected and given Calendar access. */
function calendarAccounts(list: CrmMailAccount[] | undefined) {
  return (list ?? []).filter((a) => a.status === "active" && a.services?.calendar)
}

/** Logs a meeting on a record, or edits one. */
export function MeetingDialog({
  open,
  onOpenChange,
  record,
  related = [],
  meeting,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  record: MeetingRecord
  /** Linked records the meeting can also go on. */
  related?: CrmRecordRef[]
  /** The meeting being edited. */
  meeting?: CrmActivity
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-1rem)] max-w-[calc(100vw-1rem)] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <CalendarDays className="h-5 w-5 text-muted-foreground" /> {meeting ? "Edit meeting" : "New meeting"}
          </DialogTitle>
          <DialogDescription>
            {meeting ? "Changes reach its Google Calendar event when it's on yours." : `On ${record.title}. A call is a meeting too.`}
          </DialogDescription>
        </DialogHeader>
        {open && <MeetingForm record={record} related={related} meeting={meeting} onDone={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  )
}

function MeetingForm({ record, related, meeting, onDone }: { record: MeetingRecord; related: CrmRecordRef[]; meeting?: CrmActivity; onDone: () => void }) {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const say = useCalendarToast()
  const { toast } = useToast()
  const { connect, pending: connecting } = useConnectGmail()
  const team = useCrmRecordTeam(record.kind, record.id)
  const accountsQuery = useCrmMailAccounts(can.mail)
  const people = useMemo(() => (meta?.people ?? []).filter((p) => p.id !== meta?.me.id), [meta])

  const startLocal = meeting ? toLocalInput(meeting.occurred_at) : roundedNow()
  const [title, setTitle] = useState(meeting?.title ?? "")
  const [when, setWhen] = useState(startLocal)
  const [ends, setEnds] = useState(meeting ? toLocalInput(meeting.ends_at) : addMinutes(startLocal, 30))
  const [location, setLocation] = useState(meeting?.location ?? "")
  const [agenda, setAgenda] = useState(meeting?.agenda ?? "")
  const [notes, setNotes] = useState(meeting ? fromTokens(meeting.body) : "")
  const [mentioned, setMentioned] = useState<CrmPerson[]>(() => (meeting ? mentionedIn(meeting.body, meta?.people ?? []) : []))
  const [guests, setGuests] = useState<PersonEntry[]>(() => (meeting?.attendees ?? []).map(fromAttendee))
  const [alsoOn, setAlsoOn] = useState<Set<string>>(new Set())

  const calAccounts = calendarAccounts(accountsQuery.data?.accounts)
  const lacking = (accountsQuery.data?.accounts ?? []).find((a) => a.status === "needs_auth" || !a.services?.calendar)
  // On a calendar when it has an event there: a first attempt that failed left none, and offers to try again.
  const existing = meeting?.calendar && meeting.calendar.status !== "cancelled" && meeting.calendar.event_link ? meeting.calendar : undefined
  const [onCalendar, setOnCalendar] = useState(!meeting)
  const [accountId, setAccountId] = useState<number | null>(null)
  const [meet, setMeet] = useState(false)
  const [notify, setNotify] = useState(true)
  const account = calAccounts.find((a) => a.id === accountId) ?? calAccounts[0]

  // A new meeting goes on a calendar by default only once there's one to go on.
  useEffect(() => {
    if (!meeting && accountsQuery.isSuccess && calAccounts.length === 0) setOnCalendar(false)
  }, [accountsQuery.isSuccess, calAccounts.length, meeting])

  const save = useCrmWrite((crm, payload: Record<string, unknown>) =>
    meeting
      ? crm.patch<{ calendar?: CalendarOutcome }>(`/crm/activities/${meeting.id}`, payload)
      : crm.post<{ id: number; calendar?: CalendarOutcome }>(`/crm/records/${record.kind}/${record.id}/activities`, payload),
  )

  const me = meta?.me.id
  const teamOthers = (team.data?.items ?? []).filter((m) => m.id !== me && m.email)
  const has = (email: string) => guests.some((g) => g.email.toLowerCase() === email.toLowerCase())
  const toggle = (entry: PersonEntry) =>
    setGuests(has(entry.email) ? guests.filter((g) => g.email.toLowerCase() !== entry.email.toLowerCase()) : [...guests, entry])

  const endsBad = Boolean(when && ends && new Date(ends) <= new Date(when))
  const ready = title.trim() !== "" && when !== "" && !endsBad

  const submit = async () => {
    const records = related.filter((r) => alsoOn.has(`${r.kind}:${r.id}`)).map((r) => ({ kind: r.kind, id: r.id }))
    const attendees = guests.map(toAttendee)
    const body = toTokens(notes, mentioned)
    let payload: Record<string, unknown>
    if (!meeting) {
      payload = { kind: "meeting", title, body, agenda, location, occurred_at: toISO(when), ends_at: toISO(ends), attendees, records }
    } else {
      // Only what changed, so an untouched meeting doesn't tell its guests about nothing.
      payload = {}
      if (title !== meeting.title) payload.title = title
      if (body !== meeting.body) payload.body = body
      if (agenda !== (meeting.agenda ?? "")) payload.agenda = agenda
      if (location !== (meeting.location ?? "")) payload.location = location
      if (toISO(when) !== new Date(meeting.occurred_at).toISOString()) payload.occurred_at = toISO(when)
      if (ends && (!meeting.ends_at || toISO(ends) !== new Date(meeting.ends_at).toISOString())) payload.ends_at = toISO(ends)
      const before = JSON.stringify((meeting.attendees ?? []).map((a) => a.email).sort())
      if (JSON.stringify(attendees.map((a) => a.email).sort()) !== before) payload.attendees = attendees
    }
    const wantsCalendar = existing ? existing.mine : onCalendar && account
    if (wantsCalendar) {
      payload.calendar = { account_id: existing ? 0 : account?.id, meet, notify: notify && guests.length > 0 }
    }
    if (meeting && Object.keys(payload).filter((k) => k !== "calendar").length === 0 && !(payload.calendar && (meet || !existing))) {
      onDone()
      return
    }
    try {
      const res = await save.mutateAsync(payload)
      say(res?.calendar, guests.length, notify, meeting && existing ? "updated" : "added")
      if (!res?.calendar) toast({ title: meeting ? "Meeting saved" : "Meeting logged" })
      onDone()
    } catch (err) {
      toast({ title: "Couldn't save the meeting", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) void submit()
      }}
    >
      <Input autoFocus placeholder="What's it about? (a call, a coffee, a site visit…)" value={title} onChange={(e) => setTitle(e.target.value)} aria-label="Title" />

      <div className="grid gap-3 sm:grid-cols-3">
        <div className="space-y-1">
          <Label className="text-xs text-muted-foreground">Starts</Label>
          <Input
            className="h-9"
            type="datetime-local"
            value={when}
            onChange={(e) => {
              const next = e.target.value
              // Moving the start keeps the length.
              if (when && ends && next) {
                const length = (new Date(ends).getTime() - new Date(when).getTime()) / 60_000
                if (length > 0) setEnds(addMinutes(next, length))
              }
              setWhen(next)
            }}
          />
        </div>
        <div className="space-y-1">
          <Label className="text-xs text-muted-foreground">Ends</Label>
          <Input className={cn("h-9", endsBad && "border-destructive/60")} type="datetime-local" value={ends} onChange={(e) => setEnds(e.target.value)} />
          {endsBad && <p className="text-xs text-red-600">Ends before it starts.</p>}
        </div>
        <div className="space-y-1">
          <Label className="text-xs text-muted-foreground">Where</Label>
          <Input className="h-9" placeholder="Phone, an address…" value={location} onChange={(e) => setLocation(e.target.value)} />
        </div>
      </div>

      <div className="space-y-2">
        <Label className="text-xs text-muted-foreground">Guests</Label>
        {(teamOthers.length > 0 || record.contacts.length > 0) && (
          <div className="flex flex-wrap gap-1.5">
            {teamOthers.map((m) => {
              const on = has(m.email)
              return (
                <button
                  key={`t${m.id}`}
                  type="button"
                  aria-pressed={on}
                  title={`${m.email} · on the team for this ${record.kind === "company" ? "organization" : record.kind}`}
                  onClick={() => toggle({ email: m.email, name: m.name, kind: "team", user_id: m.id })}
                  className={cn(badgeVariants({ variant: on ? "default" : "outline" }), "gap-1 font-medium", !on && "hover:bg-muted")}
                >
                  {on ? <Check className="h-3 w-3" /> : <Plus className="h-3 w-3" />} {m.name}
                </button>
              )
            })}
            {record.contacts.map((c) => {
              const on = has(c.email)
              return (
                <button
                  key={`c${c.id}`}
                  type="button"
                  aria-pressed={on}
                  title={c.email}
                  onClick={() => toggle({ email: c.email, name: c.name, kind: "contact", contact_id: c.id })}
                  className={cn(badgeVariants({ variant: on ? "default" : "secondary" }), "gap-1 font-medium", !on && "hover:bg-muted")}
                >
                  {on ? <Check className="h-3 w-3" /> : <Plus className="h-3 w-3" />} {c.name}
                </button>
              )
            })}
          </div>
        )}
        <PeopleField
          value={guests}
          onChange={setGuests}
          placeholder="Add anyone by name or email"
          renderExtra={(p) => <ResponseIcon response={p.response} />}
        />
        <p className="text-xs text-muted-foreground">Teammates first, then this {record.kind === "company" ? "organization" : record.kind}&apos;s contacts. Search finds any CRM contact or Google contact, or type an address.</p>
      </div>

      <div className="space-y-1">
        <Label className="text-xs text-muted-foreground">Agenda (guests see this in the invitation)</Label>
        <Textarea rows={2} value={agenda} onChange={(e) => setAgenda(e.target.value)} placeholder="What you'll cover" />
      </div>

      <div className="space-y-1">
        <Label className="text-xs text-muted-foreground">Notes (only in the CRM)</Label>
        <MentionTextarea
          value={notes}
          onChange={setNotes}
          people={people}
          onMention={(p) => setMentioned((m) => (m.some((x) => x.id === p.id) ? m : [...m, p]))}
          placeholder="How it went, what's next. Type @ to mention someone."
          rows={3}
        />
      </div>

      {!meeting && related.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          Also log on:
          {related.map((r) => {
            const key = `${r.kind}:${r.id}`
            const on = alsoOn.has(key)
            return (
              <button
                key={key}
                type="button"
                aria-pressed={on}
                onClick={() => {
                  const next = new Set(alsoOn)
                  if (on) next.delete(key)
                  else next.add(key)
                  setAlsoOn(next)
                }}
                className={cn(badgeVariants({ variant: on ? "default" : "outline" }), "font-medium", !on && "hover:bg-muted")}
              >
                {r.title}
              </button>
            )
          })}
        </div>
      )}

      <CalendarOptions
        mail={can.mail}
        loading={accountsQuery.isPending && can.mail}
        existing={existing}
        cancelledBefore={meeting?.calendar?.status === "cancelled"}
        accounts={calAccounts}
        lacking={lacking}
        configured={accountsQuery.data?.configured ?? false}
        connecting={connecting}
        onConnect={(email) => {
          if (!window.confirm("Connecting takes you to Google and back, and this meeting won't be saved. Go on?")) return
          void connect(email)
        }}
        onCalendar={onCalendar}
        setOnCalendar={setOnCalendar}
        account={account}
        setAccountId={setAccountId}
        meet={meet}
        setMeet={setMeet}
        hasMeet={Boolean(existing?.meet_link)}
        notify={notify}
        setNotify={setNotify}
        guests={guests.length}
      />

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={!ready || save.isPending}>
          {save.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          {meeting ? "Save" : onCalendar && account && guests.length > 0 && notify ? "Save and invite" : "Save meeting"}
        </Button>
      </DialogFooter>
    </form>
  )
}

/** Now, rounded up to the next quarter hour: when a new meeting starts by default. */
function roundedNow() {
  const local = localNow()
  const d = new Date(local)
  const minutes = d.getMinutes()
  const up = (15 - (minutes % 15)) % 15
  return addMinutes(local, up)
}

function CalendarOptions(props: {
  mail: boolean
  loading: boolean
  existing?: CrmActivity["calendar"]
  cancelledBefore: boolean
  accounts: CrmMailAccount[]
  lacking?: CrmMailAccount
  configured: boolean
  connecting: boolean
  onConnect: (email?: string) => void
  onCalendar: boolean
  setOnCalendar: (v: boolean) => void
  account?: CrmMailAccount
  setAccountId: (id: number) => void
  meet: boolean
  setMeet: (v: boolean) => void
  hasMeet: boolean
  notify: boolean
  setNotify: (v: boolean) => void
  guests: number
}) {
  const { existing } = props
  const box = (children: ReactNode) => <div className="space-y-3 rounded-lg border bg-muted/30 p-3">{children}</div>

  if (!props.mail) {
    return box(
      <p className="flex items-center gap-2 text-sm text-muted-foreground">
        <CalendarDays className="h-4 w-4" /> Google Calendar isn&apos;t available here: it needs your own Gmail access in the CRM, and isn&apos;t used while working as someone else.
      </p>,
    )
  }
  if (props.loading) {
    return box(
      <p className="flex items-center gap-2 text-sm text-muted-foreground">
        <Loader2 className="h-4 w-4 animate-spin" /> Checking your Google accounts…
      </p>,
    )
  }

  if (existing) {
    return box(
      <>
        <p className="flex flex-wrap items-center gap-1.5 text-sm">
          <CalendarCheck2 className="h-4 w-4 text-muted-foreground" />
          On {existing.mine ? "your" : `${existing.account_email}'s`} Google Calendar
          {existing.event_link && (
            <a href={existing.event_link} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-0.5 text-primary hover:underline">
              open <ExternalLink className="h-3 w-3" />
            </a>
          )}
        </p>
        {!existing.mine ? (
          <p className="text-xs text-muted-foreground">Changes are saved in the CRM only; {existing.account_email} would change the event itself.</p>
        ) : (
          <>
            {!props.hasMeet && <Toggle label="Add a Google Meet link" checked={props.meet} onChange={props.setMeet} icon={Video} />}
            <Toggle
              label="Email guests about changes"
              checked={props.notify && props.guests > 0}
              disabled={props.guests === 0}
              onChange={props.setNotify}
            />
          </>
        )}
      </>,
    )
  }

  if (props.accounts.length === 0) {
    return box(
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="min-w-0 text-sm text-muted-foreground">
          {props.lacking
            ? `Connect ${props.lacking.email} again to add Google Calendar, and meetings will go on it with invitations sent.`
            : "Connect your Google account to put meetings on your calendar and send invitations."}
        </p>
        <Button type="button" size="sm" variant="outline" disabled={props.connecting || !props.configured} onClick={() => props.onConnect(props.lacking?.email)}>
          {props.connecting ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <CalendarDays className="mr-1.5 h-4 w-4" />}
          {props.lacking ? "Reconnect" : "Connect Google"}
        </Button>
      </div>,
    )
  }

  return box(
    <>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Toggle
          label={props.cancelledBefore ? "Put it back on Google Calendar" : "Add to Google Calendar"}
          checked={props.onCalendar}
          onChange={props.setOnCalendar}
          icon={CalendarDays}
        />
        {props.onCalendar && props.accounts.length > 1 && (
          <Select value={String(props.account?.id ?? "")} onValueChange={(v) => props.setAccountId(Number(v))}>
            <SelectTrigger className="h-8 w-auto max-w-full gap-2" aria-label="Calendar">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {props.accounts.map((a) => (
                <SelectItem key={a.id} value={String(a.id)}>
                  {a.email}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
      {props.onCalendar && (
        <div className="space-y-2 pl-1">
          {props.accounts.length === 1 && <p className="text-xs text-muted-foreground">On {props.account?.email}&apos;s calendar.</p>}
          <Toggle label="Add a Google Meet link" checked={props.meet} onChange={props.setMeet} icon={Video} />
          <Toggle
            label={props.guests > 0 ? `Email invitations to ${props.guests} guest${props.guests === 1 ? "" : "s"}` : "Email invitations (add guests first)"}
            checked={props.notify && props.guests > 0}
            disabled={props.guests === 0}
            onChange={props.setNotify}
          />
        </div>
      )}
    </>,
  )
}

function Toggle({
  label,
  checked,
  onChange,
  disabled,
  icon: Icon,
}: {
  label: string
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
  icon?: typeof Video
}) {
  return (
    <label className={cn("flex cursor-pointer items-center gap-2 text-sm", disabled && "cursor-not-allowed opacity-60")}>
      <Switch checked={checked} disabled={disabled} onCheckedChange={onChange} />
      {Icon && <Icon className="h-4 w-4 text-muted-foreground" />}
      {label}
    </label>
  )
}

/** When a meeting is, in one line. */
export function meetingWhen(m: CrmActivity) {
  return `${formatDateTime(m.occurred_at)}${m.ends_at ? ` – ${formatDateTime(m.ends_at)}` : ""}`
}
