"use client"

import { useCallback, useEffect, useState } from "react"
import { CheckCircle2, Loader2, Send, XCircle } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { InfoTip } from "@/components/ui/info-tip"
import { useApp } from "@/context/AppProvider"
import type { W9AdminRow, W9RequestResult, W9UserStatus } from "@/types/w9"

const FILING_LABELS: Record<string, string> = {
  not_started: "Not started",
  requested: "Requested, not filled in",
  in_progress: "Started, not finished",
  completed: "On file",
  legacy_approved: "On file (approved before TaxBandits)",
  manually_cleared: "Cleared by an admin",
  invalid: "Rejected, needs a new form",
}

/**
 * One person's W-9: where their filing stands this year, any money held until
 * it clears, and a way to send them the form by hand.
 *
 * The thresholds ask on their own as money is earned; the button is for
 * everything else — while enforcement is off, ahead of a large payout, or for
 * someone the automatic path missed. Outcomes are shown inline rather than as
 * toasts.
 */
export function UserW9Section({
  userId,
  name,
  hold,
  onRequested,
}: {
  userId: string
  name: string
  /** Their row in the escrow overview, when they have money held. */
  hold?: W9AdminRow | null
  /** Called after a request goes out, so the page can refresh what it shows. */
  onRequested?: () => void
}) {
  const { authFetch } = useApp()
  const [status, setStatus] = useState<W9UserStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [confirming, setConfirming] = useState(false)
  const [sending, setSending] = useState(false)
  const [result, setResult] = useState<W9RequestResult | null>(null)
  const [error, setError] = useState<string | null>(null)

  const loadStatus = useCallback(async () => {
    setLoading(true)
    try {
      const res = await authFetch(`/admin/w9/${encodeURIComponent(userId)}/status`)
      if (!res.ok) throw new Error()
      setStatus(await res.json())
      setError(null)
    } catch {
      setError("Couldn't load this person's W-9 status.")
    } finally {
      setLoading(false)
    }
  }, [authFetch, userId])

  useEffect(() => {
    setStatus(null)
    setResult(null)
    setConfirming(false)
    void loadStatus()
  }, [loadStatus])

  const send = async () => {
    setSending(true)
    setError(null)
    try {
      const res = await authFetch(`/admin/w9/${encodeURIComponent(userId)}/request`, { method: "POST" })
      const body = await res.json().catch(() => ({}))
      if (!res.ok) {
        setError(body?.error || "The request couldn't be sent.")
        return
      }
      setResult(body as W9RequestResult)
      void loadStatus()
      onRequested?.()
    } catch {
      setError("The request couldn't be sent.")
    } finally {
      setSending(false)
      setConfirming(false)
    }
  }

  const held = hold && Number(hold.escrowed_sfluv) > 0 ? hold : null

  return (
    <section className="space-y-3">
      <h4 className="flex items-center gap-1.5 text-sm font-semibold">
        W-9
        <InfoTip>
          Sending the request emails them the form&apos;s link, sends a push notification, and puts a prompt in the
          app.
        </InfoTip>
      </h4>
      <div className="space-y-3 rounded-md border p-4">
        {loading && !status ? (
          <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
        ) : status ? (
          <div className="flex flex-wrap gap-2 text-sm">
            <Badge variant={status.cleared ? "default" : "secondary"}>
              {status.tax_year}: {FILING_LABELS[status.filing_status] || status.filing_status.replace(/_/g, " ")}
            </Badge>
            <Badge variant="outline">
              Earned {status.earned_sfluv} of {status.threshold_sfluv} SFLUV this year
            </Badge>
            {!!status.tin_mismatch_count && (
              <Badge variant={status.support_needed ? "destructive" : "outline"}>
                Failed the IRS TIN match {status.tin_mismatch_count === 1 ? "once" : `${status.tin_mismatch_count} times`}
              </Badge>
            )}
          </div>
        ) : null}

        {held && (
          <div className="grid grid-cols-2 gap-2 rounded-md bg-muted/40 p-3 text-sm sm:grid-cols-3">
            <div>
              <p className="text-xs text-muted-foreground">Held until it clears</p>
              <p className="font-medium">{held.escrowed_sfluv} SFLUV</p>
            </div>
            <div>
              <p className="text-xs text-muted-foreground">Earned {held.tax_year}</p>
              <p>{held.earned_sfluv} SFLUV</p>
            </div>
            <div>
              <p className="text-xs text-muted-foreground">Held since</p>
              <p>{held.oldest_escrow_at ? new Date(held.oldest_escrow_at).toLocaleDateString() : "—"}</p>
            </div>
          </div>
        )}

        {status?.support_needed ? (
          <p className="text-sm text-muted-foreground">
            The app has stopped letting them retry on their own and asked them to email support. Talk to them first,
            then send a new form from here once you know what went wrong.
          </p>
        ) : status?.correction_needed ? (
          <p className="text-sm text-muted-foreground">
            {status.filing_status === "invalid"
              ? "They don't have a fresh form yet. They get one by tapping the W-9 prompt in the app, or you can send it from here."
              : (status.tin_mismatch_count ?? 0) >= 2
                ? "They have a fresh form from an admin. Sending from here re-sends that same form."
                : "They have a fresh form and were told what to check. Sending from here re-sends that same form."}
          </p>
        ) : null}

        {status?.cleared ? (
          <p className="text-sm text-muted-foreground">They already have a W-9 on file for {status.tax_year}.</p>
        ) : confirming ? (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm">Send the W-9 request to {name}?</span>
            <Button size="sm" onClick={() => void send()} disabled={sending}>
              {sending ? <Loader2 className="h-4 w-4 animate-spin" /> : "Send it"}
            </Button>
            <Button size="sm" variant="outline" onClick={() => setConfirming(false)} disabled={sending}>
              Cancel
            </Button>
          </div>
        ) : (
          <Button size="sm" variant="outline" onClick={() => setConfirming(true)} disabled={loading || !status}>
            <Send className="mr-2 h-4 w-4" />
            {status?.filing_status === "invalid"
              ? "Send a new W-9 form"
              : status && status.filing_status !== "not_started"
                ? "Send the W-9 request again"
                : "Request a W-9"}
          </Button>
        )}

        {result && (
          <div className="space-y-1 rounded-md bg-muted/50 p-3 text-sm">
            <div className="font-medium">Request sent</div>
            <Outcome ok={result.email_sent}>
              {result.email_sent ? `Email sent to ${result.email}` : `No email: ${result.email_error || "not sent"}`}
            </Outcome>
            <Outcome ok={result.push_delivered}>
              {result.push_delivered ? "Push notification sent" : "No push: they have no app with notifications on"}
            </Outcome>
            <Outcome ok={!!result.tier}>
              {result.tier ? "In-app prompt and bell entry waiting for them" : "In-app prompt couldn't be set up"}
            </Outcome>
          </div>
        )}

        {error && <p className="text-sm text-destructive">{error}</p>}
      </div>
    </section>
  )
}

function Outcome({ ok, children }: { ok: boolean; children: React.ReactNode }) {
  return (
    <div className="flex items-center gap-2">
      {ok ? <CheckCircle2 className="h-4 w-4 text-green-600" /> : <XCircle className="h-4 w-4 text-muted-foreground" />}
      <span>{children}</span>
    </div>
  )
}
