"use client"

import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from "react"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { AlarmClock, AlertTriangle, CalendarClock, CheckSquare, Ellipsis, Pencil, RotateCw, Trash2, TriangleAlert } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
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
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { CrmEmpty, CrmNoAccess } from "@/components/crm/crm-shell"
import { PersonChip, RecordLink, crmErrorMessage } from "@/components/crm/parts"
import { useToast } from "@/hooks/use-toast"
import {
  formatDate,
  plainMentions,
  timeAgo,
  useCrmMeta,
  useCrmTasks,
  useCrmWrite,
  type CrmActivity,
  type CrmPerson,
  type CrmTaskParams,
} from "@/lib/crm/api"
import { CrmError } from "@/lib/crm/client"
import { cn } from "@/lib/utils"

// ── Due dates ────────────────────────────────────────────────────────────────

// The server buckets tasks by the calendar day in Pacific time, so the page
// groups by the same clock; otherwise a filter and its group could disagree
// for someone in another time zone.
const PACIFIC = "America/Los_Angeles"
const pacificDay = new Intl.DateTimeFormat("en-US", { timeZone: PACIFIC, year: "numeric", month: "numeric", day: "numeric" })

/** Days since the epoch for a moment's Pacific calendar day, so days subtract cleanly. */
function pacificDayNumber(date: Date) {
  const parts = Object.fromEntries(pacificDay.formatToParts(date).map((p) => [p.type, p.value]))
  return Date.UTC(Number(parts.year), Number(parts.month) - 1, Number(parts.day)) / 86_400_000
}

function daysFromToday(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return null
  return pacificDayNumber(date) - pacificDayNumber(new Date())
}

export type DueBucket = "overdue" | "today" | "week" | "later" | "none"

export function dueBucket(dueAt: string | undefined): DueBucket {
  const diff = dueAt ? daysFromToday(dueAt) : null
  if (diff === null) return "none"
  if (diff < 0) return "overdue"
  if (diff === 0) return "today"
  if (diff <= 7) return "week"
  return "later"
}

/** "Today, 3:00 PM", "Fri", "Dec 4", without a time when it was set to a date alone. */
function dueText(dueAt: string) {
  const date = new Date(dueAt)
  const diff = daysFromToday(dueAt)
  if (diff === null) return formatDate(dueAt)
  const day =
    diff === 0
      ? "Today"
      : diff === 1
        ? "Tomorrow"
        : diff === -1
          ? "Yesterday"
          : Math.abs(diff) < 7
            ? date.toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric" })
            : date.getFullYear() === new Date().getFullYear()
              ? date.toLocaleDateString(undefined, { month: "short", day: "numeric" })
              : formatDate(dueAt)
  // Midnight is how a date-only due is stored; showing "12:00 AM" would read as a deadline.
  const dateOnly = date.getHours() === 0 && date.getMinutes() === 0
  return dateOnly ? day : `${day}, ${date.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" })}`
}

export function TaskDue({ task, done }: { task: CrmActivity; done: boolean }) {
  if (done && task.done_at) {
    return <span className="whitespace-nowrap">Done {timeAgo(task.done_at)}</span>
  }
  if (!task.due_at) return null
  const overdue = dueBucket(task.due_at) === "overdue"
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 whitespace-nowrap",
        overdue && !done && "font-medium text-red-600 dark:text-red-400",
      )}
    >
      <CalendarClock className="h-3.5 w-3.5 shrink-0" />
      {overdue && !done ? "Overdue · " : ""}
      {dueText(task.due_at)}
    </span>
  )
}

export function PriorityBadge({ priority }: { priority?: string }) {
  if (priority === "high") return <Badge variant="destructive">High</Badge>
  if (priority === "medium") return <Badge variant="warning">Medium</Badge>
  if (priority === "low") return <Badge variant="secondary">Low</Badge>
  return null
}

// ── Marking done ─────────────────────────────────────────────────────────────

/**
 * Ticks a task done or not done at once, before the server answers, and
 * puts it back if the server says no. `dataUpdatedAt` is the list's own
 * query, so fresh data takes over from the guesses once it arrives.
 */
export function useTaskDone(dataUpdatedAt: number) {
  const { toast } = useToast()
  const write = useCrmWrite<{ id: number; done: boolean }>((crm, { id, done }) => crm.patch(`/crm/activities/${id}`, { done }))
  const [overrides, setOverrides] = useState<Record<number, boolean>>({})
  const pending = useRef(new Set<number>())

  useEffect(() => {
    setOverrides((current) => {
      const kept: Record<number, boolean> = {}
      for (const [id, done] of Object.entries(current)) {
        if (pending.current.has(Number(id))) kept[Number(id)] = done
      }
      return kept
    })
  }, [dataUpdatedAt])

  const { mutateAsync } = write
  const setDone = useCallback(
    async (task: CrmActivity, done: boolean) => {
      pending.current.add(task.id)
      setOverrides((current) => ({ ...current, [task.id]: done }))
      try {
        await mutateAsync({ id: task.id, done })
      } catch (err) {
        setOverrides((current) => {
          const next = { ...current }
          delete next[task.id]
          return next
        })
        toast({ title: "Couldn't update the task", description: crmErrorMessage(err), variant: "destructive" })
      } finally {
        pending.current.delete(task.id)
      }
    },
    [mutateAsync, toast],
  )

  const isDone = useCallback((task: CrmActivity) => overrides[task.id] ?? Boolean(task.done_at), [overrides])
  return { isDone, setDone }
}

// ── A task row ───────────────────────────────────────────────────────────────

export function TaskRow({
  task,
  done,
  onDone,
  me,
  people,
  compact,
  showAssignee = true,
}: {
  task: CrmActivity
  done: boolean
  onDone: (task: CrmActivity, done: boolean) => void
  me?: CrmPerson
  people?: CrmPerson[]
  /** The dashboard's short form: no body, no menu. */
  compact?: boolean
  showAssignee?: boolean
}) {
  const [editing, setEditing] = useState(false)
  const [deleting, setDeleting] = useState(false)
  // The server lets the assignee tick a task off even without edit on it.
  const canToggle = task.can_edit || (!!me && task.assignee?.id === me.id)
  const body = compact ? "" : plainMentions(task.body ?? "").trim()
  const fromSomeoneElse = !!me && !!task.author && task.author.id !== me.id && task.assignee?.id === me.id

  return (
    <li className={cn("flex gap-3", compact ? "py-2.5" : "px-card py-3")}>
      <div className="flex h-6 shrink-0 items-center">
        <Checkbox
          checked={done}
          disabled={!canToggle}
          onCheckedChange={(checked) => onDone(task, checked === true)}
          aria-label={done ? `Mark "${task.title}" not done` : `Mark "${task.title}" done`}
          title={canToggle ? undefined : "Only its assignee or someone who can edit it can tick this off"}
        />
      </div>
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span
            className={cn("min-w-0 break-words font-medium leading-6", done && "text-muted-foreground line-through")}
          >
            {task.title}
          </span>
          {!done && <PriorityBadge priority={task.priority} />}
        </div>
        {body && <p className="line-clamp-2 whitespace-pre-line break-words text-sm text-muted-foreground">{body}</p>}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <TaskDue task={task} done={done} />
          {task.reminder_at && !done && !compact && (
            <span className="inline-flex items-center gap-1 whitespace-nowrap" title="Reminder">
              <AlarmClock className="h-3.5 w-3.5" />
              {dueText(task.reminder_at)}
            </span>
          )}
          {task.records.map((record) => (
            // RecordLink sets its own colour, dark mode included; these keep it quiet in the meta line.
            <RecordLink
              key={`${record.kind}:${record.id}`}
              record={record}
              className="max-w-[16rem] font-normal text-muted-foreground hover:text-foreground dark:text-muted-foreground dark:hover:text-foreground"
            />
          ))}
          {showAssignee &&
            (task.assignee ? (
              <span className="inline-flex min-w-0 items-center gap-1">
                <span className="sr-only">Assigned to</span>
                <PersonChip name={me && task.assignee.id === me.id ? "You" : task.assignee.name} />
              </span>
            ) : (
              <span>Unassigned</span>
            ))}
          {fromSomeoneElse && !compact && <span className="whitespace-nowrap">from {task.author!.name}</span>}
        </div>
      </div>
      {!compact && task.can_edit && (
        <>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" className="-mr-2 h-8 w-8 shrink-0 text-muted-foreground" aria-label={`Options for "${task.title}"`}>
                <Ellipsis className="h-4 w-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-40">
              <DropdownMenuItem onSelect={() => setEditing(true)}>
                <Pencil /> Edit
              </DropdownMenuItem>
              <DropdownMenuItem destructive onSelect={() => setDeleting(true)}>
                <Trash2 /> Delete
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
          <TaskEditDialog task={task} people={people} open={editing} onOpenChange={setEditing} />
          <TaskDeleteDialog task={task} open={deleting} onOpenChange={setDeleting} />
        </>
      )}
    </li>
  )
}

// ── Editing ──────────────────────────────────────────────────────────────────

function pad(n: number) {
  return String(n).padStart(2, "0")
}

/** A stored time as the browser-local date and time inputs show it. */
function toInputs(value?: string): { date: string; time: string } {
  if (!value) return { date: "", time: "" }
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return { date: "", time: "" }
  const date = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
  const time = d.getHours() === 0 && d.getMinutes() === 0 ? "" : `${pad(d.getHours())}:${pad(d.getMinutes())}`
  return { date, time }
}

function fromInputs(date: string, time: string, fallbackTime: string) {
  const d = new Date(`${date}T${time || fallbackTime}`)
  return Number.isNaN(d.getTime()) ? null : d.toISOString()
}

const MENTION = /@\[([^\]]+)\]\(user:[^)]+\)/g

/**
 * The editor shows mentions as plain "@Name", so put the original mention
 * tokens back wherever those names survive the edit; otherwise saving a typo
 * fix would quietly drop everyone the task mentions.
 */
function restoreMentions(text: string, original: string) {
  const tokens = new Map<string, string>()
  original.replace(MENTION, (whole, name: string) => {
    tokens.set(name, whole)
    return whole
  })
  let out = text
  for (const [name, token] of [...tokens].sort((a, b) => b[0].length - a[0].length)) {
    const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
    out = out.replace(new RegExp(`@${escaped}(?![\\p{L}\\p{N}_])`, "gu"), token)
  }
  return out
}

const NONE = "__none"

/** Edits a task's title, details, due date, priority, assignee and reminder. */
export function TaskEditDialog({
  task,
  people,
  open,
  onOpenChange,
}: {
  task: CrmActivity
  people?: CrmPerson[]
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto">
        {open && <TaskEditForm task={task} people={people ?? []} onClose={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  )
}

function TaskEditForm({ task, people, onClose }: { task: CrmActivity; people: CrmPerson[]; onClose: () => void }) {
  const { toast } = useToast()
  const save = useCrmWrite<Record<string, unknown>>((crm, patch) => crm.patch(`/crm/activities/${task.id}`, patch))

  const originalBody = plainMentions(task.body ?? "")
  const originalDue = toInputs(task.due_at)
  const originalReminder = toInputs(task.reminder_at)

  const [title, setTitle] = useState(task.title)
  const [body, setBody] = useState(originalBody)
  const [dueDate, setDueDate] = useState(originalDue.date)
  const [dueTime, setDueTime] = useState(originalDue.time)
  const [priority, setPriority] = useState(task.priority || NONE)
  const [assignee, setAssignee] = useState(task.assignee?.id ?? NONE)
  const [reminderDate, setReminderDate] = useState(originalReminder.date)
  const [reminderTime, setReminderTime] = useState(originalReminder.time)
  const [error, setError] = useState("")

  // The current assignee stays pickable even if they've since lost CRM access.
  const choices = useMemo(() => {
    const list = [...people]
    if (task.assignee && !list.some((p) => p.id === task.assignee!.id)) list.unshift(task.assignee)
    return list
  }, [people, task.assignee])

  // The API leaves a time alone when it's sent empty, so a set date can be moved but not removed.
  const dueCleared = !dueDate && !!originalDue.date
  const reminderCleared = !reminderDate && !!originalReminder.date

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setError("")
    const cleanTitle = title.trim()
    if (!cleanTitle) {
      setError("A task needs a title.")
      return
    }
    const patch: Record<string, unknown> = {}
    if (cleanTitle !== task.title) patch.title = cleanTitle
    if (body !== originalBody) patch.body = restoreMentions(body, task.body ?? "")
    if (dueDate && (dueDate !== originalDue.date || dueTime !== originalDue.time)) {
      patch.due_at = fromInputs(dueDate, dueTime, "00:00")
    }
    if (reminderDate && (reminderDate !== originalReminder.date || reminderTime !== originalReminder.time)) {
      patch.reminder_at = fromInputs(reminderDate, reminderTime, "09:00")
    }
    if (dueCleared) patch.clear_due = true
    if (reminderCleared) patch.clear_reminder = true
    const nextPriority = priority === NONE ? "" : priority
    if (nextPriority !== (task.priority || "")) patch.priority = nextPriority
    const nextAssignee = assignee === NONE ? "" : assignee
    if (nextAssignee !== (task.assignee?.id ?? "")) patch.assignee_id = nextAssignee

    if (Object.keys(patch).length === 0) {
      onClose()
      return
    }
    try {
      await save.mutateAsync(patch)
      toast({ title: "Task saved" })
      onClose()
    } catch (err) {
      setError(crmErrorMessage(err))
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      <DialogHeader>
        <DialogTitle>Edit task</DialogTitle>
        <DialogDescription className="sr-only">Change the task&apos;s details.</DialogDescription>
      </DialogHeader>

      <div className="space-y-1.5">
        <Label htmlFor="task-title">Title</Label>
        <Input id="task-title" value={title} onChange={(e) => setTitle(e.target.value)} maxLength={300} required />
      </div>

      <div className="space-y-1.5">
        <Label htmlFor="task-body">Details</Label>
        <Textarea id="task-body" value={body} onChange={(e) => setBody(e.target.value)} rows={4} />
      </div>

      <fieldset className="space-y-1.5">
        <legend className="text-sm font-medium leading-none">Due</legend>
        <div className="grid grid-cols-[minmax(0,3fr)_minmax(0,2fr)] gap-2 pt-1.5">
          <Input type="date" aria-label="Due date" value={dueDate} onChange={(e) => setDueDate(e.target.value)} />
          <Input type="time" aria-label="Due time" value={dueTime} onChange={(e) => setDueTime(e.target.value)} disabled={!dueDate} />
        </div>
        {dueCleared ? (
          <p className="text-xs text-muted-foreground">The due date will be removed.</p>
        ) : (
          <p className="text-xs text-muted-foreground">Leave the time empty for a whole day.</p>
        )}
      </fieldset>

      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-1.5">
          <Label>Priority</Label>
          <Select value={priority} onValueChange={setPriority}>
            <SelectTrigger aria-label="Priority">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={NONE}>None</SelectItem>
              <SelectItem value="low">Low</SelectItem>
              <SelectItem value="medium">Medium</SelectItem>
              <SelectItem value="high">High</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-1.5">
          <Label>Assignee</Label>
          <Select value={assignee} onValueChange={setAssignee}>
            <SelectTrigger aria-label="Assignee">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={NONE}>Unassigned</SelectItem>
              {choices.map((p) => (
                <SelectItem key={p.id} value={p.id}>
                  {p.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>

      <fieldset className="space-y-1.5">
        <legend className="text-sm font-medium leading-none">Reminder</legend>
        <div className="grid grid-cols-[minmax(0,3fr)_minmax(0,2fr)] gap-2 pt-1.5">
          <Input type="date" aria-label="Reminder date" value={reminderDate} onChange={(e) => setReminderDate(e.target.value)} />
          <Input
            type="time"
            aria-label="Reminder time"
            value={reminderTime}
            onChange={(e) => setReminderTime(e.target.value)}
            disabled={!reminderDate}
          />
        </div>
        {reminderCleared ? (
          <p className="text-xs text-muted-foreground">The reminder will be removed.</p>
        ) : (
          <p className="text-xs text-muted-foreground">The assignee is notified then. Without a time, 9:00 AM.</p>
        )}
      </fieldset>

      {error && (
        <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
          <AlertTriangle className="h-4 w-4 flex-shrink-0" />
          <span>{error}</span>
        </div>
      )}

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose} disabled={save.isPending}>
          Cancel
        </Button>
        <Button type="submit" disabled={save.isPending}>
          {save.isPending ? "Saving…" : "Save"}
        </Button>
      </DialogFooter>
    </form>
  )
}

function TaskDeleteDialog({ task, open, onOpenChange }: { task: CrmActivity; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { toast } = useToast()
  const remove = useCrmWrite<number>((crm, id) => crm.del(`/crm/activities/${id}`))
  const confirm = async () => {
    try {
      await remove.mutateAsync(task.id)
      toast({ title: "Task deleted" })
      onOpenChange(false)
    } catch (err) {
      toast({ title: "Couldn't delete the task", description: crmErrorMessage(err), variant: "destructive" })
    }
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>Delete this task?</DialogTitle>
          <DialogDescription>
            &ldquo;{task.title}&rdquo; will be removed from {task.records.length === 1 ? "the record" : "every record"} it&apos;s on.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={remove.isPending}>
            Cancel
          </Button>
          <Button variant="destructive" onClick={() => void confirm()} disabled={remove.isPending}>
            {remove.isPending ? "Deleting…" : "Delete"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// ── The page ─────────────────────────────────────────────────────────────────

type Scope = NonNullable<CrmTaskParams["scope"]>
type Status = "open" | "done"
type Due = Exclude<NonNullable<CrmTaskParams["due"]>, "">

const SCOPES: { value: Scope; label: string; short: string }[] = [
  { value: "mine", label: "Assigned to me", short: "To me" },
  { value: "created", label: "Assigned by me", short: "By me" },
  { value: "all", label: "All I can see", short: "All" },
]

const DUE_FILTERS: { value: Due; label: string }[] = [
  { value: "overdue", label: "Overdue" },
  { value: "today", label: "Today" },
  { value: "week", label: "This week" },
  { value: "later", label: "Later" },
  { value: "none", label: "No date" },
]

const GROUPS: { value: DueBucket; label: string }[] = [
  { value: "overdue", label: "Overdue" },
  { value: "today", label: "Today" },
  { value: "week", label: "This week" },
  { value: "later", label: "Later" },
  { value: "none", label: "No due date" },
]

function pick<T extends string>(value: string | null, allowed: readonly T[], fallback: T): T {
  return allowed.includes(value as T) ? (value as T) : fallback
}

export function CrmTasksPage() {
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()

  // Filters live in the URL so the dashboard can link straight to "overdue"
  // and a refresh keeps the view.
  const scope = pick(searchParams.get("scope"), ["mine", "created", "all"] as const, "mine")
  const status = pick(searchParams.get("status"), ["open", "done"] as const, "open")
  const dueParam = searchParams.get("due")
  const due: Due | "" = DUE_FILTERS.some((d) => d.value === dueParam) ? (dueParam as Due) : ""

  const setFilter = (name: "scope" | "status" | "due", value: string, fallback: string) => {
    const next = new URLSearchParams(searchParams.toString())
    if (!value || value === fallback) next.delete(name)
    else next.set(name, value)
    const query = next.toString()
    router.replace(query ? `${pathname}?${query}` : pathname, { scroll: false })
  }

  const meta = useCrmMeta()
  const tasks = useCrmTasks({ scope, status, due })
  const { isDone, setDone } = useTaskDone(tasks.dataUpdatedAt)
  const me = meta.data?.me
  const items = tasks.data?.items

  const groups = useMemo(() => {
    if (!items || status !== "open") return null
    const byBucket = new Map<DueBucket, CrmActivity[]>()
    for (const task of items) {
      const bucket = dueBucket(task.due_at)
      byBucket.set(bucket, [...(byBucket.get(bucket) ?? []), task])
    }
    return GROUPS.map((g) => ({ ...g, tasks: byBucket.get(g.value) ?? [] })).filter((g) => g.tasks.length > 0)
  }, [items, status])

  const row = (task: CrmActivity) => (
    <TaskRow
      key={task.id}
      task={task}
      done={isDone(task)}
      onDone={(t, d) => void setDone(t, d)}
      me={me}
      people={meta.data?.people}
      showAssignee={scope !== "mine"}
    />
  )

  return (
    <div className="space-y-6">
      <div className="space-y-4">
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <Tabs value={scope} onValueChange={(v) => setFilter("scope", v, "mine")}>
            <TabsList className="w-full sm:w-auto">
              {SCOPES.map((s) => (
                <TabsTrigger key={s.value} value={s.value} className="flex-1 sm:flex-none">
                  <span className="sm:hidden">{s.short}</span>
                  <span className="hidden sm:inline">{s.label}</span>
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
          <Tabs value={status} onValueChange={(v) => setFilter("status", v, "open")}>
            <TabsList className="w-full sm:w-auto">
              <TabsTrigger value="open" className="flex-1 sm:flex-none">
                Open
              </TabsTrigger>
              <TabsTrigger value="done" className="flex-1 sm:flex-none">
                Done
              </TabsTrigger>
            </TabsList>
          </Tabs>
        </div>

        <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Filter by due date">
          {DUE_FILTERS.map((d) => {
            const active = due === d.value
            return (
              <Button
                key={d.value}
                type="button"
                size="sm"
                variant={active ? "default" : "outline"}
                aria-pressed={active}
                onClick={() => setFilter("due", active ? "" : d.value, "")}
              >
                {d.label}
              </Button>
            )
          })}
          {items && !tasks.isPlaceholderData && (
            <span className="ml-auto text-sm text-muted-foreground">
              {items.length === 1 ? "1 task" : `${items.length.toLocaleString()} tasks`}
            </span>
          )}
        </div>
      </div>

      {tasks.isPending ? (
        <TaskListSkeleton />
      ) : tasks.isError ? (
        tasks.error instanceof CrmError && tasks.error.status === 403 ? (
          <CrmNoAccess what="tasks" />
        ) : (
          <CrmEmpty
            icon={TriangleAlert}
            title="Tasks couldn't load"
            body={crmErrorMessage(tasks.error)}
            action={
              <Button variant="outline" onClick={() => void tasks.refetch()}>
                <RotateCw className="mr-2 h-4 w-4" /> Try again
              </Button>
            }
          />
        )
      ) : !items || items.length === 0 ? (
        <TasksEmpty
          scope={scope}
          status={status}
          filtered={!!due}
          onClear={() => setFilter("due", "", "")}
        />
      ) : (
        <div className={cn("space-y-6 transition-opacity", tasks.isPlaceholderData && "opacity-60")}>
          {groups ? (
            groups.map((group) => (
              <section key={group.value} aria-labelledby={`tasks-${group.value}`}>
                <Card className="overflow-hidden">
                  <CardHeader>
                    <CardTitle
                      id={`tasks-${group.value}`}
                      role="heading"
                      aria-level={2}
                      className={cn(
                        "flex items-center gap-2 text-lg",
                        group.value === "overdue" && "text-red-600 dark:text-red-400",
                      )}
                    >
                      {group.label}
                      <Badge variant="secondary">{group.tasks.length}</Badge>
                    </CardTitle>
                  </CardHeader>
                  {/* The rows run edge to edge, straight under the header's rule. */}
                  <CardContent className="p-0 [[data-card-header]+&]:pt-0">
                    <ul className="divide-y divide-border/70">{group.tasks.map(row)}</ul>
                  </CardContent>
                </Card>
              </section>
            ))
          ) : (
            <Card className="overflow-hidden">
              <CardContent className="p-0">
                <ul className="divide-y divide-border/70">{items.map(row)}</ul>
              </CardContent>
            </Card>
          )}
        </div>
      )}
    </div>
  )
}

function TasksEmpty({ scope, status, filtered, onClear }: { scope: Scope; status: Status; filtered: boolean; onClear: () => void }) {
  if (filtered) {
    return (
      <CrmEmpty
        icon={CheckSquare}
        title="No tasks match"
        body="Nothing here for that due date."
        action={
          <Button variant="outline" onClick={onClear}>
            Clear the date filter
          </Button>
        }
      />
    )
  }
  if (status === "done") {
    return <CrmEmpty icon={CheckSquare} title="No finished tasks yet" body="Tasks show here once they're ticked off." />
  }
  const body =
    scope === "mine"
      ? "Tasks assigned to you show here. Add one from a contact, organization or deal."
      : scope === "created"
        ? "Tasks you give other people show here until they're done."
        : "Open tasks on records you can see show here."
  return <CrmEmpty icon={CheckSquare} title={scope === "mine" ? "Nothing on your list" : "No open tasks"} body={body} />
}

function TaskListSkeleton() {
  return (
    <Card className="overflow-hidden" aria-busy="true" aria-label="Loading tasks">
      <CardContent className="p-0">
        <ul className="divide-y divide-border/70">
          {[0, 1, 2, 3, 4].map((i) => (
            <li key={i} className="flex gap-3 px-card py-3">
              <Skeleton className="mt-1 h-4 w-4 shrink-0 rounded-[4px]" />
              <div className="flex-1 space-y-2">
                <Skeleton className={cn("h-4", i % 2 ? "w-2/3" : "w-1/2")} />
                <Skeleton className="h-3 w-1/3" />
              </div>
            </li>
          ))}
        </ul>
      </CardContent>
    </Card>
  )
}
