"use client"

import { useEffect, useMemo, useRef, useState, type ClipboardEvent, type KeyboardEvent, type MutableRefObject, type ReactNode } from "react"
import { AlertTriangle, FileText, Loader2, Mail, Paperclip, Plus, RotateCw, Send, Users, X } from "lucide-react"

import { badgeVariants } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Textarea } from "@/components/ui/textarea"
import { useCrmCan } from "@/components/crm/crm-shell"
import {
  MAIL_MAX_ATTACHMENT_BYTES,
  MailSetupProblem,
  formatAddress,
  formatBytes,
  isEmail,
  parseAddress,
  splitAddresses,
  useConnectGmail,
  useMailCallbackNotice,
  type MailAddress,
} from "@/components/crm/inbox-shared"
import { KindIcon, crmErrorMessage } from "@/components/crm/parts"
import { RecordPicker, useDebounced } from "@/components/crm/record-picker"
import { useToast } from "@/hooks/use-toast"
import {
  LEVEL,
  formatMoney,
  useCrmMeta,
  useCrmSearch,
  useCrmWrite,
  type CrmPerson,
  type CrmRecord,
  type CrmRecordDetail,
  type CrmRecordRef,
} from "@/lib/crm/api"
import { CrmError } from "@/lib/crm/client"
import {
  fileToBase64,
  fillMergeFields,
  useCrmMailAccounts,
  useCrmMailSendAs,
  useCrmMailTemplates,
  type CrmMailAccount,
  type CrmMailSendRequest,
  type CrmMailTemplate,
} from "@/lib/crm/mail"
import { cn } from "@/lib/utils"

/**
 * Writing mail from the CRM: the compose dialog (new mail, replies, forwards)
 * and the "Email" button on record pages. Mail goes out through the person's
 * own Gmail; a thread linked to records on sending is saved on them, where
 * anyone who can see the record can read it.
 */

export interface ComposeDraft {
  account?: number
  /** Addresses to send from, best first; the first the account can send as is chosen. */
  from?: string[]
  to?: string[]
  cc?: string[]
  bcc?: string[]
  subject?: string
  body?: string
  /** The message replied to or forwarded, kept below what's written. */
  quote?: string
  quoteKind?: "reply" | "forward"
  reply_to?: { thread_id: string; message_id: string }
  /** The Gmail draft being finished: saving replaces it, sending discards it. */
  draft?: { message_id: string }
  /** Records to put the thread on once it's sent. */
  links?: CrmRecordRef[]
  /** Records the thread is on already; a reply sent from here is added to them. */
  alreadyLinked?: CrmRecordRef[]
  attachments?: File[]
}

type Problem = { field?: string; message: string; reconnect?: string }

const FIELD_LABELS: Record<string, string> = {
  to: "To",
  cc: "Cc",
  bcc: "Bcc",
  from: "From",
  subject: "Subject",
  body: "Message",
  attachments: "Attachments",
  reply_to: "Reply",
  records: "Linked records",
}

function toAddresses(list?: string[]) {
  const out: MailAddress[] = []
  for (const raw of list ?? []) {
    const a = parseAddress(raw)
    if (a && !out.some((o) => o.email.toLowerCase() === a.email.toLowerCase())) out.push(a)
  }
  return out
}

function escapeHtml(text: string) {
  return text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;")
}

/** A minimal HTML twin of the plain text, so line breaks survive in every client. */
function textToHtml(text: string) {
  return `<div dir="auto">${escapeHtml(text).replace(/\r?\n/g, "<br>")}</div>`
}

/** A Gmail signature (HTML) as the plain text it's sent as. */
function signatureText(html: string) {
  if (!html.trim()) return ""
  // A parsed document is inert: nothing in it runs or loads.
  const doc = new DOMParser().parseFromString(html.replace(/<br\s*\/?>/gi, "\n").replace(/<\/(p|div|tr|li)>/gi, "$&\n"), "text/html")
  doc.querySelectorAll("style, script, head, title").forEach((n) => n.remove())
  return (doc.body?.textContent ?? "").replace(/[ \t]+\n/g, "\n").replace(/\n{3,}/g, "\n\n").trim()
}

function problemFrom(err: unknown, accountEmail?: string): Problem {
  const message = crmErrorMessage(err)
  if (err instanceof CrmError) {
    if (err.status === 422) {
      try {
        const parsed = JSON.parse(err.message) as { field?: string }
        const field = parsed.field || undefined
        const clean = field && message.startsWith(`${field}: `) ? message.slice(field.length + 2) : message
        return { field, message: clean }
      } catch {
        // plain text
      }
    }
    if (err.status === 409) return { message, reconnect: accountEmail }
  }
  return { message }
}

function contactEmails(r: CrmRecord | undefined): string[] {
  const list = r?.emails
  return Array.isArray(list) ? list.filter((e): e is string => typeof e === "string" && e.trim() !== "") : []
}

function str(v: unknown) {
  return typeof v === "string" && v.trim() ? v : undefined
}

/**
 * Merge values from the record the mail is written from. On an organization
 * or deal, "the contact" is the linked contact the mail is addressed to, or
 * the only linked contact; with several and no match it's left to the
 * template's fallback rather than guessed.
 */
function mergeValues(record: CrmRecordDetail | undefined, me: CrmPerson | undefined, fromEmail: string, firstTo?: MailAddress) {
  const values: Record<string, string | undefined> = { "me.name": me?.name, "me.email": fromEmail || me?.email }
  if (!record) return values
  const contacts = record.linked?.contact?.items ?? []
  const companies = record.linked?.company?.items ?? []
  const deals = record.linked?.deal?.items ?? []
  const target = firstTo?.email.toLowerCase()

  const contact =
    record.kind === "contact"
      ? record
      : (contacts.find((c) => target && contactEmails(c).some((e) => e.toLowerCase() === target)) ?? (contacts.length === 1 ? contacts[0] : undefined))
  if (contact) {
    const emails = contactEmails(contact)
    values["contact.first_name"] = str(contact.first_name)
    values["contact.last_name"] = str(contact.last_name)
    values["contact.full_name"] = [str(contact.first_name), str(contact.last_name)].filter(Boolean).join(" ") || undefined
    values["contact.email"] = (target && emails.find((e) => e.toLowerCase() === target)) || emails[0]
  }

  values["organization.name"] =
    record.kind === "company" ? record.title : (record.company?.title ?? (companies.length === 1 ? companies[0].title : undefined))

  const deal = record.kind === "deal" ? record : deals.length === 1 ? deals[0] : undefined
  if (deal) {
    values["deal.name"] = deal.title
    const cents = typeof deal.amount_cents === "number" ? deal.amount_cents : undefined
    values["deal.amount"] = cents === undefined ? undefined : formatMoney(cents, str(deal.currency) || "USD")
  }
  return values
}

/** Merge fields in `text` that will come out blank: no value and no fallback. */
function unfilledFields(text: string, values: Record<string, string | undefined>) {
  const out = new Set<string>()
  for (const m of text.matchAll(/\{\{\s*([a-z_.]+)\s*(\|[^}]*)?\}\}/gi)) {
    const key = m[1].toLowerCase()
    if (!m[2] && !values[key]?.trim()) out.add(key)
  }
  return Array.from(out)
}

// ── The dialog ───────────────────────────────────────────────────────────────

export function ComposeMailDialog({
  open,
  onOpenChange,
  initial,
  record,
  onSent,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  initial?: ComposeDraft
  /** The record it's written from, for merge fields. */
  record?: CrmRecordDetail
  onSent?: (result: { thread_id: string }) => void
}) {
  const can = useCrmCan()
  const dirty = useRef(false)
  const busy = useRef(false)

  if (!can.mail) return null

  const change = (next: boolean) => {
    if (next) {
      onOpenChange(true)
      return
    }
    if (busy.current) return
    if (dirty.current && !window.confirm("Discard this email? It hasn't been sent or saved.")) return
    dirty.current = false
    onOpenChange(false)
  }

  const title = initial?.draft ? "Edit draft" : initial?.quoteKind === "forward" ? "Forward" : initial?.reply_to ? "Reply" : "New email"

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent className="flex max-h-[calc(100dvh-1rem)] max-w-[calc(100vw-1rem)] flex-col gap-3 overflow-hidden p-4 sm:max-w-2xl sm:p-6">
        <DialogHeader className="pr-8 text-left">
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="sr-only">Write an email and send it from your Gmail.</DialogDescription>
        </DialogHeader>
        {open && (
          <ComposeForm
            initial={initial}
            record={record}
            dirtyRef={dirty}
            busyRef={busy}
            onDone={(threadId) => {
              dirty.current = false
              onOpenChange(false)
              if (threadId) onSent?.({ thread_id: threadId })
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

function ComposeForm({
  initial,
  record,
  dirtyRef,
  busyRef,
  onDone,
}: {
  initial?: ComposeDraft
  record?: CrmRecordDetail
  dirtyRef: MutableRefObject<boolean>
  busyRef: MutableRefObject<boolean>
  onDone: (threadId?: string) => void
}) {
  const { toast } = useToast()
  const meta = useCrmMeta()
  const accountsQuery = useCrmMailAccounts()
  const templates = useCrmMailTemplates()
  const { connect, pending: connecting } = useConnectGmail()

  const isReply = Boolean(initial?.reply_to)
  const active = (accountsQuery.data?.accounts ?? []).filter((a) => a.status === "active")
  const [accountId, setAccountId] = useState<number | null>(initial?.account ?? null)
  // A reply stays in the account its thread is in; Gmail can't thread it anywhere else.
  const choosable = isReply ? active.filter((a) => a.id === initial?.account) : active
  const account = choosable.find((a) => a.id === accountId) ?? choosable[0]
  const sendAs = useCrmMailSendAs(account?.id ?? null)
  const [from, setFrom] = useState<string | null>(null)

  const [to, setTo] = useState<MailAddress[]>(() => toAddresses(initial?.to))
  const [cc, setCc] = useState<MailAddress[]>(() => toAddresses(initial?.cc))
  const [bcc, setBcc] = useState<MailAddress[]>(() => toAddresses(initial?.bcc))
  const [showCc, setShowCc] = useState((initial?.cc?.length ?? 0) > 0)
  const [showBcc, setShowBcc] = useState((initial?.bcc?.length ?? 0) > 0)
  const [subject, setSubject] = useState(initial?.subject ?? "")
  const [body, setBody] = useState(initial?.body ?? "")
  const [quote, setQuote] = useState<string | null>(initial?.quote ?? null)
  const [showQuote, setShowQuote] = useState(initial?.quoteKind === "forward")
  const [files, setFiles] = useState<File[]>(initial?.attachments ?? [])
  const [links, setLinks] = useState<CrmRecordRef[]>(initial?.links ?? [])
  const [problem, setProblem] = useState<Problem | null>(null)
  const [templateNote, setTemplateNote] = useState<string | null>(null)
  const [preparing, setPreparing] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)

  const send = useCrmWrite((crm, req: CrmMailSendRequest) => crm.post<{ message_id: string; thread_id: string }>("/crm/mail/send", req))
  const saveDraft = useCrmWrite((crm, req: CrmMailSendRequest) => crm.post<{ draft_id: string; thread_id: string }>("/crm/mail/drafts", req))
  const busy = preparing || send.isPending || saveDraft.isPending
  useEffect(() => {
    busyRef.current = busy
  }, [busy, busyRef])

  const touch = () => {
    dirtyRef.current = true
    setProblem(null)
  }

  // ── From ──
  const fromOptions = useMemo(() => {
    if (!account) return []
    // The server sends verificationStatus too; an alias still pending can't send.
    const list = (sendAs.data ?? []).filter((s) => s.verificationStatus !== "pending")
    const options = list.map((s) => ({ email: s.sendAsEmail, name: s.displayName, isDefault: s.isDefault }))
    if (!options.some((o) => o.email.toLowerCase() === account.email.toLowerCase())) {
      options.unshift({ email: account.email, name: "", isDefault: options.length === 0 })
    }
    return options
  }, [account, sendAs.data])
  const preferred = (initial?.account === account?.id ? (initial?.from ?? []) : [])
    .map((e) => fromOptions.find((o) => o.email.toLowerCase() === e.toLowerCase()))
    .find(Boolean)
  const fromEmail =
    (from && fromOptions.find((o) => o.email === from)?.email) || preferred?.email || fromOptions.find((o) => o.isDefault)?.email || account?.email || ""

  // ── Signature ──
  // The From address's Gmail signature goes under what's written, as Gmail
  // does. A draft being finished has it in its text already.
  const [signed, setSigned] = useState(!initial?.draft)
  const signatureHtml = (sendAs.data ?? []).find((s) => s.sendAsEmail.toLowerCase() === fromEmail.toLowerCase())?.signature ?? ""
  const signature = useMemo(() => signatureText(signatureHtml), [signatureHtml])

  // ── Size ──
  const totalBytes = files.reduce((sum, f) => sum + f.size, 0)
  const tooBig = totalBytes > MAIL_MAX_ATTACHMENT_BYTES

  const addFiles = (list: FileList | null) => {
    if (!list || list.length === 0) return
    touch()
    setFiles((prev) => [
      ...prev,
      ...Array.from(list).filter((f) => !prev.some((p) => p.name === f.name && p.size === f.size && p.lastModified === f.lastModified)),
    ])
  }

  const applyTemplate = (t: CrmMailTemplate) => {
    if (body.trim() && !window.confirm(`Replace what you've written with "${t.name}"?`)) return
    const values = mergeValues(record, meta.data?.me, fromEmail, to[0])
    const missing = unfilledFields(`${isReply ? "" : t.subject}\n${t.body}`, values)
    setBody(fillMergeFields(t.body, values))
    // A reply keeps its "Re:" subject, so it stays in the same conversation.
    if (!isReply && t.subject.trim()) setSubject(fillMergeFields(t.subject, values))
    setTemplateNote(
      missing.length > 0
        ? `Nothing to fill ${missing.map((f) => `{{${f}}}`).join(", ")} with here, so ${missing.length === 1 ? "it was" : "they were"} left blank. Check the text before sending.`
        : null,
    )
    touch()
  }

  const check = (mode: "send" | "draft"): Problem | null => {
    if (!account) return { message: "Connect a Gmail account to send from." }
    const all = [...to, ...cc, ...bcc]
    // A draft can wait for its recipients.
    if (all.length === 0 && mode === "send") return { field: "to", message: "Add at least one recipient." }
    for (const [field, list] of [
      ["to", to],
      ["cc", cc],
      ["bcc", bcc],
    ] as const) {
      const bad = list.find((a) => !isEmail(a.email))
      if (bad) return { field, message: `"${bad.email}" isn't an email address.` }
    }
    if (all.length > 100) return { field: "to", message: "An email can go to at most 100 people." }
    if (tooBig) return { field: "attachments", message: `Attachments can be at most 24 MB together; these are ${formatBytes(totalBytes)}.` }
    return null
  }

  const build = async (): Promise<CrmMailSendRequest> => {
    const own = body.replace(/\s+$/, "")
    const withSignature = signed && signature ? `${own}\n\n-- \n${signature}` : own
    const text = quote ? `${withSignature}\n\n${quote}` : withSignature
    const attachments = await Promise.all(
      files.map(async (f) => ({ name: f.name, mime: f.type || "application/octet-stream", data: await fileToBase64(f) })),
    )
    return {
      account_id: account!.id,
      from: fromEmail,
      to: to.map(formatAddress),
      cc: cc.map(formatAddress),
      bcc: bcc.map(formatAddress),
      subject: subject.trim(),
      body_text: text,
      body_html: textToHtml(text),
      reply_to: initial?.reply_to,
      draft: initial?.draft,
      links: links.map((l) => ({ kind: l.kind, id: l.id })),
      attachments,
    }
  }

  const submit = async (mode: "send" | "draft") => {
    if (busy) return
    const issue = check(mode)
    if (issue) {
      setProblem(issue)
      return
    }
    if (mode === "send" && !subject.trim() && !window.confirm("Send this without a subject?")) return
    setPreparing(true)
    let req: CrmMailSendRequest
    try {
      req = await build()
    } catch {
      setPreparing(false)
      setProblem({ field: "attachments", message: "An attachment couldn't be read. Remove it and attach it again." })
      return
    }
    setPreparing(false)
    try {
      if (mode === "send") {
        const res = await send.mutateAsync(req)
        toast({
          title: "Sent",
          description: links.length > 0 ? `The thread is on ${links.map((l) => l.title).join(", ")}.` : undefined,
        })
        onDone(res.thread_id)
      } else {
        await saveDraft.mutateAsync(req)
        toast({
          title: "Draft saved in Gmail",
          description:
            links.length > 0
              ? "It's under Drafts, where you can finish it. A draft doesn't keep the records you picked; pick them again when you send it."
              : "It's under Drafts, where you can finish it.",
        })
        onDone()
      }
    } catch (err) {
      setProblem(problemFrom(err, account?.email))
    }
  }

  // Ctrl/Cmd+Enter sends. Blurring first turns a half-typed address into a
  // chip; the send runs once that has rendered, with the latest state.
  const submitRef = useRef(submit)
  useEffect(() => {
    submitRef.current = submit
  })
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault()
      if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
      setTimeout(() => void submitRef.current("send"), 0)
    }
  }

  // ── No account to send from ──
  if (accountsQuery.isPending) {
    return (
      <div className="space-y-3" aria-busy="true">
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-40 w-full" />
      </div>
    )
  }
  if (accountsQuery.isError) {
    return (
      <div className="space-y-4 text-sm">
        <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
          <AlertTriangle className="h-4 w-4 flex-shrink-0" />
          <span>Your Gmail accounts couldn&apos;t load: {crmErrorMessage(accountsQuery.error)}</span>
        </div>
        <Button variant="outline" size="sm" onClick={() => void accountsQuery.refetch()}>
          <RotateCw className="mr-1.5 h-4 w-4" /> Try again
        </Button>
      </div>
    )
  }
  if (!account) {
    const data = accountsQuery.data
    const stale = (data.accounts ?? []).find((a) => a.status === "needs_auth" && (!isReply || a.id === initial?.account))
    return (
      <div className="space-y-4 text-sm">
        {!data.configured && !stale ? (
          <MailSetupProblem problem={data.setup_problem} />
        ) : (
          <>
            <p className="text-muted-foreground">
              {stale
                ? `${stale.email} needs to be connected again before you can send from it.`
                : `Connect your ${data.domain || "sfluv.org"} Gmail account to send mail from the CRM.`}
            </p>
            <Button onClick={() => void connect(stale?.email)} disabled={connecting || !data.configured}>
              {connecting ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Mail className="mr-1.5 h-4 w-4" />}
              {stale ? "Reconnect" : "Connect Gmail"}
            </Button>
          </>
        )}
      </div>
    )
  }

  const addressProblem = problem && (problem.field === "to" || problem.field === "cc" || problem.field === "bcc" || problem.field === "from")
  const fromValue = `${account.id}|${fromEmail}`
  const templateList = templates.data ?? []

  return (
    <>
      <div className="-mx-4 min-h-0 flex-1 overflow-y-auto px-4 sm:-mx-6 sm:px-6" onKeyDown={onKeyDown}>
        <div className="space-y-2.5 pb-1">
          <div className="flex items-center gap-2">
            <span className="w-10 shrink-0 text-sm text-muted-foreground">From</span>
            {choosable.length === 1 && fromOptions.length <= 1 ? (
              <span className="min-w-0 truncate text-sm">{fromEmail}</span>
            ) : (
              <Select
                value={fromValue}
                disabled={busy}
                onValueChange={(v) => {
                  const cut = v.indexOf("|")
                  const id = Number(v.slice(0, cut))
                  const email = v.slice(cut + 1)
                  touch()
                  if (id !== account.id) {
                    setAccountId(id)
                    setFrom(null)
                  } else {
                    setFrom(email)
                  }
                }}
              >
                <SelectTrigger className="h-9 min-w-0 flex-1" aria-label="Send from">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {choosable.map((acc: CrmMailAccount) =>
                    acc.id === account.id ? (
                      fromOptions.map((o) => (
                        <SelectItem key={`${acc.id}|${o.email}`} value={`${acc.id}|${o.email}`}>
                          {o.name ? `${o.name} <${o.email}>` : o.email}
                        </SelectItem>
                      ))
                    ) : (
                      <SelectItem key={`${acc.id}|${acc.email}`} value={`${acc.id}|${acc.email}`}>
                        {acc.email}
                      </SelectItem>
                    ),
                  )}
                </SelectContent>
              </Select>
            )}
          </div>

          <AddressField
            label="To"
            value={to}
            onChange={(next) => {
              touch()
              setTo(next)
            }}
            invalid={problem?.field === "to"}
            autoFocus={to.length === 0}
            disabled={busy}
            trailing={
              <span className="flex shrink-0 gap-1 self-start pt-1">
                {!showCc && (
                  <button type="button" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setShowCc(true)}>
                    Cc
                  </button>
                )}
                {!showBcc && (
                  <button type="button" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setShowBcc(true)}>
                    Bcc
                  </button>
                )}
              </span>
            }
          />
          {showCc && (
            <AddressField
              label="Cc"
              value={cc}
              onChange={(next) => {
                touch()
                setCc(next)
              }}
              invalid={problem?.field === "cc"}
              disabled={busy}
            />
          )}
          {showBcc && (
            <AddressField
              label="Bcc"
              value={bcc}
              onChange={(next) => {
                touch()
                setBcc(next)
              }}
              invalid={problem?.field === "bcc"}
              disabled={busy}
            />
          )}
          {addressProblem && <FieldProblem problem={problem} />}

          <Input
            value={subject}
            onChange={(e) => {
              touch()
              setSubject(e.target.value)
            }}
            placeholder="Subject"
            aria-label="Subject"
            disabled={busy}
            maxLength={900}
          />

          <Textarea
            value={body}
            onChange={(e) => {
              touch()
              setBody(e.target.value)
            }}
            placeholder="Write your email"
            aria-label="Message"
            rows={9}
            disabled={busy}
            autoFocus={to.length > 0}
            className="min-h-[180px] resize-y"
          />
          {templateNote && (
            <div className="flex items-start gap-2 rounded-lg bg-yellow-50 p-3 text-xs text-yellow-800 dark:bg-yellow-900/20 dark:text-yellow-300">
              <AlertTriangle className="mt-px h-3.5 w-3.5 flex-shrink-0" />
              <span>{templateNote}</span>
            </div>
          )}
          {signature && (
            <div className="rounded-lg border border-dashed px-3 py-2 text-xs">
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium text-muted-foreground">{signed ? "Your signature is added below" : "No signature"}</span>
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  className="h-auto p-0 text-xs"
                  disabled={busy}
                  onClick={() => {
                    touch()
                    setSigned(!signed)
                  }}
                >
                  {signed ? "Leave it off" : "Add it"}
                </Button>
              </div>
              {signed && <p className="mt-1 whitespace-pre-wrap break-words text-muted-foreground">-- {"\n"}{signature}</p>}
            </div>
          )}

          {quote !== null && (
            <div className="space-y-1.5 border-t pt-2">
              <div className="flex items-center justify-between gap-2">
                <button
                  type="button"
                  className="text-xs font-medium text-muted-foreground hover:text-foreground"
                  onClick={() => setShowQuote(!showQuote)}
                  aria-expanded={showQuote}
                >
                  {showQuote ? "Hide" : "Show"} the {initial?.quoteKind === "forward" ? "forwarded" : "quoted"} message
                </button>
                <button
                  type="button"
                  className="text-xs text-muted-foreground hover:text-destructive"
                  onClick={() => {
                    touch()
                    setQuote(null)
                  }}
                >
                  Remove it
                </button>
              </div>
              {showQuote && (
                <Textarea
                  value={quote}
                  onChange={(e) => {
                    touch()
                    setQuote(e.target.value)
                  }}
                  aria-label="Quoted message"
                  rows={7}
                  disabled={busy}
                  className="resize-y text-xs text-muted-foreground"
                />
              )}
            </div>
          )}

          {files.length > 0 && (
            <div className="space-y-1.5">
              <ul className="flex flex-wrap gap-1.5">
                {files.map((f, i) => (
                  <li
                    key={`${f.name}-${f.size}-${f.lastModified}-${i}`}
                    className={cn(badgeVariants({ variant: "secondary" }), "max-w-full gap-1.5 font-normal")}
                  >
                    <Paperclip className="h-3 w-3 shrink-0 text-muted-foreground" />
                    <span className="truncate font-medium">{f.name}</span>
                    <span className="shrink-0 text-muted-foreground">{formatBytes(f.size)}</span>
                    <button
                      type="button"
                      className="shrink-0 text-muted-foreground hover:text-foreground"
                      aria-label={`Remove ${f.name}`}
                      disabled={busy}
                      onClick={() => {
                        touch()
                        setFiles(files.filter((_, j) => j !== i))
                      }}
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </li>
                ))}
              </ul>
              <p className={cn("text-xs", tooBig ? "text-destructive" : "text-muted-foreground")}>
                {formatBytes(totalBytes)} of 24 MB{tooBig ? ". Remove some to send." : ""}
              </p>
            </div>
          )}
          {problem?.field === "attachments" && <FieldProblem problem={problem} />}

          <div className="rounded-lg border border-dashed px-3 py-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-xs font-medium text-muted-foreground">Linked to</span>
              {links.length === 0 && (initial?.alreadyLinked?.length ?? 0) === 0 && <span className="text-xs text-muted-foreground">no records</span>}
              {initial?.alreadyLinked?.map((r) => (
                <RecordChip key={`already-${r.kind}:${r.id}`} record={r} />
              ))}
              {links.map((r) => (
                <RecordChip
                  key={`${r.kind}:${r.id}`}
                  record={r}
                  onRemove={
                    busy
                      ? undefined
                      : () => {
                          touch()
                          setLinks(links.filter((l) => !(l.kind === r.kind && l.id === r.id)))
                        }
                  }
                />
              ))}
              <RecordPicker
                kinds={["contact", "company", "deal"]}
                exclude={[...links, ...(initial?.alreadyLinked ?? [])]}
                onPick={(r) => {
                  touch()
                  setLinks((prev) => (prev.some((l) => l.kind === r.kind && l.id === r.id) ? prev : [...prev, r]))
                }}
                trigger={
                  <Button type="button" variant="link" size="sm" className="h-auto gap-0.5 p-0 text-xs" disabled={busy}>
                    <Plus className="h-3 w-3" /> Add
                  </Button>
                }
              />
            </div>
            <p className="mt-1 text-xs text-muted-foreground">
              {links.length > 0 || (initial?.alreadyLinked?.length ?? 0) > 0
                ? "Once it's sent, the whole thread is saved on these records, and anyone who can see them can read it."
                : "Link it to put the thread on a record's timeline once it's sent. Anyone who can see that record can read it."}
            </p>
          </div>
          {problem?.field === "records" && <FieldProblem problem={problem} />}

          {problem && !addressProblem && problem.field !== "attachments" && problem.field !== "records" && (
            <div className="space-y-2">
              <FieldProblem problem={problem} />
              {problem.reconnect && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={connecting}
                  onClick={() => {
                    // Google's sign-in leaves this page, and this email isn't saved anywhere yet.
                    if (dirtyRef.current && !window.confirm("Reconnecting takes you to Google and back, and this email will be lost. Copy anything you need first. Go on?")) return
                    void connect(problem.reconnect)
                  }}
                >
                  {connecting ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <RotateCw className="mr-1.5 h-4 w-4" />}
                  Reconnect {problem.reconnect}
                </Button>
              )}
            </div>
          )}
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-1 border-t pt-3">
        <input
          ref={fileInput}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            addFiles(e.target.files)
            e.target.value = ""
          }}
        />
        <Button type="button" variant="ghost" size="sm" onClick={() => fileInput.current?.click()} disabled={busy} aria-label="Attach files">
          <Paperclip className="h-4 w-4 sm:mr-1.5" />
          <span className="hidden sm:inline">Attach</span>
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="ghost" size="sm" disabled={busy} aria-label="Use a template">
              <FileText className="h-4 w-4 sm:mr-1.5" />
              <span className="hidden sm:inline">Templates</span>
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="max-h-72 w-64 overflow-y-auto">
            <DropdownMenuLabel>Fill from a template</DropdownMenuLabel>
            <DropdownMenuSeparator />
            {templates.isPending ? (
              <DropdownMenuItem disabled>
                <Loader2 className="animate-spin" /> Loading…
              </DropdownMenuItem>
            ) : templates.isError ? (
              <DropdownMenuItem disabled>Templates couldn&apos;t load</DropdownMenuItem>
            ) : templateList.length === 0 ? (
              <DropdownMenuItem disabled className="whitespace-normal">
                No templates yet. Add them under Settings, Email templates.
              </DropdownMenuItem>
            ) : (
              templateList.map((t) => (
                <DropdownMenuItem key={t.id} onSelect={() => applyTemplate(t)}>
                  <span className="min-w-0">
                    <span className="block truncate">{t.name}</span>
                    {t.subject && <span className="block truncate text-xs text-muted-foreground">{t.subject}</span>}
                  </span>
                </DropdownMenuItem>
              ))
            )}
          </DropdownMenuContent>
        </DropdownMenu>
        <div className="ml-auto flex gap-2">
          <Button type="button" variant="outline" size="sm" onClick={() => void submit("draft")} disabled={busy}>
            {saveDraft.isPending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : null}
            Save draft
          </Button>
          <Button type="button" size="sm" onClick={() => void submit("send")} disabled={busy || tooBig} title="Send (Ctrl or Cmd + Enter)">
            {send.isPending || preparing ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Send className="mr-1.5 h-4 w-4" />}
            {send.isPending ? "Sending…" : "Send"}
          </Button>
        </div>
      </div>
    </>
  )
}

function FieldProblem({ problem }: { problem: Problem }) {
  const label = problem.field ? FIELD_LABELS[problem.field] : undefined
  return (
    <div role="alert" className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
      <AlertTriangle className="h-4 w-4 flex-shrink-0" />
      <span>
        {label ? <span className="font-medium">{label}: </span> : null}
        {problem.message}
      </span>
    </div>
  )
}

function RecordChip({ record, onRemove }: { record: CrmRecordRef; onRemove?: () => void }) {
  return (
    <span className={cn(badgeVariants({ variant: "outline" }), "max-w-full gap-1 font-medium")}>
      <KindIcon kind={record.kind} className="h-3 w-3 shrink-0 text-muted-foreground" />
      <span className="truncate">{record.title}</span>
      {onRemove && (
        <button
          type="button"
          onClick={onRemove}
          aria-label={`Don't link ${record.title}`}
          className="-mr-0.5 rounded-full text-muted-foreground hover:text-foreground"
        >
          <X className="h-3 w-3" />
        </button>
      )}
    </span>
  )
}

// ── Address chips ────────────────────────────────────────────────────────────

/**
 * Recipients as chips: type an address and press Enter or a comma, paste a
 * list, or pick one of the CRM's contacts as you type.
 */
function AddressField({
  label,
  value,
  onChange,
  invalid,
  autoFocus,
  disabled,
  trailing,
}: {
  label: string
  value: MailAddress[]
  onChange: (next: MailAddress[]) => void
  invalid?: boolean
  autoFocus?: boolean
  disabled?: boolean
  trailing?: ReactNode
}) {
  const [text, setText] = useState("")
  const [focused, setFocused] = useState(false)
  const [highlight, setHighlight] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const query = useDebounced(text.trim(), 200)
  const search = useCrmSearch(query, ["contact"], focused && query.length >= 2)

  const taken = new Set(value.map((a) => a.email.toLowerCase()))
  const suggestions =
    focused && text.trim().length >= 2
      ? (search.data?.items ?? []).filter((r) => r.subtitle && isEmail(r.subtitle) && !taken.has(r.subtitle.toLowerCase())).slice(0, 6)
      : []
  const active = Math.min(highlight, Math.max(suggestions.length - 1, 0))

  const add = (items: MailAddress[]) => {
    const next = [...value]
    for (const a of items) {
      if (!next.some((n) => n.email.toLowerCase() === a.email.toLowerCase())) next.push(a)
    }
    if (next.length !== value.length) onChange(next)
    setText("")
    setHighlight(0)
  }

  const commit = (raw: string) => {
    const parsed = splitAddresses(raw)
      .map(parseAddress)
      .filter((a): a is MailAddress => a !== null)
    if (parsed.length === 0) {
      setText("")
      return
    }
    add(parsed)
  }

  const pick = (r: CrmRecordRef) => add([{ name: r.title === r.subtitle ? "" : r.title, email: r.subtitle ?? "" }])

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown" && suggestions.length > 0) {
      e.preventDefault()
      setHighlight((active + 1) % suggestions.length)
    } else if (e.key === "ArrowUp" && suggestions.length > 0) {
      e.preventDefault()
      setHighlight((active - 1 + suggestions.length) % suggestions.length)
    } else if (e.key === "Enter" || e.key === "," || e.key === ";" || (e.key === "Tab" && text.trim())) {
      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) return // that's "send"
      if (!text.trim()) {
        if (e.key === "Enter") e.preventDefault()
        return
      }
      e.preventDefault()
      if ((e.key === "Enter" || e.key === "Tab") && suggestions[active]) pick(suggestions[active])
      else commit(text)
    } else if (e.key === "Backspace" && !text && value.length > 0) {
      onChange(value.slice(0, -1))
    }
  }

  const onPaste = (e: ClipboardEvent<HTMLInputElement>) => {
    const pasted = e.clipboardData.getData("text")
    if (/[,;\n]/.test(pasted) || splitAddresses(pasted).length > 1) {
      e.preventDefault()
      commit(text + pasted)
    }
  }

  return (
    <div className="relative">
      <div
        className={cn(
          "flex min-h-10 items-start gap-2 rounded-lg border border-input bg-card/90 px-3 py-1.5 shadow-sm focus-within:border-primary/55 focus-within:ring-2 focus-within:ring-ring/35",
          invalid && "border-destructive/60",
          disabled && "opacity-60",
        )}
        onClick={() => inputRef.current?.focus()}
      >
        <span className="w-7 shrink-0 pt-1 text-sm text-muted-foreground">{label}</span>
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
          {value.map((a) => {
            const ok = isEmail(a.email)
            return (
              <span
                key={a.email.toLowerCase()}
                title={a.name ? `${a.name} <${a.email}>` : a.email}
                className={cn(badgeVariants({ variant: ok ? "secondary" : "destructive" }), "max-w-full gap-1 font-normal")}
              >
                <span className="truncate">{a.name || a.email}</span>
                {!disabled && (
                  <button
                    type="button"
                    aria-label={`Remove ${a.email}`}
                    className="-mr-0.5 rounded-full opacity-70 hover:opacity-100"
                    onClick={(e) => {
                      e.stopPropagation()
                      onChange(value.filter((v) => v !== a))
                    }}
                  >
                    <X className="h-3 w-3" />
                  </button>
                )}
              </span>
            )
          })}
          <input
            ref={inputRef}
            value={text}
            disabled={disabled}
            autoFocus={autoFocus}
            aria-label={label}
            autoComplete="off"
            className="h-7 min-w-[8rem] flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
            placeholder={value.length === 0 ? "Name or email" : ""}
            onChange={(e) => {
              setText(e.target.value)
              setHighlight(0)
            }}
            onKeyDown={onKeyDown}
            onPaste={onPaste}
            onFocus={() => setFocused(true)}
            onBlur={() => {
              setFocused(false)
              if (text.trim()) commit(text)
            }}
          />
        </div>
        {trailing}
      </div>
      {suggestions.length > 0 && (
        <ul role="listbox" aria-label="Contacts" className="absolute left-0 right-0 top-full z-50 mt-1 overflow-hidden rounded-lg border bg-popover p-1 shadow-md">
          {suggestions.map((r, i) => (
            <li key={`${r.kind}:${r.id}`} role="option" aria-selected={i === active}>
              <button
                type="button"
                // Keeps focus in the input, so its blur doesn't commit the half-typed text first.
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => pick(r)}
                className={cn("flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm", i === active ? "bg-muted" : "hover:bg-muted")}
              >
                <KindIcon kind="contact" className="shrink-0 text-muted-foreground" />
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{r.title}</span>
                  <span className="block truncate text-xs text-muted-foreground">{r.subtitle}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

// ── On a record page ─────────────────────────────────────────────────────────

/** Who on this record mail can go to: a contact's addresses, an organization's and its people's, a deal's people. */
function recordAddresses(record: CrmRecordDetail): MailAddress[] {
  const out: MailAddress[] = []
  const add = (name: string, email: string | undefined) => {
    const clean = email?.trim()
    if (!clean || !isEmail(clean) || out.some((a) => a.email.toLowerCase() === clean.toLowerCase())) return
    out.push({ name: name.toLowerCase() === clean.toLowerCase() ? "" : name, email: clean })
  }
  if (record.kind === "contact") {
    for (const e of contactEmails(record)) add(record.title, e)
    return out
  }
  if (record.kind === "company") add(record.title, str(record.email))
  for (const c of record.linked?.contact?.items ?? []) add(c.title, contactEmails(c)[0])
  return out
}

/** The record page's "Email" button. */
export function RecordMailActions({ record }: { record: CrmRecordDetail }) {
  const can = useCrmCan()
  useMailCallbackNotice()
  const targets = useMemo(() => recordAddresses(record), [record])
  const show = can.mail && targets.length > 0
  const accounts = useCrmMailAccounts(show)
  const { connect, pending: connecting } = useConnectGmail()
  const [draft, setDraft] = useState<ComposeDraft | null>(null)

  if (!show) return null

  const button = (
    <Button variant="outline" size="sm" disabled={accounts.isPending}>
      {accounts.isPending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Mail className="mr-1.5 h-4 w-4" />}
      Email
    </Button>
  )
  if (accounts.isPending) return button

  const data = accounts.data
  const usable = (data?.accounts ?? []).filter((a) => a.status === "active")

  if (!data || usable.length === 0) {
    const stale = data?.accounts?.find((a) => a.status === "needs_auth")
    return (
      <Popover>
        <PopoverTrigger asChild>{button}</PopoverTrigger>
        <PopoverContent align="end" className="w-[min(20rem,calc(100vw-2rem))] space-y-3 text-sm">
          {accounts.isError ? (
            <>
              <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
                <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                <span>Your Gmail accounts couldn&apos;t load: {crmErrorMessage(accounts.error)}</span>
              </div>
              <Button size="sm" variant="outline" onClick={() => void accounts.refetch()}>
                <RotateCw className="mr-1.5 h-4 w-4" /> Try again
              </Button>
            </>
          ) : data && !data.configured && !stale ? (
            <MailSetupProblem problem={data.setup_problem} />
          ) : (
            <>
              <p className="font-medium">{stale ? "Reconnect Gmail to email from here" : "Connect Gmail to email from here"}</p>
              <p className="text-muted-foreground">
                {stale
                  ? `${stale.email} needs to be connected again.`
                  : `Mail goes out from your own ${data?.domain || "sfluv.org"} Gmail. You'll come back to this page once it's connected.`}
              </p>
              <Button size="sm" onClick={() => void connect(stale?.email)} disabled={connecting || (data && !data.configured)}>
                {connecting ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Mail className="mr-1.5 h-4 w-4" />}
                {stale ? "Reconnect" : "Connect Gmail"}
              </Button>
            </>
          )}
        </PopoverContent>
      </Popover>
    )
  }

  // Linking on send needs edit on the record; with less, the send would be refused.
  const links: CrmRecordRef[] = record.level >= LEVEL.edit ? [{ kind: record.kind, id: record.id, title: record.title }] : []
  const start = (list: MailAddress[]) => setDraft({ to: list.map(formatAddress), links })

  const dialog = (
    <ComposeMailDialog open={draft !== null} onOpenChange={(open) => !open && setDraft(null)} initial={draft ?? undefined} record={record} />
  )

  if (targets.length === 1) {
    return (
      <>
        <Button variant="outline" size="sm" onClick={() => start(targets)}>
          <Mail className="mr-1.5 h-4 w-4" /> Email
        </Button>
        {dialog}
      </>
    )
  }

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" size="sm">
            <Mail className="mr-1.5 h-4 w-4" /> Email
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-72 max-w-[calc(100vw-2rem)]">
          <DropdownMenuLabel>Write to</DropdownMenuLabel>
          {targets.map((a) => (
            <DropdownMenuItem key={a.email} onSelect={() => start([a])}>
              <span className="min-w-0">
                <span className="block truncate">{a.name || a.email}</span>
                {a.name && <span className="block truncate text-xs text-muted-foreground">{a.email}</span>}
              </span>
            </DropdownMenuItem>
          ))}
          {record.kind !== "contact" && targets.length <= 20 && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => start(targets)}>
                <Users /> All {targets.length} at once
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {dialog}
    </>
  )
}
