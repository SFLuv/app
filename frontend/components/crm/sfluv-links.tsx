"use client"

import { useState } from "react"
import Link from "next/link"
import { useQuery } from "@tanstack/react-query"
import { AlertTriangle, ExternalLink, Link2, Loader2, Lock, Plus, Search, Sparkles, X } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useToast } from "@/hooks/use-toast"
import { useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { useDebounced } from "@/components/crm/record-picker"
import { qs, useCrmApi, useCrmKey } from "@/lib/crm/client"
import { useCrmWrite, type CrmKind, type CrmPerson } from "@/lib/crm/api"

/**
 * SFLUV items attached to a record: a contact's user account, an
 * organization's partner organization or merchant location, a deal's workflow
 * or transaction. They're read live from the app. Anyone who can see the record
 * sees each item's summary; details the app keeps to admins (W-9 status,
 * payouts, balances, form answers) show only to people who see them there.
 */

interface SfluvItem {
  link_id?: number
  type: string
  ref: string
  title: string
  subtitle?: string
  status?: string
  path?: string
  details?: Record<string, string>
  restricted?: boolean
  missing?: boolean
  linked_by?: CrmPerson
  linked_at?: string
}

interface SfluvItemType {
  type: string
  label: string
  plural: string
  kinds: string[]
  hint: string
  /** How far this person can search it: by name, by exact value, or not at all. */
  search: "full" | "exact" | "none"
}

function useItemTypes() {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({ queryKey: key("sfluv-types"), queryFn: () => crm.get<SfluvItemType[]>("/crm/sfluv/types"), staleTime: Infinity })
}

function ItemRow({
  item,
  types,
  canEdit,
  showPath,
  onRemove,
}: {
  item: SfluvItem
  types: SfluvItemType[]
  canEdit: boolean
  /** The app screen it links to is admin-only, so only admins get the link. */
  showPath: boolean
  onRemove?: () => void
}) {
  const [open, setOpen] = useState(false)
  const typeLabel = types.find((t) => t.type === item.type)?.label ?? item.type
  const details = Object.entries(item.details ?? {})
  return (
    <li className="group rounded-lg border p-2.5">
      <div className="flex items-start justify-between gap-2">
        <button type="button" className="min-w-0 text-left" onClick={() => setOpen(!open)} disabled={details.length === 0 && !item.restricted}>
          <span className="block text-[11px] font-medium uppercase tracking-wide text-muted-foreground">{typeLabel}</span>
          <span className="block truncate text-sm font-medium">{item.title}</span>
          {item.subtitle ? <span className="block truncate text-xs text-muted-foreground">{item.subtitle}</span> : null}
        </button>
        <span className="flex shrink-0 items-center gap-1">
          {item.missing ? (
            <Badge variant="secondary">No longer in SFLUV</Badge>
          ) : item.status ? (
            <Badge variant="outline" className="font-medium capitalize">
              {item.status}
            </Badge>
          ) : null}
          {item.path && showPath && (
            <Button variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground" asChild>
              <Link href={item.path} aria-label="Open in SFLUV">
                <ExternalLink className="h-3.5 w-3.5" />
              </Link>
            </Button>
          )}
          {canEdit && onRemove && (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={`Remove ${item.title}`}
              onClick={onRemove}
              className="h-7 w-7 text-muted-foreground opacity-0 hover:text-red-600 focus-visible:opacity-100 group-hover:opacity-100"
            >
              <X className="h-3.5 w-3.5" />
            </Button>
          )}
        </span>
      </div>
      {open && (
        <div className="mt-2 space-y-1 border-t pt-2 text-xs">
          {details.map(([k, v]) => (
            <p key={k} className="break-words">
              <span className="text-muted-foreground">{k}: </span>
              <span>{v}</span>
            </p>
          ))}
          {item.restricted && (
            <p className="flex items-center gap-1 text-muted-foreground">
              <Lock className="h-3 w-3" /> More detail is visible to SFLUV admins only.
            </p>
          )}
        </div>
      )}
    </li>
  )
}

function AttachDialog({
  open,
  onOpenChange,
  kind,
  types,
  onPick,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  kind: CrmKind
  types: SfluvItemType[]
  /** `value` is what was typed: exact-only lookups need it to attach. */
  onPick: (item: SfluvItem, value: string) => void
}) {
  const crm = useCrmApi()
  const key = useCrmKey()
  const ordered = [...types]
    .filter((t) => t.search !== "none")
    .sort((a, b) => Number(b.kinds.includes(kind)) - Number(a.kinds.includes(kind)))
  const [type, setType] = useState(ordered[0]?.type ?? "user")
  const [q, setQ] = useState("")
  const debounced = useDebounced(q, 300)
  const search = useQuery({
    queryKey: key("sfluv-search", type, debounced),
    queryFn: () => crm.get<{ items: SfluvItem[] }>(`/crm/sfluv/search${qs({ type, q: debounced })}`),
    enabled: open && debounced.trim().length > 0,
  })
  const hint = types.find((t) => t.type === type)?.hint
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Attach from SFLUV</DialogTitle>
          <DialogDescription>Link a user, organization, merchant, workflow or other SFLUV item to this record.</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Select
            value={type}
            onValueChange={(t) => {
              setType(t)
              setQ("")
            }}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {ordered.map((t) => (
                <SelectItem key={t.type} value={t.type}>
                  {t.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <div className="relative">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input autoFocus className="pl-9" placeholder={hint} value={q} onChange={(e) => setQ(e.target.value)} />
          </div>
          <div className="max-h-72 space-y-1 overflow-y-auto">
            {search.isFetching && (search.data?.items ?? []).length === 0 ? (
              <p className="flex items-center gap-2 p-2 text-sm text-muted-foreground">
                <Loader2 className="h-4 w-4 animate-spin" /> Searching…
              </p>
            ) : (search.data?.items ?? []).length === 0 ? (
              <p className="p-2 text-sm text-muted-foreground">{debounced ? "Nothing matches." : hint}</p>
            ) : (
              (search.data?.items ?? []).map((it) => (
                <button
                  key={`${it.type}:${it.ref}`}
                  type="button"
                  onClick={() => onPick(it, debounced.trim())}
                  className="flex w-full items-start justify-between gap-2 rounded-md p-2 text-left hover:bg-muted"
                >
                  <span className="min-w-0">
                    <span className="block truncate text-sm font-medium">{it.title}</span>
                    {it.subtitle ? <span className="block truncate text-xs text-muted-foreground">{it.subtitle}</span> : null}
                  </span>
                  {it.status ? (
                    <Badge variant="outline" className="shrink-0 capitalize">
                      {it.status}
                    </Badge>
                  ) : null}
                </button>
              ))
            )}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** The record page's "Linked in SFLUV" panel. */
export function SfluvLinksPanel({ kind, id, level }: { kind: CrmKind; id: number; level: number }) {
  const can = useCrmCan()
  const crm = useCrmApi()
  const key = useCrmKey()
  const { toast } = useToast()
  const types = useItemTypes().data ?? []
  const [adding, setAdding] = useState(false)
  const data = useQuery({
    queryKey: key("sfluv-items", kind, id),
    queryFn: () => crm.get<{ items: SfluvItem[]; suggestions: SfluvItem[]; details: boolean }>(`/crm/records/${kind}/${id}/sfluv`),
  })
  const attach = useCrmWrite((api, item: SfluvItem & { value?: string }) =>
    api.post(`/crm/records/${kind}/${id}/sfluv`, { type: item.type, ref: item.ref, value: item.value }),
  )
  const detach = useCrmWrite((api, linkId: number) => api.del(`/crm/records/${kind}/${id}/sfluv/${linkId}`))
  const canEdit = can.edit && level >= 3
  const fail = (err: unknown) => toast({ title: "That didn't work", description: crmErrorMessage(err), variant: "destructive" })

  const items = data.data?.items ?? []
  const suggestions = data.data?.suggestions ?? []

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0">
        <CardTitle className="flex items-center gap-2 text-lg">
          <Link2 className="h-4 w-4 text-muted-foreground" />
          Linked in SFLUV
        </CardTitle>
        {canEdit && (
          <Button variant="ghost" size="sm" className="h-7 px-2" onClick={() => setAdding(true)}>
            <Plus className="mr-1 h-3.5 w-3.5" /> Attach
          </Button>
        )}
      </CardHeader>
      <CardContent className="space-y-4">
        {data.isPending ? (
          <p className="text-sm text-muted-foreground">Loading…</p>
        ) : data.isError ? (
          <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
            <AlertTriangle className="h-4 w-4 flex-shrink-0" />
            <span>{crmErrorMessage(data.error)}</span>
          </div>
        ) : (
          <>
            {items.length === 0 ? (
              <p className="text-sm text-muted-foreground">Nothing attached.</p>
            ) : (
              <ul className="space-y-2">
                {items.map((it) => (
                  <ItemRow
                    key={it.link_id}
                    item={it}
                    types={types}
                    canEdit={canEdit}
                    showPath={data.data?.details === true}
                    onRemove={it.link_id ? () => void detach.mutateAsync(it.link_id as number).catch(fail) : undefined}
                  />
                ))}
              </ul>
            )}
            {canEdit && suggestions.length > 0 && (
              <div className="space-y-2">
                <p className="flex items-center gap-1 text-xs font-medium text-muted-foreground">
                  <Sparkles className="h-3 w-3" /> Looks like
                </p>
                {suggestions.map((s) => (
                  <button
                    key={`${s.type}:${s.ref}`}
                    type="button"
                    onClick={() => void attach.mutateAsync(s).catch(fail)}
                    className="flex w-full items-center justify-between gap-2 rounded-lg border border-dashed p-2 text-left text-sm hover:bg-muted/50"
                  >
                    <span className="min-w-0">
                      <span className="block truncate font-medium">{s.title}</span>
                      <span className="block truncate text-xs text-muted-foreground">
                        {types.find((t) => t.type === s.type)?.label}
                        {s.subtitle ? ` · ${s.subtitle}` : ""}
                      </span>
                    </span>
                    <Plus className="h-4 w-4 shrink-0 text-muted-foreground" />
                  </button>
                ))}
              </div>
            )}
          </>
        )}
      </CardContent>
      <AttachDialog
        open={adding}
        onOpenChange={setAdding}
        kind={kind}
        types={types}
        onPick={(item, value) =>
          void attach
            .mutateAsync({ ...item, value })
            .then(() => setAdding(false))
            .catch(fail)
        }
      />
    </Card>
  )
}
