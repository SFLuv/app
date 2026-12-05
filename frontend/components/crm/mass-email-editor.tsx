"use client"

import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import {
  ArrowLeft,
  CalendarClock,
  CalendarX2,
  Check,
  Copy,
  EllipsisVertical,
  Loader2,
  Mail,
  MailCheck,
  Pencil,
  Save,
  Trash2,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useToast } from "@/hooks/use-toast"
import { CrmEmpty, CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { useDebounced } from "@/components/crm/record-picker"
import { BlocksCard } from "@/components/crm/mass-email-blocks"
import {
  DeleteEmailDialog,
  ImportHtmlDialog,
  PreviousEmailDialog,
  ScheduleDialog,
  TestSendDialog,
} from "@/components/crm/mass-email-dialogs"
import {
  DetailsCard,
  DetailsReadOnly,
  fromLine,
  PreviewCard,
  RecipientsCard,
  RecipientsReadOnly,
} from "@/components/crm/mass-email-fields"
import { DeliveryReport } from "@/components/crm/mass-email-report"
import {
  draftOf,
  ErrorNote,
  hasDeliveryReport,
  isEditableStatus,
  isNoLongerEditable,
  keyed,
  MassEmailStatusBadge,
  NO_LONGER_EDITABLE,
  stateOf,
  whenLine,
  type EditorBlock,
  type EditorState,
} from "@/components/crm/mass-email-shared"
import { useCrmWrite } from "@/lib/crm/api"
import { CrmError, useCrmApi, useCrmKey } from "@/lib/crm/client"
import { useMassEmail, useMassEmailHtml, type MassEmail, type MassEmailDraft } from "@/lib/crm/email"
import { cn } from "@/lib/utils"

/**
 * One mass email: written and previewed while it's a draft, locked once it's
 * scheduled (until "Edit"), and a delivery report once it goes out.
 *
 * The form is a working copy of the email, saved only when asked (or before
 * a test or scheduling, which need the saved version). The preview is drawn
 * by the server from the unsaved copy, so it shows exactly what would go out.
 */
export function MassEmailEditor({ id }: { id: number }) {
  const can = useCrmCan()
  if (!Number.isInteger(id) || id <= 0) return <Unavailable />
  // Anyone in the CRM can see what was sent and to whom; writing, testing and
  // scheduling need mass email permission.
  if (!can.mass_email) return <ReadOnlyMassEmail id={id} />
  // Keyed, so moving to another email (after Duplicate) starts a fresh form.
  return <Editor key={id} id={id} />
}

/** A mass email for someone who can't write them: what it says, who it's for, and how it went. */
function ReadOnlyMassEmail({ id }: { id: number }) {
  const query = useMassEmail(id)
  const email = query.data
  const html = useMassEmailHtml(email ? id : null, email?.updated_at)
  if (query.isPending) {
    return (
      <div className="flex min-h-[40vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" aria-label="Loading the email" />
      </div>
    )
  }
  if (query.isError || !email) return <Unavailable error={query.error} />
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="ghost" size="sm" asChild>
          <Link href="/crm/mass-emails">
            <ArrowLeft className="mr-1.5 h-4 w-4" /> Mass email
          </Link>
        </Button>
        <h2 className="min-w-0 flex-1 truncate text-2xl font-bold tracking-tight">{email.subject || "(no subject)"}</h2>
        <MassEmailStatusBadge status={email.status} />
      </div>
      <p className="text-sm text-muted-foreground">
        You can see this email and how it went. Writing, testing and scheduling mass email need mass email permission.
      </p>
      <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <div className="min-w-0 space-y-6">
          <DetailsReadOnly email={email} />
          <RecipientsReadOnly email={email} live={false} />
          {hasDeliveryReport(email.status) && <DeliveryReport email={email} />}
        </div>
        <PreviewCard
          html={html.data}
          pending={html.isPending}
          updating={html.isFetching && !html.isPending}
          error={html.error}
          subject={email.subject}
          preheader={email.preheader}
          from={fromLine(email)}
          description="The email as it was saved."
        />
      </div>
    </div>
  )
}

function Unavailable({ error }: { error?: unknown }) {
  if (error instanceof CrmError && error.status === 403) return <CrmNoAccess what="mass email" />
  return (
    <CrmEmpty
      icon={Mail}
      title="This email isn't available"
      body={error ? `It may have been deleted. ${crmErrorMessage(error)}` : "It may have been deleted."}
      action={
        <Button variant="outline" asChild>
          <Link href="/crm/mass-emails">Back to mass email</Link>
        </Button>
      }
    />
  )
}

/** The server draws the unsaved draft, a moment after typing stops. */
function useLivePreview(draftJson: string, enabled: boolean) {
  const crm = useCrmApi()
  const key = useCrmKey()
  const body = useDebounced(draftJson, 600)
  const query = useQuery({
    queryKey: key("mass-emails", "preview", body),
    queryFn: () => crm.post<{ html: string }>("/crm/mass-emails/preview", JSON.parse(body) as MassEmailDraft),
    enabled: enabled && body !== "",
    placeholderData: keepPreviousData,
    staleTime: Infinity,
    gcTime: 60_000,
    retry: false,
  })
  return { query, waiting: body !== draftJson }
}

type DialogName = "" | "test" | "schedule" | "import" | "previous" | "delete"

function Editor({ id }: { id: number }) {
  const router = useRouter()
  const { toast } = useToast()
  const query = useMassEmail(id)
  const email = query.data

  const [state, setState] = useState<EditorState | null>(null)
  /** The draft as last loaded or saved, as JSON, to tell whether there's anything to save. */
  const [baseline, setBaseline] = useState("")
  const [unlocked, setUnlocked] = useState(false)
  const [conflict, setConflict] = useState(false)
  const [pane, setPane] = useState<"edit" | "preview">("edit")
  const [dialog, setDialog] = useState<DialogName>("")

  const reset = useCallback((from: MassEmail) => {
    const next = stateOf(from)
    setState(next)
    setBaseline(JSON.stringify(draftOf(next)))
  }, [])

  // The form is filled from the server once. Every write refetches the email,
  // and that must not overwrite what's being typed.
  const loaded = useRef(false)
  useEffect(() => {
    if (!email || loaded.current) return
    loaded.current = true
    reset(email)
  }, [email, reset])

  const draft = useMemo(() => (state ? draftOf(state) : null), [state])
  const draftJson = useMemo(() => (draft ? JSON.stringify(draft) : ""), [draft])
  const dirty = state !== null && draftJson !== baseline

  const status = email?.status ?? "draft"
  const statusEditable = isEditableStatus(status)
  const editing = !!email && (status === "draft" || (status === "scheduled" && unlocked))
  const unsaved = dirty && statusEditable
  // Sending began (or the server refused a save) with changes still open.
  const lost = dirty && (conflict || !statusEditable)

  const live = useLivePreview(draftJson, editing)
  const saved = useMassEmailHtml(email && !editing ? id : null, email?.updated_at)

  // Scheduled and sending emails move on their own: check back around the
  // scheduled time, and every few seconds while it sends.
  useEffect(() => {
    if (status !== "scheduled" && status !== "sending") return
    let wait = 5_000
    if (status === "scheduled") {
      const due = email?.scheduled_at ? new Date(email.scheduled_at).getTime() - Date.now() : 0
      wait = Math.min(Math.max(due + 2_000, 3_000), 60_000)
    }
    const timer = window.setTimeout(() => void query.refetch(), wait)
    return () => window.clearTimeout(timer)
  }, [status, email?.scheduled_at, query.dataUpdatedAt]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!unsaved) return
    const warn = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = ""
    }
    window.addEventListener("beforeunload", warn)
    return () => window.removeEventListener("beforeunload", warn)
  }, [unsaved])

  const put = useCrmWrite((crm, body: MassEmailDraft) => crm.put<MassEmail>(`/crm/mass-emails/${id}`, body))
  const unschedule = useCrmWrite((crm) => crm.post<MassEmail>(`/crm/mass-emails/${id}/unschedule`))
  const duplicate = useCrmWrite((crm) => crm.post<{ id: number }>(`/crm/mass-emails/${id}/duplicate`))
  const remove = useCrmWrite((crm) => crm.del(`/crm/mass-emails/${id}`))

  const save = async (quiet = false): Promise<boolean> => {
    if (!draft) return false
    if (!dirty) return true
    const sent = draftJson
    try {
      await put.mutateAsync(draft)
      setBaseline(sent)
      setConflict(false)
      if (!quiet) toast({ title: "Saved" })
      return true
    } catch (err) {
      if (isNoLongerEditable(err)) {
        setConflict(true)
        void query.refetch()
        toast({ title: "Not saved", description: NO_LONGER_EDITABLE, variant: "destructive" })
      } else {
        toast({ title: "Couldn't save", description: crmErrorMessage(err), variant: "destructive" })
      }
      return false
    }
  }
  const saveQuietly = () => save(true)

  const onUnschedule = async () => {
    try {
      await unschedule.mutateAsync(undefined)
      toast({ title: "Unscheduled", description: "It's a draft again, and won't go out until it's scheduled." })
    } catch (err) {
      toast({
        title: "Couldn't unschedule it",
        description: isNoLongerEditable(err) ? NO_LONGER_EDITABLE : crmErrorMessage(err),
        variant: "destructive",
      })
    }
  }

  const onEdit = () => {
    // Someone may have changed it since the page opened; start from the latest.
    if (!dirty && email) reset(email)
    setUnlocked(true)
  }

  const onDuplicate = async () => {
    if (unsaved && !(await saveQuietly())) return
    try {
      const res = await duplicate.mutateAsync(undefined)
      toast({ title: "Duplicated", description: "You're now editing the copy, a new draft." })
      router.push(`/crm/mass-emails/${res.id}`)
    } catch (err) {
      toast({ title: "Couldn't duplicate it", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const onDelete = async () => {
    try {
      await remove.mutateAsync(undefined)
      toast({ title: "Email deleted" })
      router.push("/crm/mass-emails")
    } catch (err) {
      setDialog("")
      toast({ title: "Couldn't delete it", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const confirmLeave = (e: MouseEvent) => {
    if (unsaved && !window.confirm("Leave without saving? Your changes will be lost.")) e.preventDefault()
  }

  const patch = (next: Partial<EditorState>) => setState((s) => (s ? { ...s, ...next } : s))
  const setBlocks = (update: (prev: EditorBlock[]) => EditorBlock[]) => setState((s) => (s ? { ...s, blocks: update(s.blocks) } : s))

  // A failed refetch keeps the email on screen; only a failed first load gives up.
  if (query.isError && !email) return <Unavailable error={query.error} />
  if (!email || !state || !draft) return <EditorSkeleton />

  const subject = editing ? state.subject : email.subject
  const from = fromLine(email)

  const menu = (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" className="h-9 w-9" aria-label="More options">
          <EllipsisVertical className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem disabled={duplicate.isPending} onSelect={() => void onDuplicate()}>
          <Copy /> Duplicate
        </DropdownMenuItem>
        {status !== "sending" && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem destructive onSelect={() => setDialog("delete")}>
              <Trash2 /> Delete
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )

  const actions = editing ? (
    <>
      <Button variant="outline" size="sm" disabled={!dirty || put.isPending} onClick={() => void save()}>
        {put.isPending ? (
          <Loader2 className="mr-1.5 h-4 w-4 animate-spin" />
        ) : dirty ? (
          <Save className="mr-1.5 h-4 w-4" />
        ) : (
          <Check className="mr-1.5 h-4 w-4" />
        )}
        {dirty ? "Save" : "Saved"}
      </Button>
      <Button variant="outline" size="sm" onClick={() => setDialog("test")}>
        <MailCheck className="mr-1.5 h-4 w-4" /> Send a test
      </Button>
      {status === "scheduled" && (
        <Button variant="outline" size="sm" disabled={unschedule.isPending} onClick={() => void onUnschedule()}>
          <CalendarX2 className="mr-1.5 h-4 w-4" /> Unschedule
        </Button>
      )}
      <Button size="sm" onClick={() => setDialog("schedule")}>
        <CalendarClock className="mr-1.5 h-4 w-4" /> {status === "scheduled" ? "Reschedule" : "Schedule"}
      </Button>
      {menu}
    </>
  ) : status === "scheduled" ? (
    <>
      <Button variant="outline" size="sm" onClick={() => setDialog("test")}>
        <MailCheck className="mr-1.5 h-4 w-4" /> Send a test
      </Button>
      <Button variant="outline" size="sm" disabled={unschedule.isPending} onClick={() => void onUnschedule()}>
        {unschedule.isPending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <CalendarX2 className="mr-1.5 h-4 w-4" />}
        Unschedule
      </Button>
      <Button size="sm" onClick={onEdit}>
        <Pencil className="mr-1.5 h-4 w-4" /> Edit
      </Button>
      {menu}
    </>
  ) : (
    <>
      <Button variant="outline" size="sm" disabled={duplicate.isPending} onClick={() => void onDuplicate()}>
        <Copy className="mr-1.5 h-4 w-4" /> Duplicate
      </Button>
      {status !== "sending" && (
        <Button variant="ghost" size="icon" className="h-9 w-9 text-muted-foreground hover:text-red-600" aria-label="Delete" onClick={() => setDialog("delete")}>
          <Trash2 className="h-4 w-4" />
        </Button>
      )}
    </>
  )

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader className="gap-4 sm:flex-row sm:items-start sm:justify-between">
          <div className="min-w-0 space-y-2">
            <Link
              href="/crm/mass-emails"
              onClick={confirmLeave}
              className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground"
            >
              <ArrowLeft className="h-3 w-3" /> Mass email
            </Link>
            <CardTitle role="heading" aria-level={2} className="flex items-start gap-2 leading-tight">
              <Mail className="mt-0.5 h-6 w-6 shrink-0 text-muted-foreground" aria-hidden />
              <span className={cn("min-w-0 break-words", !subject && "text-muted-foreground")}>{subject || "No subject yet"}</span>
            </CardTitle>
            <CardDescription className="flex flex-wrap items-center gap-2">
              <MassEmailStatusBadge status={status} />
              <span>{whenLine(email)}</span>
              {status === "scheduled" && editing && <span>· Saved changes go out with it.</span>}
              {unsaved && <span className="font-medium text-amber-700 dark:text-amber-300">· Unsaved changes</span>}
            </CardDescription>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>
        </CardHeader>
      </Card>

      {lost && <ErrorNote>{NO_LONGER_EDITABLE} Changes you hadn&apos;t saved aren&apos;t in it.</ErrorNote>}
      {status === "failed" && !email.last_error && <ErrorNote>Sending failed. The delivery report shows who it reached.</ErrorNote>}

      {editing ? (
        <>
          {/* On narrow screens the form and the preview take turns. */}
          <Tabs value={pane} onValueChange={(v) => setPane(v as "edit" | "preview")} className="lg:hidden">
            <TabsList className="grid w-full grid-cols-2">
              <TabsTrigger value="edit">Edit</TabsTrigger>
              <TabsTrigger value="preview">Preview</TabsTrigger>
            </TabsList>
          </Tabs>
          <div className="grid items-start gap-6 lg:grid-cols-2 2xl:grid-cols-[minmax(0,7fr)_minmax(0,6fr)]">
            <div className={cn("min-w-0 space-y-6", pane !== "edit" && "hidden lg:block")}>
              <DetailsCard state={state} onChange={patch} from={from} />
              <RecipientsCard state={state} onChange={patch} />
              <BlocksCard
                blocks={state.blocks}
                setBlocks={setBlocks}
                onImportHtml={() => setDialog("import")}
                onStartFrom={() => setDialog("previous")}
              />
            </div>
            <div className={cn("min-w-0 lg:sticky lg:top-0", pane !== "preview" && "hidden lg:block")}>
              <PreviewCard
                html={live.query.data?.html}
                pending={live.query.isPending}
                updating={live.waiting || live.query.isFetching}
                error={live.query.isError ? live.query.error : null}
                subject={state.subject}
                preheader={state.preheader}
                from={from}
                description="As it will look, updated as you type."
              />
            </div>
          </div>
        </>
      ) : (
        <>
          {hasDeliveryReport(status) && <DeliveryReport email={email} />}
          <div className="grid items-start gap-6 lg:grid-cols-2">
            <div className="min-w-0 space-y-6">
              <DetailsReadOnly email={email} />
              <RecipientsReadOnly email={email} live={statusEditable} />
            </div>
            <PreviewCard
              html={saved.data}
              pending={saved.isPending}
              updating={saved.isFetching && !saved.isPending}
              error={saved.isError ? saved.error : null}
              subject={email.subject}
              preheader={email.preheader}
              from={from}
              description={statusEditable ? "As it will go out." : "As it went out."}
            />
          </div>
        </>
      )}

      <TestSendDialog
        open={dialog === "test"}
        onOpenChange={(open) => setDialog(open ? "test" : "")}
        emailId={id}
        subject={subject}
        unsaved={editing && unsaved}
        save={saveQuietly}
      />
      <ScheduleDialog
        open={dialog === "schedule"}
        onOpenChange={(open) => setDialog(open ? "schedule" : "")}
        // Once scheduled it's locked again, until "Edit".
        onScheduled={() => setUnlocked(false)}
        emailId={id}
        draft={draft}
        scheduledAt={status === "scheduled" ? email.scheduled_at : undefined}
        unsaved={unsaved}
        save={saveQuietly}
      />
      <ImportHtmlDialog
        open={dialog === "import"}
        onOpenChange={(open) => setDialog(open ? "import" : "")}
        hasContent={state.blocks.length > 0}
        onImport={(html, mode) => {
          const block = keyed({ type: "html", html })
          setBlocks((prev) => (mode === "replace" ? [block] : [...prev, block]))
        }}
      />
      <PreviousEmailDialog
        open={dialog === "previous"}
        onOpenChange={(open) => setDialog(open ? "previous" : "")}
        currentId={id}
        onPick={(from) =>
          patch({
            subject: from.subject ?? "",
            preheader: from.preheader ?? "",
            headline: from.headline ?? "",
            blocks: (from.blocks ?? []).map(keyed),
          })
        }
      />
      <DeleteEmailDialog
        open={dialog === "delete"}
        onOpenChange={(open) => setDialog(open ? "delete" : "")}
        status={status}
        busy={remove.isPending}
        onConfirm={() => void onDelete()}
      />
    </div>
  )
}

function EditorSkeleton() {
  return (
    <div className="space-y-6">
      <Skeleton className="h-28 w-full rounded-xl" />
      <div className="grid gap-6 lg:grid-cols-2">
        <div className="space-y-6">
          <Skeleton className="h-72 rounded-xl" />
          <Skeleton className="h-48 rounded-xl" />
        </div>
        <Skeleton className="h-[32rem] rounded-xl" />
      </div>
    </div>
  )
}
