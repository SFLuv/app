"use client"

import { useCallback, useEffect, useRef, useState } from "react"
import { Loader2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { InfoTip } from "@/components/ui/info-tip"
import { useApp } from "@/context/AppProvider"
import { LibrarySurvey } from "@/types/event-survey"
import { SurveyPicker } from "@/components/surveys/survey-picker"
import { SurveyResponses } from "@/components/surveys/survey-responses"

interface EventSurveyModalProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** "/admin/volunteer-events" or "/affiliates/volunteer-events". */
  eventsBase: string
  /** "/admin/surveys" or "/affiliates/surveys". */
  surveysBase: string
  eventId: string
  eventTitle: string
  recurring: boolean
}

/**
 * The survey on one event: which library survey it carries (change it here),
 * and this event's responses. See docs/features/event-surveys.md.
 * Messages are inline: this app has no toast host mounted.
 */
export function EventSurveyModal({ open, onOpenChange, eventsBase, surveysBase, eventId, eventTitle, recurring }: EventSurveyModalProps) {
  const { authFetch } = useApp()
  // authFetch is a new function on every render of the app context. Loaders
  // read it through a ref so they run when their inputs change, not on every
  // re-render (which reloaded this view, spinner and all, every few seconds).
  const authFetchRef = useRef(authFetch)
  authFetchRef.current = authFetch
  const [loading, setLoading] = useState(true)
  const [current, setCurrent] = useState<LibrarySurvey | null>(null)
  const [choice, setChoice] = useState("")
  const [applyToSeries, setApplyToSeries] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const [notice, setNotice] = useState("")

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const res = await authFetchRef.current(`${eventsBase}/${encodeURIComponent(eventId)}/survey`)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { survey: LibrarySurvey | null }
      setCurrent(body.survey)
      setChoice(body.survey?.id ?? "")
    } catch {
      setError("Couldn't load this event's survey.")
    } finally {
      setLoading(false)
    }
  }, [eventsBase, eventId])

  useEffect(() => {
    if (open) void load()
  }, [open, load])

  const save = async () => {
    setSaving(true)
    setError("")
    setNotice("")
    try {
      const res = await authFetch(`${eventsBase}/${encodeURIComponent(eventId)}/survey`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ survey_id: choice || null, apply_to_series: recurring && applyToSeries }),
      })
      if (!res.ok) {
        const text = (await res.text()).trim().replace(/^needs_approval:\s*/, "")
        setError(text ? text.charAt(0).toUpperCase() + text.slice(1) + "." : "Couldn't save.")
        return
      }
      const body = (await res.json()) as { event_ids: string[] }
      const extra = (body.event_ids?.length ?? 1) - 1
      setNotice(
        (choice ? "Survey attached" : "Survey removed") +
          (extra > 0 ? ` on this event and ${extra} later occurrence${extra === 1 ? "" : "s"}.` : "."),
      )
      await load()
    } catch {
      setError("Couldn't save.")
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            <span className="inline-flex items-center gap-1.5">
              Survey: {eventTitle}
              <InfoTip>
                People who redeem this event&apos;s QR code are offered the survey right away, and get it again when
                they scan their code, until they answer or the codes expire.
              </InfoTip>
            </span>
          </DialogTitle>
          <DialogDescription className="sr-only">Choose the survey for this event and read its responses.</DialogDescription>
        </DialogHeader>
        {loading ? (
          <div className="flex justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin" />
          </div>
        ) : (
          <div className="space-y-4">
            <SurveyPicker surveysBase={surveysBase} value={choice} onChange={(id) => setChoice(id)} disabled={saving} />
            {recurring && (
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={applyToSeries} onChange={(e) => setApplyToSeries(e.target.checked)} />
                Also apply to the later occurrences of this series
              </label>
            )}
            {error && <p className="text-sm text-[#b42318] dark:text-[#ffb4a8]">{error}</p>}
            {notice && <p className="text-sm text-emerald-700 dark:text-emerald-400">{notice}</p>}
            <div className="flex justify-end">
              <Button onClick={save} disabled={saving || choice === (current?.id ?? "")}>
                {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                Save
              </Button>
            </div>
            {current && (
              <div className="space-y-2 border-t pt-4">
                <p className="text-sm font-semibold">Responses at this event</p>
                <SurveyResponses
                  surveyPath={`${surveysBase}/${current.id}`}
                  eventId={eventId}
                  fileName={`${current.title}-${eventTitle}`}
                />
              </div>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
