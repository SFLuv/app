"use client"

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import {
  AlertTriangle,
  Archive,
  ArrowLeft,
  Download,
  EllipsisVertical,
  ExternalLink,
  Flag,
  Forward,
  Inbox as InboxIcon,
  Link2,
  Loader2,
  Mail,
  Maximize2,
  Paperclip,
  Pencil,
  Plus,
  Reply,
  ReplyAll,
  RotateCw,
  ShieldAlert,
  ShieldCheck,
  Star,
  Tag,
  Trash2,
  Undo2,
  X,
} from "lucide-react"
import { toast as sonnerToast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card } from "@/components/ui/card"
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import {
  MAIL_MAX_ATTACHMENT_BYTES,
  addressLabel,
  decodeMimeWords,
  formatBytes,
  isShortcutEvent,
  mailDate,
  mailDateLong,
  messageText,
  parseAddress,
  useAttachmentFiles,
  useConnectGmail,
  useDiscardDraft,
  useMailLink,
  useMailModify,
  useMailUnlink,
  type MailAction,
} from "@/components/crm/inbox-shared"
import { ComposeMailDialog, type ComposeDraft } from "@/components/crm/mail-compose"
import { SafeMailBody } from "@/components/crm/mail-thread-card"
import { Avatar, RecordLink, crmErrorMessage } from "@/components/crm/parts"
import { RecordPicker } from "@/components/crm/record-picker"
import { useToast } from "@/hooks/use-toast"
import type { CrmRecordRef } from "@/lib/crm/api"
import { CrmError } from "@/lib/crm/client"
import {
  useCrmMailOverview,
  useCrmMailSendAs,
  useCrmMailThread,
  type CrmMailLabel,
  type CrmMailParsedMessage,
  type CrmMailThreadDetail,
} from "@/lib/crm/mail"
import { cn } from "@/lib/utils"

/**
 * One thread, read live from Gmail: its messages (mail HTML only ever drawn
 * through SafeMailBody), what it's linked to, and replying, forwarding and
 * filing it.
 */

const hasLabel = (m: CrmMailParsedMessage, label: string) => (m.labels ?? []).includes(label)

function reSubject(subject: string) {
  return /^\s*re:/i.test(subject) ? subject : `Re: ${subject}`.trim()
}

function fwdSubject(subject: string) {
  return /^\s*(fwd?|fw):/i.test(subject) ? subject : `Fwd: ${subject}`.trim()
}

function replyQuote(m: CrmMailParsedMessage) {
  const text = messageText(m)
  return `On ${mailDateLong(m.date)}, ${m.from} wrote:\n${text
    .split("\n")
    .map((line) => (line ? `> ${line}` : ">"))
    .join("\n")}`
}

function forwardQuote(m: CrmMailParsedMessage) {
  const lines = [
    "---------- Forwarded message ---------",
    `From: ${m.from}`,
    `Date: ${mailDateLong(m.date)}`,
    `Subject: ${m.subject}`,
    `To: ${m.to.map(decodeMimeWords).join(", ")}`,
  ]
  if (m.cc.length > 0) lines.push(`Cc: ${m.cc.map(decodeMimeWords).join(", ")}`)
  return `${lines.join("\n")}\n\n${messageText(m)}`
}

/** A suggested contact: one click links the thread to them. */
export function SuggestionChip({ record, pending, disabled, onLink }: { record: CrmRecordRef; pending?: boolean; disabled?: boolean; onLink: () => void }) {
  return (
    <button
      type="button"
      onClick={onLink}
      disabled={disabled || pending}
      title={`Link this thread to ${record.title}`}
      className="inline-flex max-w-full items-center gap-1 rounded-full border border-dashed border-primary/45 bg-primary/5 px-2 py-0.5 text-xs font-medium text-primary transition-colors hover:bg-primary/10 disabled:opacity-60"
    >
      {pending ? <Loader2 className="h-3 w-3 shrink-0 animate-spin" /> : <Plus className="h-3 w-3 shrink-0" />}
      <span className="truncate">Suggested: {record.title}</span>
    </button>
  )
}

/** Linking from the inbox, with what it means said each time. */
export function useLinkThread() {
  const link = useMailLink()
  const { toast } = useToast()
  const [pending, setPending] = useState<string | null>(null)
  const run = async (accountId: number, threadId: string, records: CrmRecordRef[]) => {
    if (records.length === 0) return
    const id = `${accountId}:${threadId}:${records.map((r) => `${r.kind}:${r.id}`).join(",")}`
    setPending(id)
    try {
      await link.mutateAsync({ accountId, threadId, records })
      const names = records.map((r) => r.title).join(", ")
      toast({ title: `Linked to ${names}`, description: "Anyone who can see it can now read this thread." })
    } catch (err) {
      const denied = err instanceof CrmError && (err.status === 403 || err.status === 404)
      toast({
        title: "Couldn't link the thread",
        description: denied ? "Linking mail needs edit access to the record, and you can only view it." : crmErrorMessage(err),
        variant: "destructive",
      })
    } finally {
      setPending(null)
    }
  }
  const isPending = (accountId: number, threadId: string, record: CrmRecordRef) =>
    pending !== null && pending.startsWith(`${accountId}:${threadId}:`) && pending.includes(`${record.kind}:${record.id}`)
  return { run, isPending, busy: pending !== null }
}

export function MailThreadPane({
  accountId,
  threadId,
  accountEmail,
  showAccount,
  listMessageCount,
  onClose,
  mode = "pane",
  onExpand,
}: {
  accountId: number
  threadId: string
  accountEmail?: string
  showAccount: boolean
  /** The list's count, so a reply arriving while the thread is open is fetched. */
  listMessageCount?: number
  onClose: () => void
  /** "pane" beside the inbox list, closed with an X; "page" on its own page, left with a back arrow. */
  mode?: "pane" | "page"
  /** Beside the list: open this thread on its own page. */
  onExpand?: () => void
}) {
  const detail = useCrmMailThread(accountId, threadId)
  const frame = { mode, onExpand }
  const { connect, pending: connecting } = useConnectGmail()

  if (detail.isPending) {
    return (
      <PaneFrame onClose={onClose} {...frame}>
        <div className="space-y-4 p-4" aria-busy="true" aria-label="Loading the thread">
          <Skeleton className="h-6 w-2/3" />
          <Skeleton className="h-16 w-full rounded-lg" />
          <Skeleton className="h-40 w-full" />
        </div>
      </PaneFrame>
    )
  }

  if (detail.isError) {
    const err = detail.error
    const needsAuth = err instanceof CrmError && err.status === 409
    const gone = err instanceof CrmError && err.status === 404
    return (
      <PaneFrame onClose={onClose} {...frame}>
        <div className="p-8 text-center">
          <AlertTriangle className="mx-auto h-6 w-6 text-muted-foreground" />
          <p className="mt-2 font-medium">
            {gone ? "This thread isn't in Gmail any more" : needsAuth ? "This account needs to be connected again" : "This thread couldn't load"}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">{crmErrorMessage(err)}</p>
          <div className="mt-4 flex justify-center gap-2">
            {needsAuth ? (
              <Button size="sm" onClick={() => void connect(accountEmail)} disabled={connecting}>
                {connecting ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <RotateCw className="mr-1.5 h-4 w-4" />}
                Reconnect
              </Button>
            ) : !gone ? (
              <Button size="sm" variant="outline" onClick={() => void detail.refetch()}>
                Try again
              </Button>
            ) : null}
          </div>
        </div>
      </PaneFrame>
    )
  }

  return (
    <ThreadView
      key={`${accountId}:${threadId}`}
      detail={detail.data}
      showAccount={showAccount}
      listMessageCount={listMessageCount}
      refetch={() => void detail.refetch()}
      refetching={detail.isFetching}
      onClose={onClose}
      frame={frame}
    />
  )
}

interface ThreadFrame {
  mode?: "pane" | "page"
  onExpand?: () => void
}

/**
 * The thread's frame: a header band with the close button (or, on its own
 * page, a back arrow) at its top left and the thread's actions, over a body
 * that scrolls on its own, so the list beside it stays where it was.
 */
function PaneFrame({
  onClose,
  toolbar,
  children,
  mode = "pane",
  onExpand,
}: { onClose: () => void; toolbar?: ReactNode; children: ReactNode } & ThreadFrame) {
  const page = mode === "page"
  return (
    <Card className="flex h-full min-h-[20rem] flex-col overflow-hidden">
      <div className="flex min-h-12 shrink-0 items-center gap-1 border-b border-border/70 bg-header/80 px-2 py-1.5">
        <Button
          variant="ghost"
          size="icon"
          className="h-9 w-9"
          onClick={onClose}
          aria-label={page ? "Back" : "Close the thread"}
          title={page ? "Back (u)" : "Close the thread (u)"}
        >
          {page ? <ArrowLeft className="h-4 w-4" /> : <X className="h-4 w-4" />}
        </Button>
        {!page && onExpand && (
          <Button
            variant="ghost"
            size="icon"
            className="h-9 w-9"
            onClick={onExpand}
            aria-label="Open on its own page"
            title="Open on its own page (or double-click it in the list)"
          >
            <Maximize2 className="h-4 w-4" />
          </Button>
        )}
        {toolbar}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>
    </Card>
  )
}

function ThreadView({
  detail,
  showAccount,
  listMessageCount,
  refetch,
  refetching,
  onClose,
  frame,
}: {
  detail: CrmMailThreadDetail
  showAccount: boolean
  listMessageCount?: number
  refetch: () => void
  refetching: boolean
  onClose: () => void
  frame?: ThreadFrame
}) {
  const { account_id: accountId, thread_id: threadId } = detail
  const modify = useMailModify()
  const sendAs = useCrmMailSendAs(accountId)
  const overview = useCrmMailOverview()
  const discard = useDiscardDraft()
  const { fetchFile } = useAttachmentFiles()
  const { toast } = useToast()
  const [compose, setCompose] = useState<ComposeDraft | null>(null)
  const [forwarding, setForwarding] = useState(false)

  const messages = detail.messages
  const sent = messages.filter((m) => !hasLabel(m, "DRAFT"))
  const drafts = messages.filter((m) => hasLabel(m, "DRAFT"))
  const last = sent[sent.length - 1]
  const subject = messages[0]?.subject || last?.subject || ""
  const starred = messages.some((m) => hasLabel(m, "STARRED"))
  const important = messages.some((m) => hasLabel(m, "IMPORTANT"))
  const inInbox = messages.some((m) => hasLabel(m, "INBOX"))
  const inTrash = messages.some((m) => hasLabel(m, "TRASH"))
  const inSpam = messages.some((m) => hasLabel(m, "SPAM"))

  // The person's own labels in this account, and which this thread has.
  const accountLabels: CrmMailLabel[] = overview.data?.accounts.find((a) => a.account_id === accountId)?.labels ?? []
  const threadLabels = accountLabels.filter((l) => messages.some((m) => hasLabel(m, l.id)))

  // Opening an unread thread reads it, once.
  const marked = useRef(false)
  useEffect(() => {
    if (marked.current) return
    if (messages.some((m) => hasLabel(m, "UNREAD"))) {
      marked.current = true
      void modify(accountId, threadId, "read")
    }
  }, [messages, accountId, threadId, modify])

  // New mail in this thread shows up in the list first; fetch it here too.
  const seenCount = useRef(messages.length)
  useEffect(() => {
    if (listMessageCount && listMessageCount > seenCount.current && listMessageCount > messages.length) {
      seenCount.current = listMessageCount
      refetch()
    }
  }, [listMessageCount, messages.length, refetch])

  /** Every address this account sends as, so replies don't go back to ourselves. */
  const mine = useMemo(() => {
    const set = new Set([detail.account_email.toLowerCase()])
    for (const s of sendAs.data ?? []) set.add(s.sendAsEmail.toLowerCase())
    return set
  }, [detail.account_email, sendAs.data])

  const replyDraft = (m: CrmMailParsedMessage, all: boolean): ComposeDraft => {
    const fromMe = mine.has(m.from_email.toLowerCase()) || hasLabel(m, "SENT")
    const seen = new Set(mine)
    const keep = (list: string[]) =>
      list.filter((raw) => {
        const a = parseAddress(raw)
        if (!a) return false
        const e = a.email.toLowerCase()
        if (seen.has(e)) return false
        seen.add(e)
        return true
      })
    const to = fromMe ? keep(m.to) : keep([m.from])
    const cc = all ? keep(fromMe ? m.cc : [...m.to, ...m.cc]) : []
    // Reply from the address the mail came to, when it's one of ours.
    const preferFrom = fromMe ? [m.from_email] : [...m.to, ...m.cc].map((raw) => parseAddress(raw)?.email ?? "").filter((e) => mine.has(e.toLowerCase()))
    return {
      account: accountId,
      from: preferFrom,
      to,
      cc,
      subject: reSubject(m.subject || subject),
      quote: replyQuote(m),
      quoteKind: "reply",
      reply_to: { thread_id: threadId, message_id: m.id },
      alreadyLinked: detail.crm_thread_id > 0 ? detail.linked : undefined,
    }
  }

  const reply = (m: CrmMailParsedMessage, all: boolean) => setCompose(replyDraft(m, all))
  const canReplyAll = (m: CrmMailParsedMessage) => {
    const d = replyDraft(m, true)
    return (d.to?.length ?? 0) + (d.cc?.length ?? 0) > 1
  }

  const forward = async (m: CrmMailParsedMessage) => {
    let attachments: File[] = []
    const total = m.attachments.reduce((sum, att) => sum + (att.size || 0), 0)
    if (total > MAIL_MAX_ATTACHMENT_BYTES) {
      toast({
        title: "The attachments are too large to forward from here",
        description: `They come to ${formatBytes(total)}, over the 24 MB limit, so the message is forwarded without them.`,
        variant: "warning",
      })
    } else if (m.attachments.length > 0) {
      setForwarding(true)
      try {
        attachments = await Promise.all(m.attachments.map((att) => fetchFile(accountId, m.id, att)))
      } catch (err) {
        toast({
          title: "The attachments couldn't be added",
          description: `${crmErrorMessage(err)}. The message is forwarded without them.`,
          variant: "warning",
        })
      } finally {
        setForwarding(false)
      }
    }
    setCompose({ account: accountId, subject: fwdSubject(m.subject || subject), quote: forwardQuote(m), quoteKind: "forward", attachments })
  }

  const file = async (action: MailAction) => {
    // Archiving, trashing, reporting spam and marking unread move on to the list.
    onClose()
    const ok = await modify(accountId, threadId, action)
    if (!ok) return
    const undo: Partial<Record<MailAction, [MailAction, string]>> = {
      archive: ["unarchive", "Archived"],
      trash: ["untrash", "Moved to trash"],
      spam: ["unspam", "Reported as spam"],
    }
    const back = undo[action]
    if (back) {
      // sonner directly, for the Undo button the app's toast helper doesn't offer.
      sonnerToast.success(back[1], {
        action: { label: "Undo", onClick: () => void modify(accountId, threadId, back[0]) },
      })
    }
  }

  /** Picks a draft up again in the composer, attachments and all. */
  const editDraft = async (m: CrmMailParsedMessage) => {
    let attachments: File[] = []
    const total = m.attachments.reduce((sum, att) => sum + (att.size || 0), 0)
    if (m.attachments.length > 0 && total <= MAIL_MAX_ATTACHMENT_BYTES) {
      setForwarding(true)
      try {
        attachments = await Promise.all(m.attachments.map((att) => fetchFile(accountId, m.id, att)))
      } catch (err) {
        toast({ title: "The draft's attachments couldn't be added", description: crmErrorMessage(err), variant: "warning" })
      } finally {
        setForwarding(false)
      }
    }
    // A reply draft answers the last message before it.
    const before = sent.filter((x) => new Date(x.date).getTime() <= new Date(m.date).getTime())
    const answered = before[before.length - 1] ?? last
    setCompose({
      account: accountId,
      from: m.from_email ? [m.from_email] : undefined,
      to: m.to,
      cc: m.cc,
      bcc: m.bcc ?? [],
      subject: m.subject,
      body: messageText(m),
      reply_to: answered ? { thread_id: threadId, message_id: answered.id } : undefined,
      draft: { message_id: m.id },
      attachments,
      alreadyLinked: detail.crm_thread_id > 0 ? detail.linked : undefined,
    })
  }

  const discardDraft = async (m: CrmMailParsedMessage) => {
    if (!window.confirm("Discard this draft? Gmail deletes it for good.")) return
    try {
      await discard.mutateAsync({ accountId, messageId: m.id })
      toast({ title: "Draft discarded" })
      if (sent.length === 0) onClose()
    } catch (err) {
      toast({ title: "Couldn't discard the draft", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const toggleLabel = (l: CrmMailLabel) => void modify(accountId, threadId, threadLabels.some((t) => t.id === l.id) ? "unlabel" : "label", l.id)

  // Shortcuts for the open thread; the list has its own.
  const keys = useRef({ reply: () => {}, replyAll: () => {}, forward: () => {}, archive: () => {}, trash: () => {}, spam: () => {}, star: () => {}, unread: () => {} })
  keys.current = {
    reply: () => last && reply(last, false),
    replyAll: () => last && reply(last, canReplyAll(last)),
    forward: () => last && void forward(last),
    archive: () => inInbox && !inTrash && !inSpam && void file("archive"),
    trash: () => !inTrash && void file("trash"),
    spam: () => !inSpam && !inTrash && void file("spam"),
    star: () => void modify(accountId, threadId, starred ? "unstar" : "star"),
    unread: () => void file("unread"),
  }
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!isShortcutEvent(e)) return
      const k = keys.current
      const run = (fn: () => void) => {
        e.preventDefault()
        fn()
      }
      if (e.key === "U" && e.shiftKey) return run(k.unread)
      switch (e.key) {
        case "r":
          return run(k.reply)
        case "a":
          return run(k.replyAll)
        case "f":
          return run(k.forward)
        case "e":
          return run(k.archive)
        case "#":
          return run(k.trash)
        case "!":
          return run(k.spam)
        case "s":
          return run(k.star)
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [])

  const gmailUrl = `https://mail.google.com/mail/u/${encodeURIComponent(detail.account_email)}/#all/${encodeURIComponent(threadId)}`

  const toolbar = (
    <div className="ml-auto flex items-center gap-0.5">
      <IconButton label={starred ? "Unstar" : "Star"} onClick={() => void modify(accountId, threadId, starred ? "unstar" : "star")}>
        <Star className={cn("h-4 w-4", starred && "fill-amber-400 text-amber-500")} />
      </IconButton>
      <IconButton label="Mark unread" onClick={() => void file("unread")}>
        <Mail className="h-4 w-4" />
      </IconButton>
      {inTrash ? (
        <IconButton label="Take out of the trash" onClick={() => void modify(accountId, threadId, "untrash")}>
          <Undo2 className="h-4 w-4" />
        </IconButton>
      ) : inSpam ? (
        <IconButton label="Not spam" onClick={() => void modify(accountId, threadId, "unspam")}>
          <ShieldCheck className="h-4 w-4" />
        </IconButton>
      ) : inInbox ? (
        <IconButton label="Archive" onClick={() => void file("archive")}>
          <Archive className="h-4 w-4" />
        </IconButton>
      ) : (
        <IconButton label="Move to inbox" onClick={() => void modify(accountId, threadId, "unarchive")}>
          <InboxIcon className="h-4 w-4" />
        </IconButton>
      )}
      {!inTrash && !inSpam && (
        <IconButton label="Report spam" onClick={() => void file("spam")}>
          <ShieldAlert className="h-4 w-4" />
        </IconButton>
      )}
      {!inTrash && (
        <IconButton label="Move to trash" onClick={() => void file("trash")}>
          <Trash2 className="h-4 w-4" />
        </IconButton>
      )}
      {accountLabels.length > 0 && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon" className="h-9 w-9" aria-label="Labels" title="Labels">
              <Tag className="h-4 w-4" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuLabel>Label as</DropdownMenuLabel>
            {accountLabels.map((l) => (
              <DropdownMenuCheckboxItem
                key={l.id}
                checked={threadLabels.some((t) => t.id === l.id)}
                onSelect={(e) => e.preventDefault()}
                onCheckedChange={() => toggleLabel(l)}
              >
                <LabelSwatch label={l} />
                <span className="truncate">{l.name}</span>
              </DropdownMenuCheckboxItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" className="h-9 w-9" aria-label="More">
            <EllipsisVertical className="h-4 w-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-48">
          {last && (
            <>
              <DropdownMenuItem onSelect={() => reply(last, false)}>
                <Reply /> Reply
              </DropdownMenuItem>
              {canReplyAll(last) && (
                <DropdownMenuItem onSelect={() => reply(last, true)}>
                  <ReplyAll /> Reply all
                </DropdownMenuItem>
              )}
              <DropdownMenuItem onSelect={() => void forward(last)} disabled={forwarding}>
                <Forward /> Forward
              </DropdownMenuItem>
              <DropdownMenuSeparator />
            </>
          )}
          <DropdownMenuItem onSelect={() => void modify(accountId, threadId, important ? "unimportant" : "important")}>
            <Flag /> {important ? "Mark not important" : "Mark important"}
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={refetch}>
            <RotateCw /> Refresh
          </DropdownMenuItem>
          <DropdownMenuItem asChild>
            <a href={gmailUrl} target="_blank" rel="noreferrer noopener">
              <ExternalLink /> Open in Gmail
            </a>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )

  return (
    <PaneFrame onClose={onClose} toolbar={toolbar} {...frame}>
      <div className="space-y-3 border-b px-3 py-3 sm:px-4">
        <div className="flex items-start gap-2">
          <h2 className="min-w-0 flex-1 break-words text-xl font-semibold tracking-tight">{subject || "(no subject)"}</h2>
          {refetching && <Loader2 className="mt-1.5 h-4 w-4 shrink-0 animate-spin text-muted-foreground" aria-label="Refreshing" />}
        </div>
        {(showAccount || inTrash || inSpam || important || sent.length === 0 || threadLabels.length > 0) && (
          <div className="flex flex-wrap items-center gap-1.5">
            {showAccount && <Badge variant="outline">{detail.account_email}</Badge>}
            {inTrash && <Badge variant="destructive">In the trash</Badge>}
            {inSpam && <Badge variant="destructive">Spam</Badge>}
            {sent.length === 0 && <Badge variant="warning">Draft</Badge>}
            {important && (
              <Badge variant="outline" className="gap-1">
                <Flag className="h-3 w-3 fill-amber-400 text-amber-500" /> Important
              </Badge>
            )}
            {threadLabels.map((l) => (
              <span
                key={l.id}
                className="inline-flex max-w-full items-center gap-1 rounded-full border px-2 py-0.5 text-xs"
                style={l.background_color ? { backgroundColor: l.background_color, borderColor: l.background_color, color: l.text_color } : undefined}
              >
                <span className="truncate">{l.name}</span>
                <button type="button" aria-label={`Remove the label ${l.name}`} title={`Remove the label ${l.name}`} className="-mr-0.5 rounded-full opacity-70 hover:opacity-100" onClick={() => toggleLabel(l)}>
                  <X className="h-3 w-3" />
                </button>
              </span>
            ))}
          </div>
        )}
        {inSpam && (
          <div className="flex flex-wrap items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20" role="status">
            <ShieldAlert className="h-4 w-4 shrink-0 text-destructive" />
            <span className="min-w-0 flex-1">Gmail put this in spam. Be careful with its links and attachments.</span>
            <Button size="sm" variant="outline" onClick={() => void modify(accountId, threadId, "unspam")}>
              <ShieldCheck className="mr-1.5 h-4 w-4" /> Not spam
            </Button>
          </div>
        )}
        <ThreadRecords detail={detail} />
      </div>

      <div>
        {messages.map((m, i) => (
          <MessageItem
            key={m.id}
            message={m}
            accountId={accountId}
            startOpen={i === messages.length - 1}
            actions={
              hasLabel(m, "DRAFT") ? (
                <DraftActions onEdit={() => void editDraft(m)} onDiscard={() => void discardDraft(m)} busy={forwarding || discard.isPending} />
              ) : m === last ? null : (
                <MessageActions
                  onReply={() => reply(m, false)}
                  onReplyAll={canReplyAll(m) ? () => reply(m, true) : undefined}
                  onForward={() => void forward(m)}
                  forwarding={forwarding}
                />
              )
            }
          />
        ))}
      </div>

      {last ? (
        <div className="flex flex-wrap gap-2 border-t px-3 py-3 sm:px-4">
          <Button variant="outline" size="sm" onClick={() => reply(last, false)}>
            <Reply className="mr-1.5 h-4 w-4" /> Reply
          </Button>
          {canReplyAll(last) && (
            <Button variant="outline" size="sm" onClick={() => reply(last, true)}>
              <ReplyAll className="mr-1.5 h-4 w-4" /> Reply all
            </Button>
          )}
          <Button variant="outline" size="sm" onClick={() => void forward(last)} disabled={forwarding}>
            {forwarding ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Forward className="mr-1.5 h-4 w-4" />}
            Forward
          </Button>
        </div>
      ) : drafts.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2 border-t px-3 py-3 sm:px-4">
          <span className="mr-auto text-sm text-muted-foreground">This is a draft.</span>
          <DraftActions onEdit={() => void editDraft(drafts[drafts.length - 1])} onDiscard={() => void discardDraft(drafts[drafts.length - 1])} busy={forwarding || discard.isPending} />
        </div>
      ) : null}

      <ComposeMailDialog open={compose !== null} onOpenChange={(open) => !open && setCompose(null)} initial={compose ?? undefined} />
    </PaneFrame>
  )
}

function LabelSwatch({ label }: { label: CrmMailLabel }) {
  return (
    <span
      className={cn("h-2.5 w-2.5 shrink-0 rounded-full border", !label.background_color && "border-muted-foreground/50")}
      style={label.background_color ? { backgroundColor: label.background_color, borderColor: label.background_color } : undefined}
      aria-hidden
    />
  )
}

function DraftActions({ onEdit, onDiscard, busy }: { onEdit: () => void; onDiscard: () => void; busy: boolean }) {
  return (
    <div className="flex flex-wrap gap-1">
      <Button variant="outline" size="sm" className="h-8 px-2.5 text-xs" onClick={onEdit} disabled={busy}>
        {busy ? <Loader2 className="mr-1 h-3.5 w-3.5 animate-spin" /> : <Pencil className="mr-1 h-3.5 w-3.5" />} Edit draft
      </Button>
      <Button variant="ghost" size="sm" className="h-8 px-2.5 text-xs" onClick={onDiscard} disabled={busy}>
        <Trash2 className="mr-1 h-3.5 w-3.5" /> Discard
      </Button>
    </div>
  )
}

function IconButton({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <Button variant="ghost" size="icon" className="h-9 w-9" onClick={onClick} aria-label={label} title={label}>
      {children}
    </Button>
  )
}

/** What the thread is on, what it could be on, and linking it. */
function ThreadRecords({ detail }: { detail: CrmMailThreadDetail }) {
  const { run, isPending, busy } = useLinkThread()
  const unlink = useMailUnlink()
  const { toast } = useToast()
  const [unlinking, setUnlinking] = useState<string | null>(null)
  const { account_id: accountId, thread_id: threadId } = detail

  const doUnlink = async (r: CrmRecordRef) => {
    if (!window.confirm(`Take this thread off ${r.title}? People who can see ${r.title} won't find it there any more.`)) return
    setUnlinking(`${r.kind}:${r.id}`)
    try {
      await unlink.mutateAsync({ crmThreadId: detail.crm_thread_id, record: r })
      toast({ title: `Unlinked from ${r.title}` })
    } catch (err) {
      toast({ title: "Couldn't unlink the thread", description: crmErrorMessage(err), variant: "destructive" })
    } finally {
      setUnlinking(null)
    }
  }

  return (
    <div className="space-y-2 rounded-lg border bg-header/40 p-3">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-xs font-medium text-muted-foreground">Linked to</span>
        {detail.linked.length === 0 && <span className="text-xs text-muted-foreground">no records</span>}
        {detail.linked.map((r) => {
          const key = `${r.kind}:${r.id}`
          return (
            <span key={key} className="inline-flex max-w-full items-center gap-1 rounded-full border bg-card px-2 py-0.5 text-xs">
              <RecordLink record={r} className="text-xs" />
              {detail.crm_thread_id > 0 && (
                <button
                  type="button"
                  aria-label={`Unlink from ${r.title}`}
                  title={`Unlink from ${r.title}`}
                  className="-mr-0.5 rounded-full text-muted-foreground hover:text-foreground disabled:opacity-50"
                  disabled={unlinking !== null}
                  onClick={() => void doUnlink(r)}
                >
                  {unlinking === key ? <Loader2 className="h-3 w-3 animate-spin" /> : <X className="h-3 w-3" />}
                </button>
              )}
            </span>
          )
        })}
        <RecordPicker
          kinds={["contact", "company", "deal"]}
          exclude={detail.linked}
          onPick={(r) => void run(accountId, threadId, [r])}
          trigger={
            <button
              type="button"
              aria-label="Link to a record"
              title="Link to a record"
              className="inline-flex h-6 w-6 items-center justify-center rounded-full border border-dashed text-primary hover:bg-muted disabled:opacity-50"
              disabled={busy}
            >
              <Link2 className="h-3 w-3" />
            </button>
          }
        />
      </div>
      {detail.suggested.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          {detail.suggested.map((r) => (
            <SuggestionChip
              key={`${r.kind}:${r.id}`}
              record={r}
              pending={isPending(accountId, threadId, r)}
              disabled={busy}
              onLink={() => void run(accountId, threadId, [r])}
            />
          ))}
          {detail.suggested.length > 1 && (
            <button
              type="button"
              className="text-xs font-medium text-primary hover:underline disabled:opacity-50"
              disabled={busy}
              onClick={() => void run(accountId, threadId, detail.suggested)}
            >
              Link all {detail.suggested.length}
            </button>
          )}
        </div>
      )}
      <p className="text-xs text-muted-foreground">
        {detail.linked.length > 0
          ? "Saved in the CRM: anyone who can see these records can read this thread."
          : "Only you can read this thread here. Linking it saves it on the record, where anyone who can see the record can read it."}
      </p>
    </div>
  )
}

function MessageActions({
  onReply,
  onReplyAll,
  onForward,
  forwarding,
}: {
  onReply: () => void
  onReplyAll?: () => void
  onForward: () => void
  forwarding: boolean
}) {
  return (
    <div className="flex flex-wrap gap-1">
      <Button variant="ghost" size="sm" className="h-8 px-2 text-xs" onClick={onReply}>
        <Reply className="mr-1 h-3.5 w-3.5" /> Reply
      </Button>
      {onReplyAll && (
        <Button variant="ghost" size="sm" className="h-8 px-2 text-xs" onClick={onReplyAll}>
          <ReplyAll className="mr-1 h-3.5 w-3.5" /> Reply all
        </Button>
      )}
      <Button variant="ghost" size="sm" className="h-8 px-2 text-xs" onClick={onForward} disabled={forwarding}>
        <Forward className="mr-1 h-3.5 w-3.5" /> Forward
      </Button>
    </div>
  )
}

function MessageItem({
  message,
  accountId,
  startOpen,
  actions,
}: {
  message: CrmMailParsedMessage
  accountId: number
  startOpen: boolean
  actions: ReactNode
}) {
  const [open, setOpen] = useState(startOpen)
  const { download, busy } = useAttachmentFiles()
  const from = parseAddress(message.from)
  const fromLabel = from?.name || from?.email || message.from || "Unknown sender"
  const draft = hasLabel(message, "DRAFT")
  const recipients = [
    message.to.length > 0 ? `to ${message.to.map(addressLabel).join(", ")}` : "",
    message.cc.length > 0 ? `cc ${message.cc.map(addressLabel).join(", ")}` : "",
  ]
    .filter(Boolean)
    .join(" · ")

  return (
    <article className="border-b border-border/70 last:border-b-0">
      <button
        type="button"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="flex w-full items-start gap-3 px-3 py-3 text-left hover:bg-muted/30 sm:px-4"
      >
        <Avatar name={fromLabel} size="md" />
        <span className="min-w-0 flex-1">
          <span className="flex items-baseline justify-between gap-2">
            <span className="min-w-0 truncate text-sm font-semibold">
              {fromLabel}
              {draft && <span className="ml-1.5 text-xs font-medium text-amber-600 dark:text-amber-400">Draft</span>}
            </span>
            <span className="shrink-0 text-xs text-muted-foreground" title={mailDateLong(message.date)}>
              {mailDate(message.date)}
            </span>
          </span>
          {open ? (
            <span className="block truncate text-xs text-muted-foreground" title={[...message.to, ...message.cc].map(decodeMimeWords).join(", ")}>
              {from?.email && from.email !== fromLabel ? `${from.email} ` : ""}
              {recipients}
            </span>
          ) : (
            <span className="block truncate text-xs text-muted-foreground">{message.snippet}</span>
          )}
        </span>
      </button>
      {open && (
        <div className="space-y-3 px-3 pb-4 sm:px-4 sm:pl-16">
          <SafeMailBody html={message.body_html} text={message.body_text || message.snippet} />
          {message.attachments.length > 0 && (
            <ul className="flex flex-wrap gap-2" aria-label="Attachments">
              {message.attachments.map((att) => (
                <li key={att.id} className="max-w-full">
                  <button
                    type="button"
                    onClick={() => void download(accountId, message.id, att)}
                    disabled={busy === att.id}
                    title={`Download ${att.name || "the attachment"}`}
                    className="inline-flex max-w-full items-center gap-1.5 rounded-lg border bg-card px-2.5 py-1.5 text-xs transition-colors hover:bg-muted disabled:opacity-60"
                  >
                    {busy === att.id ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" /> : <Paperclip className="h-3.5 w-3.5 shrink-0" />}
                    <span className="truncate font-medium">{att.name || "attachment"}</span>
                    <span className="shrink-0 text-muted-foreground">{formatBytes(att.size)}</span>
                    <Download className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {actions}
        </div>
      )}
    </article>
  )
}
