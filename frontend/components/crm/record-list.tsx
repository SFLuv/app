"use client"

import { useEffect, useMemo, useState } from "react"
import Link from "next/link"
import { useRouter, useSearchParams } from "next/navigation"
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  Bookmark,
  Columns3,
  Building2,
  Handshake,
  Users,
  Filter,
  KanbanSquare,
  Loader2,
  Plus,
  Search,
  Share2,
  Tag,
  Trash2,
  UserRound,
  X,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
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
  DropdownMenuCheckboxItem,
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
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useToast } from "@/hooks/use-toast"
import { CrmEmpty, useCrmCan } from "@/components/crm/crm-shell"
import { CreateRecordDialog } from "@/components/crm/create-record-dialog"
import { crmErrorMessage, FieldDisplay, LevelBadge, PersonChip, SharedBadge } from "@/components/crm/parts"
import { useDebounced } from "@/components/crm/record-picker"
import { ExportButton } from "@/components/crm/export-button"
import {
  CRM_LEVELS,
  fieldValue,
  kindLabel,
  recordHref,
  useCrmList,
  useCrmMeta,
  useCrmViews,
  useCrmWrite,
  type CrmField,
  type CrmFilter,
  type CrmKind,
  type CrmLevelName,
  type CrmListParams,
  type CrmMeta,
  type CrmRecord,
} from "@/lib/crm/api"
import { cn } from "@/lib/utils"

const DEFAULT_COLUMNS: Record<CrmKind, string[]> = {
  contact: ["emails", "phones", "company", "lifecycle_stage", "owner_id", "updated_at"],
  company: ["domain", "city", "lifecycle_stage", "owner_id", "updated_at"],
  deal: ["amount_cents", "stage_id", "close_date", "company", "owner_id", "updated_at"],
}

const PAGE_SIZE = 50

/** The "company" column is a link, not a field: a contact's or deal's organization. */
const COMPANY_COLUMN: CrmField = { key: "company", label: "Organization", type: "text", editable: false, sortable: false }

function storedColumns(kind: CrmKind) {
  try {
    const raw = window.localStorage.getItem(`sfluv.crm.columns.${kind}`)
    if (raw) return JSON.parse(raw) as string[]
  } catch {
    // Storage can be unavailable; the defaults stand.
  }
  return DEFAULT_COLUMNS[kind]
}

function storeColumns(kind: CrmKind, columns: string[]) {
  try {
    window.localStorage.setItem(`sfluv.crm.columns.${kind}`, JSON.stringify(columns))
  } catch {
    // Nothing to do: columns just won't be remembered.
  }
}

/** Which operators each field type can be filtered with. */
function opsFor(field: CrmField): { value: string; label: string; needsValue: boolean }[] {
  const empty = [
    { value: "empty", label: "is empty", needsValue: false },
    { value: "not_empty", label: "is not empty", needsValue: false },
  ]
  switch (field.type) {
    case "select":
      return [{ value: "eq", label: "is", needsValue: true }, { value: "neq", label: "is not", needsValue: true }, ...empty]
    case "tags":
      return [{ value: "has", label: "has tag", needsValue: true }, { value: "not_has", label: "doesn't have tag", needsValue: true }, ...empty]
    case "emails":
    case "phones":
      return [{ value: "contains", label: "contains", needsValue: true }, ...empty]
    case "money":
    case "number":
      return [
        { value: "gt", label: "is more than", needsValue: true },
        { value: "lt", label: "is less than", needsValue: true },
        { value: "eq", label: "is", needsValue: true },
        ...empty,
      ]
    case "date":
    case "datetime":
      return [
        { value: "before", label: "is before", needsValue: true },
        { value: "after", label: "is after", needsValue: true },
        { value: "eq", label: "is on", needsValue: true },
        ...empty,
      ]
    case "checkbox":
      return [{ value: "eq", label: "is", needsValue: true }]
    case "owner":
      return [
        { value: "eq", label: "is", needsValue: true },
        { value: "neq", label: "is not", needsValue: true },
        { value: "empty", label: "has no owner", needsValue: false },
      ]
    case "stage":
    case "pipeline":
      return [{ value: "eq", label: "is", needsValue: true }, { value: "neq", label: "is not", needsValue: true }]
    default:
      return [
        { value: "contains", label: "contains", needsValue: true },
        { value: "not_contains", label: "doesn't contain", needsValue: true },
        { value: "eq", label: "is exactly", needsValue: true },
        ...empty,
      ]
  }
}

function FilterValueInput({
  field,
  value,
  onChange,
  meta,
}: {
  field: CrmField
  value: string
  onChange: (v: string) => void
  meta?: CrmMeta
}) {
  const choices: { value: string; label: string }[] | null =
    field.type === "select"
      ? (field.options ?? [])
      : field.type === "tags"
        ? (meta?.tags ?? []).map((t) => ({ value: t.name, label: t.name }))
        : field.type === "owner"
          ? (meta?.people ?? []).map((p) => ({ value: p.id, label: p.name }))
          : field.type === "stage"
            ? (meta?.pipelines ?? []).flatMap((p) => p.stages.map((s) => ({ value: String(s.id), label: `${s.name} (${p.name})` })))
            : field.type === "pipeline"
              ? (meta?.pipelines ?? []).map((p) => ({ value: String(p.id), label: p.name }))
              : field.type === "checkbox"
                ? [
                    { value: "true", label: "Yes" },
                    { value: "false", label: "No" },
                  ]
                : null
  if (choices) {
    return (
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger className="h-8">
          <SelectValue placeholder="Pick one" />
        </SelectTrigger>
        <SelectContent>
          {choices.map((c) => (
            <SelectItem key={c.value} value={c.value}>
              {c.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    )
  }
  return (
    <Input
      className="h-8"
      type={field.type === "date" || field.type === "datetime" ? "date" : "text"}
      inputMode={field.type === "money" || field.type === "number" ? "decimal" : undefined}
      placeholder={field.type === "money" ? "Amount" : "Value"}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    />
  )
}

function FilterBuilder({
  fields,
  filters,
  onChange,
  meta,
}: {
  fields: CrmField[]
  filters: CrmFilter[]
  onChange: (next: CrmFilter[]) => void
  meta?: CrmMeta
}) {
  const filterable = fields.filter((f) => f.type !== "textarea")
  const [fieldKey, setFieldKey] = useState(filterable[0]?.key ?? "")
  const field = filterable.find((f) => f.key === fieldKey) ?? filterable[0]
  const ops = field ? opsFor(field) : []
  const [op, setOp] = useState(ops[0]?.value ?? "")
  const [value, setValue] = useState("")
  useEffect(() => {
    setOp(field ? opsFor(field)[0].value : "")
    setValue("")
  }, [fieldKey]) // eslint-disable-line react-hooks/exhaustive-deps
  const needsValue = ops.find((o) => o.value === op)?.needsValue ?? true

  const describe = (f: CrmFilter) => {
    const fd = fields.find((x) => x.key === f.field)
    const opLabel = fd ? opsFor(fd).find((o) => o.value === f.op)?.label : f.op
    let shown = f.value === undefined ? "" : String(f.value)
    if (fd?.type === "owner") shown = meta?.people.find((p) => p.id === shown)?.name ?? shown
    if (fd?.type === "select") shown = fd.options?.find((o) => o.value === shown)?.label ?? shown
    if (fd?.type === "stage") {
      shown = meta?.pipelines.flatMap((p) => p.stages).find((s) => String(s.id) === shown)?.name ?? shown
    }
    return `${fd?.label ?? f.field} ${opLabel}${shown ? ` ${shown}` : ""}`
  }

  return (
    <div className="space-y-3">
      {filters.length > 0 && (
        <div className="space-y-1.5">
          {filters.map((f, i) => (
            <div key={i} className="flex items-center justify-between gap-2 rounded-md bg-muted/50 py-1 pl-2 pr-1 text-sm">
              <span className="min-w-0 truncate">{describe(f)}</span>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="h-6 w-6 shrink-0 text-muted-foreground"
                aria-label="Remove filter"
                onClick={() => onChange(filters.filter((_, j) => j !== i))}
              >
                <X className="h-3.5 w-3.5" />
              </Button>
            </div>
          ))}
        </div>
      )}
      <div className="space-y-2">
        <Select value={fieldKey} onValueChange={setFieldKey}>
          <SelectTrigger className="h-8">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {filterable.map((f) => (
              <SelectItem key={f.key} value={f.key}>
                {f.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={op} onValueChange={setOp}>
          <SelectTrigger className="h-8">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {ops.map((o) => (
              <SelectItem key={o.value} value={o.value}>
                {o.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {needsValue && field && <FilterValueInput field={field} value={value} onChange={setValue} meta={meta} />}
        <Button
          size="sm"
          className="w-full"
          disabled={!field || (needsValue && value === "")}
          onClick={() => {
            onChange([...filters, { field: field.key, op, value: needsValue ? value : undefined }])
            setValue("")
          }}
        >
          Add filter
        </Button>
      </div>
    </div>
  )
}

function SaveViewDialog({
  open,
  onOpenChange,
  kind,
  params,
  columns,
  onSaved,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  kind: CrmKind
  params: CrmListParams
  columns: string[]
  onSaved: (id: number) => void
}) {
  const [name, setName] = useState("")
  const { toast } = useToast()
  const save = useCrmWrite((crm, body: unknown) => crm.post<{ id: number }>("/crm/views", body as Record<string, unknown>))
  useEffect(() => {
    if (open) setName("")
  }, [open])
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-sm">
        <DialogHeader>
          <DialogTitle>Save this view</DialogTitle>
          <DialogDescription>Saves the search, filters, sort and columns. Views are yours only.</DialogDescription>
        </DialogHeader>
        <Input autoFocus placeholder="View name" value={name} onChange={(e) => setName(e.target.value)} />
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button
            disabled={!name.trim() || save.isPending}
            onClick={async () => {
              try {
                const { page: _page, ...rest } = params
                const res = await save.mutateAsync({ object_kind: kind, name, config: { params: rest, columns } })
                onSaved(res.id)
                onOpenChange(false)
              } catch (err) {
                toast({ title: "Couldn't save the view", description: crmErrorMessage(err), variant: "destructive" })
              }
            }}
          >
            Save view
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Bulk actions on the selected rows. */
function BulkBar({
  kind,
  ids,
  onDone,
  meta,
}: {
  kind: CrmKind
  ids: number[]
  onDone: () => void
  meta?: CrmMeta
}) {
  const can = useCrmCan()
  const { toast } = useToast()
  const [dialog, setDialog] = useState<"" | "assign" | "tag" | "untag" | "share" | "delete">("")
  const [owner, setOwner] = useState("")
  const [tag, setTag] = useState("")
  const [shareWith, setShareWith] = useState("")
  const [level, setLevel] = useState<CrmLevelName>("view")
  const bulk = useCrmWrite((crm, body: Record<string, unknown>) =>
    crm.post<{ changed: number; skipped: number }>(`/crm/records/${kind}/bulk`, body),
  )

  const run = async (body: Record<string, unknown>, verb: string) => {
    try {
      const res = await bulk.mutateAsync({ ids, ...body })
      toast({
        title: `${verb} ${res.changed} ${kindLabel(kind, res.changed !== 1).toLowerCase()}`,
        description: res.skipped ? `${res.skipped} skipped: you don't have access to change ${res.skipped === 1 ? "it" : "them"}.` : undefined,
      })
      setDialog("")
      onDone()
    } catch (err) {
      toast({ title: "That didn't work", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  return (
    <Card>
      <CardContent className="flex flex-wrap items-center gap-2 p-3 text-sm">
        <span className="font-medium">{ids.length} selected</span>
        <Button size="sm" variant="outline" onClick={() => setDialog("assign")}>
          <UserRound className="mr-1.5 h-3.5 w-3.5" /> Assign
        </Button>
        <Button size="sm" variant="outline" onClick={() => setDialog("tag")}>
          <Tag className="mr-1.5 h-3.5 w-3.5" /> Tag
        </Button>
        <Button size="sm" variant="outline" onClick={() => setDialog("untag")}>
          Remove tag
        </Button>
        <Button size="sm" variant="outline" onClick={() => setDialog("share")}>
          <Share2 className="mr-1.5 h-3.5 w-3.5" /> Share
        </Button>
        {can.delete && (
          <Button size="sm" variant="destructive" onClick={() => setDialog("delete")}>
            <Trash2 className="mr-1.5 h-3.5 w-3.5" /> Delete
          </Button>
        )}
        <Button size="sm" variant="ghost" onClick={onDone}>
          Clear
        </Button>
      </CardContent>

      <Dialog open={dialog !== ""} onOpenChange={(o) => !o && setDialog("")}>
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>
              {dialog === "assign" && "Give them to someone"}
              {dialog === "tag" && "Add a tag"}
              {dialog === "untag" && "Remove a tag"}
              {dialog === "share" && "Share them"}
              {dialog === "delete" && `Delete ${ids.length} ${kindLabel(kind, ids.length !== 1).toLowerCase()}?`}
            </DialogTitle>
            <DialogDescription>
              {dialog === "assign" && "The new owner manages them. You keep access only if they're shared with you."}
              {dialog === "share" && "Adds the share to each one you manage; it never lowers anyone's access."}
              {dialog === "delete" && "Only the ones you manage are deleted. This can't be undone from the CRM."}
              {(dialog === "tag" || dialog === "untag") && "Applies to each one you can edit."}
            </DialogDescription>
          </DialogHeader>
          {dialog === "assign" && (
            <Select value={owner} onValueChange={setOwner}>
              <SelectTrigger>
                <SelectValue placeholder="Pick a person" />
              </SelectTrigger>
              <SelectContent>
                {(meta?.people ?? []).map((p) => (
                  <SelectItem key={p.id} value={p.id}>
                    {p.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
          {(dialog === "tag" || dialog === "untag") && (
            <>
              <Input placeholder="Tag" value={tag} onChange={(e) => setTag(e.target.value)} list="crm-bulk-tags" />
              <datalist id="crm-bulk-tags">
                {(meta?.tags ?? []).map((t) => (
                  <option key={t.id} value={t.name} />
                ))}
              </datalist>
            </>
          )}
          {dialog === "share" && (
            <div className="space-y-2">
              <Select value={shareWith} onValueChange={setShareWith}>
                <SelectTrigger>
                  <SelectValue placeholder="Share with" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="everyone">Everyone in the CRM</SelectItem>
                  {(meta?.teams ?? []).map((t) => (
                    <SelectItem key={t.id} value={`team:${t.id}`}>
                      {t.name} (team)
                    </SelectItem>
                  ))}
                  {(meta?.people ?? [])
                    .filter((p) => p.id !== meta?.me.id)
                    .map((p) => (
                      <SelectItem key={p.id} value={`user:${p.id}`}>
                        {p.name}
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
              <Select value={level} onValueChange={(v) => setLevel(v as CrmLevelName)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {CRM_LEVELS.filter((l) => shareWith !== "everyone" || l.value !== "manage").map((l) => (
                    <SelectItem key={l.value} value={l.value}>
                      {l.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setDialog("")}>
              Cancel
            </Button>
            <Button
              variant={dialog === "delete" ? "destructive" : "default"}
              disabled={
                bulk.isPending ||
                (dialog === "assign" && !owner) ||
                ((dialog === "tag" || dialog === "untag") && !tag.trim()) ||
                (dialog === "share" && !shareWith)
              }
              onClick={() => {
                if (dialog === "assign") void run({ action: "assign", owner_id: owner }, "Assigned")
                if (dialog === "tag") void run({ action: "tag", tag: tag.trim() }, "Tagged")
                if (dialog === "untag") void run({ action: "untag", tag: tag.trim() }, "Untagged")
                if (dialog === "delete") void run({ action: "delete" }, "Deleted")
                if (dialog === "share") {
                  const share =
                    shareWith === "everyone"
                      ? { subject_kind: "everyone", level }
                      : shareWith.startsWith("team:")
                        ? { subject_kind: "team", team_id: Number(shareWith.slice(5)), level }
                        : { subject_kind: "user", user_id: shareWith.slice(5), level }
                  void run({ action: "share", share }, "Shared")
                }
              }}
            >
              {bulk.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              {dialog === "delete" ? "Delete" : "Apply"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  )
}

function subtitleOf(record: CrmRecord) {
  if (record.kind === "contact") return (record.emails as string[] | undefined)?.[0] ?? (record.job_title as string)
  if (record.kind === "company") return record.domain as string
  return record.company?.title
}

/** A list of one kind of record, with everything a list does. */
export function RecordList({ kind }: { kind: CrmKind }) {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const router = useRouter()
  const searchParams = useSearchParams()
  const views = useCrmViews(kind)

  const [q, setQ] = useState("")
  const search = useDebounced(q, 300)
  const [owner, setOwner] = useState("")
  const [filters, setFilters] = useState<CrmFilter[]>([])
  const [sort, setSort] = useState("-updated_at")
  const [page, setPage] = useState(1)
  const [columns, setColumns] = useState<string[]>(DEFAULT_COLUMNS[kind])
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [viewId, setViewId] = useState<number | null>(null)
  const [savingView, setSavingView] = useState(false)
  const [creating, setCreating] = useState(false)

  useEffect(() => setColumns(storedColumns(kind)), [kind])
  useEffect(() => {
    if (searchParams.get("new") === "1" && can.edit) setCreating(true)
  }, [searchParams, can.edit])
  useEffect(() => setPage(1), [search, owner, filters, sort])

  const params: CrmListParams = { q: search, owner, filters, sort, page, page_size: PAGE_SIZE }
  const list = useCrmList(kind, params)
  const fields = meta?.fields[kind] ?? []
  const fieldFor = (key: string) => (key === "company" ? COMPANY_COLUMN : fields.find((f) => f.key === key))
  const visibleColumns = columns.map(fieldFor).filter((f): f is CrmField => Boolean(f))
  const items = list.data?.items ?? []
  const total = list.data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const deleteView = useCrmWrite((crm, id: number) => crm.del(`/crm/views/${id}`))

  const applyView = (id: number | null) => {
    setViewId(id)
    const view = views.data?.find((v) => v.id === id)
    const p = view?.config.params ?? {}
    setQ(p.q ?? "")
    setOwner(p.owner ?? "")
    setFilters(p.filters ?? [])
    setSort(p.sort ?? "-updated_at")
    if (view?.config.columns) setColumns(view.config.columns)
  }

  const toggleSort = (field: CrmField) => {
    if (!field.sortable) return
    setSort(sort === field.key ? `-${field.key}` : sort === `-${field.key}` ? field.key : field.key)
  }

  const allSelected = items.length > 0 && items.every((r) => selected.has(r.id))
  const plural = kindLabel(kind, true)

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[12rem] flex-1">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            className="pl-9"
            placeholder={`Search ${plural.toLowerCase()}`}
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>

        {/* "All" is the empty owner filter; the tab needs a non-empty value to stand for it. */}
        <Tabs value={owner || "all"} onValueChange={(v) => setOwner(v === "all" ? "" : v)}>
          <TabsList className="h-auto flex-wrap justify-start" aria-label="Whose records">
            {[
              { value: "all", label: "All" },
              { value: "me", label: "Mine" },
              { value: "others", label: "Shared with me" },
              // A leaver's records wait here for a CRM admin to hand them over.
              ...(can.admin ? [{ value: "orphaned", label: "Needs an owner" }] : []),
            ].map((o) => (
              <TabsTrigger key={o.value} value={o.value}>
                {o.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>

        <Popover>
          <PopoverTrigger asChild>
            <Button variant="outline">
              <Filter className="mr-2 h-4 w-4" /> Filters{filters.length > 0 ? ` (${filters.length})` : ""}
            </Button>
          </PopoverTrigger>
          <PopoverContent align="end" className="w-72">
            <FilterBuilder fields={fields} filters={filters} onChange={setFilters} meta={meta} />
          </PopoverContent>
        </Popover>

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="outline">
              <Bookmark className="mr-2 h-4 w-4" />
              {views.data?.find((v) => v.id === viewId)?.name ?? "Views"}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuItem onSelect={() => applyView(null)}>All {plural.toLowerCase()}</DropdownMenuItem>
            {(views.data ?? []).map((v) => (
              <DropdownMenuItem key={v.id} onSelect={() => applyView(v.id)} className="justify-between">
                <span className="truncate">{v.name}</span>
                <button
                  type="button"
                  aria-label={`Delete view ${v.name}`}
                  className="text-muted-foreground hover:text-red-600"
                  onClick={(e) => {
                    e.preventDefault()
                    e.stopPropagation()
                    void deleteView.mutateAsync(v.id).then(() => viewId === v.id && setViewId(null))
                  }}
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </DropdownMenuItem>
            ))}
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => setSavingView(true)}>Save current view…</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="outline" size="icon" aria-label="Choose columns">
              <Columns3 className="h-4 w-4" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="max-h-80 w-56 overflow-y-auto">
            <DropdownMenuLabel>Columns</DropdownMenuLabel>
            {[...(kind === "company" ? [] : [COMPANY_COLUMN]), ...fields.filter((f) => f.type !== "textarea")].map((f) => (
              <DropdownMenuCheckboxItem
                key={f.key}
                checked={columns.includes(f.key)}
                onSelect={(e) => e.preventDefault()}
                onCheckedChange={(checked) => {
                  const next = checked ? [...columns, f.key] : columns.filter((c) => c !== f.key)
                  setColumns(next)
                  storeColumns(kind, next)
                }}
              >
                {f.label}
              </DropdownMenuCheckboxItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>

        {can.export && <ExportButton kind={kind} params={params} />}

        {kind === "deal" && (
          <Button variant="outline" asChild>
            <Link href="/crm/deals/board">
              <KanbanSquare className="mr-2 h-4 w-4" /> Board
            </Link>
          </Button>
        )}

        {can.edit && (
          <Button onClick={() => setCreating(true)}>
            <Plus className="mr-2 h-4 w-4" /> New {kindLabel(kind).toLowerCase()}
          </Button>
        )}
      </div>

      {selected.size > 0 && <BulkBar kind={kind} ids={[...selected]} meta={meta} onDone={() => setSelected(new Set())} />}

      <div className="space-y-4">
        {list.isError ? (
          <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
            <AlertTriangle className="h-4 w-4 flex-shrink-0" />
            <span>
              Couldn&apos;t load {plural.toLowerCase()}: {crmErrorMessage(list.error)}
            </span>
          </div>
        ) : list.isPending || !meta ? (
          <Card>
            <CardContent className="space-y-2 p-4">
              {Array.from({ length: 6 }).map((_, i) => (
                <Skeleton key={i} className="h-11 w-full" />
              ))}
            </CardContent>
          </Card>
        ) : items.length === 0 ? (
          <CrmEmpty
            icon={kind === "company" ? Building2 : kind === "contact" ? Users : Handshake}
            title={search || filters.length || owner ? `No ${plural.toLowerCase()} match` : `No ${plural.toLowerCase()} yet`}
            body={
              search || filters.length || owner
                ? "Try a different search or fewer filters."
                : `Add your first ${kindLabel(kind).toLowerCase()}, or import a spreadsheet. Records others share with you appear here too.`
            }
            action={
              can.edit && !search && !filters.length ? (
                <Button onClick={() => setCreating(true)}>
                  <Plus className="mr-2 h-4 w-4" /> New {kindLabel(kind).toLowerCase()}
                </Button>
              ) : undefined
            }
          />
        ) : (
          <Card className="overflow-hidden">
            <CardContent className="overflow-x-auto p-0">
              <table className="w-full min-w-[640px] text-sm">
                <thead>
                  <tr>
                    <th className="w-10 px-3 py-3 text-left text-xs font-medium text-muted-foreground">
                      <Checkbox
                        aria-label="Select all on this page"
                        checked={allSelected}
                        onCheckedChange={(c) => setSelected(c === true ? new Set(items.map((r) => r.id)) : new Set())}
                      />
                    </th>
                    <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">
                      <button type="button" className="inline-flex items-center gap-1" onClick={() => setSort(sort === "title" ? "-title" : "title")}>
                        Name
                        {sort === "title" && <ArrowUp className="h-3 w-3" />}
                        {sort === "-title" && <ArrowDown className="h-3 w-3" />}
                      </button>
                    </th>
                    {visibleColumns.map((f) => (
                      <th key={f.key} className="whitespace-nowrap px-3 py-3 text-left text-xs font-medium text-muted-foreground">
                        <button
                          type="button"
                          className={cn("inline-flex items-center gap-1", !f.sortable && "cursor-default")}
                          onClick={() => toggleSort(f)}
                        >
                          {f.label}
                          {sort === f.key && <ArrowUp className="h-3 w-3" />}
                          {sort === `-${f.key}` && <ArrowDown className="h-3 w-3" />}
                        </button>
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody className={cn(list.isFetching && "opacity-70")}>
                  {items.map((r) => (
                    <tr
                      key={r.id}
                      className="cursor-pointer border-t transition-colors hover:bg-muted/30"
                      onClick={(e) => {
                        if ((e.target as HTMLElement).closest("a,button,[role=checkbox]")) return
                        router.push(recordHref(kind, r.id))
                      }}
                    >
                      <td className="px-3 py-2">
                        <Checkbox
                          aria-label={`Select ${r.title}`}
                          checked={selected.has(r.id)}
                          onCheckedChange={(c) => {
                            const next = new Set(selected)
                            if (c === true) next.add(r.id)
                            else next.delete(r.id)
                            setSelected(next)
                          }}
                        />
                      </td>
                      <td className="max-w-[18rem] px-3 py-2">
                        <Link href={recordHref(kind, r.id)} className="block truncate font-medium hover:underline">
                          {r.title}
                        </Link>
                        <span className="flex items-center gap-1.5">
                          {subtitleOf(r) ? <span className="truncate text-xs text-muted-foreground">{subtitleOf(r)}</span> : null}
                          {r.owner_id !== meta.me.id && r.level < 4 ? <LevelBadge level={r.level} /> : r.is_shared ? <SharedBadge /> : null}
                        </span>
                      </td>
                      {visibleColumns.map((f) => (
                        <td key={f.key} className="max-w-[16rem] truncate px-3 py-2 align-middle">
                          {f.key === "company" ? (
                            r.company ? (
                              <Link href={recordHref("company", r.company.id)} className="hover:underline">
                                {r.company.title}
                              </Link>
                            ) : (
                              <span className="text-muted-foreground">—</span>
                            )
                          ) : f.type === "owner" ? (
                            r.owner ? <PersonChip name={r.owner.name} /> : <span className="text-muted-foreground">Unassigned</span>
                          ) : (
                            <FieldDisplay field={f} value={fieldValue(r, f)} record={r} meta={meta} />
                          )}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </CardContent>
          </Card>
        )}

        {items.length > 0 && (
          <div className="flex items-center justify-between text-sm text-muted-foreground">
            <span>
              {total.toLocaleString()} {total === 1 ? kindLabel(kind).toLowerCase() : plural.toLowerCase()}
            </span>
            {pages > 1 && (
              <span className="flex items-center gap-2">
                <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage(page - 1)}>
                  Previous
                </Button>
                Page {page} of {pages}
                <Button variant="outline" size="sm" disabled={page >= pages} onClick={() => setPage(page + 1)}>
                  Next
                </Button>
              </span>
            )}
          </div>
        )}
      </div>

      <SaveViewDialog
        open={savingView}
        onOpenChange={setSavingView}
        kind={kind}
        params={params}
        columns={columns}
        onSaved={(id) => setViewId(id)}
      />
      <CreateRecordDialog
        kind={kind}
        open={creating}
        onOpenChange={(o) => {
          setCreating(o)
          if (!o && searchParams.get("new")) router.replace(`/crm/${kind === "company" ? "organizations" : kind === "contact" ? "contacts" : "deals"}`)
        }}
      />
    </div>
  )
}
