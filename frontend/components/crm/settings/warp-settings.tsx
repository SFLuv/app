"use client"

import { useQuery } from "@tanstack/react-query"
import { ShieldAlert } from "lucide-react"

import { Skeleton } from "@/components/ui/skeleton"
import { CrmEmpty } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { SettingsAlert } from "@/components/crm/settings/shared"
import type { WarpSession } from "@/components/crm/warp"
import { useCrmApi } from "@/lib/crm/client"
import { formatDateTime } from "@/lib/crm/api"

function minutes(s: WarpSession) {
  const end = new Date(s.ended_at ?? s.expires_at).getTime()
  const m = Math.max(1, Math.round((Math.min(end, Date.now()) - new Date(s.started_at).getTime()) / 60000))
  return `${m} min`
}

function SessionList({ items, showTarget }: { items: WarpSession[]; showTarget: boolean }) {
  return (
    <div className="overflow-x-auto rounded-md border">
      <table className="w-full min-w-[520px] text-sm">
        <thead className="bg-muted/60 text-left text-xs uppercase text-muted-foreground">
          <tr>
            <th className="px-3 py-2 font-medium">When</th>
            <th className="px-3 py-2 font-medium">Admin</th>
            {showTarget && <th className="px-3 py-2 font-medium">Viewed as</th>}
            <th className="px-3 py-2 font-medium">Length</th>
            <th className="px-3 py-2 font-medium">Changes</th>
            <th className="px-3 py-2 font-medium">Why</th>
          </tr>
        </thead>
        <tbody className="divide-y">
          {items.map((s) => (
            <tr key={s.id}>
              <td className="whitespace-nowrap px-3 py-2">{formatDateTime(s.started_at)}</td>
              <td className="px-3 py-2">{s.admin?.name ?? "—"}</td>
              {showTarget && <td className="px-3 py-2">{s.target.name}</td>}
              <td className="px-3 py-2">
                {minutes(s)}
                {!s.ended_at && new Date(s.expires_at) > new Date() ? " (open)" : ""}
              </td>
              <td className="px-3 py-2">{s.change_count}</td>
              <td className="max-w-[16rem] truncate px-3 py-2 text-muted-foreground">{s.reason || "—"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function useSessions(path: string, key: string) {
  const crm = useCrmApi()
  return useQuery({ queryKey: ["crm", "self", key], queryFn: () => crm.get<{ items: WarpSession[] }>(path) })
}

/** Every time a CRM admin viewed the caller's CRM as them. */
export function WarpHistorySettings() {
  const q = useSessions("/crm/warp/history", "warp-history")
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted-foreground">
        Each time a CRM admin viewed your CRM as you. Anything they changed is marked as their admin action on the record&apos;s timeline.
      </p>
      {q.isPending ? (
        <Skeleton className="h-24 w-full rounded-lg" />
      ) : q.isError ? (
        <SettingsAlert>
          <p>{crmErrorMessage(q.error)}</p>
        </SettingsAlert>
      ) : (q.data?.items ?? []).length === 0 ? (
        <CrmEmpty icon={ShieldAlert} title="No admin has viewed your CRM" />
      ) : (
        <SessionList items={q.data?.items ?? []} showTarget={false} />
      )}
    </div>
  )
}

/** Recent view-as sessions across the CRM, for CRM admins. */
export function WarpLogSettings() {
  const q = useSessions("/crm/warp/log", "warp-log")
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted-foreground">
        The last 100 times a CRM admin viewed someone&apos;s CRM as them. Every change made during one is also in the audit log.
      </p>
      {q.isPending ? (
        <Skeleton className="h-24 w-full rounded-lg" />
      ) : q.isError ? (
        <SettingsAlert>
          <p>{crmErrorMessage(q.error)}</p>
        </SettingsAlert>
      ) : (q.data?.items ?? []).length === 0 ? (
        <CrmEmpty icon={ShieldAlert} title="Nobody has used view-as yet" />
      ) : (
        <SessionList items={q.data?.items ?? []} showTarget />
      )}
    </div>
  )
}
