"use client"

import { ChevronRight, Loader2, Lock } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import type { W9AdminOverview } from "@/types/w9"

/**
 * Every SFLUV held in escrow until a W-9 clears, against what the faucet
 * holds, and who it is held for. Choosing a person opens their user record,
 * where their W-9 can be requested.
 *
 * Escrow is reserved and must not be allocated elsewhere, so it is subtracted
 * from what is available. There is no coverage shortfall to report: a hold
 * can never accumulate, because the payment after one is refused rather than
 * held too.
 */
export function EscrowBreakdown({
  overview,
  loading,
  onOpenUser,
}: {
  overview: W9AdminOverview | null
  loading: boolean
  onOpenUser: (userId: string) => void
}) {
  const rows = overview?.rows ?? []
  return (
    <Card>
      <CardHeader className="gap-3 sm:flex-row sm:items-center sm:justify-between">
        <CardTitle className="flex items-center gap-2">
          <Lock className="h-5 w-5 text-muted-foreground" />
          Escrow
          <InfoTip>
            Payments held until the person&apos;s W-9 clears. They release on their own when it does. Open someone to
            see their W-9 or send them the form.
          </InfoTip>
        </CardTitle>
        <Badge variant={rows.length > 0 ? "destructive" : "secondary"} className="w-fit">
          {overview?.people_with_holds ?? 0} with money held
        </Badge>
      </CardHeader>
      <CardContent>
        {loading && !overview ? (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
          </div>
        ) : (
          <div className="space-y-5">
            <div className="space-y-1 rounded-lg border p-4 font-mono text-sm">
              <div className="flex justify-between">
                <span>Faucet on-chain</span>
                <span>{overview?.faucet_sfluv ?? "0"} SFLUV</span>
              </div>
              <div className="flex justify-between text-muted-foreground">
                <span>&minus; allocated</span>
                <span>{overview?.allocated_sfluv ?? "0"}</span>
              </div>
              <div className="flex justify-between text-muted-foreground">
                <span>&minus; escrowed (reserved)</span>
                <span>{overview?.escrowed_sfluv ?? "0"}</span>
              </div>
              <div className="flex justify-between border-t pt-1 font-semibold">
                <span>Available to allocate</span>
                <span>{overview?.available_sfluv ?? "0"} SFLUV</span>
              </div>
              {(overview?.oldest_escrow_age_days ?? 0) > 0 && (
                <div className="flex justify-between text-muted-foreground">
                  <span>Oldest hold</span>
                  <span>{overview?.oldest_escrow_age_days} days</span>
                </div>
              )}
            </div>

            {rows.length === 0 ? (
              <p className="py-4 text-center text-sm text-muted-foreground">Nobody has money held right now.</p>
            ) : (
              <div className="overflow-x-auto rounded-lg border">
                <table className="w-full min-w-[560px] text-sm">
                  <thead className="bg-muted/60 text-left text-xs uppercase text-muted-foreground">
                    <tr>
                      <th className="px-4 py-2 font-medium">Person</th>
                      <th className="px-4 py-2 font-medium">W-9</th>
                      <th className="px-4 py-2 text-right font-medium">Earned</th>
                      <th className="px-4 py-2 text-right font-medium">Held</th>
                      <th className="px-4 py-2 font-medium">Held since</th>
                      <th className="w-8 px-2 py-2" aria-hidden />
                    </tr>
                  </thead>
                  <tbody className="divide-y">
                    {rows.map((row) => (
                      <tr
                        key={`${row.user_id}-${row.tax_year}`}
                        className="cursor-pointer hover:bg-muted/40"
                        onClick={() => onOpenUser(row.user_id)}
                      >
                        <td className="px-4 py-2">
                          <button
                            type="button"
                            className="text-left font-medium hover:underline"
                            onClick={(event) => {
                              event.stopPropagation()
                              onOpenUser(row.user_id)
                            }}
                          >
                            {row.contact_name || row.contact_email || row.user_id}
                          </button>
                          {row.contact_name && row.contact_email && (
                            <p className="text-xs text-muted-foreground">{row.contact_email}</p>
                          )}
                        </td>
                        <td className="px-4 py-2">
                          <Badge variant={row.filing_status === "completed" ? "secondary" : "outline"} className="capitalize">
                            {row.filing_status.replace(/_/g, " ")}
                          </Badge>
                        </td>
                        <td className="px-4 py-2 text-right tabular-nums">
                          {row.earned_sfluv}
                          <span className="ml-1 text-xs text-muted-foreground">{row.tax_year}</span>
                        </td>
                        <td className="px-4 py-2 text-right font-medium tabular-nums">{row.escrowed_sfluv}</td>
                        <td className="px-4 py-2 text-muted-foreground">
                          {row.oldest_escrow_at ? new Date(row.oldest_escrow_at).toLocaleDateString() : "—"}
                        </td>
                        <td className="px-2 py-2 text-muted-foreground">
                          <ChevronRight className="h-4 w-4" aria-hidden />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
