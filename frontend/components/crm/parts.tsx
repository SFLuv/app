"use client"

import Link from "next/link"
import { useEffect, useState, type ReactNode } from "react"
import { Bot, Building2, Eye, Handshake, MessageSquare, Pencil, Shield, ShieldAlert, User, Users, X } from "lucide-react"

import { Avatar as AvatarRoot, AvatarFallback } from "@/components/ui/avatar"
import { Badge, badgeVariants } from "@/components/ui/badge"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { CrmError } from "@/lib/crm/client"
import {
  formatDate,
  formatDateTime,
  formatMoney,
  initials,
  recordHref,
  type CrmField,
  type CrmKind,
  type CrmMeta,
  type CrmPerson,
  type CrmRecord,
  type CrmRecordRef,
} from "@/lib/crm/api"
import { cn } from "@/lib/utils"

/** The message to show for a failed CRM request. */
export function crmErrorMessage(error: unknown) {
  if (error instanceof CrmError) {
    try {
      const parsed = JSON.parse(error.message) as { error?: string }
      if (parsed.error) return parsed.error
    } catch {
      // plain text
    }
    return error.message
  }
  return error instanceof Error ? error.message : "Something went wrong"
}

export function KindIcon({ kind, className }: { kind: CrmKind; className?: string }) {
  const Icon = kind === "company" ? Building2 : kind === "contact" ? User : Handshake
  return <Icon className={cn("h-4 w-4", className)} />
}

export function Avatar({ name, size = "sm" }: { name: string; size?: "sm" | "md" }) {
  return (
    <AvatarRoot aria-hidden className={cn("inline-flex", size === "sm" ? "h-6 w-6" : "h-9 w-9")}>
      <AvatarFallback className={cn("bg-primary/15 font-semibold text-primary", size === "sm" ? "text-[10px]" : "text-xs")}>
        {initials(name)}
      </AvatarFallback>
    </AvatarRoot>
  )
}

export function PersonChip({ name, muted }: { name: string; muted?: boolean }) {
  return (
    <span className={cn("inline-flex min-w-0 items-center gap-1.5", muted && "text-muted-foreground")}>
      <Avatar name={name} />
      <span className="truncate">{name}</span>
    </span>
  )
}

const LEVEL_LABEL: Record<number, { label: string; icon: typeof Eye }> = {
  1: { label: "View only", icon: Eye },
  2: { label: "Can comment", icon: MessageSquare },
  3: { label: "Can edit", icon: Pencil },
  4: { label: "Manage", icon: Shield },
}

/** How much the person holds on a record, shown on records that aren't theirs. */
export function LevelBadge({ level }: { level: number }) {
  const entry = LEVEL_LABEL[level]
  if (!entry) return null
  const Icon = entry.icon
  return (
    <Badge variant="secondary" className="gap-1">
      <Icon className="h-3 w-3" />
      {entry.label}
    </Badge>
  )
}

export function SharedBadge() {
  return (
    <Badge variant="outline" className="gap-1 font-medium">
      <Users className="h-3 w-3" />
      Shared
    </Badge>
  )
}

const TAG_COLORS: Record<string, string> = {
  gray: "bg-zinc-500/12 text-zinc-700 dark:text-zinc-300 border-zinc-500/25",
  red: "bg-red-500/12 text-red-700 dark:text-red-300 border-red-500/25",
  orange: "bg-orange-500/12 text-orange-700 dark:text-orange-300 border-orange-500/25",
  yellow: "bg-yellow-500/15 text-yellow-800 dark:text-yellow-200 border-yellow-500/30",
  green: "bg-green-500/12 text-green-700 dark:text-green-300 border-green-500/25",
  teal: "bg-teal-500/12 text-teal-700 dark:text-teal-300 border-teal-500/25",
  blue: "bg-blue-500/12 text-blue-700 dark:text-blue-300 border-blue-500/25",
  purple: "bg-purple-500/12 text-purple-700 dark:text-purple-300 border-purple-500/25",
  pink: "bg-pink-500/12 text-pink-700 dark:text-pink-300 border-pink-500/25",
}
export const TAG_COLOR_NAMES = Object.keys(TAG_COLORS)

export function TagChip({ name, color, onRemove }: { name: string; color?: string; onRemove?: () => void }) {
  return (
    <span className={cn(badgeVariants({ variant: "outline" }), "gap-1 font-medium", TAG_COLORS[color ?? "gray"] ?? TAG_COLORS.gray)}>
      {name}
      {onRemove ? (
        <button type="button" onClick={onRemove} aria-label={`Remove ${name}`} className="-mr-0.5 rounded-full hover:opacity-70">
          <X className="h-3 w-3" />
        </button>
      ) : null}
    </span>
  )
}

export function TagList({ tags, meta }: { tags: string[]; meta?: CrmMeta }) {
  if (!tags || tags.length === 0) return null
  const colorOf = (name: string) => meta?.tags.find((t) => t.name.toLowerCase() === name.toLowerCase())?.color
  return (
    <span className="flex flex-wrap gap-1">
      {tags.map((t) => (
        <TagChip key={t} name={t} color={colorOf(t)} />
      ))}
    </span>
  )
}

export function StageBadge({ name, outcome }: { name?: string; outcome?: string }) {
  if (!name) return null
  const variant = outcome === "won" ? "success" : outcome === "lost" ? "destructive" : "secondary"
  return <Badge variant={variant}>{name}</Badge>
}

export function RecordLink({ record, className }: { record: CrmRecordRef; className?: string }) {
  return (
    <Link
      href={recordHref(record.kind, record.id)}
      className={cn("inline-flex min-w-0 items-center gap-1.5 font-medium text-foreground hover:underline", className)}
    >
      <KindIcon kind={record.kind} className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
      <span className="truncate">{record.title}</span>
    </Link>
  )
}

function optionLabel(field: CrmField, value: unknown) {
  if (typeof value !== "string" || !value) return ""
  return field.options?.find((o) => o.value === value)?.label ?? value
}

function stageName(meta: CrmMeta | undefined, id: unknown) {
  for (const p of meta?.pipelines ?? []) {
    const s = p.stages.find((stage) => stage.id === id)
    if (s) return s
  }
  return undefined
}

/** Shows one field's value as text, for lists and the properties panel. */
export function FieldDisplay({
  field,
  value,
  record,
  meta,
}: {
  field: CrmField
  value: unknown
  record?: CrmRecord
  meta?: CrmMeta
}): ReactNode {
  const empty = <span className="text-muted-foreground">—</span>
  if (value === null || value === undefined || value === "" || (Array.isArray(value) && value.length === 0)) {
    if (field.type === "checkbox") return "No"
    return empty
  }
  switch (field.type) {
    case "money":
      return formatMoney(Number(value), (record?.currency as string) || "USD")
    case "date":
      return formatDate(value)
    case "datetime":
      return formatDateTime(value)
    case "select":
      return optionLabel(field, value)
    case "checkbox":
      return value === true || value === "true" ? "Yes" : "No"
    case "tags":
      return <TagList tags={value as string[]} meta={meta} />
    case "emails":
      return (
        <span className="flex flex-col">
          {(value as string[]).map((e) => (
            <a key={e} href={`mailto:${e}`} className="truncate text-primary hover:underline">
              {e}
            </a>
          ))}
        </span>
      )
    case "phones":
      return (
        <span className="flex flex-col">
          {(value as string[]).map((p) => (
            <a key={p} href={`tel:${p}`} className="truncate hover:underline">
              {p}
            </a>
          ))}
        </span>
      )
    case "email":
      return (
        <a href={`mailto:${value}`} className="truncate text-primary hover:underline">
          {String(value)}
        </a>
      )
    case "url":
      return (
        <a href={String(value)} target="_blank" rel="noreferrer noopener" className="truncate text-primary hover:underline">
          {String(value).replace(/^https?:\/\//, "")}
        </a>
      )
    case "owner": {
      const person = record?.owner ?? meta?.people.find((p) => p.id === value)
      return person ? <PersonChip name={person.name} /> : <span className="text-muted-foreground">Unassigned</span>
    }
    case "stage": {
      const stage = stageName(meta, value)
      return <StageBadge name={stage?.name ?? record?.stage_name} outcome={stage?.outcome ?? record?.stage_outcome} />
    }
    case "pipeline":
      return meta?.pipelines.find((p) => p.id === value)?.name ?? (record?.pipeline_name as string) ?? empty
    case "number":
      return Number(value).toLocaleString()
    default:
      return <span className="whitespace-pre-wrap break-words">{String(value)}</span>
  }
}

/**
 * A controlled editor for one field. Text-like fields hold a draft and
 * commit on blur or Enter; choices commit at once. `onCommit` gets the value
 * the API takes for that field.
 */
export function FieldEditor({
  field,
  value,
  meta,
  record,
  onCommit,
  autoFocus,
  disabled,
  live,
}: {
  field: CrmField
  value: unknown
  meta?: CrmMeta
  record?: CrmRecord
  onCommit: (next: unknown) => void
  autoFocus?: boolean
  disabled?: boolean
  /** Commit on every keystroke (forms), rather than on blur (inline edits). */
  live?: boolean
}) {
  const asText = (v: unknown) => {
    if (v === null || v === undefined) return ""
    if (Array.isArray(v)) return v.join(", ")
    if (field.type === "money" && typeof v === "number") return String(v / 100)
    return String(v)
  }
  const [draft, setDraft] = useState(asText(value))
  useEffect(() => setDraft(asText(value)), [value]) // eslint-disable-line react-hooks/exhaustive-deps

  const commitDraft = () => {
    if (draft === asText(value)) return
    onCommit(draft)
  }

  switch (field.type) {
    case "select":
      return (
        <Select value={typeof value === "string" && value ? value : "__none"} onValueChange={(v) => onCommit(v === "__none" ? "" : v)} disabled={disabled}>
          <SelectTrigger className="h-8">
            <SelectValue placeholder="—" />
          </SelectTrigger>
          <SelectContent>
            {field.key !== "currency" && <SelectItem value="__none">—</SelectItem>}
            {(field.options ?? []).map((o) => (
              <SelectItem key={o.value} value={o.value}>
                {o.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    case "checkbox":
      return <Checkbox checked={value === true} onCheckedChange={(c) => onCommit(c === true)} disabled={disabled} />
    case "owner":
      return (
        <Select value={typeof value === "string" && value ? value : ""} onValueChange={(v) => onCommit(v)} disabled={disabled}>
          <SelectTrigger className="h-8">
            <SelectValue placeholder="Pick an owner" />
          </SelectTrigger>
          <SelectContent>
            {(meta?.people ?? []).map((p) => (
              <SelectItem key={p.id} value={p.id}>
                {p.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    case "pipeline":
      return (
        <Select value={value ? String(value) : ""} onValueChange={(v) => onCommit(Number(v))} disabled={disabled}>
          <SelectTrigger className="h-8">
            <SelectValue placeholder="Pick a pipeline" />
          </SelectTrigger>
          <SelectContent>
            {(meta?.pipelines ?? []).map((p) => (
              <SelectItem key={p.id} value={String(p.id)}>
                {p.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    case "stage": {
      const pipelineId = record?.pipeline_id ?? meta?.pipelines[0]?.id
      const pipeline = meta?.pipelines.find((p) => p.id === pipelineId) ?? meta?.pipelines[0]
      return (
        <Select value={value ? String(value) : ""} onValueChange={(v) => onCommit(Number(v))} disabled={disabled}>
          <SelectTrigger className="h-8">
            <SelectValue placeholder="Pick a stage" />
          </SelectTrigger>
          <SelectContent>
            {(pipeline?.stages ?? []).map((s) => (
              <SelectItem key={s.id} value={String(s.id)}>
                {s.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    }
    case "textarea":
      return (
        <Textarea
          value={draft}
          autoFocus={autoFocus}
          disabled={disabled}
          rows={4}
          onChange={(e) => {
            setDraft(e.target.value)
            if (live) onCommit(e.target.value)
          }}
          onBlur={live ? undefined : commitDraft}
        />
      )
    case "date":
      return (
        <Input
          type="date"
          className="h-8"
          value={draft}
          autoFocus={autoFocus}
          disabled={disabled}
          onChange={(e) => {
            setDraft(e.target.value)
            onCommit(e.target.value)
          }}
        />
      )
    case "tags":
      return <TagEditor value={(value as string[]) ?? []} meta={meta} onCommit={onCommit} disabled={disabled} />
    default: {
      const type =
        field.type === "email" ? "email" : field.type === "url" ? "url" : field.type === "number" || field.type === "money" ? "text" : "text"
      return (
        <Input
          type={type}
          inputMode={field.type === "money" || field.type === "number" ? "decimal" : undefined}
          className="h-8"
          value={draft}
          autoFocus={autoFocus}
          disabled={disabled}
          placeholder={field.type === "emails" || field.type === "phones" ? "Separate several with commas" : undefined}
          onChange={(e) => {
            setDraft(e.target.value)
            if (live) onCommit(e.target.value)
          }}
          onBlur={live ? undefined : commitDraft}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !live) {
              e.preventDefault()
              commitDraft()
            }
          }}
        />
      )
    }
  }
}

function TagEditor({
  value,
  meta,
  onCommit,
  disabled,
}: {
  value: string[]
  meta?: CrmMeta
  onCommit: (next: unknown) => void
  disabled?: boolean
}) {
  const [text, setText] = useState("")
  const colorOf = (name: string) => meta?.tags.find((t) => t.name.toLowerCase() === name.toLowerCase())?.color
  const suggestions = (meta?.tags ?? [])
    .filter((t) => !value.some((v) => v.toLowerCase() === t.name.toLowerCase()))
    .filter((t) => !text || t.name.toLowerCase().includes(text.toLowerCase()))
    .slice(0, 6)
  const add = (name: string) => {
    const clean = name.trim()
    if (!clean || value.some((v) => v.toLowerCase() === clean.toLowerCase())) return
    onCommit([...value, clean])
    setText("")
  }
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap gap-1">
        {value.map((t) => (
          <TagChip key={t} name={t} color={colorOf(t)} onRemove={disabled ? undefined : () => onCommit(value.filter((v) => v !== t))} />
        ))}
      </div>
      {!disabled && (
        <>
          <Input
            className="h-8"
            placeholder="Add a tag"
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === ",") {
                e.preventDefault()
                add(text)
              }
            }}
          />
          {suggestions.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {suggestions.map((t) => (
                <button key={t.id} type="button" onClick={() => add(t.name)} className="opacity-80 hover:opacity-100">
                  <TagChip name={t.name} color={t.color} />
                </button>
              ))}
            </div>
          )}
        </>
      )}
    </div>
  )
}

/**
 * The actor as the timeline names them. A CRM admin working as somebody is
 * always shown as themselves, acting as that person: an admin action is never
 * passed off as the person's own.
 */
export function ActorName({ actor, actingAs, via }: { actor?: CrmPerson; actingAs?: CrmPerson; via?: string }) {
  return (
    <span className="inline-flex flex-wrap items-center gap-1">
      <span className="font-medium text-foreground">{actor?.name ?? "Someone"}</span>
      {actingAs && (
        <Badge variant="warning" className="gap-1 py-0.5">
          <ShieldAlert className="h-3 w-3" /> admin, as {actingAs.name}
        </Badge>
      )}
      {via === "agent" && (
        <Badge variant="secondary" className="gap-1 py-0.5">
          <Bot className="h-3 w-3" /> via AI agent
        </Badge>
      )}
    </span>
  )
}
