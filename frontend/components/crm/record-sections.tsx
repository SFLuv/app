"use client"

import { useMemo, useState, type ReactNode } from "react"
import {
  AlertTriangle,
  CalendarDays,
  CheckSquare,
  ChevronRight,
  Link as LinkIcon,
  Loader2,
  Mail,
  Plus,
  Search,
  StickyNote,
} from "lucide-react"

import { badgeVariants } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { useToast } from "@/hooks/use-toast"
import { CrmPageActions, useCrmCan } from "@/components/crm/crm-shell"
import { MentionTextarea, toISO, toTokens } from "@/components/crm/activity-fields"
import { formatAddress, useMailLink } from "@/components/crm/inbox-shared"
import { ComposeMailDialog, recordAddresses } from "@/components/crm/mail-compose"
import { MailThreadCard } from "@/components/crm/mail-thread-card"
import { MeetingDialog, meetingWhen, type MeetingRecord } from "@/components/crm/meeting-dialog"
import { crmErrorMessage } from "@/components/crm/parts"
import { useDebounced } from "@/components/crm/record-picker"
import { TaskRow, useTaskDone } from "@/components/crm/tasks-page"
import { ActivityCard } from "@/components/crm/timeline"
import {
  formatDate,
  kindLabel,
  LEVEL,
  timeAgo,
  useCrmMeta,
  useCrmRecordActivities,
  useCrmRecordMail,
  useCrmRecordSummary,
  useCrmWrite,
  type CrmActivity,
  type CrmPerson,
  type CrmRecordDetail,
  type CrmRecordRef,
} from "@/lib/crm/api"
import { useCrmMailThreads } from "@/lib/crm/mail"
import { cn } from "@/lib/utils"

/**
 * A record's sections: its emails, meetings, tasks and notes each in their
 * own tab beside the timeline, and the "+" in the top bar that adds to them.
 */

export type AddKind = "note" | "meeting" | "task" | "email" | "thread"
export type SectionTab = "overview" | "emails" | "meetings" | "tasks" | "notes" | "timeline"

/** Section and record context the record page hands each section. */
export interface SectionProps {
  record: CrmRecordDetail
  meetingRecord: MeetingRecord
  onAdd: (kind: AddKind) => void
  onTab?: (tab: SectionTab) => void
}

// ── Adding ───────────────────────────────────────────────────────────────────

/** The "+" in the CRM's top bar: what can be added to this record. */
export function RecordAddMenu({ record, onAdd }: { record: CrmRecordDetail; onAdd: (kind: AddKind) => void }) {
  const can = useCrmCan()
  const canLog = can.edit && record.level >= LEVEL.comment
  const canLink = can.mail && record.level >= LEVEL.edit
  if (!canLog && !can.mail) return null
  return (
    <CrmPageActions>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button size="icon" aria-label={`Add to this ${kindLabel(record.kind).toLowerCase()}`} title="Add">
            <Plus className="h-4 w-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-52">
          {canLog && (
            <>
              <DropdownMenuItem onSelect={() => onAdd("note")}>
                <StickyNote /> Note
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => onAdd("meeting")}>
                <CalendarDays /> Meeting or call
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => onAdd("task")}>
                <CheckSquare /> Task
              </DropdownMenuItem>
            </>
          )}
          {can.mail && (
            <>
              {canLog && <DropdownMenuSeparator />}
              <DropdownMenuItem onSelect={() => onAdd("email")}>
                <Mail /> Email
              </DropdownMenuItem>
              {canLink && (
                <DropdownMenuItem onSelect={() => onAdd("thread")}>
                  <LinkIcon /> Link an email thread
                </DropdownMenuItem>
              )}
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
    </CrmPageActions>
  )
}

/** Whichever add dialog is open. */
export function RecordAddDialogs({
  adding,
  onClose,
  record,
  meetingRecord,
  related,
}: {
  adding: AddKind | null
  onClose: () => void
  record: CrmRecordDetail
  meetingRecord: MeetingRecord
  related: CrmRecordRef[]
}) {
  const close = (open: boolean) => !open && onClose()
  const links = record.level >= LEVEL.edit ? [{ kind: record.kind, id: record.id, title: record.title }] : []
  const to = useMemo(() => {
    const all = recordAddresses(record)
    // A contact is written to; an organization or deal starts blank, with its people a click away in the To field.
    return record.kind === "contact" ? all.slice(0, 1).map(formatAddress) : []
  }, [record])
  return (
    <>
      <NoteDialog open={adding === "note"} onOpenChange={close} record={record} related={related} />
      <MeetingDialog open={adding === "meeting"} onOpenChange={close} record={meetingRecord} related={related} />
      <TaskDialog open={adding === "task"} onOpenChange={close} record={record} related={related} />
      <ComposeMailDialog open={adding === "email"} onOpenChange={close} initial={{ to, links }} record={record} />
      <LinkThreadDialog open={adding === "thread"} onOpenChange={close} record={record} />
    </>
  )
}

function AlsoOn({ related, value, onChange }: { related: CrmRecordRef[]; value: Set<string>; onChange: (next: Set<string>) => void }) {
  if (related.length === 0) return null
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      Also log on:
      {related.map((r) => {
        const key = `${r.kind}:${r.id}`
        const on = value.has(key)
        return (
          <button
            key={key}
            type="button"
            aria-pressed={on}
            onClick={() => {
              const next = new Set(value)
              if (on) next.delete(key)
              else next.add(key)
              onChange(next)
            }}
            className={cn(badgeVariants({ variant: on ? "default" : "outline" }), "font-medium", !on && "hover:bg-muted")}
          >
            {r.title}
          </button>
        )
      })}
    </div>
  )
}

function useLog(record: CrmRecordDetail) {
  return useCrmWrite((crm, payload: Record<string, unknown>) => crm.post(`/crm/records/${record.kind}/${record.id}/activities`, payload))
}

function pickRecords(related: CrmRecordRef[], alsoOn: Set<string>) {
  return related.filter((r) => alsoOn.has(`${r.kind}:${r.id}`)).map((r) => ({ kind: r.kind, id: r.id }))
}

function NoteDialog({ open, onOpenChange, record, related }: { open: boolean; onOpenChange: (open: boolean) => void; record: CrmRecordDetail; related: CrmRecordRef[] }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-1rem)] max-w-[calc(100vw-1rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <StickyNote className="h-5 w-5 text-muted-foreground" /> New note
          </DialogTitle>
          <DialogDescription>On {record.title}. Anyone it&apos;s shared with can read it.</DialogDescription>
        </DialogHeader>
        {open && <NoteForm record={record} related={related} onDone={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  )
}

function NoteForm({ record, related, onDone }: { record: CrmRecordDetail; related: CrmRecordRef[]; onDone: () => void }) {
  const meta = useCrmMeta().data
  const { toast } = useToast()
  const [body, setBody] = useState("")
  const [mentioned, setMentioned] = useState<CrmPerson[]>([])
  const [alsoOn, setAlsoOn] = useState<Set<string>>(new Set())
  const log = useLog(record)
  const submit = async () => {
    try {
      await log.mutateAsync({ kind: "note", body: toTokens(body, mentioned), records: pickRecords(related, alsoOn) })
      onDone()
    } catch (err) {
      toast({ title: "Couldn't add the note", description: crmErrorMessage(err), variant: "destructive" })
    }
  }
  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (body.trim()) void submit()
      }}
    >
      <MentionTextarea
        value={body}
        onChange={setBody}
        people={(meta?.people ?? []).filter((p) => p.id !== meta?.me.id)}
        onMention={(p) => setMentioned((m) => (m.some((x) => x.id === p.id) ? m : [...m, p]))}
        placeholder="Write a note. Type @ to mention someone."
        rows={5}
      />
      <AlsoOn related={related} value={alsoOn} onChange={setAlsoOn} />
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={!body.trim() || log.isPending}>
          {log.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          Add note
        </Button>
      </DialogFooter>
    </form>
  )
}

function TaskDialog({ open, onOpenChange, record, related }: { open: boolean; onOpenChange: (open: boolean) => void; record: CrmRecordDetail; related: CrmRecordRef[] }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-1rem)] max-w-[calc(100vw-1rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <CheckSquare className="h-5 w-5 text-muted-foreground" /> New task
          </DialogTitle>
          <DialogDescription>On {record.title}.</DialogDescription>
        </DialogHeader>
        {open && <TaskForm record={record} related={related} onDone={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  )
}

function TaskForm({ record, related, onDone }: { record: CrmRecordDetail; related: CrmRecordRef[]; onDone: () => void }) {
  const meta = useCrmMeta().data
  const { toast } = useToast()
  const [title, setTitle] = useState("")
  const [body, setBody] = useState("")
  const [mentioned, setMentioned] = useState<CrmPerson[]>([])
  const [due, setDue] = useState("")
  const [priority, setPriority] = useState("")
  const [assignee, setAssignee] = useState("")
  const [reminder, setReminder] = useState("")
  const [alsoOn, setAlsoOn] = useState<Set<string>>(new Set())
  const log = useLog(record)
  const submit = async () => {
    const payload: Record<string, unknown> = { kind: "task", title, body: toTokens(body, mentioned), records: pickRecords(related, alsoOn) }
    if (due) payload.due_at = toISO(due)
    if (priority) payload.priority = priority
    if (assignee) payload.assignee_id = assignee
    if (reminder) payload.reminder_at = toISO(reminder)
    try {
      await log.mutateAsync(payload)
      onDone()
    } catch (err) {
      toast({ title: "Couldn't add the task", description: crmErrorMessage(err), variant: "destructive" })
    }
  }
  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (title.trim()) void submit()
      }}
    >
      <Input autoFocus placeholder="What needs doing?" value={title} onChange={(e) => setTitle(e.target.value)} aria-label="Task" />
      <div className="grid gap-3 sm:grid-cols-2">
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
          <Label className="text-xs text-muted-foreground">Remind me</Label>
          <Input className="h-9" type="datetime-local" value={reminder} onChange={(e) => setReminder(e.target.value)} />
        </div>
      </div>
      <MentionTextarea
        value={body}
        onChange={setBody}
        people={(meta?.people ?? []).filter((p) => p.id !== meta?.me.id)}
        onMention={(p) => setMentioned((m) => (m.some((x) => x.id === p.id) ? m : [...m, p]))}
        placeholder="Details (optional)"
        rows={2}
      />
      <AlsoOn related={related} value={alsoOn} onChange={setAlsoOn} />
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={!title.trim() || log.isPending}>
          {log.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          Add task
        </Button>
      </DialogFooter>
    </form>
  )
}

/** Finds a thread in the person's mailboxes and links it to this record. */
function LinkThreadDialog({ open, onOpenChange, record }: { open: boolean; onOpenChange: (open: boolean) => void; record: CrmRecordDetail }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[calc(100dvh-1rem)] max-w-[calc(100vw-1rem)] flex-col sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <LinkIcon className="h-5 w-5 text-muted-foreground" /> Link an email thread
          </DialogTitle>
          <DialogDescription>
            A linked thread is kept on {record.title}, and everyone who can see it can read the thread and download its attachments.
          </DialogDescription>
        </DialogHeader>
        {open && <LinkThreadSearch record={record} />}
      </DialogContent>
    </Dialog>
  )
}

function LinkThreadSearch({ record }: { record: CrmRecordDetail }) {
  const { toast } = useToast()
  // Starts with mail to and from the record's people; anything else is a search away.
  const initial = useMemo(() => recordAddresses(record).slice(0, 6).map((a) => a.email).join(" OR "), [record])
  const [q, setQ] = useState(initial)
  const query = useDebounced(q.trim(), 350)
  const threads = useCrmMailThreads({ folder: "all", account: "all", q: query, filter: "" })
  const link = useMailLink()
  const [linking, setLinking] = useState<string | null>(null)
  const items = threads.data?.pages.flatMap((p) => p.items) ?? []
  const problems = threads.data?.pages[0]?.problems ?? []
  const isLinked = (linked: CrmRecordRef[]) => linked.some((r) => r.kind === record.kind && r.id === record.id)

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex h-9 items-center gap-2 rounded-lg border border-input bg-card/90 px-3 shadow-sm focus-within:border-primary/55 focus-within:ring-2 focus-within:ring-ring/35">
        <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
        <input
          autoFocus
          value={q}
          onChange={(e) => setQ(e.target.value)}
          aria-label="Search your mail"
          placeholder="Search your mail, as in Gmail"
          className="h-full min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
        />
        {threads.isFetching && <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-muted-foreground" />}
      </div>
      {problems.map((p) => (
        <p key={p.account_id} className="flex items-center gap-2 rounded-lg bg-yellow-50 p-2 text-xs text-yellow-800 dark:bg-yellow-900/20 dark:text-yellow-300">
          <AlertTriangle className="h-3.5 w-3.5 shrink-0" /> {p.email}: {p.problem}
        </p>
      ))}
      <div className="min-h-[12rem] flex-1 overflow-y-auto rounded-lg border">
        {threads.isPending ? (
          <div className="space-y-2 p-3">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-12 w-full" />
            ))}
          </div>
        ) : threads.isError ? (
          <p className="p-4 text-sm text-red-600">Your mail couldn&apos;t load: {crmErrorMessage(threads.error)}</p>
        ) : items.length === 0 ? (
          <p className="p-4 text-sm text-muted-foreground">No threads match.</p>
        ) : (
          <ul className="divide-y">
            {items.map((t) => {
              const done = isLinked(t.linked)
              const key = `${t.account_id}:${t.thread_id}`
              return (
                <li key={key} className="flex items-start gap-3 px-3 py-2.5">
                  <div className="min-w-0 flex-1">
                    <p className="flex items-baseline gap-2">
                      <span className={cn("truncate text-sm", t.unread && "font-semibold")}>{t.subject || "(no subject)"}</span>
                      <span className="shrink-0 text-xs text-muted-foreground">{timeAgo(t.date)}</span>
                    </p>
                    <p className="truncate text-xs text-muted-foreground">
                      {t.from}
                      {t.message_count > 1 ? ` (${t.message_count})` : ""} · {t.snippet}
                    </p>
                    {t.linked.length > 0 && (
                      <p className="mt-0.5 truncate text-[11px] text-muted-foreground">On {t.linked.map((r) => r.title).join(", ")}</p>
                    )}
                  </div>
                  <Button
                    type="button"
                    size="icon"
                    variant={done ? "secondary" : "outline"}
                    className="h-8 w-8 shrink-0"
                    disabled={done || linking === key}
                    aria-label={done ? "Linked already" : `Link "${t.subject || "(no subject)"}"`}
                    title={done ? "Linked already" : "Link to this record"}
                    onClick={() => {
                      setLinking(key)
                      void link
                        .mutateAsync({ accountId: t.account_id, threadId: t.thread_id, records: [{ kind: record.kind, id: record.id }] })
                        .then(() => toast({ title: "Thread linked", description: `It's on ${record.title} now.` }))
                        .catch((err) => toast({ title: "Couldn't link it", description: crmErrorMessage(err), variant: "destructive" }))
                        .finally(() => setLinking(null))
                    }}
                  >
                    {linking === key ? <Loader2 className="h-4 w-4 animate-spin" /> : done ? <CheckSquare className="h-4 w-4" /> : <LinkIcon className="h-4 w-4" />}
                  </Button>
                </li>
              )
            })}
          </ul>
        )}
        {threads.hasNextPage && (
          <div className="border-t p-2">
            <Button variant="ghost" size="sm" className="w-full" disabled={threads.isFetchingNextPage} onClick={() => void threads.fetchNextPage()}>
              {threads.isFetchingNextPage && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              More
            </Button>
          </div>
        )}
      </div>
    </div>
  )
}

// ── Sections ─────────────────────────────────────────────────────────────────

function SectionCard({ title, icon: Icon, count, action, children }: { title: string; icon: typeof Mail; count?: number; action?: ReactNode; children: ReactNode }) {
  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0">
        <CardTitle className="flex min-w-0 items-center gap-2 text-lg">
          <Icon className="h-5 w-5 shrink-0 text-muted-foreground" />
          <span className="truncate">{title}</span>
          {count !== undefined && <span className="text-sm font-normal text-muted-foreground">{count}</span>}
        </CardTitle>
        {action}
      </CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  )
}

function SectionError({ what, error }: { what: string; error: unknown }) {
  return (
    <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
      <AlertTriangle className="h-4 w-4 flex-shrink-0" />
      <span>
        {what} couldn&apos;t load: {crmErrorMessage(error)}
      </span>
    </div>
  )
}

function ListSkeleton({ rows = 3 }: { rows?: number }) {
  return (
    <div className="space-y-3">
      {Array.from({ length: rows }).map((_, i) => (
        <Skeleton key={i} className="h-14 w-full" />
      ))}
    </div>
  )
}

function AddButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <Button variant="ghost" size="icon" className="h-8 w-8" aria-label={label} title={label} onClick={onClick}>
      <Plus className="h-4 w-4" />
    </Button>
  )
}

function Empty({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-muted-foreground">
      <p>{children}</p>
      {action}
    </div>
  )
}

/** Linked email threads, newest first. */
export function EmailsSection({ record, onAdd }: SectionProps) {
  const can = useCrmCan()
  const mail = useCrmRecordMail(record.kind, record.id)
  const threads = mail.data?.pages.flatMap((p) => p.items) ?? []
  const canLink = can.mail && record.level >= LEVEL.edit
  return (
    <SectionCard title="Emails" icon={Mail} count={mail.isSuccess ? threads.length : undefined} action={canLink ? <AddButton label="Link an email thread" onClick={() => onAdd("thread")} /> : undefined}>
      {mail.isPending ? (
        <ListSkeleton />
      ) : mail.isError ? (
        <SectionError what="The emails" error={mail.error} />
      ) : threads.length === 0 ? (
        <Empty
          action={
            canLink ? (
              <Button size="sm" variant="outline" onClick={() => onAdd("thread")}>
                <LinkIcon className="mr-1.5 h-4 w-4" /> Link a thread
              </Button>
            ) : undefined
          }
        >
          No email threads linked yet. Mail sent from here is linked as it goes.
        </Empty>
      ) : (
        <div className="space-y-4">
          {threads.map((t) => (
            <MailThreadCard key={t.id} thread={t} recordKind={record.kind} recordId={record.id} />
          ))}
          {mail.hasNextPage && (
            <Button variant="outline" size="sm" onClick={() => void mail.fetchNextPage()} disabled={mail.isFetchingNextPage}>
              {mail.isFetchingNextPage && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Show older
            </Button>
          )}
        </div>
      )}
    </SectionCard>
  )
}

function isUpcoming(m: CrmActivity, now: number) {
  return new Date(m.ends_at ?? m.occurred_at).getTime() >= now
}

/** Meetings (calls included), coming up first and then past ones. */
export function MeetingsSection({ record, meetingRecord, onAdd }: SectionProps) {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const query = useCrmRecordActivities(record.kind, record.id, "meeting")
  const canLog = can.edit && record.level >= LEVEL.comment
  const recordKey = `${record.kind}:${record.id}`
  const { upcoming, past } = useMemo(() => {
    const now = Date.now()
    const items = query.data?.items ?? []
    return {
      upcoming: items.filter((m) => isUpcoming(m, now)).sort((a, b) => a.occurred_at.localeCompare(b.occurred_at)),
      past: items.filter((m) => !isUpcoming(m, now)).sort((a, b) => b.occurred_at.localeCompare(a.occurred_at)),
    }
  }, [query.data])
  const list = (items: CrmActivity[]) => (
    <div className="space-y-4">
      {items.map((m) => (
        <ActivityCard key={m.id} activity={m} recordKey={recordKey} meta={meta} meetingRecord={meetingRecord} />
      ))}
    </div>
  )
  return (
    <SectionCard
      title="Meetings"
      icon={CalendarDays}
      count={query.isSuccess ? upcoming.length + past.length : undefined}
      action={canLog ? <AddButton label="New meeting" onClick={() => onAdd("meeting")} /> : undefined}
    >
      {query.isPending ? (
        <ListSkeleton />
      ) : query.isError ? (
        <SectionError what="The meetings" error={query.error} />
      ) : upcoming.length + past.length === 0 ? (
        <Empty
          action={
            canLog ? (
              <Button size="sm" variant="outline" onClick={() => onAdd("meeting")}>
                <Plus className="mr-1.5 h-4 w-4" /> Meeting
              </Button>
            ) : undefined
          }
        >
          No meetings or calls yet.
        </Empty>
      ) : (
        <div className="space-y-6">
          {upcoming.length > 0 && (
            <section className="space-y-3">
              <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Coming up</h3>
              {list(upcoming)}
            </section>
          )}
          {past.length > 0 && (
            <section className="space-y-3">
              <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Past</h3>
              {list(past)}
            </section>
          )}
        </div>
      )}
    </SectionCard>
  )
}

/** Tasks, open ones first. */
export function TasksSection({ record, onAdd }: SectionProps) {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const query = useCrmRecordActivities(record.kind, record.id, "task")
  const { isDone, setDone } = useTaskDone(query.dataUpdatedAt)
  const items = query.data?.items ?? []
  const open = items.filter((t) => !isDone(t))
  const done = items.filter((t) => isDone(t))
  const canLog = can.edit && record.level >= LEVEL.comment
  const me = meta?.me
  const row = (t: CrmActivity) => <TaskRow key={t.id} task={t} done={isDone(t)} onDone={(task, d) => void setDone(task, d)} me={me} people={meta?.people} />
  return (
    <SectionCard
      title="Tasks"
      icon={CheckSquare}
      count={query.isSuccess ? open.length : undefined}
      action={canLog ? <AddButton label="New task" onClick={() => onAdd("task")} /> : undefined}
    >
      {query.isPending ? (
        <ListSkeleton />
      ) : query.isError ? (
        <SectionError what="The tasks" error={query.error} />
      ) : items.length === 0 ? (
        <Empty
          action={
            canLog ? (
              <Button size="sm" variant="outline" onClick={() => onAdd("task")}>
                <Plus className="mr-1.5 h-4 w-4" /> Task
              </Button>
            ) : undefined
          }
        >
          No tasks yet.
        </Empty>
      ) : (
        <div className="space-y-4">
          {open.length > 0 ? <div className="divide-y rounded-lg border">{open.map(row)}</div> : <p className="text-sm text-muted-foreground">Nothing left to do.</p>}
          {done.length > 0 && (
            <section className="space-y-2">
              <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Done</h3>
              <div className="divide-y rounded-lg border">{done.map(row)}</div>
            </section>
          )}
        </div>
      )}
    </SectionCard>
  )
}

/** Notes, newest first. */
export function NotesSection({ record, onAdd }: SectionProps) {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const query = useCrmRecordActivities(record.kind, record.id, "note")
  const items = query.data?.items ?? []
  const canLog = can.edit && record.level >= LEVEL.comment
  return (
    <SectionCard
      title="Notes"
      icon={StickyNote}
      count={query.isSuccess ? items.length : undefined}
      action={canLog ? <AddButton label="New note" onClick={() => onAdd("note")} /> : undefined}
    >
      {query.isPending ? (
        <ListSkeleton />
      ) : query.isError ? (
        <SectionError what="The notes" error={query.error} />
      ) : items.length === 0 ? (
        <Empty
          action={
            canLog ? (
              <Button size="sm" variant="outline" onClick={() => onAdd("note")}>
                <Plus className="mr-1.5 h-4 w-4" /> Note
              </Button>
            ) : undefined
          }
        >
          No notes yet.
        </Empty>
      ) : (
        <div className="space-y-4">
          {items.map((n) => (
            <ActivityCard key={n.id} activity={n} recordKey={`${record.kind}:${record.id}`} meta={meta} />
          ))}
        </div>
      )}
    </SectionCard>
  )
}

function OverviewRow({ icon: Icon, children, hint }: { icon: typeof Mail; children: ReactNode; hint?: ReactNode }) {
  return (
    <li className="flex items-start gap-2.5 py-2">
      <Icon className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
      <div className="min-w-0 flex-1 text-sm">{children}</div>
      {hint && <span className="shrink-0 text-xs text-muted-foreground">{hint}</span>}
    </li>
  )
}

function OverviewBlock({ title, onMore, more, children }: { title: string; onMore?: () => void; more?: string; children: ReactNode }) {
  return (
    <section>
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">{title}</h3>
        {onMore && (
          <Button variant="ghost" size="sm" className="h-7 gap-0.5 px-2 text-xs" onClick={onMore}>
            {more ?? "All"} <ChevronRight className="h-3.5 w-3.5" />
          </Button>
        )}
      </div>
      <ul className="divide-y">{children}</ul>
    </section>
  )
}

/** What's coming up and what happened last, a line each, with the way into each section. */
export function OverviewSection({ record, onTab }: SectionProps) {
  const summary = useCrmRecordSummary(record.kind, record.id)
  const meetings = useCrmRecordActivities(record.kind, record.id, "meeting")
  const tasks = useCrmRecordActivities(record.kind, record.id, "task")
  const notes = useCrmRecordActivities(record.kind, record.id, "note")
  const mail = useCrmRecordMail(record.kind, record.id)
  const s = summary.data
  const now = Date.now()
  const upcoming = (meetings.data?.items ?? []).filter((m) => isUpcoming(m, now)).sort((a, b) => a.occurred_at.localeCompare(b.occurred_at)).slice(0, 3)
  const openTasks = (tasks.data?.items ?? []).filter((t) => !t.done_at).slice(0, 4)
  const threads = (mail.data?.pages[0]?.items ?? []).slice(0, 3)
  const lastNotes = (notes.data?.items ?? []).slice(0, 2)
  const loading = summary.isPending || meetings.isPending || tasks.isPending || notes.isPending || mail.isPending

  return (
    <Card>
      <CardContent className="space-y-5 pt-card">
        {s && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {[
              { tab: "emails" as const, label: "Emails", value: s.emails, icon: Mail },
              { tab: "meetings" as const, label: s.upcoming_meetings > 0 ? `Meetings · ${s.upcoming_meetings} ahead` : "Meetings", value: s.meetings, icon: CalendarDays },
              { tab: "tasks" as const, label: "Open tasks", value: s.open_tasks, icon: CheckSquare },
              { tab: "notes" as const, label: "Notes", value: s.notes, icon: StickyNote },
            ].map((c) => (
              <button
                key={c.tab}
                type="button"
                onClick={() => onTab?.(c.tab)}
                className="rounded-lg border p-3 text-left transition-colors hover:bg-muted/60"
              >
                <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
                  <c.icon className="h-3.5 w-3.5" /> <span className="truncate">{c.label}</span>
                </span>
                <span className="mt-1 block text-xl font-semibold tabular-nums">{c.value}</span>
              </button>
            ))}
          </div>
        )}
        {loading ? (
          <ListSkeleton rows={4} />
        ) : (
          <>
            {upcoming.length > 0 && (
              <OverviewBlock title="Coming up" onMore={() => onTab?.("meetings")}>
                {upcoming.map((m) => (
                  <OverviewRow key={m.id} icon={CalendarDays} hint={meetingWhen(m)}>
                    <span className="block truncate font-medium">{m.title || "Meeting"}</span>
                  </OverviewRow>
                ))}
              </OverviewBlock>
            )}
            {openTasks.length > 0 && (
              <OverviewBlock title="To do" onMore={() => onTab?.("tasks")}>
                {openTasks.map((t) => (
                  <OverviewRow key={t.id} icon={CheckSquare} hint={t.due_at ? `Due ${formatDate(t.due_at)}` : undefined}>
                    <span className="block truncate">{t.title}</span>
                    {t.assignee && <span className="block truncate text-xs text-muted-foreground">For {t.assignee.name}</span>}
                  </OverviewRow>
                ))}
              </OverviewBlock>
            )}
            {threads.length > 0 && (
              <OverviewBlock title="Latest email" onMore={() => onTab?.("emails")}>
                {threads.map((t) => (
                  <OverviewRow key={t.id} icon={Mail} hint={timeAgo(t.last_message_at)}>
                    <span className="block truncate font-medium">{t.subject || "(no subject)"}</span>
                    <span className="block truncate text-xs text-muted-foreground">{t.participants.slice(0, 3).join(", ")}</span>
                  </OverviewRow>
                ))}
              </OverviewBlock>
            )}
            {lastNotes.length > 0 && (
              <OverviewBlock title="Latest notes" onMore={() => onTab?.("notes")}>
                {lastNotes.map((n) => (
                  <OverviewRow key={n.id} icon={StickyNote} hint={timeAgo(n.occurred_at)}>
                    <span className="line-clamp-2 break-words">{n.body.replace(/@\[([^\]]+)\]\(user:[^)]+\)/g, "@$1")}</span>
                    {n.author && <span className="block truncate text-xs text-muted-foreground">{n.author.name}</span>}
                  </OverviewRow>
                ))}
              </OverviewBlock>
            )}
            {upcoming.length + openTasks.length + threads.length + lastNotes.length === 0 && (
              <p className="text-sm text-muted-foreground">Nothing here yet. Use + at the top to add a note, meeting, task or email.</p>
            )}
            <Button variant="ghost" size="sm" className="-ml-2 h-7 gap-0.5 px-2 text-xs" onClick={() => onTab?.("timeline")}>
              Everything that happened, on the timeline <ChevronRight className="h-3.5 w-3.5" />
            </Button>
          </>
        )}
      </CardContent>
    </Card>
  )
}
