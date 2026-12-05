"use client"

import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react"
import type { UseQueryResult } from "@tanstack/react-query"
import { AlertTriangle, Loader2, Mail } from "lucide-react"

import { Badge, type BadgeProps } from "@/components/ui/badge"
import { formatDate } from "@/lib/crm/api"
import { CrmError } from "@/lib/crm/client"
import {
  useMassEmailAudience,
  useMassEmailHtml,
  type MassEmail,
  type MassEmailAudience,
  type MassEmailBlock,
  type MassEmailCounts,
  type MassEmailDraft,
  type MassEmailStatus,
} from "@/lib/crm/email"
import { cn } from "@/lib/utils"

/**
 * Pieces the mass email list and editor share: status, times, the editor's
 * working copy of a draft, the sandboxed frames email HTML is shown in, and
 * the "who will receive it" counts.
 */

// ── Status ───────────────────────────────────────────────────────────────────

const STATUS: Record<MassEmailStatus, { label: string; variant: BadgeProps["variant"] }> = {
  draft: { label: "Draft", variant: "secondary" },
  scheduled: { label: "Scheduled", variant: "default" },
  sending: { label: "Sending", variant: "warning" },
  sent: { label: "Sent", variant: "success" },
  failed: { label: "Failed", variant: "destructive" },
  cancelled: { label: "Cancelled", variant: "outline" },
}

export function MassEmailStatusBadge({ status }: { status: MassEmailStatus }) {
  const entry = STATUS[status] ?? { label: status, variant: "outline" }
  return (
    <Badge variant={entry.variant} className="gap-1">
      {status === "sending" && <Loader2 className="h-3 w-3 animate-spin" aria-hidden />}
      {entry.label}
    </Badge>
  )
}

/** Drafts and scheduled emails can still be changed; once sending starts they can't. */
export function isEditableStatus(status: MassEmailStatus) {
  return status === "draft" || status === "scheduled"
}

/** Emails that have started going out have a delivery report. */
export function hasDeliveryReport(status: MassEmailStatus) {
  return status === "sending" || status === "sent" || status === "failed" || status === "cancelled"
}

/** The server answers 409 to a change once sending has started. */
export function isNoLongerEditable(error: unknown) {
  return error instanceof CrmError && error.status === 409
}

export const NO_LONGER_EDITABLE = "Sending has started, so this email can't be changed any more."

// ── Times and counts ─────────────────────────────────────────────────────────

/** "Tue, Dec 9, 10:00 AM" in the viewer's time zone, with the year when it isn't this one. */
export function formatWhen(iso: string | undefined, weekday = true) {
  if (!iso) return ""
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const sameYear = date.getFullYear() === new Date().getFullYear()
  return date.toLocaleString(undefined, {
    weekday: weekday ? "short" : undefined,
    month: "short",
    day: "numeric",
    year: sameYear ? undefined : "numeric",
    hour: "numeric",
    minute: "2-digit",
  })
}

/** "5 minutes ago", "yesterday", or a date once it's more than a week off. */
export function relativeTime(iso: string) {
  const seconds = (new Date(iso).getTime() - Date.now()) / 1000
  if (Number.isNaN(seconds)) return ""
  const abs = Math.abs(seconds)
  const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" })
  if (abs < 45) return "just now"
  if (abs < 45 * 60) return rtf.format(Math.round(seconds / 60), "minute")
  if (abs < 22 * 3600) return rtf.format(Math.round(seconds / 3600), "hour")
  if (abs < 7 * 86400) return rtf.format(Math.round(seconds / 86400), "day")
  return `on ${formatDate(iso)}`
}

export function people(n: number) {
  return `${n.toLocaleString()} ${n === 1 ? "person" : "people"}`
}

/** The line under an email's subject saying where it stands. */
export function whenLine(email: {
  status: MassEmailStatus
  scheduled_at?: string
  finished_at?: string
  updated_at: string
  counts?: MassEmailCounts
}) {
  const finished = email.finished_at ?? email.updated_at
  switch (email.status) {
    case "draft":
      return `Draft, edited ${relativeTime(email.updated_at)}`
    case "scheduled":
      return email.scheduled_at ? `Scheduled for ${formatWhen(email.scheduled_at)}` : "Scheduled"
    case "sending": {
      const counts = email.counts
      return counts && counts.recipients > 0
        ? `Sending now · ${counts.sent.toLocaleString()} of ${counts.recipients.toLocaleString()} sent`
        : "Sending now"
    }
    case "sent":
      return `Sent ${formatWhen(finished, false)}`
    case "failed":
      return `Failed ${formatWhen(finished, false)}`
    case "cancelled":
      return `Cancelled ${formatWhen(finished, false)}`
  }
}

/** "1,204 sent · 31 skipped · 2 failed", leaving out what's zero. */
export function countsLine(counts: MassEmailCounts) {
  const parts = [`${counts.sent.toLocaleString()} sent`]
  if (counts.skipped > 0) parts.push(`${counts.skipped.toLocaleString()} skipped`)
  if (counts.failed > 0) parts.push(`${counts.failed.toLocaleString()} failed`)
  return parts.join(" · ")
}

// ── The editor's working copy ────────────────────────────────────────────────

/**
 * Blocks carry a key of their own while they're edited, so moving one up or
 * down moves its inputs (and their focus and cursor) with it. The key never
 * leaves the browser.
 */
export type EditorBlock = MassEmailBlock & { _key: string }
export type EditorState = Omit<MassEmailDraft, "blocks"> & { blocks: EditorBlock[] }

let blockCounter = 0
export function keyed(block: MassEmailBlock): EditorBlock {
  blockCounter += 1
  return { ...block, _key: `block-${blockCounter}` }
}

function unkeyed(block: EditorBlock): MassEmailBlock {
  const { _key: _unused, ...rest } = block
  return rest as MassEmailBlock
}

export function stateOf(email: MassEmail): EditorState {
  return {
    subject: email.subject ?? "",
    preheader: email.preheader ?? "",
    headline: email.headline ?? "",
    blocks: (email.blocks ?? []).map(keyed),
    group_ids: email.group_ids ?? [],
    exclude_group_ids: email.exclude_group_ids ?? [],
    reply_to: email.reply_to ?? "",
  }
}

/** The draft as the server takes it. Fields are always in this order, so two drafts compare as JSON. */
export function draftOf(state: EditorState): MassEmailDraft {
  return {
    subject: state.subject,
    preheader: state.preheader,
    headline: state.headline,
    blocks: state.blocks.map(unkeyed),
    group_ids: state.group_ids,
    exclude_group_ids: state.exclude_group_ids,
    reply_to: state.reply_to,
  }
}

/** What a new draft starts with. */
export const DEFAULT_BLOCKS: MassEmailBlock[] = [
  { type: "heading", text: "Your headline", level: 1 },
  { type: "text", text: "Hi {{first_name | there}},\n\nWrite your message here. A blank line starts a new paragraph." },
]

export const MERGE_FIELD_LABELS: Record<string, string> = {
  first_name: "First name",
  last_name: "Last name",
  name: "Full name",
  email: "Email address",
}

export function looksLikeUrl(value: string) {
  return /^(https?:\/\/|mailto:)\S+$/i.test(value.trim())
}

export function looksLikeEmail(value: string) {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value.trim())
}

// ── Frames ───────────────────────────────────────────────────────────────────

/**
 * Email HTML is only ever shown in a frame sandboxed with no allow- flags: no
 * scripts, no forms, no same-origin access. Imported HTML in particular comes
 * from anywhere, and this keeps it from reaching the app.
 */
export function EmailFrame({ html, title, className, style }: { html: string; title: string; className?: string; style?: CSSProperties }) {
  return (
    <iframe
      sandbox=""
      srcDoc={html}
      title={title}
      referrerPolicy="no-referrer"
      className={cn("border-0 bg-white", className)}
      style={style}
    />
  )
}

const THUMB_SCALE = 0.2

/**
 * A small picture of the email: the saved HTML drawn 600px wide and scaled
 * down, inert to the pointer. Its HTML is only fetched once the card scrolls
 * near the screen, so a long list doesn't fetch every email at once.
 */
export function MassEmailThumbnail({ id, version, className }: { id: number; version: string; className?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const [near, setNear] = useState(false)

  useEffect(() => {
    const element = ref.current
    if (!element || near) return
    if (typeof IntersectionObserver === "undefined") {
      setNear(true)
      return
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setNear(true)
          observer.disconnect()
        }
      },
      { rootMargin: "200px" },
    )
    observer.observe(element)
    return () => observer.disconnect()
  }, [near])

  const html = useMassEmailHtml(near ? id : null, version)

  return (
    <div
      ref={ref}
      aria-hidden
      className={cn("relative h-24 w-[120px] shrink-0 overflow-hidden rounded-md border border-border/70 bg-white", className)}
    >
      {html.data ? (
        <iframe
          sandbox=""
          srcDoc={html.data}
          title="Email thumbnail"
          tabIndex={-1}
          loading="lazy"
          referrerPolicy="no-referrer"
          className="pointer-events-none absolute left-0 top-0 border-0"
          style={{ width: 600, height: 96 / THUMB_SCALE, transform: `scale(${THUMB_SCALE})`, transformOrigin: "top left" }}
        />
      ) : (
        <div className="flex h-full w-full items-center justify-center bg-muted/40">
          <Mail className={cn("h-5 w-5 text-muted-foreground", html.isFetching && "animate-pulse")} />
        </div>
      )}
    </div>
  )
}

// ── Audience ─────────────────────────────────────────────────────────────────

function AudienceQuery({
  groupIds,
  excludeIds,
  children,
}: {
  groupIds: number[]
  excludeIds: number[]
  children: (query: UseQueryResult<MassEmailAudience>) => ReactNode
}) {
  const query = useMassEmailAudience(groupIds, excludeIds)
  return <>{children(query)}</>
}

/**
 * Counts who the groups reach. With no group picked there's nothing to count,
 * so no request is made and the children get null.
 */
export function WithAudience({
  groupIds,
  excludeIds,
  children,
}: {
  groupIds: number[]
  excludeIds: number[]
  children: (query: UseQueryResult<MassEmailAudience> | null) => ReactNode
}) {
  if (groupIds.length === 0) return <>{children(null)}</>
  return (
    <AudienceQuery groupIds={groupIds} excludeIds={excludeIds}>
      {children}
    </AudienceQuery>
  )
}

export function wontReceive(audience: MassEmailAudience) {
  return audience.declined + audience.unsubscribed + audience.invalid
}

/** Why some won't receive it: "5 declined email from SFLuv, 3 unsubscribed". */
export function audienceBreakdown(audience: MassEmailAudience) {
  return [
    audience.declined > 0 && `${audience.declined.toLocaleString()} declined email from SFLuv`,
    audience.unsubscribed > 0 && `${audience.unsubscribed.toLocaleString()} unsubscribed`,
    audience.invalid > 0 && `${audience.invalid.toLocaleString()} without a usable address`,
  ]
    .filter(Boolean)
    .join(", ")
}

/** "312 will receive · 9 won't", with the reasons beneath. */
export function AudienceSummary({ audience, className }: { audience: MassEmailAudience; className?: string }) {
  const wont = wontReceive(audience)
  return (
    <div className={cn("space-y-1", className)}>
      <p className="text-sm">
        <span className="font-semibold tabular-nums">{audience.mailable.toLocaleString()}</span> will receive
        {wont > 0 && (
          <>
            <span className="text-muted-foreground"> · </span>
            <span className="font-semibold tabular-nums">{wont.toLocaleString()}</span> won&apos;t
          </>
        )}
      </p>
      {wont > 0 && (
        <p className="text-xs text-muted-foreground">
          {audienceBreakdown(audience)}. They stay in their groups; mass email skips them.
        </p>
      )}
    </div>
  )
}

// ── Errors ───────────────────────────────────────────────────────────────────

export function ErrorNote({ children }: { children: ReactNode }) {
  return (
    <div role="alert" className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
      <AlertTriangle className="h-4 w-4 flex-shrink-0" />
      <span>{children}</span>
    </div>
  )
}
