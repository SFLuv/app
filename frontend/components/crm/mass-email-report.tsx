"use client"

import { useEffect, useState } from "react"
import { BarChart3, Users } from "lucide-react"

import { Badge, type BadgeProps } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { crmErrorMessage } from "@/components/crm/parts"
import { ErrorNote, formatWhen } from "@/components/crm/mass-email-shared"
import { useMassEmailRecipients, type MassEmail, type MassEmailRecipient } from "@/lib/crm/email"
import { cn } from "@/lib/utils"

/** How a mass email went: its counts, and everyone it went (or didn't go) to. */

const RECIPIENT_STATUS: Record<MassEmailRecipient["status"], { label: string; variant: BadgeProps["variant"] }> = {
  queued: { label: "Queued", variant: "secondary" },
  sent: { label: "Sent", variant: "success" },
  skipped_declined: { label: "Declined email", variant: "outline" },
  skipped_unsubscribed: { label: "Unsubscribed", variant: "outline" },
  skipped_invalid: { label: "Not an address", variant: "outline" },
  failed: { label: "Failed", variant: "destructive" },
}

const FILTERS: { value: string; label: string }[] = [
  { value: "all", label: "Everyone" },
  { value: "sent", label: "Sent" },
  { value: "queued", label: "Queued" },
  { value: "skipped_declined", label: "Skipped: declined email" },
  { value: "skipped_unsubscribed", label: "Skipped: unsubscribed" },
  { value: "skipped_invalid", label: "Skipped: not an address" },
  { value: "failed", label: "Failed" },
]

function describe(email: MassEmail) {
  switch (email.status) {
    case "sending":
      return email.started_at ? `Going out now, since ${formatWhen(email.started_at, false)}. This updates as it sends.` : "Going out now. This updates as it sends."
    case "sent":
      return email.finished_at ? `Finished ${formatWhen(email.finished_at)}.` : "Finished."
    case "failed":
      return "Sending stopped with an error."
    case "cancelled":
      return "Sending was stopped before it finished."
    default:
      return ""
  }
}

export function DeliveryReport({ email }: { email: MassEmail }) {
  const [filter, setFilter] = useState("all")
  const [page, setPage] = useState(1)
  const recipients = useMassEmailRecipients(email.id, { status: filter === "all" ? "" : filter, page })
  const { counts } = email

  // While it's sending, the editor refetches the email every few seconds; the
  // table follows whenever the counts move.
  const progress = counts.sent + counts.skipped + counts.failed
  useEffect(() => {
    if (email.status === "sending") void recipients.refetch()
  }, [progress]) // eslint-disable-line react-hooks/exhaustive-deps

  const rows = recipients.data?.recipients ?? []
  const total = recipients.data?.total ?? 0
  const per = recipients.data?.per || 50
  const pages = Math.max(1, Math.ceil(total / per))

  const tiles: { label: string; value: number; tone?: string }[] = [
    { label: "Recipients", value: counts.recipients },
    { label: "Sent", value: counts.sent, tone: "text-green-700 dark:text-green-300" },
    { label: "Skipped", value: counts.skipped },
    { label: "Failed", value: counts.failed, tone: counts.failed > 0 ? "text-red-600 dark:text-red-400" : undefined },
  ]

  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <BarChart3 className="h-5 w-5 shrink-0" aria-hidden />
          Delivery
        </CardTitle>
        <CardDescription>{describe(email)}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {email.last_error ? <ErrorNote>{email.last_error}</ErrorNote> : null}

        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          {tiles.map((tile) => (
            <div key={tile.label} className="rounded-lg border border-border/70 p-3">
              <p className="text-sm text-muted-foreground">{tile.label}</p>
              <p className={cn("mt-1 text-2xl font-semibold tabular-nums", tile.tone)}>{tile.value.toLocaleString()}</p>
            </div>
          ))}
        </div>

        {email.status === "sending" && counts.recipients > 0 && (
          <div
            className="h-2 overflow-hidden rounded-full bg-muted"
            role="progressbar"
            aria-label="Sending progress"
            aria-valuemin={0}
            aria-valuemax={counts.recipients}
            aria-valuenow={progress}
          >
            <div className="h-full rounded-full bg-primary transition-[width] duration-500" style={{ width: `${Math.min(100, (progress / counts.recipients) * 100)}%` }} />
          </div>
        )}

        {counts.skipped > 0 && (
          <p className="text-xs text-muted-foreground">Skipped means they declined email from SFLuv, unsubscribed, or had no usable address.</p>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2">
          <Select
            value={filter}
            onValueChange={(v) => {
              setFilter(v)
              setPage(1)
            }}
          >
            <SelectTrigger className="h-9 w-60" aria-label="Show">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {FILTERS.map((f) => (
                <SelectItem key={f.value} value={f.value}>
                  {f.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {recipients.data && (
            <span className="text-sm text-muted-foreground">
              {total.toLocaleString()} {total === 1 ? "person" : "people"}
            </span>
          )}
        </div>

        {recipients.isError ? (
          <ErrorNote>Couldn&apos;t load the recipients: {crmErrorMessage(recipients.error)}</ErrorNote>
        ) : recipients.isPending ? (
          <div className="space-y-2">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-10 w-full" />
            ))}
          </div>
        ) : rows.length === 0 ? (
          <div className="flex flex-col items-center gap-2 py-8 text-center text-sm text-muted-foreground">
            <Users className="h-5 w-5" aria-hidden />
            {filter === "all" ? "Nobody is listed yet." : "Nobody matches."}
          </div>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-border/70">
            <table className={cn("w-full min-w-[520px] text-sm", recipients.isFetching && "opacity-70")}>
              <thead>
                <tr>
                  <th className="px-3 py-2.5 text-left text-xs font-medium text-muted-foreground">Recipient</th>
                  <th className="px-3 py-2.5 text-left text-xs font-medium text-muted-foreground">Status</th>
                  <th className="px-3 py-2.5 text-left text-xs font-medium text-muted-foreground">Detail</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r, i) => {
                  const status = RECIPIENT_STATUS[r.status] ?? { label: r.status, variant: "outline" as const }
                  return (
                    <tr key={`${r.email}-${i}`} className="border-t border-border/70">
                      <td className="max-w-[16rem] px-3 py-2">
                        <span className="block truncate font-medium">{r.name || r.email}</span>
                        {r.name ? <span className="block truncate text-xs text-muted-foreground">{r.email}</span> : null}
                      </td>
                      <td className="px-3 py-2">
                        <Badge variant={status.variant}>{status.label}</Badge>
                      </td>
                      <td className="max-w-[18rem] px-3 py-2 text-muted-foreground">
                        {r.error ? (
                          <span className="block truncate text-red-600 dark:text-red-400" title={r.error}>
                            {r.error}
                          </span>
                        ) : r.sent_at ? (
                          formatWhen(r.sent_at, false)
                        ) : (
                          "—"
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}

        {pages > 1 && (
          <div className="flex items-center justify-end gap-2 text-sm text-muted-foreground">
            <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage(page - 1)}>
              Previous
            </Button>
            Page {page} of {pages}
            <Button variant="outline" size="sm" disabled={page >= pages} onClick={() => setPage(page + 1)}>
              Next
            </Button>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
