"use client"

import { useEffect, useState } from "react"
import { useRouter } from "next/navigation"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Eye, Loader2, ShieldAlert, X } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useToast } from "@/hooks/use-toast"
import { crmErrorMessage, RecordLink } from "@/components/crm/parts"
import { eventSentence } from "@/components/crm/timeline"
import { useCrmApi, useCrmClient } from "@/lib/crm/client"
import { formatDateTime, useCrmMeta, type CrmEvent, type CrmPerson } from "@/lib/crm/api"

/**
 * Warp: a CRM admin working in somebody else's CRM, as them, with their
 * permissions. Everything done is recorded as the admin's own action; the
 * person is shown it the next time they open the CRM. Their Gmail stays
 * theirs: the inbox and sending are off for the length of the warp.
 */

export interface WarpSession {
  id: string
  admin?: CrmPerson
  target: CrmPerson
  reason: string
  started_at: string
  expires_at: string
  ended_at?: string
  seen_at?: string
  changes?: CrmEvent[]
  change_count: number
}

/** The ⋮ menu entry that starts a warp, with its dialog. */
export function WarpMenuItem() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <DropdownMenuItem
        onSelect={(e) => {
          e.preventDefault()
          setOpen(true)
        }}
      >
        <Eye /> View as someone…
      </DropdownMenuItem>
      <StartWarpDialog open={open} onOpenChange={setOpen} />
    </>
  )
}

function StartWarpDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const meta = useCrmMeta().data
  const crm = useCrmApi()
  const { setWarp } = useCrmClient()
  const router = useRouter()
  const { toast } = useToast()
  const [target, setTarget] = useState("")
  const [reason, setReason] = useState("")
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (open) {
      setTarget("")
      setReason("")
    }
  }, [open])

  const start = async () => {
    setBusy(true)
    try {
      const session = await crm.post<WarpSession>("/crm/warp", { target_id: target, reason })
      onOpenChange(false)
      setWarp({ id: session.id, targetId: session.target.id, targetName: session.target.name, expiresAt: session.expires_at })
      router.push("/crm")
    } catch (err) {
      toast({ title: "Couldn't view as them", description: crmErrorMessage(err), variant: "destructive" })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>View the CRM as someone</DialogTitle>
          <DialogDescription>
            You&apos;ll see their CRM exactly as they do, and can act for them with their permissions, for up to an hour.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-2">
            <Label>Person</Label>
            <Select value={target} onValueChange={setTarget}>
              <SelectTrigger>
                <SelectValue placeholder="Pick someone" />
              </SelectTrigger>
              <SelectContent>
                {(meta?.people ?? [])
                  .filter((p) => p.id !== meta?.me.id)
                  .map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label>Why (optional, they&apos;ll see it)</Label>
            <Input value={reason} onChange={(e) => setReason(e.target.value)} placeholder="e.g. Cleaning up deals before the quarterly review" />
          </div>
          <ul className="list-disc space-y-1 rounded-lg border bg-muted/30 p-3 pl-7 text-xs text-muted-foreground">
            <li>Everything you change is recorded as yours, as an admin action, on the timeline and in the audit log.</li>
            <li>They&apos;ll see that you viewed their CRM, and what you changed, the next time they open it.</li>
            <li>Their Gmail stays private: the inbox and sending are off while you view as them.</li>
          </ul>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={() => void start()} disabled={!target || busy}>
            {busy && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
            View as them
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Shown across the CRM while a warp is on. */
export function WarpBanner() {
  const { warp, setWarp } = useCrmClient()
  const crm = useCrmApi()
  const router = useRouter()
  const [ending, setEnding] = useState(false)

  // The session ends on the server at its expiry; drop it here then too.
  useEffect(() => {
    if (!warp) return
    const ms = new Date(warp.expiresAt).getTime() - Date.now()
    const t = setTimeout(() => setWarp(null), Math.max(0, ms))
    return () => clearTimeout(t)
  }, [warp, setWarp])

  if (!warp) return null

  const exit = async () => {
    setEnding(true)
    // Ended under the admin's own name: the warp routes ignore the header.
    await crm.post(`/crm/warp/${warp.id}/end`).catch(() => undefined)
    setWarp(null)
    setEnding(false)
    router.push("/crm")
  }

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-yellow-300 bg-yellow-50 p-3 text-sm text-yellow-800 dark:border-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300">
      <p className="flex items-start gap-2">
        <ShieldAlert className="mt-0.5 h-4 w-4 flex-shrink-0" />
        <span>
          <strong>Viewing as {warp.targetName}.</strong> You&apos;re acting with their permissions; every change is recorded as
          your admin action. Ends {formatDateTime(warp.expiresAt)}.
        </span>
      </p>
      <Button size="sm" variant="outline" onClick={() => void exit()} disabled={ending}>
        {ending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <X className="mr-1.5 h-4 w-4" />}
        Exit
      </Button>
    </div>
  )
}

function duration(session: WarpSession) {
  const end = new Date(session.ended_at ?? session.expires_at).getTime()
  const minutes = Math.max(1, Math.round((Math.min(end, Date.now()) - new Date(session.started_at).getTime()) / 60000))
  return minutes < 60 ? `${minutes} minute${minutes === 1 ? "" : "s"}` : "an hour"
}

/**
 * The notice someone sees when they open the CRM after an admin worked in it
 * as them. It stays until they dismiss it; there's no push or email.
 */
export function WarpNotice() {
  const { warp } = useCrmClient()
  const crm = useCrmApi()
  const client = useQueryClient()
  const [dismissed, setDismissed] = useState(false)
  const notices = useQuery({
    queryKey: ["crm", "self", "warp-notices"],
    queryFn: () => crm.get<{ items: WarpSession[] }>("/crm/warp/notices"),
    enabled: !warp,
    staleTime: 60_000,
  })
  const items = notices.data?.items ?? []
  if (warp || dismissed || items.length === 0) return null

  const ongoing = items.some((s) => !s.ended_at && new Date(s.expires_at) > new Date())

  const acknowledge = async () => {
    setDismissed(true)
    await crm.post("/crm/warp/notices/seen").catch(() => undefined)
    void client.invalidateQueries({ queryKey: ["crm", "self", "warp-notices"] })
  }

  return (
    <Dialog open onOpenChange={(open) => !open && void acknowledge()}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ShieldAlert className="h-5 w-5 text-amber-500" />
            An admin worked in your CRM
          </DialogTitle>
          <DialogDescription>
            A CRM admin viewed your CRM as you{ongoing ? ", and still is" : ""}. Anything they changed is marked as their admin action on
            each record&apos;s timeline.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {items.map((s) => (
            <div key={s.id} className="space-y-2 rounded-lg border p-3 text-sm">
              <p>
                <strong>{s.admin?.name ?? "A CRM admin"}</strong> viewed as you on{" "}
                {formatDateTime(s.started_at)} for {duration(s)}
                {!s.ended_at && new Date(s.expires_at) > new Date() ? " (still open)" : ""}.
              </p>
              {s.reason && <p className="text-muted-foreground">&ldquo;{s.reason}&rdquo;</p>}
              {s.change_count === 0 ? (
                <p className="text-muted-foreground">They didn&apos;t change anything.</p>
              ) : (
                <div className="space-y-1">
                  <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
                    {s.change_count} change{s.change_count === 1 ? "" : "s"}
                  </p>
                  <ul className="space-y-1">
                    {(s.changes ?? []).map((e) => (
                      <li key={e.id} className="flex flex-wrap items-center gap-x-1.5 text-sm">
                        {e.record.title ? <RecordLink record={e.record} /> : null}
                        <span className="text-muted-foreground">— {eventSentence(e)}</span>
                      </li>
                    ))}
                  </ul>
                  {(s.changes?.length ?? 0) < s.change_count && (
                    <p className="text-xs text-muted-foreground">Notes, tasks and calls they logged show on the records&apos; timelines.</p>
                  )}
                </div>
              )}
            </div>
          ))}
        </div>
        <DialogFooter>
          <Button onClick={() => void acknowledge()}>Got it</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
