"use client"

import { useEffect, useState, type ReactNode } from "react"
import { Loader2, Search } from "lucide-react"

import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { KindIcon } from "@/components/crm/parts"
import { kindLabel, useCrmSearch, type CrmKind, type CrmRecordRef } from "@/lib/crm/api"

/** Debounces a value, so typing doesn't fire a search per keystroke. */
export function useDebounced<T>(value: T, ms = 250) {
  const [debounced, setDebounced] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setDebounced(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return debounced
}

/**
 * Finds a record the person can see, by name, email or domain, and hands it
 * back. Used to link records, to log an activity on several, and anywhere a
 * screen needs "pick a contact / organization / deal".
 */
export function RecordPicker({
  kinds,
  exclude = [],
  onPick,
  trigger,
  placeholder,
  align = "start",
}: {
  kinds: CrmKind[]
  exclude?: { kind: CrmKind; id: number }[]
  onPick: (record: CrmRecordRef) => void
  trigger: ReactNode
  placeholder?: string
  align?: "start" | "end"
}) {
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState("")
  const debounced = useDebounced(q)
  const search = useCrmSearch(debounced, kinds, open)
  const results = (search.data?.items ?? []).filter((r) => !exclude.some((e) => e.kind === r.kind && e.id === r.id))

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        if (!next) setQ("")
      }}
    >
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent align={align} className="w-80 p-2">
        <div className="relative">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            autoFocus
            className="h-9 pl-9"
            placeholder={placeholder ?? `Search ${kinds.map((k) => kindLabel(k, true).toLowerCase()).join(", ")}`}
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
        <div className="mt-2 max-h-72 overflow-y-auto">
          {search.isFetching && results.length === 0 ? (
            <div className="flex items-center gap-2 px-2 py-3 text-sm text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" /> Searching…
            </div>
          ) : results.length === 0 ? (
            <p className="px-2 py-3 text-sm text-muted-foreground">
              {debounced ? "Nothing you can see matches." : "Start typing to search."}
            </p>
          ) : (
            results.map((r) => (
              <button
                key={`${r.kind}:${r.id}`}
                type="button"
                className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted"
                onClick={() => {
                  onPick(r)
                  setOpen(false)
                  setQ("")
                }}
              >
                <KindIcon kind={r.kind} className="shrink-0 text-muted-foreground" />
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{r.title}</span>
                  {r.subtitle ? <span className="block truncate text-xs text-muted-foreground">{r.subtitle}</span> : null}
                </span>
              </button>
            ))
          )}
        </div>
      </PopoverContent>
    </Popover>
  )
}
