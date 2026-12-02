"use client"

import { useState } from "react"
import { Loader2, Search } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { useToast } from "@/hooks/use-toast"
import { crmErrorMessage, KindIcon } from "@/components/crm/parts"
import { useDebounced } from "@/components/crm/record-picker"
import { kindLabel, useCrmSearch, useCrmWrite, type CrmRecordDetail, type CrmRecordRef } from "@/lib/crm/api"

/**
 * Merges a duplicate into this record. This one stays; the other fills its
 * blanks, adds its emails, phones and tags, hands over its links, timeline,
 * shares, mail and SFLUV items, and is deleted. Both must be records you
 * manage.
 */
export function MergeDialog({ open, onOpenChange, record }: { open: boolean; onOpenChange: (open: boolean) => void; record: CrmRecordDetail }) {
  const { toast } = useToast()
  const [q, setQ] = useState("")
  const [picked, setPicked] = useState<CrmRecordRef | null>(null)
  const debounced = useDebounced(q)
  const search = useCrmSearch(debounced, [record.kind], open && !picked)
  const merge = useCrmWrite((crm, otherId: number) => crm.post(`/crm/records/${record.kind}/${record.id}/merge`, { other_id: otherId }))
  const results = (search.data?.items ?? []).filter((r) => r.id !== record.id)
  const label = kindLabel(record.kind).toLowerCase()

  const close = (next: boolean) => {
    if (!next) {
      setQ("")
      setPicked(null)
    }
    onOpenChange(next)
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Merge a duplicate into {record.title}</DialogTitle>
          <DialogDescription>
            {picked
              ? `${picked.title} fills in anything blank here and adds its emails, phones and tags. Its linked records, timeline, shares, mail and SFLUV items move to ${record.title}, and ${picked.title} is deleted.`
              : `Find the ${label} to merge in. You need to manage both.`}
          </DialogDescription>
        </DialogHeader>
        {picked ? (
          <div className="flex items-center gap-2 rounded-lg border p-3 text-sm">
            <KindIcon kind={picked.kind} className="text-muted-foreground" />
            <span className="font-medium">{picked.title}</span>
            {picked.subtitle ? <span className="text-muted-foreground">· {picked.subtitle}</span> : null}
          </div>
        ) : (
          <div className="space-y-2">
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <Input autoFocus className="pl-9" placeholder={`Search ${kindLabel(record.kind, true).toLowerCase()}`} value={q} onChange={(e) => setQ(e.target.value)} />
            </div>
            <div className="max-h-64 overflow-y-auto">
              {results.length === 0 ? (
                <p className="p-2 text-sm text-muted-foreground">{debounced ? "Nothing you can see matches." : "Start typing."}</p>
              ) : (
                results.map((r) => (
                  <button
                    key={r.id}
                    type="button"
                    onClick={() => setPicked(r)}
                    className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted"
                  >
                    <KindIcon kind={r.kind} className="shrink-0 text-muted-foreground" />
                    <span className="min-w-0 flex-1 truncate">{r.title}</span>
                    {r.subtitle ? <span className="truncate text-xs text-muted-foreground">{r.subtitle}</span> : null}
                  </button>
                ))
              )}
            </div>
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={() => (picked ? setPicked(null) : close(false))}>
            {picked ? "Back" : "Cancel"}
          </Button>
          {picked && (
            <Button
              variant="destructive"
              disabled={merge.isPending}
              onClick={() =>
                void merge
                  .mutateAsync(picked.id)
                  .then(() => {
                    toast({ title: "Merged", description: `${picked.title} is now part of ${record.title}.` })
                    close(false)
                  })
                  .catch((err) => toast({ title: "Couldn't merge", description: crmErrorMessage(err), variant: "destructive" }))
              }
            >
              {merge.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Merge and delete {picked.title}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
