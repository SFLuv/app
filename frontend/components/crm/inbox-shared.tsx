"use client"

import { useCallback, useEffect, useState } from "react"
import { useQueryClient, type InfiniteData, type QueryKey } from "@tanstack/react-query"
import { AlertTriangle } from "lucide-react"

import { crmErrorMessage } from "@/components/crm/parts"
import { useToast } from "@/hooks/use-toast"
import { useCrmWrite, type CrmKind, type CrmRecordRef } from "@/lib/crm/api"
import { useCrmApi, useCrmKey } from "@/lib/crm/client"
import { attachmentPath, type CrmMailAttachmentInfo, type CrmMailThreadDetail, type CrmMailThreadsPage } from "@/lib/crm/mail"

/**
 * What the inbox, the compose dialog and the Gmail settings share: starting a
 * Google connection and reading its result, changing a thread's labels,
 * linking, downloads, and reading mail addresses.
 */

// ── Connecting Gmail ─────────────────────────────────────────────────────────

/** Where Google should send the person back to: this page, minus an earlier result. */
function returnPath() {
  const url = new URL(window.location.href)
  url.searchParams.delete("mail_connected")
  url.searchParams.delete("mail_error")
  const path = url.pathname + url.search
  return path.startsWith("/crm") ? path : "/crm/settings?section=mail"
}

/** Starts a Google sign-in for Gmail and sends the browser there. */
export function useConnectGmail() {
  const crm = useCrmApi()
  const { toast } = useToast()
  const [pending, setPending] = useState(false)

  // Coming back with the browser's back button restores this page as it was,
  // spinner and all.
  useEffect(() => {
    const reset = (e: PageTransitionEvent) => e.persisted && setPending(false)
    window.addEventListener("pageshow", reset)
    return () => window.removeEventListener("pageshow", reset)
  }, [])

  const connect = useCallback(
    async (loginHint?: string) => {
      setPending(true)
      try {
        const res = await crm.post<{ authorize_url: string }>("/crm/mail/connect", { return_to: returnPath(), login_hint: loginHint ?? "" })
        window.location.href = res.authorize_url
      } catch (err) {
        setPending(false)
        toast({ title: "Couldn't start connecting Gmail", description: crmErrorMessage(err), variant: "destructive" })
      }
    },
    [crm, toast],
  )

  return { connect, pending }
}

/**
 * Google comes back to the page that started the sign-in with
 * ?mail_connected=<email> or ?mail_error=<message>. This says what happened
 * and takes the parameter off the address, so a reload doesn't say it again.
 */
export function useMailCallbackNotice() {
  const { toast } = useToast()
  const client = useQueryClient()
  const key = useCrmKey()

  useEffect(() => {
    const url = new URL(window.location.href)
    const connected = url.searchParams.get("mail_connected")
    const error = url.searchParams.get("mail_error")
    if (connected === null && error === null) return
    url.searchParams.delete("mail_connected")
    url.searchParams.delete("mail_error")
    window.history.replaceState(null, "", url.pathname + url.search + url.hash)
    if (connected !== null) {
      toast({ title: "Gmail connected", description: connected ? `${connected} is connected to the CRM.` : undefined })
    } else {
      toast({ title: "Gmail wasn't connected", description: error || "Try again.", variant: "destructive" })
    }
    void client.invalidateQueries({ queryKey: key("mail") })
  }, [client, key, toast])
}

/** The server can't connect Gmail at all; says why, plainly. */
export function MailSetupProblem({ problem }: { problem?: string }) {
  const why = (problem || "the Google sign-in for the CRM isn't set up").trim()
  const sentence = `${why.charAt(0).toUpperCase()}${why.slice(1)}${/[.!?]$/.test(why) ? "" : "."}`
  return (
    <div className="flex gap-3 rounded-xl border border-amber-500/30 bg-amber-500/10 p-4 text-left text-sm" role="status">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
      <div className="min-w-0 space-y-1">
        <p className="font-medium text-black dark:text-white">Gmail can&apos;t be connected on this server yet</p>
        <p className="break-words text-muted-foreground">{sentence} Someone who runs the server needs to finish setting it up.</p>
      </div>
    </div>
  )
}

// ── Changing threads ─────────────────────────────────────────────────────────

export type MailAction =
  | "read"
  | "unread"
  | "star"
  | "unstar"
  | "important"
  | "unimportant"
  | "archive"
  | "unarchive"
  | "spam"
  | "unspam"
  | "trash"
  | "untrash"
  | "label"
  | "unlabel"

/** A thread, by account. */
export interface MailTarget {
  account_id: number
  thread_id: string
}

/** What an action does to a thread's labels. label is the label's id, for label and unlabel. */
export function relabel(labels: string[] | null | undefined, action: MailAction, label?: string): string[] {
  const set = new Set(labels ?? [])
  const add = (...l: string[]) => l.forEach((x) => set.add(x))
  const drop = (...l: string[]) => l.forEach((x) => set.delete(x))
  switch (action) {
    case "read":
      drop("UNREAD")
      break
    case "unread":
      add("UNREAD")
      break
    case "star":
      add("STARRED")
      break
    case "unstar":
      drop("STARRED")
      break
    case "important":
      add("IMPORTANT")
      break
    case "unimportant":
      drop("IMPORTANT")
      break
    case "archive":
      drop("INBOX")
      break
    case "unarchive":
      add("INBOX")
      break
    case "spam":
      add("SPAM")
      drop("INBOX")
      break
    case "unspam":
      drop("SPAM")
      add("INBOX")
      break
    case "trash":
      add("TRASH")
      break
    case "untrash":
      drop("TRASH")
      break
    case "label":
      if (label) add(label)
      break
    case "unlabel":
      if (label) drop(label)
      break
  }
  return Array.from(set)
}

/** Whether an action takes a thread out of the folder being looked at. */
function leavesFolder(folder: string | undefined, action: MailAction) {
  switch (action) {
    case "trash":
      return folder !== "trash"
    case "untrash":
      return folder === "trash"
    case "spam":
      return folder !== "spam"
    case "unspam":
      return folder === "spam"
    case "archive":
      return folder === "inbox"
    case "unstar":
      return folder === "starred"
    case "unimportant":
      return folder === "important"
    default:
      return false
  }
}

/** Moving a thread between folders, which the list is read again for. */
const MOVES: MailAction[] = ["archive", "unarchive", "spam", "unspam", "trash", "untrash", "label", "unlabel"]

/**
 * The screen changes first and the request follows, so starring or reading
 * doesn't wait on Gmail. Shared by one thread and many.
 */
function useOptimisticMail() {
  const key = useCrmKey()
  const client = useQueryClient()
  return useCallback(
    async (targets: MailTarget[], action: MailAction, label?: string) => {
      const listKey = key("mail", "threads")
      const hit = (item: MailTarget) => targets.some((t) => t.account_id === item.account_id && t.thread_id === item.thread_id)
      // A poll already on its way would put back what Gmail had a moment ago.
      // Only lists with data are stopped: stopping a first load would leave it empty.
      const shown = client
        .getQueriesData<InfiniteData<CrmMailThreadsPage>>({ queryKey: listKey })
        .filter(([, data]) => data)
        .map(([queryKey]) => queryKey)
      await Promise.all(shown.map((queryKey) => client.cancelQueries({ queryKey, exact: true })))
      for (const queryKey of shown) {
        const data = client.getQueryData<InfiniteData<CrmMailThreadsPage>>(queryKey)
        if (!data) continue
        const leaves = leavesFolder(folderOf(queryKey), action)
        client.setQueryData<InfiniteData<CrmMailThreadsPage>>(queryKey, {
          ...data,
          pages: data.pages.map((page) => ({
            ...page,
            items: page.items.flatMap((item) => {
              if (!hit(item)) return [item]
              if (leaves) return []
              const labels = relabel(item.labels, action, label)
              return [{ ...item, labels, unread: labels.includes("UNREAD"), starred: labels.includes("STARRED") }]
            }),
          })),
        })
      }
      for (const t of targets) {
        client.setQueryData<CrmMailThreadDetail>(key("mail", "thread", t.account_id, t.thread_id), (old) =>
          old ? { ...old, messages: old.messages.map((m) => ({ ...m, labels: relabel(m.labels, action, label) })) } : old,
        )
      }
    },
    [client, key],
  )
}

/** Reads the lists, counts and threads again after a change. */
function useMailRefresh() {
  const key = useCrmKey()
  const client = useQueryClient()
  return useCallback(
    (action: MailAction, targets: MailTarget[], failed: boolean) => {
      if (failed || MOVES.includes(action)) void client.invalidateQueries({ queryKey: key("mail", "threads") })
      void client.invalidateQueries({ queryKey: key("mail", "overview") })
      if (failed) for (const t of targets) void client.invalidateQueries({ queryKey: key("mail", "thread", t.account_id, t.thread_id) })
    },
    [client, key],
  )
}

/** Changes one thread's labels in Gmail. */
export function useMailModify() {
  const crm = useCrmApi()
  const { toast } = useToast()
  const optimistic = useOptimisticMail()
  const refresh = useMailRefresh()

  return useCallback(
    async (accountId: number, threadId: string, action: MailAction, label?: string) => {
      const targets = [{ account_id: accountId, thread_id: threadId }]
      await optimistic(targets, action, label)
      let ok = true
      try {
        await crm.post(`/crm/mail/accounts/${accountId}/threads/${encodeURIComponent(threadId)}/modify`, { action, label })
      } catch (err) {
        ok = false
        toast({ title: "Gmail didn't make that change", description: crmErrorMessage(err), variant: "destructive" })
      }
      refresh(action, targets, !ok)
      return ok
    },
    [crm, optimistic, refresh, toast],
  )
}

/**
 * Changes many threads at once, across accounts. labelByAccount gives the
 * label's id in each account, since the same label has a different id in
 * each; a thread in an account without it is left alone.
 */
export function useMailModifyMany() {
  const crm = useCrmApi()
  const { toast } = useToast()
  const optimistic = useOptimisticMail()
  const refresh = useMailRefresh()

  return useCallback(
    async (targets: MailTarget[], action: MailAction, labelByAccount?: Map<number, string>) => {
      const groups = new Map<string, MailTarget[]>()
      let skipped = 0
      for (const t of targets) {
        const label = labelByAccount ? labelByAccount.get(t.account_id) : ""
        if (labelByAccount && !label) {
          skipped++
          continue
        }
        const list = groups.get(label ?? "") ?? []
        list.push(t)
        groups.set(label ?? "", list)
      }
      for (const [label, list] of groups) await optimistic(list, action, label || undefined)
      let failed = 0
      let firstError = ""
      for (const [label, list] of groups) {
        for (let i = 0; i < list.length; i += 100) {
          const chunk = list.slice(i, i + 100)
          try {
            const res = await crm.post<{ done: number; failed: { error: string }[] }>("/crm/mail/threads/modify", {
              action,
              label: label || undefined,
              threads: chunk,
            })
            failed += res.failed?.length ?? 0
            if (!firstError && res.failed?.length) firstError = res.failed[0].error
          } catch (err) {
            failed += chunk.length
            if (!firstError) firstError = crmErrorMessage(err)
          }
        }
      }
      if (failed > 0) {
        toast({
          title: failed === targets.length ? "Gmail didn't make that change" : `${failed} of ${targets.length} threads weren't changed`,
          description: firstError,
          variant: "destructive",
        })
      } else if (skipped > 0) {
        toast({ title: `${skipped} thread${skipped === 1 ? " was" : "s were"} left alone`, description: "Their account has no label by that name." })
      }
      refresh(action, targets, failed > 0)
      return failed === 0
    },
    [crm, optimistic, refresh, toast],
  )
}

function folderOf(queryKey: QueryKey): string | undefined {
  const params = queryKey[4]
  return params && typeof params === "object" && "folder" in params ? String((params as { folder: unknown }).folder) : undefined
}

/** Deletes a Gmail draft outright, by its message id. */
export function useDiscardDraft() {
  return useCrmWrite((crm, args: { accountId: number; messageId: string }) =>
    crm.del(`/crm/mail/accounts/${args.accountId}/drafts/${encodeURIComponent(args.messageId)}`),
  )
}

/** Links a Gmail thread to records (edit on each is needed). */
export function useMailLink() {
  return useCrmWrite((crm, args: { accountId: number; threadId: string; records: { kind: CrmKind; id: number }[] }) =>
    crm.post<{ linked: CrmRecordRef[] | null }>(`/crm/mail/accounts/${args.accountId}/threads/${encodeURIComponent(args.threadId)}/link`, {
      records: args.records.map((r) => ({ kind: r.kind, id: r.id })),
    }),
  )
}

/** Takes a saved thread off one record. */
export function useMailUnlink() {
  return useCrmWrite((crm, args: { crmThreadId: number; record: CrmRecordRef }) =>
    crm.del(`/crm/mail/threads/${args.crmThreadId}/links/${args.record.kind}/${args.record.id}`),
  )
}

// ── Attachments ──────────────────────────────────────────────────────────────

/** Gmail's limit is 25 MB of attachments; the server holds a send to 24. */
export const MAIL_MAX_ATTACHMENT_BYTES = 24 * 1024 * 1024

/**
 * Attachments come through the server with the person's sign-in, so a plain
 * link can't fetch them; they're read as a blob and saved, never shown in the app.
 */
export function useAttachmentFiles() {
  const crm = useCrmApi()
  const { toast } = useToast()
  const [busy, setBusy] = useState<string | null>(null)

  const fetchFile = useCallback(
    async (accountId: number, messageId: string, att: CrmMailAttachmentInfo) => {
      const res = await crm.raw(attachmentPath(accountId, messageId, att))
      const blob = await res.blob()
      return new File([blob], att.name || "attachment", { type: att.mime || "application/octet-stream" })
    },
    [crm],
  )

  const download = useCallback(
    async (accountId: number, messageId: string, att: CrmMailAttachmentInfo) => {
      setBusy(att.id)
      try {
        const file = await fetchFile(accountId, messageId, att)
        // Saved as bytes, never opened in the app's own origin.
        const url = URL.createObjectURL(new Blob([file], { type: "application/octet-stream" }))
        const a = document.createElement("a")
        a.href = url
        a.download = file.name
        document.body.appendChild(a)
        a.click()
        a.remove()
        setTimeout(() => URL.revokeObjectURL(url), 30_000)
      } catch (err) {
        toast({ title: `Couldn't download ${att.name || "the attachment"}`, description: crmErrorMessage(err), variant: "destructive" })
      } finally {
        setBusy(null)
      }
    },
    [fetchFile, toast],
  )

  return { download, fetchFile, busy }
}

// ── Keyboard ─────────────────────────────────────────────────────────────────

/** Keys typed into a field, or with a modifier, or while a dialog or menu is up, aren't shortcuts. */
export function isShortcutEvent(e: KeyboardEvent) {
  if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return false
  const t = e.target as HTMLElement | null
  if (t && (t.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(t.tagName) || t.closest("[role=dialog], [role=menu], [role=listbox]"))) return false
  return !document.querySelector("[role=dialog], [role=menu]")
}

// ── Addresses and formatting ─────────────────────────────────────────────────

export interface MailAddress {
  name: string
  email: string
}

const EMAIL_RE = /^[^\s@<>(),;:"[\]\\]+@[^\s@<>(),;:"[\]\\]+\.[^\s@<>(),;:"[\]\\]+$/

export function isEmail(value: string) {
  return EMAIL_RE.test(value.trim())
}

/**
 * Decodes RFC 2047 words (=?utf-8?q?Jos=C3=A9?=). The server sends To and Cc
 * that way when a name isn't plain ASCII.
 */
export function decodeMimeWords(value: string) {
  if (!value || !value.includes("=?")) return value
  return value.replace(/=\?([^?]+)\?([bBqQ])\?([^?]*)\?=(\s+(?==\?))?/g, (whole, charset: string, enc: string, text: string) => {
    try {
      let bytes: Uint8Array
      if (enc.toUpperCase() === "B") {
        bytes = Uint8Array.from(atob(text), (c) => c.charCodeAt(0))
      } else {
        const s = text.replace(/_/g, " ")
        const out: number[] = []
        for (let i = 0; i < s.length; i++) {
          if (s[i] === "=" && /^[0-9a-f]{2}$/i.test(s.slice(i + 1, i + 3))) {
            out.push(parseInt(s.slice(i + 1, i + 3), 16))
            i += 2
          } else {
            out.push(s.charCodeAt(i))
          }
        }
        bytes = Uint8Array.from(out)
      }
      return new TextDecoder(charset.split("*")[0].toLowerCase()).decode(bytes)
    } catch {
      return whole
    }
  })
}

/** "Jane Doe <jane@x.org>", "\"Doe, Jane\" <jane@x.org>" or "jane@x.org" as a name and address. */
export function parseAddress(raw: string): MailAddress | null {
  const value = decodeMimeWords(raw).trim()
  if (!value) return null
  const match = value.match(/^(.*?)\s*<([^<>]+)>\s*$/)
  if (match) {
    const name = match[1]
      .trim()
      .replace(/^"(.*)"$/, "$1")
      .replace(/\\(.)/g, "$1")
      .trim()
    return { name, email: match[2].trim() }
  }
  return { name: "", email: value.replace(/^mailto:/i, "") }
}

/** An address as the server takes it, the name quoted so commas and dots in it are safe. */
export function formatAddress(a: MailAddress) {
  const name = a.name.replace(/[\\"\r\n]/g, "").trim()
  if (!name || name.toLowerCase() === a.email.toLowerCase()) return a.email
  return `"${name}" <${a.email}>`
}

/** The name to show for an address header. */
export function addressLabel(raw: string) {
  const a = parseAddress(raw)
  if (!a) return raw
  return a.name || a.email
}

/** Splits pasted or typed text into addresses, leaving commas inside quotes and <> alone. */
export function splitAddresses(raw: string): string[] {
  const out: string[] = []
  let current = ""
  let quoted = false
  let angle = false
  const push = () => {
    const part = current.trim()
    current = ""
    if (!part) return
    // "a@x.org b@y.org" with no names is two addresses.
    if (!part.includes("<") && !part.includes('"') && /\s/.test(part)) out.push(...part.split(/\s+/).filter(Boolean))
    else out.push(part)
  }
  for (const ch of raw) {
    if (ch === '"') quoted = !quoted
    else if (ch === "<" && !quoted) angle = true
    else if (ch === ">" && !quoted) angle = false
    if (!quoted && !angle && (ch === "," || ch === ";" || ch === "\n")) {
      push()
      continue
    }
    current += ch
  }
  push()
  return out
}

export function formatBytes(bytes: number) {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B"
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(bytes < 10 * 1024 * 1024 ? 1 : 0)} MB`
}

/** Gmail-style: the time today, the day this year, the full date before that. */
export function mailDate(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 1971) return ""
  const now = new Date()
  if (date.toDateString() === now.toDateString()) return date.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" })
  if (date.getFullYear() === now.getFullYear()) return date.toLocaleDateString(undefined, { month: "short", day: "numeric" })
  return date.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" })
}

export function mailDateLong(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 1971) return ""
  return date.toLocaleString(undefined, { weekday: "short", month: "short", day: "numeric", year: "numeric", hour: "numeric", minute: "2-digit" })
}

/** A message's text, for quoting: the plain part, or the HTML read as text. */
export function messageText(message: { body_text: string; body_html: string; snippet: string }) {
  if (message.body_text.trim()) return message.body_text.replace(/\r\n/g, "\n").trimEnd()
  if (message.body_html.trim()) {
    // A parsed document is inert: nothing in it runs or loads.
    const html = message.body_html.replace(/<br\s*\/?>/gi, "\n").replace(/<\/(p|div|tr|li|h[1-6]|blockquote)>/gi, "$&\n")
    const doc = new DOMParser().parseFromString(html, "text/html")
    doc.querySelectorAll("style, script, head, title").forEach((n) => n.remove())
    return (doc.body?.textContent ?? "").replace(/[ \t]+\n/g, "\n").replace(/\n{3,}/g, "\n\n").trim()
  }
  return message.snippet
}
