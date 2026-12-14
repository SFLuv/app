"use client"

import { useMemo, useState, type ReactNode } from "react"
import {
  AlertTriangle,
  ArrowRightLeft,
  CalendarDays,
  CheckSquare,
  History,
  Link2,
  Loader2,
  Mail,
  MoreHorizontal,
  Share2,
  StickyNote,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/hooks/use-toast"
import { ActorName, crmErrorMessage, RecordLink } from "@/components/crm/parts"
import { MailThreadCard } from "@/components/crm/mail-thread-card"
import {
  MeetingDetails,
  MeetingDialog,
  meetingWhen,
  useCalendarToast,
  type CalendarOutcome,
  type MeetingRecord,
} from "@/components/crm/meeting-dialog"
import { TaskEditDialog } from "@/components/crm/tasks-page"
import {
  formatDateTime,
  kindLabel,
  timeAgo,
  useCrmMeta,
  useCrmTimeline,
  useCrmWrite,
  type CrmActivity,
  type CrmEvent,
  type CrmKind,
  type CrmMeta,
} from "@/lib/crm/api"
import { cn } from "@/lib/utils"

function str(v: unknown) {
  return v === null || v === undefined ? "" : String(v)
}

/** One line saying what an event was. */
export function eventSentence(event: CrmEvent): ReactNode {
  const d = event.detail ?? {}
  const kind = kindLabel(event.record.kind).toLowerCase()
  switch (event.kind) {
    case "created":
      return d.source === "google_contacts" ? "added it from Google Contacts" : `created this ${kind}`
    case "updated": {
      const changes = (d.changes as { label: string }[] | undefined) ?? []
      return `changed ${changes.map((c) => c.label.toLowerCase()).join(", ") || "it"}`
    }
    case "stage_changed":
      return (
        <>
          moved it from <strong>{str((d.from as Record<string, unknown>)?.name)}</strong> to{" "}
          <strong>{str((d.to as Record<string, unknown>)?.name)}</strong>
        </>
      )
    case "shared":
      return `shared it with ${str(d.subject)} (${str(d.level)})${d.with_deal ? ", along with a deal" : ""}`
    case "share_changed":
      return `changed ${str(d.subject)}'s access to ${str(d.level)}`
    case "unshared":
      return `stopped sharing it with ${str(d.subject)}`
    case "linked":
    case "unlinked": {
      // The other record is named only when the reader can see it.
      const other = d.hidden ? `a ${kindLabel(str(d.kind) as CrmKind).toLowerCase()} you can't see` : `${kindLabel(str(d.kind) as CrmKind).toLowerCase()} ${str(d.title)}`
      return `${event.kind} ${other}`
    }
    case "merged":
      return `merged ${str(d.title)} into this ${kind}`
    case "mail_linked":
      return `linked an email thread: ${str(d.subject)}`
    case "mail_unlinked":
      return `unlinked an email thread: ${str(d.subject)}`
    case "item_linked":
      return `attached ${str(d.label)} from SFLUV`
    case "item_unlinked":
      return `removed ${str(d.label)} from SFLUV`
    case "owner_changed":
      return `gave it to ${str(d.to)}`
    case "imported":
      return "imported it from a spreadsheet"
    default:
      return event.kind.replace(/_/g, " ")
  }
}

/** Renders @[Name](user:id) tokens as highlighted names. */
export function RichBody({ body }: { body: string }) {
  const parts: ReactNode[] = []
  const re = /@\[([^\]]+)\]\(user:[^)]+\)/g
  let last = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(body)) !== null) {
    if (m.index > last) parts.push(body.slice(last, m.index))
    parts.push(
      <span key={m.index} className="rounded bg-primary/12 px-1 font-medium text-primary">
        @{m[1]}
      </span>,
    )
    last = m.index + m[0].length
  }
  if (last < body.length) parts.push(body.slice(last))
  return <p className="whitespace-pre-wrap break-words text-sm">{parts}</p>
}

// Calls were folded into meetings; "call" only comes from an older server.
const ACTIVITY_ICON = { note: StickyNote, call: CalendarDays, meeting: CalendarDays, task: CheckSquare }
const ACTIVITY_VERB = { note: "left a note", call: "logged a meeting", meeting: "logged a meeting", task: "added a task" }

/**
 * A note, meeting or task, on the timeline or in its own section. A task
 * opens the same editor as on the Tasks page and a meeting its own form; a
 * note edits its text in place.
 */
export function ActivityCard({
  activity,
  recordKey,
  meta,
  meetingRecord,
}: {
  activity: CrmActivity
  recordKey: string
  meta?: CrmMeta
  /** The record a meeting is edited from; without it, a meeting edits its notes in place. */
  meetingRecord?: MeetingRecord
}) {
  const { toast } = useToast()
  const say = useCalendarToast()
  const [editing, setEditing] = useState(false)
  const [editingTask, setEditingTask] = useState(false)
  const [editingMeeting, setEditingMeeting] = useState(false)
  const [body, setBody] = useState(activity.body)
  const update = useCrmWrite((crm, patch: Record<string, unknown>) => crm.patch(`/crm/activities/${activity.id}`, patch))
  const remove = useCrmWrite((crm) => crm.del<{ calendar?: CalendarOutcome }>(`/crm/activities/${activity.id}`))
  const isMeeting = activity.kind === "meeting" || activity.kind === "call"
  const Icon = ACTIVITY_ICON[activity.kind]
  const isAssignee = activity.assignee?.id === meta?.me.id
  const others = activity.records.filter((r) => `${r.kind}:${r.id}` !== recordKey)

  const patch = async (p: Record<string, unknown>) => {
    try {
      await update.mutateAsync(p)
      setEditing(false)
    } catch (err) {
      toast({ title: "Couldn't save", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  return (
    <div className="flex gap-3">
      <span className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-muted">
        <Icon className="h-4 w-4 text-muted-foreground" />
      </span>
      <div className="min-w-0 flex-1 rounded-lg border p-3">
        <div className="flex items-start justify-between gap-2">
          <p className="text-sm text-muted-foreground">
            <ActorName actor={activity.author} actingAs={activity.acting_as} via={activity.via} /> {ACTIVITY_VERB[activity.kind]}
            <span title={formatDateTime(activity.occurred_at)}> · {timeAgo(activity.occurred_at)}</span>
          </p>
          {activity.can_edit && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" className="h-7 w-7" aria-label="Activity options">
                  <MoreHorizontal className="h-4 w-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem
                  onSelect={() =>
                    activity.kind === "task" ? setEditingTask(true) : isMeeting && meetingRecord ? setEditingMeeting(true) : setEditing(true)
                  }
                >
                  Edit
                </DropdownMenuItem>
                <DropdownMenuItem
                  destructive
                  onSelect={() => {
                    const cal = activity.calendar
                    const onCalendar = isMeeting && cal && cal.status !== "cancelled" && cal.event_link
                    const question = !onCalendar
                      ? "Delete this from the CRM?"
                      : cal.mine
                        ? `Delete this meeting? Its Google Calendar event is cancelled too${(activity.attendees?.length ?? 0) > 0 ? ", and the guests are told" : ""}.`
                        : `Delete this meeting from the CRM? It's on ${cal.account_email}'s calendar, which only they can change.`
                    if (window.confirm(question)) {
                      void remove
                        .mutateAsync(undefined)
                        .then((res) => {
                          if (res?.calendar && res.calendar.status !== "synced") say(res.calendar, 0, false, "cancelled")
                        })
                        .catch((err) => toast({ title: "Couldn't delete", description: crmErrorMessage(err), variant: "destructive" }))
                    }
                  }}
                >
                  Delete
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>

        {activity.kind === "task" && (
          <label className="mt-2 flex items-start gap-2">
            <Checkbox
              className="mt-0.5"
              checked={Boolean(activity.done_at)}
              disabled={!(activity.can_edit || isAssignee) || update.isPending}
              onCheckedChange={(c) => void patch({ done: c === true })}
            />
            <span className={cn("text-sm font-medium", activity.done_at && "text-muted-foreground line-through")}>
              {activity.title}
            </span>
          </label>
        )}
        {isMeeting && activity.title && <p className="mt-2 text-sm font-medium">{activity.title}</p>}

        <div className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
          {isMeeting && <span>{meetingWhen(activity)}</span>}
          {isMeeting && activity.location && <span>{activity.location}</span>}
          {/* What a call logged before calls became meetings. */}
          {isMeeting && activity.direction && <span className="capitalize">{activity.direction}</span>}
          {isMeeting && activity.outcome && <span>{activity.outcome}</span>}
          {isMeeting && activity.duration_minutes ? <span>{activity.duration_minutes} min</span> : null}
          {activity.kind === "task" && activity.due_at && (
            <span className={cn(!activity.done_at && new Date(activity.due_at) < new Date() && "font-medium text-red-600")}>
              Due {formatDateTime(activity.due_at)}
            </span>
          )}
          {activity.kind === "task" && activity.assignee && <span>For {activity.assignee.name}</span>}
          {activity.kind === "task" && activity.priority && <span className="capitalize">{activity.priority} priority</span>}
        </div>

        {isMeeting && <MeetingDetails meeting={activity} />}

        {editing ? (
          <div className="mt-2 space-y-2">
            <Textarea rows={4} value={body} onChange={(e) => setBody(e.target.value)} />
            <div className="flex gap-2">
              <Button size="sm" onClick={() => void patch({ body })} disabled={update.isPending}>
                Save
              </Button>
              <Button size="sm" variant="outline" onClick={() => setEditing(false)}>
                Cancel
              </Button>
            </div>
          </div>
        ) : activity.body ? (
          <div className="mt-2">
            <RichBody body={activity.body} />
          </div>
        ) : null}

        {others.length > 0 && (
          <p className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
            Also on {others.map((r) => <RecordLink key={`${r.kind}:${r.id}`} record={r} className="text-xs font-normal" />)}
          </p>
        )}
      </div>
      {activity.kind === "task" && activity.can_edit && (
        <TaskEditDialog task={activity} people={meta?.people} open={editingTask} onOpenChange={setEditingTask} />
      )}
      {isMeeting && activity.can_edit && meetingRecord && (
        <MeetingDialog open={editingMeeting} onOpenChange={setEditingMeeting} record={meetingRecord} meeting={activity} />
      )}
    </div>
  )
}

function EventRow({ event }: { event: CrmEvent }) {
  const Icon =
    event.kind === "stage_changed"
      ? ArrowRightLeft
      : event.kind.includes("share")
        ? Share2
        : event.kind.includes("link") || event.kind.includes("item")
          ? Link2
          : event.kind.startsWith("mail")
            ? Mail
            : History
  return (
    <div className="flex items-start gap-3 pl-1.5 text-sm text-muted-foreground">
      <Icon className="mt-0.5 h-4 w-4 shrink-0" />
      <p className="min-w-0">
        <ActorName actor={event.actor} actingAs={event.acting_as} via={event.via} /> {eventSentence(event)}
        <span title={formatDateTime(event.created_at)}> · {timeAgo(event.created_at)}</span>
      </p>
    </div>
  )
}

/** A record's timeline, newest first, with more loaded on request. */
export function Timeline({ kind, id, meetingRecord }: { kind: CrmKind; id: number; meetingRecord?: MeetingRecord }) {
  const meta = useCrmMeta().data
  const timeline = useCrmTimeline(kind, id)
  const items = useMemo(() => timeline.data?.pages.flatMap((p) => p.items) ?? [], [timeline.data])
  const recordKey = `${kind}:${id}`

  let body: ReactNode
  if (timeline.isPending) {
    body = (
      <div className="space-y-3">
        {Array.from({ length: 4 }).map((_, i) => (
          <Skeleton key={i} className="h-16 w-full" />
        ))}
      </div>
    )
  } else if (timeline.isError) {
    body = (
      <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
        <AlertTriangle className="h-4 w-4 flex-shrink-0" />
        <span>The timeline couldn&apos;t load: {crmErrorMessage(timeline.error)}</span>
      </div>
    )
  } else if (items.length === 0) {
    body = <p className="text-sm text-muted-foreground">Nothing logged yet.</p>
  } else {
    body = (
      <div className="space-y-4">
        {items.map((item) =>
          item.type === "activity" && item.activity ? (
            <ActivityCard key={`a${item.activity.id}`} activity={item.activity} recordKey={recordKey} meta={meta} meetingRecord={meetingRecord} />
          ) : item.type === "event" && item.event ? (
            <EventRow key={`e${item.event.id}`} event={item.event} />
          ) : item.type === "mail" && item.mail ? (
            <MailThreadCard key={`m${item.mail.id}`} thread={item.mail} recordKind={kind} recordId={id} />
          ) : null,
        )}
        {timeline.hasNextPage && (
          <Button variant="outline" size="sm" onClick={() => void timeline.fetchNextPage()} disabled={timeline.isFetchingNextPage}>
            {timeline.isFetchingNextPage && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
            Show older
          </Button>
        )}
      </div>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <History className="h-5 w-5 text-muted-foreground" />
          Timeline
        </CardTitle>
      </CardHeader>
      <CardContent>{body}</CardContent>
    </Card>
  )
}
