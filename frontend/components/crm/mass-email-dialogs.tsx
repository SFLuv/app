"use client"

import { useEffect, useMemo, useRef, useState } from "react"
import { CalendarClock, FileUp, Loader2, Search, Send, Trash2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/hooks/use-toast"
import { crmErrorMessage } from "@/components/crm/parts"
import {
  audienceBreakdown,
  ErrorNote,
  formatWhen,
  isNoLongerEditable,
  MassEmailStatusBadge,
  MassEmailThumbnail,
  NO_LONGER_EDITABLE,
  people,
  whenLine,
  wontReceive,
  WithAudience,
} from "@/components/crm/mass-email-shared"
import { useCrmMeta, useCrmWrite } from "@/lib/crm/api"
import { useCrmApi } from "@/lib/crm/client"
import {
  useMassEmails,
  useMassEmailTestRecipients,
  type MassEmail,
  type MassEmailDraft,
  type MassEmailStatus,
} from "@/lib/crm/email"
import { cn } from "@/lib/utils"

/** The mass email editor's dialogs. */

// ── Send a test ──────────────────────────────────────────────────────────────

export function TestSendDialog({
  open,
  onOpenChange,
  emailId,
  subject,
  unsaved,
  save,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  emailId: number
  subject: string
  unsaved: boolean
  /** Saves the open changes; false if that failed (and said why). */
  save: () => Promise<boolean>
}) {
  const { toast } = useToast()
  const me = useCrmMeta().data?.me
  const team = useMassEmailTestRecipients(open)
  const [userId, setUserId] = useState("")
  const [busy, setBusy] = useState(false)
  const send = useCrmWrite((crm, user_id: string) => crm.post<{ sent_to: string }>(`/crm/mass-emails/${emailId}/test`, { user_id }))

  // Each time it opens, it offers the sender first.
  useEffect(() => {
    if (!open) return
    const list = team.data ?? []
    setUserId((current) => {
      if (current && list.some((p) => p.user_id === current)) return current
      return list.find((p) => p.user_id === me?.id)?.user_id ?? list[0]?.user_id ?? ""
    })
  }, [open, team.data, me?.id])

  const onSend = async () => {
    setBusy(true)
    try {
      if (unsaved && !(await save())) return
      const res = await send.mutateAsync(userId)
      toast({ title: "Test sent", description: `To ${res?.sent_to ?? "them"}. Its subject starts with "TEST:".` })
      onOpenChange(false)
    } catch (err) {
      toast({ title: "Couldn't send the test", description: crmErrorMessage(err), variant: "destructive" })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Send a test</DialogTitle>
          <DialogDescription>
            To one SFLuv team member, exactly as everyone will get it, except the subject reads &ldquo;TEST:{" "}
            {subject.trim() || "(no subject)"}&rdquo;.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <Label htmlFor="mass-email-test-to">Send it to</Label>
          {team.isError ? (
            <ErrorNote>Couldn&apos;t load the team: {crmErrorMessage(team.error)}</ErrorNote>
          ) : team.isPending ? (
            <Skeleton className="h-10 w-full" />
          ) : (team.data ?? []).length === 0 ? (
            <p className="text-sm text-muted-foreground">There&apos;s nobody on the SFLuv team to send a test to.</p>
          ) : (
            <Select value={userId} onValueChange={setUserId}>
              <SelectTrigger id="mass-email-test-to">
                <SelectValue placeholder="Pick a team member" />
              </SelectTrigger>
              <SelectContent>
                {(team.data ?? []).map((person) => (
                  <SelectItem key={person.user_id} value={person.user_id}>
                    {person.name}
                    <span className="ml-1.5 text-muted-foreground">{person.email}</span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
          {unsaved && <p className="text-xs text-muted-foreground">Your unsaved changes are saved first.</p>}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button disabled={!userId || busy} onClick={() => void onSend()}>
            {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Send className="mr-2 h-4 w-4" />}
            Send test
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// ── Schedule ─────────────────────────────────────────────────────────────────

/** A date as a datetime-local input's value, in the viewer's time zone. */
function toLocalInput(date: Date) {
  const shifted = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return shifted.toISOString().slice(0, 16)
}

function tomorrowAtNine() {
  const date = new Date()
  date.setDate(date.getDate() + 1)
  date.setHours(9, 0, 0, 0)
  return date
}

/** How far ahead "now" is: far enough that the request lands before the time. */
const SOON_SECONDS = 10

export function ScheduleDialog({
  open,
  onOpenChange,
  onScheduled,
  emailId,
  draft,
  scheduledAt,
  unsaved,
  save,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onScheduled: () => void
  emailId: number
  draft: MassEmailDraft
  /** Set when it's already scheduled: this is a reschedule. */
  scheduledAt?: string
  unsaved: boolean
  save: () => Promise<boolean>
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        {/* A closed dialog's content is unmounted, so each opening starts fresh. */}
        <ScheduleBody
          emailId={emailId}
          draft={draft}
          scheduledAt={scheduledAt}
          unsaved={unsaved}
          save={save}
          onScheduled={onScheduled}
          onDone={() => onOpenChange(false)}
        />
      </DialogContent>
    </Dialog>
  )
}

function ScheduleBody({
  emailId,
  draft,
  scheduledAt,
  unsaved,
  save,
  onScheduled,
  onDone,
}: {
  emailId: number
  draft: MassEmailDraft
  scheduledAt?: string
  unsaved: boolean
  save: () => Promise<boolean>
  onScheduled: () => void
  onDone: () => void
}) {
  const { toast } = useToast()
  const [mode, setMode] = useState<"soon" | "at">("at")
  const [local, setLocal] = useState(() =>
    scheduledAt && new Date(scheduledAt).getTime() > Date.now() ? toLocalInput(new Date(scheduledAt)) : "",
  )
  const [busy, setBusy] = useState(false)
  // Ticks while open, so a time that slips into the past is caught.
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 10_000)
    return () => window.clearInterval(timer)
  }, [])
  const schedule = useCrmWrite((crm, at: string) => crm.post<MassEmail>(`/crm/mass-emails/${emailId}/schedule`, { at }))

  const at = mode === "at" && local ? new Date(local) : null
  const past = at !== null && at.getTime() < now + 5_000
  const zone = useMemo(() => {
    try {
      return Intl.DateTimeFormat().resolvedOptions().timeZone
    } catch {
      return ""
    }
  }, [])

  const pick = (date: Date) => {
    setMode("at")
    setLocal(toLocalInput(date))
  }

  const confirm = async () => {
    setBusy(true)
    try {
      if (unsaved && !(await save())) return
      // "Now" is worked out at the moment of confirming, not when it was picked.
      const when = mode === "soon" ? new Date(Date.now() + SOON_SECONDS * 1000) : at
      if (!when) return
      const res = await schedule.mutateAsync(when.toISOString())
      toast({
        title: mode === "soon" ? "Sending in a few seconds" : "Scheduled",
        description: mode === "soon" ? undefined : `It goes out ${formatWhen(res?.scheduled_at ?? when.toISOString())}.`,
      })
      onScheduled()
      onDone()
    } catch (err) {
      toast({
        title: "Couldn't schedule it",
        description: isNoLongerEditable(err) ? NO_LONGER_EDITABLE : crmErrorMessage(err),
        variant: "destructive",
      })
    } finally {
      setBusy(false)
    }
  }

  return (
    <WithAudience groupIds={draft.group_ids} excludeIds={draft.exclude_group_ids}>
      {(audienceQuery) => {
        const audience = audienceQuery?.data
        const problems: string[] = []
        if (!draft.subject.trim()) problems.push("Add a subject first.")
        if (draft.group_ids.length === 0) problems.push("Pick at least one group to send to.")
        else if (audienceQuery?.isError) problems.push(`Couldn't count the recipients: ${crmErrorMessage(audienceQuery.error)}`)
        else if (audience && audience.mailable === 0)
          problems.push(
            audience.total === 0
              ? "The groups you picked have nobody in them."
              : "Nobody in the groups you picked can receive it: they've all declined email or unsubscribed.",
          )
        if (past) problems.push(`That time has passed. Pick a later one, or "In ${SOON_SECONDS} seconds".`)

        const counting = draft.group_ids.length > 0 && !audience && !audienceQuery?.isError
        const chosen = mode === "soon" || at !== null
        const ready = problems.length === 0 && chosen && !!audience
        const wont = audience ? wontReceive(audience) : 0
        const whenText = mode === "soon" ? `in about ${SOON_SECONDS} seconds` : at ? `at ${formatWhen(at.toISOString())}` : ""

        return (
          <>
            <DialogHeader>
              <DialogTitle>{scheduledAt ? "Reschedule" : "Schedule"} this email</DialogTitle>
              <DialogDescription>
                It goes out on its own at the time you pick. To send it now, choose &ldquo;In {SOON_SECONDS} seconds&rdquo;.
              </DialogDescription>
            </DialogHeader>

            <div className="space-y-4">
              <div className="space-y-2">
                <Label htmlFor="mass-email-when">When</Label>
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" variant={mode === "soon" ? "default" : "outline"} aria-pressed={mode === "soon"} onClick={() => setMode("soon")}>
                    In {SOON_SECONDS} seconds
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => pick(new Date(Date.now() + 60 * 60_000))}>
                    In 1 hour
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => pick(tomorrowAtNine())}>
                    Tomorrow 9 AM
                  </Button>
                </div>
                <Input
                  id="mass-email-when"
                  type="datetime-local"
                  aria-describedby="mass-email-when-hint"
                  min={toLocalInput(new Date(now))}
                  value={mode === "soon" ? "" : local}
                  onChange={(e) => {
                    setMode("at")
                    setLocal(e.target.value)
                  }}
                />
                <p id="mass-email-when-hint" className="text-xs text-muted-foreground">
                  {mode === "soon"
                    ? `It goes out about ${SOON_SECONDS} seconds after you confirm.`
                    : `In your time zone${zone ? ` (${zone})` : ""}.`}
                </p>
              </div>

              {problems.map((problem) => (
                <ErrorNote key={problem}>{problem}</ErrorNote>
              ))}

              {counting && (
                <p className="flex items-center gap-2 text-sm text-muted-foreground">
                  <Loader2 className="h-4 w-4 animate-spin" /> Counting recipients…
                </p>
              )}

              {audience && problems.length === 0 && (
                <div className="space-y-1 rounded-lg border border-primary/30 bg-primary/5 p-3 text-sm">
                  <p className="font-medium">
                    {chosen ? `Send to ${people(audience.mailable)} ${whenText}` : `Send to ${people(audience.mailable)}`}
                  </p>
                  {wont > 0 && (
                    <p className="text-muted-foreground">
                      {wont.toLocaleString()} won&apos;t receive it: {audienceBreakdown(audience)}.
                    </p>
                  )}
                  {unsaved && <p className="text-muted-foreground">Your unsaved changes are saved first.</p>}
                  {!chosen && <p className="text-muted-foreground">Pick when above.</p>}
                </div>
              )}
            </div>

            <DialogFooter>
              <Button variant="outline" onClick={onDone}>
                Cancel
              </Button>
              <Button disabled={!ready || busy} onClick={() => void confirm()}>
                {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <CalendarClock className="mr-2 h-4 w-4" />}
                {mode === "soon" ? "Send now" : scheduledAt ? "Reschedule" : "Schedule"}
              </Button>
            </DialogFooter>
          </>
        )
      }}
    </WithAudience>
  )
}

// ── Import HTML ──────────────────────────────────────────────────────────────

/**
 * A whole page is cut down to its body (and the styles in its head), since it
 * goes inside SFLuv's own frame. DOMParser builds an inert document: nothing
 * in it runs or loads.
 */
function bodyOf(html: string) {
  if (!/<body[\s>]/i.test(html)) return html.trim()
  const doc = new DOMParser().parseFromString(html, "text/html")
  const styles = Array.from(doc.head.querySelectorAll("style"))
    .map((style) => style.outerHTML)
    .join("\n")
  return [styles, doc.body.innerHTML.trim()].filter(Boolean).join("\n")
}

export function ImportHtmlDialog({
  open,
  onOpenChange,
  hasContent,
  onImport,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  hasContent: boolean
  onImport: (html: string, mode: "add" | "replace") => void
}) {
  const { toast } = useToast()
  const [html, setHtml] = useState("")
  const [fileName, setFileName] = useState("")
  const fileRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!open) return
    setHtml("")
    setFileName("")
  }, [open])

  const onFile = async (file: File | undefined) => {
    if (!file) return
    try {
      setHtml(await file.text())
      setFileName(file.name)
    } catch {
      toast({ title: "Couldn't read that file", variant: "destructive" })
    }
  }

  const done = (mode: "add" | "replace") => {
    onImport(bodyOf(html), mode)
    onOpenChange(false)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Import HTML</DialogTitle>
          <DialogDescription>
            Paste HTML or choose an .html file. It&apos;s sent as it is, between SFLuv&apos;s header and footer; scripts, event
            handlers and javascript: links are removed.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => fileRef.current?.click()}>
              <FileUp className="mr-1.5 h-4 w-4" /> Choose an .html file
            </Button>
            {fileName && <span className="truncate text-sm text-muted-foreground">{fileName}</span>}
            <input
              ref={fileRef}
              type="file"
              accept=".html,.htm,text/html"
              className="hidden"
              onChange={(e) => {
                void onFile(e.target.files?.[0])
                e.target.value = ""
              }}
            />
          </div>
          <Textarea
            aria-label="HTML to import"
            spellCheck={false}
            rows={12}
            className="max-h-[50vh] min-h-[220px] font-mono text-xs"
            placeholder="<table>…</table>"
            value={html}
            onChange={(e) => {
              setHtml(e.target.value)
              setFileName("")
            }}
          />
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          {hasContent && (
            <Button variant="outline" disabled={!html.trim()} onClick={() => done("replace")}>
              Replace the content
            </Button>
          )}
          <Button disabled={!html.trim()} onClick={() => done("add")}>
            {hasContent ? "Add as a block" : "Import"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// ── Start from a previous email ──────────────────────────────────────────────

export function PreviousEmailDialog({
  open,
  onOpenChange,
  currentId,
  onPick,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentId: number
  onPick: (email: MassEmail) => void
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Start from a previous email</DialogTitle>
          <DialogDescription>
            Copies its subject, preheader, headline and content into this one, in place of what&apos;s here. The recipients and
            Reply-To stay as they are.
          </DialogDescription>
        </DialogHeader>
        <PreviousEmailList currentId={currentId} onPick={onPick} onDone={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  )
}

function PreviousEmailList({ currentId, onPick, onDone }: { currentId: number; onPick: (email: MassEmail) => void; onDone: () => void }) {
  const { toast } = useToast()
  const crm = useCrmApi()
  const list = useMassEmails()
  const [q, setQ] = useState("")
  const [loading, setLoading] = useState<number | null>(null)

  const emails = useMemo(() => {
    const needle = q.trim().toLowerCase()
    return (list.data?.emails ?? [])
      .filter((e) => e.id !== currentId && (!needle || e.subject.toLowerCase().includes(needle)))
      .sort((a, b) => new Date(b.updated_at).getTime() - new Date(a.updated_at).getTime())
  }, [list.data, q, currentId])

  const choose = async (id: number) => {
    setLoading(id)
    try {
      onPick(await crm.get<MassEmail>(`/crm/mass-emails/${id}`))
      toast({ title: "Copied in", description: "Nothing is saved until you save." })
      onDone()
    } catch (err) {
      toast({ title: "Couldn't copy that email", description: crmErrorMessage(err), variant: "destructive" })
    } finally {
      setLoading(null)
    }
  }

  return (
    <div className="space-y-3">
      <div className="relative">
        <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
        <Input className="pl-9" placeholder="Search by subject" aria-label="Search by subject" value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
      {list.isError ? (
        <ErrorNote>Couldn&apos;t load the emails: {crmErrorMessage(list.error)}</ErrorNote>
      ) : list.isPending ? (
        <div className="space-y-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-24 w-full" />
          ))}
        </div>
      ) : emails.length === 0 ? (
        <p className="py-6 text-center text-sm text-muted-foreground">{q ? "No email matches." : "There are no other emails yet."}</p>
      ) : (
        <ul className="-mx-1 max-h-[55vh] space-y-1 overflow-y-auto px-1">
          {emails.map((email) => (
            // The subject's button is stretched over the row; a frame can't sit inside a button itself.
            <li
              key={email.id}
              className={cn(
                "relative flex items-center gap-3 rounded-lg p-2 transition-colors focus-within:ring-2 focus-within:ring-ring hover:bg-muted/50",
                loading === email.id && "bg-muted/50",
                loading !== null && loading !== email.id && "opacity-60",
              )}
            >
              <MassEmailThumbnail id={email.id} version={email.updated_at} />
              <div className="min-w-0 flex-1 space-y-1">
                <button
                  type="button"
                  disabled={loading !== null}
                  onClick={() => void choose(email.id)}
                  className={cn(
                    "block max-w-full truncate text-left font-medium after:absolute after:inset-0 after:rounded-lg focus-visible:outline-none",
                    !email.subject && "text-muted-foreground",
                  )}
                >
                  {email.subject || "No subject"}
                </button>
                <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                  <MassEmailStatusBadge status={email.status} />
                  {whenLine(email)}
                </div>
              </div>
              {loading === email.id && <Loader2 className="h-4 w-4 shrink-0 animate-spin text-muted-foreground" />}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

// ── Delete ───────────────────────────────────────────────────────────────────

export function DeleteEmailDialog({
  open,
  onOpenChange,
  status,
  busy,
  onConfirm,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  status: MassEmailStatus
  busy: boolean
  onConfirm: () => void
}) {
  const consequence =
    status === "scheduled"
      ? "It's scheduled; deleting it means it won't go out."
      : status === "draft"
        ? "The draft is gone for good."
        : "Its delivery report goes with it. The email has already gone out and stays in people's inboxes."
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-sm">
        <DialogHeader>
          <DialogTitle>Delete this email?</DialogTitle>
          <DialogDescription>{consequence} This can&apos;t be undone.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button variant="destructive" disabled={busy} onClick={onConfirm}>
            {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Trash2 className="mr-2 h-4 w-4" />}
            Delete
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
