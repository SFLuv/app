"use client"

import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { qs, useCrmApi, useCrmClient, useCrmKey } from "@/lib/crm/client"

/**
 * The CRM's types and queries, one place for every screen.
 *
 * Records come back from the API as their fields flattened into one object
 * (see backend/structs/crm.go), described by the field registry in
 * /crm/meta, so the screens render any kind — and any custom field — from
 * the same components.
 */

export type CrmKind = "company" | "contact" | "deal"
export const CRM_KINDS: CrmKind[] = ["contact", "company", "deal"]

export interface CrmPerson {
  id: string
  name: string
  email: string
}

export interface CrmTeam {
  id: number
  name: string
  members: number
}

export interface CrmOption {
  value: string
  label: string
}

export type CrmFieldType =
  | "text"
  | "textarea"
  | "email"
  | "phone"
  | "url"
  | "select"
  | "number"
  | "money"
  | "date"
  | "checkbox"
  | "tags"
  | "emails"
  | "phones"
  | "owner"
  | "stage"
  | "pipeline"
  | "datetime"

export interface CrmField {
  key: string
  label: string
  type: CrmFieldType
  options?: CrmOption[]
  required?: boolean
  editable: boolean
  sortable: boolean
  custom?: boolean
}

export interface CrmStage {
  id: number
  pipeline_id: number
  name: string
  position: number
  probability: number
  outcome: "open" | "won" | "lost"
}

export interface CrmPipeline {
  id: number
  name: string
  position: number
  stages: CrmStage[]
}

export interface CrmTag {
  id: number
  name: string
  color: string
  uses: number
}

export interface CrmMeta {
  me: CrmPerson
  fields: Record<CrmKind, CrmField[]>
  pipelines: CrmPipeline[]
  tags: CrmTag[]
  people: CrmPerson[]
  teams: CrmTeam[]
}

export interface CrmRecordRef {
  kind: CrmKind
  id: number
  title: string
  subtitle?: string
}

export interface CrmRecord {
  id: number
  kind: CrmKind
  title: string
  /** 1 view, 2 comment, 3 edit, 4 manage — already capped by the person's permissions. */
  level: number
  owner_id: string | null
  owner: CrmPerson | null
  is_shared: boolean
  props: Record<string, unknown>
  tags: string[]
  created_at: string
  updated_at: string
  company?: CrmRecordRef | null
  stage_name?: string
  stage_outcome?: "open" | "won" | "lost"
  stage_probability?: number
  pipeline_name?: string
  [key: string]: unknown
}

export interface CrmShare {
  id: number
  subject_kind: "user" | "team" | "everyone"
  user?: CrmPerson
  team?: CrmTeam
  level: CrmLevelName
  shared_by?: CrmPerson
  created_at: string
}

export interface CrmRecordDetail extends CrmRecord {
  linked: Record<CrmKind, { items: CrmRecord[]; hidden: number }>
  shares: CrmShare[]
}

export interface CrmActivity {
  id: number
  kind: "note" | "call" | "meeting" | "task"
  author?: CrmPerson
  acting_as?: CrmPerson
  via: "app" | "warp" | "agent"
  title: string
  body: string
  occurred_at: string
  direction?: "inbound" | "outbound" | ""
  duration_minutes?: number
  outcome?: string
  ends_at?: string
  location?: string
  assignee?: CrmPerson
  due_at?: string
  priority?: "low" | "medium" | "high" | ""
  reminder_at?: string
  done_at?: string
  records: CrmRecordRef[]
  created_at: string
  updated_at: string
  can_edit: boolean
}

export interface CrmEvent {
  id: number
  kind: string
  actor?: CrmPerson
  acting_as?: CrmPerson
  via: "app" | "warp" | "agent"
  detail: Record<string, unknown>
  record: CrmRecordRef
  created_at: string
}

export interface CrmMailMessage {
  id: number
  from: string
  to: string[]
  cc: string[]
  subject: string
  snippet: string
  body_text: string
  body_html: string
  sent_at: string
  direction: "in" | "out"
  attachments: { name: string; size: number; mime: string }[]
}

export interface CrmMailThreadItem {
  id: number
  subject: string
  participants: string[]
  last_message_at: string
  message_count: number
  linked_by?: CrmPerson
  messages: CrmMailMessage[]
  can_unlink: boolean
}

export interface CrmTimelineItem {
  type: "activity" | "event" | "mail"
  at: string
  activity?: CrmActivity
  event?: CrmEvent
  mail?: CrmMailThreadItem
}

export interface CrmFilter {
  field: string
  op: string
  value?: unknown
}

export interface CrmListParams {
  q?: string
  owner?: string
  filters?: CrmFilter[]
  sort?: string
  page?: number
  page_size?: number
  company_id?: number
  contact_id?: number
  deal_id?: number
  tag?: string
  stage_id?: number
  pipeline_id?: number
}

export interface CrmListResponse {
  items: CrmRecord[]
  total: number
  page: number
  page_size: number
}

export interface CrmView {
  id: number
  object_kind: CrmKind
  name: string
  config: { params?: CrmListParams; columns?: string[] }
  created_at: string
  updated_at: string
}

export interface CrmStageTotal {
  stage_id: number
  name: string
  outcome: "open" | "won" | "lost"
  probability: number
  count: number
  amounts: Record<string, number>
}

export interface CrmDashboard {
  counts: {
    contacts: number
    organizations: number
    open_deals: number
    shared_with_me: number
    tasks_overdue: number
    tasks_today: number
  }
  pipeline_id: number
  pipeline_name: string
  stages: CrmStageTotal[]
  won_this_month: Record<string, number>
  closing: CrmRecord[]
  tasks: CrmActivity[]
  recent: CrmEvent[]
}

export interface CrmBoard {
  pipeline: CrmPipeline
  pipelines: CrmPipeline[]
  columns: { stage: CrmStage; deals: CrmRecord[]; amounts: Record<string, number> }[]
  total: number
  truncated: boolean
}

// ── Naming and formatting ────────────────────────────────────────────────────

export type CrmLevelName = "view" | "comment" | "edit" | "manage"

export const CRM_LEVELS: { value: CrmLevelName; label: string; hint: string }[] = [
  { value: "view", label: "Can view", hint: "Read it, its timeline and its linked mail" },
  { value: "comment", label: "Can comment", hint: "Also log notes, calls and tasks" },
  { value: "edit", label: "Can edit", hint: "Also change fields and stages, link mail and records" },
  { value: "manage", label: "Can manage", hint: "Also share it, and delete it" },
]

export const LEVEL = { view: 1, comment: 2, edit: 3, manage: 4 } as const

export function kindSegment(kind: CrmKind) {
  return kind === "company" ? "organizations" : kind === "contact" ? "contacts" : "deals"
}

export function kindFromSegment(segment: string): CrmKind | null {
  if (segment === "organizations") return "company"
  if (segment === "contacts") return "contact"
  if (segment === "deals") return "deal"
  return null
}

export function recordHref(kind: CrmKind, id: number) {
  return `/crm/${kindSegment(kind)}/${id}`
}

export function kindLabel(kind: CrmKind, plural = false) {
  if (kind === "company") return plural ? "Organizations" : "Organization"
  if (kind === "contact") return plural ? "Contacts" : "Contact"
  return plural ? "Deals" : "Deal"
}

/** A field's value on a record; custom fields live in props. */
export function fieldValue(record: CrmRecord, field: CrmField): unknown {
  if (field.custom) return record.props?.[field.key.replace(/^props\./, "")]
  return record[field.key]
}

export function formatMoney(cents: number | null | undefined, currency = "USD") {
  if (cents === null || cents === undefined || Number.isNaN(cents)) return ""
  const amount = cents / 100
  if (currency === "SFLUV") {
    return `${amount.toLocaleString(undefined, { maximumFractionDigits: 2 })} SFLUV`
  }
  return amount.toLocaleString(undefined, { style: "currency", currency, maximumFractionDigits: amount % 1 === 0 ? 0 : 2 })
}

export function formatAmounts(amounts: Record<string, number> | undefined) {
  const entries = Object.entries(amounts ?? {}).filter(([, cents]) => cents > 0)
  if (entries.length === 0) return formatMoney(0)
  return entries.map(([currency, cents]) => formatMoney(cents, currency)).join(" · ")
}

export function formatDate(value: unknown) {
  if (typeof value !== "string" || !value) return ""
  const date = value.length === 10 ? new Date(`${value}T12:00:00`) : new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" })
}

export function formatDateTime(value: unknown) {
  if (typeof value !== "string" || !value) return ""
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString(undefined, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" })
}

export function timeAgo(value: string) {
  const ms = Date.now() - new Date(value).getTime()
  const minutes = Math.round(ms / 60000)
  if (minutes < 1) return "just now"
  if (minutes < 60) return `${minutes}m ago`
  const hours = Math.round(minutes / 60)
  if (hours < 24) return `${hours}h ago`
  const days = Math.round(hours / 24)
  if (days < 30) return `${days}d ago`
  return formatDate(value)
}

export function initials(name: string) {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return "?"
  return (parts[0][0] + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase()
}

/** Turns @[Name](user:id) mention tokens into plain names. */
export function plainMentions(body: string) {
  return body.replace(/@\[([^\]]+)\]\(user:[^)]+\)/g, "@$1")
}

function listQuery(params: CrmListParams) {
  return qs({
    q: params.q,
    owner: params.owner,
    filters: params.filters && params.filters.length > 0 ? JSON.stringify(params.filters) : undefined,
    sort: params.sort,
    page: params.page,
    page_size: params.page_size,
    company_id: params.company_id,
    contact_id: params.contact_id,
    deal_id: params.deal_id,
    tag: params.tag,
    stage_id: params.stage_id,
    pipeline_id: params.pipeline_id,
  })
}

// ── Queries ──────────────────────────────────────────────────────────────────

export function useCrmMeta() {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({ queryKey: key("meta"), queryFn: () => crm.get<CrmMeta>("/crm/meta"), staleTime: 5 * 60_000 })
}

export function useCrmList(kind: CrmKind, params: CrmListParams, enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("list", kind, params),
    queryFn: () => crm.get<CrmListResponse>(`/crm/records/${kind}${listQuery(params)}`),
    placeholderData: keepPreviousData,
    enabled,
  })
}

export function useCrmRecord(kind: CrmKind, id: number) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("record", kind, id),
    queryFn: () => crm.get<CrmRecordDetail>(`/crm/records/${kind}/${id}`),
    enabled: id > 0,
  })
}

export function useCrmTimeline(kind: CrmKind, id: number) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useInfiniteQuery({
    queryKey: key("timeline", kind, id),
    initialPageParam: "",
    queryFn: ({ pageParam }) =>
      crm.get<{ items: CrmTimelineItem[] }>(`/crm/records/${kind}/${id}/timeline${qs({ before: pageParam, limit: 40 })}`),
    getNextPageParam: (last) => (last.items.length >= 40 ? last.items[last.items.length - 1].at : undefined),
    enabled: id > 0,
  })
}

export interface CrmTaskParams {
  scope?: "mine" | "created" | "all"
  status?: "open" | "done" | "all"
  due?: "" | "overdue" | "today" | "week" | "later" | "none"
  record_kind?: CrmKind
  record_id?: number
}

export function useCrmTasks(params: CrmTaskParams) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("tasks", params),
    queryFn: () => crm.get<{ items: CrmActivity[] }>(`/crm/tasks${qs({ ...params })}`),
    placeholderData: keepPreviousData,
  })
}

export function useCrmDashboard(pipelineId?: number) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("dashboard", pipelineId ?? 0),
    queryFn: () => crm.get<CrmDashboard>(`/crm/dashboard${qs({ pipeline_id: pipelineId })}`),
    placeholderData: keepPreviousData,
  })
}

export function useCrmBoard(pipelineId: number | undefined, params: CrmListParams) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("board", pipelineId ?? 0, params),
    queryFn: () => crm.get<CrmBoard>(`/crm/board${listQuery({ ...params, pipeline_id: pipelineId })}`),
    placeholderData: keepPreviousData,
  })
}

export function useCrmViews(kind: CrmKind) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({ queryKey: key("views", kind), queryFn: () => crm.get<CrmView[]>(`/crm/views${qs({ kind })}`) })
}

export function useCrmSearch(q: string, kinds?: CrmKind[], enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("search", q, kinds?.join(",") ?? ""),
    queryFn: () => crm.get<{ items: CrmRecordRef[] }>(`/crm/search${qs({ q, kinds: kinds?.join(",") })}`),
    enabled: enabled,
    placeholderData: keepPreviousData,
  })
}

/**
 * A write. After it succeeds every CRM query refetches (only the ones on
 * screen actually do), which is simpler than tracking which lists a change
 * touched and costs nothing at the CRM's size.
 */
export function useCrmWrite<TArgs, TResult = unknown>(fn: (crm: ReturnType<typeof useCrmApi>, args: TArgs) => Promise<TResult>) {
  const crm = useCrmApi()
  const client = useQueryClient()
  const { scope } = useCrmClient()
  return useMutation({
    mutationFn: (args: TArgs) => fn(crm, args),
    onSuccess: () => client.invalidateQueries({ queryKey: ["crm", scope] }),
  })
}
