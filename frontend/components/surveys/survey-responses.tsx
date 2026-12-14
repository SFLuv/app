"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { Download, Loader2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import { useApp } from "@/context/AppProvider"
import { EventSurveyQuestion, EventSurveyResponse, ratingMax } from "@/types/event-survey"

const payoutLabel: Record<string, string> = {
  paid: "Paid",
  pending: "Sending",
  escrowed: "Held (W-9)",
  blocked: "Not sent (W-9)",
  failed: "Failed, can retry",
  none: "No bonus",
}

interface SurveyResponsesProps {
  /** e.g. "/admin/surveys/<id>"; responses come from `${surveyPath}/responses`. */
  surveyPath: string
  /** Only this event's responses; all of the survey's events when omitted. */
  eventId?: string
  fileName: string
  /** Event titles by id, to label responses when showing several events. */
  eventTitles?: Record<string, string>
}

/** A survey's responses, with rating averages and a CSV download. */
export function SurveyResponses({ surveyPath, eventId, fileName, eventTitles }: SurveyResponsesProps) {
  const { authFetch } = useApp()
  // authFetch is a new function on every render of the app context. Loaders
  // read it through a ref so they run when their inputs change, not on every
  // re-render (which reloaded this view, spinner and all, every few seconds).
  const authFetchRef = useRef(authFetch)
  authFetchRef.current = authFetch
  const [responses, setResponses] = useState<EventSurveyResponse[] | null>(null)
  const [error, setError] = useState("")
  const query = eventId ? `?event_id=${encodeURIComponent(eventId)}` : ""

  const load = useCallback(async () => {
    setResponses(null)
    setError("")
    try {
      const res = await authFetchRef.current(`${surveyPath}/responses${query}`)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { responses: EventSurveyResponse[] }
      setResponses(body.responses || [])
    } catch {
      setError("Couldn't load the responses.")
      setResponses([])
    }
  }, [surveyPath, query])

  useEffect(() => {
    void load()
  }, [load])

  const downloadCsv = async () => {
    try {
      const res = await authFetch(`${surveyPath}/responses.csv${query}`)
      if (!res.ok) throw new Error()
      const url = URL.createObjectURL(await res.blob())
      const a = document.createElement("a")
      a.href = url
      a.download = `${fileName.replace(/[^a-z0-9]+/gi, "-").toLowerCase() || "survey"}.csv`
      a.click()
      URL.revokeObjectURL(url)
    } catch {
      setError("Couldn't download the responses.")
    }
  }

  const ratingSummary = useMemo(() => {
    const sums: Record<string, { prompt: string; max: number; total: number; count: number }> = {}
    for (const r of responses || []) {
      for (const q of r.questions) {
        if (q.kind !== "rating") continue
        const a = r.answers.find((x) => x.question_id === q.id)
        if (a?.rating == null) continue
        sums[q.id] ??= { prompt: q.prompt, max: ratingMax(q), total: 0, count: 0 }
        sums[q.id].total += a.rating
        sums[q.id].count += 1
      }
    }
    return Object.values(sums)
  }, [responses])

  const answerText = (r: EventSurveyResponse, q: EventSurveyQuestion) => {
    const a = r.answers.find((x) => x.question_id === q.id)
    if (!a) return "—"
    if (a.rating != null) return `${a.rating} / ${ratingMax(q)}`
    if (a.choices?.length) return a.choices.join(", ")
    return a.choice || a.text || "—"
  }

  if (responses === null) {
    return (
      <div className="flex justify-center py-6">
        <Loader2 className="h-5 w-5 animate-spin" />
      </div>
    )
  }

  return (
    <div className="space-y-3">
      {error && <p className="text-sm text-[#b42318] dark:text-[#ffb4a8]">{error}</p>}
      {responses.length === 0 ? (
        <p className="text-sm text-muted-foreground">No responses yet.</p>
      ) : (
        <>
          <div className="flex items-center justify-between">
            <p className="text-sm text-muted-foreground">
              {responses.length} response{responses.length === 1 ? "" : "s"}
            </p>
            <Button size="sm" variant="outline" onClick={downloadCsv}>
              <Download className="mr-2 h-3.5 w-3.5" />
              Download CSV
            </Button>
          </div>
          {ratingSummary.length > 0 && (
            <div className="space-y-1 rounded-md bg-muted px-3 py-2 text-sm">
              {ratingSummary.map((s) => (
                <div key={s.prompt}>
                  <span className="font-semibold">{(s.total / s.count).toFixed(1)} / {s.max}</span>{" "}
                  <span className="text-muted-foreground">
                    {s.prompt} ({s.count})
                  </span>
                </div>
              ))}
            </div>
          )}
          {responses.map((r) => (
            <div key={r.id} className="space-y-1 rounded-md border p-3 text-sm">
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <span className="font-semibold">{r.name || r.email || r.address.slice(0, 10)}</span>
                <span className="text-xs text-muted-foreground">
                  {!eventId && eventTitles?.[r.event_id] ? `${eventTitles[r.event_id]} · ` : ""}
                  {new Date(r.submitted_at * 1000).toLocaleString()} · {payoutLabel[r.payout_state] || r.payout_state}
                  {r.bonus_sfluv > 0 ? ` · ${r.bonus_sfluv} SFLUV` : ""}
                </span>
              </div>
              {r.questions.map((q) => (
                <div key={q.id}>
                  <span className="text-muted-foreground">{q.prompt}</span>{" "}
                  <span className="whitespace-pre-line">{answerText(r, q)}</span>
                </div>
              ))}
            </div>
          ))}
        </>
      )}
    </div>
  )
}
