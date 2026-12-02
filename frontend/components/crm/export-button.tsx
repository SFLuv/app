"use client"

import { useState } from "react"
import { Download, Loader2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import { useToast } from "@/hooks/use-toast"
import { crmErrorMessage } from "@/components/crm/parts"
import { qs, useCrmApi } from "@/lib/crm/client"
import { kindSegment, type CrmKind, type CrmListParams } from "@/lib/crm/api"

/**
 * Downloads what the list shows (its search, filters and sort, every page)
 * as CSV. The server builds the file from the same visible set the list
 * reads, so an export can never include a record the person can't open.
 */
export function ExportButton({ kind, params }: { kind: CrmKind; params: CrmListParams }) {
  const crm = useCrmApi()
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)

  const download = async () => {
    setBusy(true)
    try {
      const res = await crm.raw(
        `/crm/records/${kind}/export${qs({
          q: params.q,
          owner: params.owner,
          sort: params.sort,
          filters: params.filters && params.filters.length > 0 ? JSON.stringify(params.filters) : undefined,
        })}`,
      )
      const blob = await res.blob()
      const url = URL.createObjectURL(blob)
      const a = document.createElement("a")
      a.href = url
      a.download = `sfluv-crm-${kindSegment(kind)}-${new Date().toISOString().slice(0, 10)}.csv`
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(url)
    } catch (err) {
      toast({ title: "Couldn't export", description: crmErrorMessage(err), variant: "destructive" })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Button variant="outline" onClick={() => void download()} disabled={busy}>
      {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Download className="mr-2 h-4 w-4" />}
      Export
    </Button>
  )
}
