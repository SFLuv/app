"use client"

import { useMemo, useRef, useState, type ReactNode } from "react"
import {
  AlertTriangle,
  ArrowRightLeft,
  CalendarDays,
  CheckSquare,
  History,
  Link2,
  Loader2,
  Mail,
  MessageSquare,
  MoreHorizontal,
  Phone,
  Share2,
  StickyNote,
} from "lucide-react"

import { badgeVariants } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/hooks/use-toast"
import { useCrmCan } from "@/components/crm/crm-shell"
import { ActorName, Avatar, crmErrorMessage, RecordLink } from "@/components/crm/parts"
import { MailThreadCard } from "@/components/crm/mail-thread-card"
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
  type CrmPerson,
  type CrmRecordRef,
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
      return `created this ${kind}`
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

const ACTIVITY_ICON = { note: StickyNote, call: Phone, meeting: CalendarDays, task: CheckSquare }
const ACTIVITY_VERB = { note: "left a note", call: "logged a call", meeting: "logged a meeting", task: "added a task" }

function ActivityCard({ activity, recordKey, meta }: { activity: CrmActivity; recordKey: string; meta?: CrmMeta }) {
  const { toast } = useToast()
  const [editing, setEditing] = useState(false)
  // A task opens the same editor as on the Tasks page; the rest edit their text in place.
  const [editingTask, setEditingTask] = useState(false)
  const [body, setBody] = useState(activity.body)
  const update = useCrmWrite((crm, patch: Record<string, unknown>) => crm.patch(`/crm/activities/${activity.id}`, patch))
  const remove = useCrmWrite((crm) => crm.del(`/crm/activities/${activity.id}`))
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
                <DropdownMenuItem onSelect={() => (activity.kind === "task" ? setEditingTask(true) : setEditing(true))}>
                  Edit
                </DropdownMenuItem>
                <DropdownMenuItem
                  destructive
                  onSelect={() => {
                    if (window.confirm("Delete this from the timeline?")) {
                      void remove.mutateAsync(undefined).catch((err) => toast({ title: "Couldn't delete", description: crmErrorMessage(err), variant: "destructive" }))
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
        {activity.kind === "meeting" && activity.title && (
          <p className="mt-2 text-sm font-medium">{activity.title}</p>
        )}

        <div className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
          {activity.kind === "call" && activity.direction && <span className="capitalize">{activity.direction}</span>}
          {activity.kind === "call" && activity.outcome && <span>{activity.outcome}</span>}
          {activity.kind === "call" && activity.duration_minutes ? <span>{activity.duration_minutes} min</span> : null}
          {activity.kind === "meeting" && (
            <span>
              {formatDateTime(activity.occurred_at)}
              {activity.ends_at ? ` – ${formatDateTime(activity.ends_at)}` : ""}
            </span>
          )}
          {activity.kind === "meeting" && activity.location && <span>{activity.location}</span>}
          {activity.kind === "task" && activity.due_at && (
            <span className={cn(!activity.done_at && new Date(activity.due_at) < new Date() && "font-medium text-red-600")}>
              Due {formatDateTime(activity.due_at)}
            </span>
          )}
          {activity.kind === "task" && activity.assignee && <span>For {activity.assignee.name}</span>}
          {activity.kind === "task" && activity.priority && <span className="capitalize">{activity.priority} priority</span>}
        </div>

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
export function Timeline({ kind, id }: { kind: CrmKind; id: number }) {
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
            <ActivityCard key={`a${item.activity.id}`} activity={item.activity} recordKey={recordKey} meta={meta} />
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

// ── The composer ─────────────────────────────────────────────────────────────

/**
 * A textarea that offers CRM people after "@". The text shows "@Name"; the
 * names picked are turned into mention tokens when it's sent.
 */
function MentionTextarea({
  value,
  onChange,
  people,
  onMention,
  placeholder,
  rows = 3,
}: {
  value: string
  onChange: (v: string) => void
  people: CrmPerson[]
  onMention: (p: CrmPerson) => void
  placeholder?: string
  rows?: number
}) {
  const ref = useRef<HTMLTextAreaElement>(null)
  const [query, setQuery] = useState<string | null>(null)
  const matches = query === null ? [] : people.filter((p) => p.name.toLowerCase().includes(query.toLowerCase())).slice(0, 6)

  const onInput = (text: string) => {
    onChange(text)
    const caret = ref.current?.selectionStart ?? text.length
    const before = text.slice(0, caret)
    const m = /(^|\s)@([\w.\- ]{0,30})$/.exec(before)
    setQuery(m ? m[2] : null)
  }

  const pick = (p: CrmPerson) => {
    const el = ref.current
    const caret = el?.selectionStart ?? value.length
    const before = value.slice(0, caret).replace(/@([\w.\- ]{0,30})$/, `@${p.name} `)
    onChange(before + value.slice(caret))
    onMention(p)
    setQuery(null)
    setTimeout(() => el?.focus(), 0)
  }

  return (
    <div className="relative">
      <Textarea
        ref={ref}
        rows={rows}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onInput(e.target.value)}
        onKeyDown={(e) => {
          if (matches.length > 0 && (e.key === "Enter" || e.key === "Tab")) {
            e.preventDefault()
            pick(matches[0])
          }
          if (e.key === "Escape") setQuery(null)
        }}
      />
      {matches.length > 0 && (
        <div className="absolute left-2 top-full z-20 mt-1 w-64 rounded-lg border bg-popover p-1 shadow-md">
          {matches.map((p) => (
            <button
              key={p.id}
              type="button"
              className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted"
              onMouseDown={(e) => {
                e.preventDefault()
                pick(p)
              }}
            >
              <Avatar name={p.name} />
              <span className="truncate">{p.name}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function toTokens(text: string, mentioned: CrmPerson[]) {
  let out = text
  for (const p of mentioned) {
    out = out.split(`@${p.name}`).join(`@[${p.name}](user:${p.id})`)
  }
  return out
}

function localNow() {
  const d = new Date()
  d.setMinutes(d.getMinutes() - d.getTimezoneOffset())
  return d.toISOString().slice(0, 16)
}

function toISO(local: string) {
  return local ? new Date(local).toISOString() : undefined
}

type ComposerKind = "note" | "call" | "meeting" | "task"

/** Logs a note, call, meeting or task on a record. */
export function Composer({
  kind,
  id,
  level,
  related = [],
}: {
  kind: CrmKind
  id: number
  level: number
  /** Linked records the activity can also go on. */
  related?: CrmRecordRef[]
}) {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const { toast } = useToast()
  const [tab, setTab] = useState<ComposerKind>("note")
  const [body, setBody] = useState("")
  const [mentioned, setMentioned] = useState<CrmPerson[]>([])
  const [title, setTitle] = useState("")
  const [direction, setDirection] = useState("outbound")
  const [outcome, setOutcome] = useState("Connected")
  const [duration, setDuration] = useState("")
  const [when, setWhen] = useState(localNow())
  const [ends, setEnds] = useState("")
  const [location, setLocation] = useState("")
  const [due, setDue] = useState("")
  const [priority, setPriority] = useState("")
  const [assignee, setAssignee] = useState("")
  const [reminder, setReminder] = useState("")
  const [alsoOn, setAlsoOn] = useState<Set<string>>(new Set())
  const log = useCrmWrite((crm, payload: Record<string, unknown>) => crm.post(`/crm/records/${kind}/${id}/activities`, payload))

  if (!can.edit || level < 2) {
    return (
      <Card>
        <CardContent className="pt-card">
          <p className="text-sm text-muted-foreground">You can view this {kindLabel(kind).toLowerCase()} but not log activity on it.</p>
        </CardContent>
      </Card>
    )
  }

  const reset = () => {
    setBody("")
    setMentioned([])
    setTitle("")
    setDuration("")
    setWhen(localNow())
    setEnds("")
    setLocation("")
    setDue("")
    setPriority("")
    setAssignee("")
    setReminder("")
    setAlsoOn(new Set())
  }

  const submit = async () => {
    const records = related
      .filter((r) => alsoOn.has(`${r.kind}:${r.id}`))
      .map((r) => ({ kind: r.kind, id: r.id }))
    const payload: Record<string, unknown> = { kind: tab, body: toTokens(body, mentioned), records }
    if (tab === "call") {
      payload.direction = direction
      payload.outcome = outcome
      if (duration) payload.duration_minutes = Number(duration)
      payload.occurred_at = toISO(when)
    }
    if (tab === "meeting") {
      payload.title = title
      payload.occurred_at = toISO(when)
      if (ends) payload.ends_at = toISO(ends)
      payload.location = location
    }
    if (tab === "task") {
      payload.title = title
      if (due) payload.due_at = toISO(due)
      if (priority) payload.priority = priority
      if (assignee) payload.assignee_id = assignee
      if (reminder) payload.reminder_at = toISO(reminder)
    }
    try {
      await log.mutateAsync(payload)
      reset()
    } catch (err) {
      toast({ title: "Couldn't log it", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const ready = tab === "note" ? body.trim() !== "" : tab === "task" ? title.trim() !== "" : true
  const tabs: { value: ComposerKind; label: string; icon: typeof StickyNote }[] = [
    { value: "note", label: "Note", icon: MessageSquare },
    { value: "call", label: "Call", icon: Phone },
    { value: "meeting", label: "Meeting", icon: CalendarDays },
    { value: "task", label: "Task", icon: CheckSquare },
  ]

  return (
    <Card>
      <CardContent className="pt-card">
        <Tabs value={tab} onValueChange={(v) => setTab(v as ComposerKind)} className="space-y-4">
          <TabsList className="grid w-full grid-cols-4">
            {tabs.map((t) => (
              <TabsTrigger key={t.value} value={t.value} className="gap-1.5 px-2">
                <t.icon className="hidden h-3.5 w-3.5 sm:block" /> {t.label}
              </TabsTrigger>
            ))}
          </TabsList>

          {/* One panel for every kind: the fields below are shared, so
              switching kinds keeps what's been typed. */}
          <TabsContent value={tab} className="mt-0 space-y-4">
            {(tab === "meeting" || tab === "task") && (
              <Input placeholder={tab === "task" ? "What needs doing?" : "Meeting title"} value={title} onChange={(e) => setTitle(e.target.value)} />
            )}

            {tab === "call" && (
              <div className="grid gap-3 sm:grid-cols-4">
                <Select value={direction} onValueChange={setDirection}>
                  <SelectTrigger className="h-9">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="outbound">Outbound</SelectItem>
                    <SelectItem value="inbound">Inbound</SelectItem>
                  </SelectContent>
                </Select>
                <Select value={outcome} onValueChange={setOutcome}>
                  <SelectTrigger className="h-9">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {["Connected", "Left voicemail", "No answer", "Busy", "Wrong number"].map((o) => (
                      <SelectItem key={o} value={o}>
                        {o}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Input className="h-9" inputMode="numeric" placeholder="Minutes" value={duration} onChange={(e) => setDuration(e.target.value.replace(/\D/g, ""))} />
                <Input className="h-9" type="datetime-local" value={when} onChange={(e) => setWhen(e.target.value)} />
              </div>
            )}

            {tab === "meeting" && (
              <div className="grid gap-3 sm:grid-cols-3">
                <div className="space-y-1">
                  <Label className="text-xs text-muted-foreground">Starts</Label>
                  <Input className="h-9" type="datetime-local" value={when} onChange={(e) => setWhen(e.target.value)} />
                </div>
                <div className="space-y-1">
                  <Label className="text-xs text-muted-foreground">Ends</Label>
                  <Input className="h-9" type="datetime-local" value={ends} onChange={(e) => setEnds(e.target.value)} />
                </div>
                <div className="space-y-1">
                  <Label className="text-xs text-muted-foreground">Where</Label>
                  <Input className="h-9" value={location} onChange={(e) => setLocation(e.target.value)} />
                </div>
              </div>
            )}

            {tab === "task" && (
              <div className="grid gap-3 sm:grid-cols-4">
                <div className="space-y-1">
                  <Label className="text-xs text-muted-foreground">Due</Label>
                  <Input className="h-9" type="datetime-local" value={due} onChange={(e) => setDue(e.target.value)} />
                </div>
                <div className="space-y-1">
                  <Label className="text-xs text-muted-foreground">For</Label>
                  <Select value={assignee || "__me"} onValueChange={(v) => setAssignee(v === "__me" ? "" : v)}>
                    <SelectTrigger className="h-9">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__me">Me</SelectItem>
                      {(meta?.people ?? [])
                        .filter((p) => p.id !== meta?.me.id)
                        .map((p) => (
                          <SelectItem key={p.id} value={p.id}>
                            {p.name}
                          </SelectItem>
                        ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1">
                  <Label className="text-xs text-muted-foreground">Priority</Label>
                  <Select value={priority || "__none"} onValueChange={(v) => setPriority(v === "__none" ? "" : v)}>
                    <SelectTrigger className="h-9">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__none">None</SelectItem>
                      <SelectItem value="low">Low</SelectItem>
                      <SelectItem value="medium">Medium</SelectItem>
                      <SelectItem value="high">High</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1">
                  <Label className="text-xs text-muted-foreground">Remind</Label>
                  <Input className="h-9" type="datetime-local" value={reminder} onChange={(e) => setReminder(e.target.value)} />
                </div>
              </div>
            )}

            <MentionTextarea
              value={body}
              onChange={setBody}
              people={(meta?.people ?? []).filter((p) => p.id !== meta?.me.id)}
              onMention={(p) => setMentioned((m) => (m.some((x) => x.id === p.id) ? m : [...m, p]))}
              placeholder={tab === "note" ? "Write a note. Type @ to mention someone." : "Notes (optional)"}
              rows={tab === "note" ? 3 : 2}
            />

            {related.length > 0 && (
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

            <div className="flex justify-end">
              <Button size="sm" onClick={() => void submit()} disabled={!ready || log.isPending}>
                {log.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                {tab === "note" ? "Add note" : tab === "task" ? "Add task" : `Log ${tab}`}
              </Button>
            </div>
          </TabsContent>
        </Tabs>
      </CardContent>
    </Card>
  )
}
