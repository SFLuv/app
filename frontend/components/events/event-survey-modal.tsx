"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { ArrowDown, ArrowUp, Download, Loader2, Plus, Trash2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { useApp } from "@/context/AppProvider"
import {
  EventSurvey,
  EventSurveyQuestion,
  EventSurveyResponse,
  SurveyQuestionKind,
} from "@/types/event-survey"

interface EventSurveyModalProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  eventId: string
  eventTitle: string
  recurring: boolean
}

// A question being edited: options as one line each, so the editor is a plain
// textarea.
interface DraftQuestion {
  key: string
  id: string
  kind: SurveyQuestionKind
  prompt: string
  optionsText: string
  required: boolean
}

const DEFAULT_BONUS = 5

let draftCounter = 0
const newKey = () => `q${Date.now()}_${draftCounter++}`

const toDraft = (q: EventSurveyQuestion): DraftQuestion => ({
  key: newKey(),
  id: q.id,
  kind: q.kind,
  prompt: q.prompt,
  optionsText: (q.options || []).join("\n"),
  required: q.required,
})

// A starting point for the common case: feedback on a volunteer shift.
const volunteerTemplate = (): DraftQuestion[] => [
  { key: newKey(), id: "", kind: "rating", prompt: "How was your experience volunteering today?", optionsText: "", required: true },
  { key: newKey(), id: "", kind: "choice", prompt: "Would you volunteer with us again?", optionsText: "Yes\nMaybe\nNo", required: true },
  { key: newKey(), id: "", kind: "text", prompt: "What could we do better?", optionsText: "", required: false },
  { key: newKey(), id: "", kind: "text", prompt: "Anything else you'd like to share?", optionsText: "", required: false },
]

const kindLabel: Record<SurveyQuestionKind, string> = {
  rating: "Rating 1–5",
  choice: "Multiple choice",
  text: "Short answer",
}

const payoutLabel: Record<string, string> = {
  paid: "Paid",
  pending: "Sending",
  escrowed: "Held (W-9)",
  blocked: "Not sent (W-9)",
  failed: "Failed, can retry",
  none: "No bonus",
}

/**
 * The survey on a volunteer event: participants who redeemed the event's QR
 * code scan it again to answer, and get the bonus. Admin only.
 * See docs/features/event-surveys.md.
 *
 * Messages are shown inline: this app has no toast host mounted.
 */
export function EventSurveyModal({ open, onOpenChange, eventId, eventTitle, recurring }: EventSurveyModalProps) {
  const { authFetch } = useApp()
  const [tab, setTab] = useState<"edit" | "responses">("edit")
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [hasSurvey, setHasSurvey] = useState(false)
  const [responseCount, setResponseCount] = useState(0)
  const [intro, setIntro] = useState("")
  const [bonus, setBonus] = useState(String(DEFAULT_BONUS))
  const [questions, setQuestions] = useState<DraftQuestion[]>([])
  const [applyToSeries, setApplyToSeries] = useState(true)
  const [error, setError] = useState("")
  const [notice, setNotice] = useState("")
  const [responses, setResponses] = useState<EventSurveyResponse[] | null>(null)

  const base = `/admin/volunteer-events/${encodeURIComponent(eventId)}/survey`

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const res = await authFetch(base)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { survey: EventSurvey | null; response_count: number }
      setResponseCount(body.response_count || 0)
      if (body.survey) {
        setHasSurvey(true)
        setIntro(body.survey.intro || "")
        setBonus(String(body.survey.bonus_sfluv ?? 0))
        setQuestions(body.survey.questions.map(toDraft))
      } else {
        setHasSurvey(false)
        setIntro("")
        setBonus(String(DEFAULT_BONUS))
        setQuestions(volunteerTemplate())
      }
    } catch {
      setError("Couldn't load the survey.")
    } finally {
      setLoading(false)
    }
  }, [authFetch, base])

  const loadResponses = useCallback(async () => {
    try {
      const res = await authFetch(`${base}/responses`)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { responses: EventSurveyResponse[] }
      setResponses(body.responses || [])
    } catch {
      setError("Couldn't load the responses.")
    }
  }, [authFetch, base])

  useEffect(() => {
    if (open) void load()
  }, [open, load])

  useEffect(() => {
    if (open && tab === "responses" && responses === null) void loadResponses()
  }, [open, tab, responses, loadResponses])

  const update = (key: string, patch: Partial<DraftQuestion>) =>
    setQuestions((qs) => qs.map((q) => (q.key === key ? { ...q, ...patch } : q)))
  const move = (index: number, delta: number) =>
    setQuestions((qs) => {
      const next = [...qs]
      const target = index + delta
      if (target < 0 || target >= next.length) return qs
      ;[next[index], next[target]] = [next[target], next[index]]
      return next
    })

  const save = async () => {
    setError("")
    setNotice("")
    const bonusNumber = Number(bonus)
    if (!Number.isInteger(bonusNumber) || bonusNumber < 0) {
      setError("The bonus must be a whole number of SFLUV.")
      return
    }
    setSaving(true)
    try {
      const res = await authFetch(base, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          intro,
          bonus_sfluv: bonusNumber,
          apply_to_series: recurring && applyToSeries,
          questions: questions.map((q) => ({
            id: q.id,
            kind: q.kind,
            prompt: q.prompt,
            required: q.required,
            options: q.kind === "choice" ? q.optionsText.split("\n").map((o) => o.trim()).filter(Boolean) : undefined,
          })),
        }),
      })
      if (!res.ok) {
        const text = await res.text()
        setError(text ? text.charAt(0).toUpperCase() + text.slice(1) + "." : "Couldn't save the survey.")
        return
      }
      const body = (await res.json()) as { survey: EventSurvey; event_ids: string[] }
      setHasSurvey(true)
      setQuestions(body.survey.questions.map(toDraft))
      setNotice(
        body.event_ids.length > 1
          ? `Saved on this event and ${body.event_ids.length - 1} later occurrence${body.event_ids.length === 2 ? "" : "s"}.`
          : "Saved.",
      )
    } catch {
      setError("Couldn't save the survey.")
    } finally {
      setSaving(false)
    }
  }

  const remove = async () => {
    if (!window.confirm("Remove the survey from this event? Answers already given are kept.")) return
    setSaving(true)
    setError("")
    try {
      const res = await authFetch(`${base}${recurring && applyToSeries ? "?series=true" : ""}`, { method: "DELETE" })
      if (!res.ok) throw new Error()
      setHasSurvey(false)
      setQuestions(volunteerTemplate())
      setNotice("Survey removed.")
    } catch {
      setError("Couldn't remove the survey.")
    } finally {
      setSaving(false)
    }
  }

  const downloadCsv = async () => {
    try {
      const res = await authFetch(`${base}/responses.csv`)
      if (!res.ok) throw new Error()
      const blob = await res.blob()
      const url = URL.createObjectURL(blob)
      const a = document.createElement("a")
      a.href = url
      a.download = `survey-${eventTitle.replace(/[^a-z0-9]+/gi, "-").toLowerCase() || eventId}.csv`
      a.click()
      URL.revokeObjectURL(url)
    } catch {
      setError("Couldn't download the responses.")
    }
  }

  // Average of each rating question, across the responses that answered it.
  const ratingSummary = useMemo(() => {
    if (!responses) return []
    const sums: Record<string, { prompt: string; total: number; count: number }> = {}
    for (const r of responses) {
      for (const q of r.questions) {
        if (q.kind !== "rating") continue
        const a = r.answers.find((x) => x.question_id === q.id)
        if (a?.rating == null) continue
        sums[q.id] ??= { prompt: q.prompt, total: 0, count: 0 }
        sums[q.id].total += a.rating
        sums[q.id].count += 1
      }
    }
    return Object.values(sums)
  }, [responses])

  const answerText = (r: EventSurveyResponse, q: EventSurveyQuestion) => {
    const a = r.answers.find((x) => x.question_id === q.id)
    if (!a) return "—"
    if (a.rating != null) return `${a.rating} / 5`
    return a.choice || a.text || "—"
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Survey: {eventTitle}</DialogTitle>
          <DialogDescription>
            People who redeemed this event&apos;s QR code get the survey when they scan it again, or right after
            redeeming. Answering pays the bonus once per person, from the faucet.
          </DialogDescription>
        </DialogHeader>

        <div className="flex gap-2">
          <Button size="sm" variant={tab === "edit" ? "default" : "outline"} onClick={() => setTab("edit")}>
            Questions
          </Button>
          <Button size="sm" variant={tab === "responses" ? "default" : "outline"} onClick={() => setTab("responses")}>
            Responses{responseCount > 0 ? ` (${responseCount})` : ""}
          </Button>
        </div>

        {error && <p className="text-sm text-[#b42318] dark:text-[#ffb4a8]">{error}</p>}
        {notice && <p className="text-sm text-emerald-700 dark:text-emerald-400">{notice}</p>}

        {loading ? (
          <div className="flex justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin" />
          </div>
        ) : tab === "edit" ? (
          <div className="space-y-4">
            {!hasSurvey && (
              <p className="rounded-md bg-muted px-3 py-2 text-sm text-muted-foreground">
                This event has no survey yet. Below is a starting point: edit it and save to attach it.
              </p>
            )}
            <div className="grid gap-3 sm:grid-cols-[1fr_140px]">
              <label className="space-y-1 text-sm">
                <span className="font-medium">Introduction (optional)</span>
                <Textarea rows={2} value={intro} maxLength={1000} onChange={(e) => setIntro(e.target.value)} />
              </label>
              <label className="space-y-1 text-sm">
                <span className="font-medium">Bonus (SFLUV)</span>
                <Input type="number" min={0} max={100} step={1} value={bonus} onChange={(e) => setBonus(e.target.value)} />
              </label>
            </div>

            <div className="space-y-3">
              {questions.map((q, i) => (
                <div key={q.key} className="space-y-2 rounded-md border p-3">
                  <div className="flex items-center gap-2">
                    <span className="text-sm font-semibold">{i + 1}.</span>
                    <select
                      className="h-9 rounded-md border bg-background px-2 text-sm"
                      value={q.kind}
                      onChange={(e) => update(q.key, { kind: e.target.value as SurveyQuestionKind })}
                    >
                      {(Object.keys(kindLabel) as SurveyQuestionKind[]).map((k) => (
                        <option key={k} value={k}>
                          {kindLabel[k]}
                        </option>
                      ))}
                    </select>
                    <label className="ml-auto flex items-center gap-1 text-xs">
                      <input type="checkbox" checked={q.required} onChange={(e) => update(q.key, { required: e.target.checked })} />
                      Required
                    </label>
                    <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => move(i, -1)} disabled={i === 0} aria-label="Move up">
                      <ArrowUp className="h-4 w-4" />
                    </Button>
                    <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => move(i, 1)} disabled={i === questions.length - 1} aria-label="Move down">
                      <ArrowDown className="h-4 w-4" />
                    </Button>
                    <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => setQuestions((qs) => qs.filter((x) => x.key !== q.key))} aria-label="Remove question">
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  </div>
                  <Input placeholder="Question" value={q.prompt} maxLength={300} onChange={(e) => update(q.key, { prompt: e.target.value })} />
                  {q.kind === "choice" && (
                    <Textarea
                      rows={3}
                      placeholder={"One answer per line"}
                      value={q.optionsText}
                      onChange={(e) => update(q.key, { optionsText: e.target.value })}
                    />
                  )}
                </div>
              ))}
              {questions.length < 12 && (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setQuestions((qs) => [...qs, { key: newKey(), id: "", kind: "rating", prompt: "", optionsText: "", required: false }])}
                >
                  <Plus className="mr-2 h-3.5 w-3.5" />
                  Add question
                </Button>
              )}
            </div>

            {recurring && (
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={applyToSeries} onChange={(e) => setApplyToSeries(e.target.checked)} />
                Also apply to the later occurrences of this series
              </label>
            )}

            <div className="flex flex-wrap justify-end gap-2">
              {hasSurvey && (
                <Button variant="outline" onClick={remove} disabled={saving}>
                  Remove survey
                </Button>
              )}
              <Button onClick={save} disabled={saving || questions.length === 0}>
                {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                {hasSurvey ? "Save changes" : "Attach survey"}
              </Button>
            </div>
          </div>
        ) : (
          <div className="space-y-4">
            {responses === null ? (
              <div className="flex justify-center py-8">
                <Loader2 className="h-5 w-5 animate-spin" />
              </div>
            ) : responses.length === 0 ? (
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
                        <span className="font-semibold">{(s.total / s.count).toFixed(1)} / 5</span>{" "}
                        <span className="text-muted-foreground">
                          {s.prompt} ({s.count})
                        </span>
                      </div>
                    ))}
                  </div>
                )}
                <div className="space-y-3">
                  {responses.map((r) => (
                    <div key={r.id} className="space-y-1 rounded-md border p-3 text-sm">
                      <div className="flex flex-wrap items-baseline justify-between gap-2">
                        <span className="font-semibold">{r.name || r.email || r.address.slice(0, 10)}</span>
                        <span className="text-xs text-muted-foreground">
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
                </div>
              </>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
