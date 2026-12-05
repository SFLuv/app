"use client"

import { useCallback, useEffect, useRef, useState } from "react"
import { Archive, ArchiveRestore, ChevronLeft, Loader2, Pencil, Plus } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { useApp } from "@/context/AppProvider"
import { LibrarySurvey, SurveyEventUse } from "@/types/event-survey"
import { SurveyEditorDialog } from "@/components/surveys/survey-editor-dialog"
import { SurveyResponses } from "@/components/surveys/survey-responses"

interface SurveysManagerProps {
  /** "/admin/surveys" (every survey) or "/affiliates/surveys" (the organization's). */
  surveysBase: string
  isAdmin: boolean
}

/**
 * The survey library, shared by the admin Events tab and the affiliate page
 * (like VolunteerEventsManager). Lists surveys; opening one shows the events
 * it is on and its responses, per event or across all of them.
 */
export function SurveysManager({ surveysBase, isAdmin }: SurveysManagerProps) {
  const { authFetch } = useApp()
  // authFetch is a new function on every render of the app context. Loaders
  // read it through a ref so they run when their inputs change, not on every
  // re-render (which reloaded this view, spinner and all, every few seconds).
  const authFetchRef = useRef(authFetch)
  authFetchRef.current = authFetch
  const [surveys, setSurveys] = useState<LibrarySurvey[] | null>(null)
  const [showArchived, setShowArchived] = useState(false)
  const [error, setError] = useState("")
  const [editing, setEditing] = useState<LibrarySurvey | null>(null)
  const [editorOpen, setEditorOpen] = useState(false)
  const [openSurvey, setOpenSurvey] = useState<LibrarySurvey | null>(null)
  const [events, setEvents] = useState<SurveyEventUse[]>([])
  const [eventFilter, setEventFilter] = useState("")

  const load = useCallback(async () => {
    setError("")
    try {
      const res = await authFetchRef.current(`${surveysBase}${showArchived ? "?archived=true" : ""}`)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { surveys: LibrarySurvey[] }
      setSurveys(body.surveys || [])
    } catch {
      setError("Couldn't load surveys.")
      setSurveys([])
    }
  }, [surveysBase, showArchived])

  useEffect(() => {
    void load()
  }, [load])

  const open = async (survey: LibrarySurvey) => {
    setOpenSurvey(survey)
    setEventFilter("")
    setEvents([])
    try {
      const res = await authFetch(`${surveysBase}/${survey.id}`)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { survey: LibrarySurvey; events: SurveyEventUse[] }
      setOpenSurvey(body.survey)
      setEvents(body.events || [])
    } catch {
      setError("Couldn't load the survey.")
    }
  }

  const setArchived = async (survey: LibrarySurvey, archived: boolean) => {
    try {
      const res = await authFetch(`${surveysBase}/${survey.id}/archive`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ archived }),
      })
      if (!res.ok) throw new Error()
      await load()
      if (openSurvey?.id === survey.id) setOpenSurvey({ ...survey, archived })
    } catch {
      setError("Couldn't update the survey.")
    }
  }

  const reviewBonus = async (approve: boolean) => {
    if (!openSurvey) return
    setError("")
    try {
      const res = await authFetch(`${surveysBase}/${openSurvey.id}/bonus-review`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ approve }),
      })
      if (!res.ok) {
        setError((await res.text()).trim() || "Couldn't review the bonus raise.")
        return
      }
      await load()
      await open(openSurvey)
    } catch {
      setError("Couldn't review the bonus raise.")
    }
  }

  const editor = (
    <SurveyEditorDialog
      open={editorOpen}
      onOpenChange={setEditorOpen}
      surveysBase={surveysBase}
      survey={editing}
      canShare={isAdmin}
      onSaved={(saved) => {
        void load()
        if (openSurvey?.id === saved.id) setOpenSurvey(saved)
      }}
    />
  )

  if (openSurvey) {
    const titles = Object.fromEntries(events.map((e) => [e.event_id, e.title]))
    return (
      <Card>
        <CardHeader className="space-y-2">
          <Button variant="ghost" size="sm" className="w-fit px-0" onClick={() => setOpenSurvey(null)}>
            <ChevronLeft className="mr-1 h-4 w-4" />
            All surveys
          </Button>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle>{openSurvey.title}</CardTitle>
            {/* A shared SFLuv survey is read-only for affiliates. */}
            {(isAdmin || openSurvey.organization_id !== null) && (
            <div className="flex gap-2">
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setEditing(openSurvey)
                  setEditorOpen(true)
                }}
              >
                <Pencil className="mr-2 h-3.5 w-3.5" />
                Edit
              </Button>
              <Button size="sm" variant="outline" onClick={() => setArchived(openSurvey, !openSurvey.archived)}>
                {openSurvey.archived ? <ArchiveRestore className="mr-2 h-3.5 w-3.5" /> : <Archive className="mr-2 h-3.5 w-3.5" />}
                {openSurvey.archived ? "Restore" : "Archive"}
              </Button>
            </div>
            )}
          </div>
          <CardDescription>
            {openSurvey.questions.length} question{openSurvey.questions.length === 1 ? "" : "s"}
            {openSurvey.bonus_sfluv > 0 ? ` · ${openSurvey.bonus_sfluv} SFLUV bonus` : " · no bonus"}
            {isAdmin ? ` · ${openSurvey.organization_name || (openSurvey.organization_id ? "Affiliate" : "SFLuv")}` : ""}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {error && <p className="text-sm text-[#b42318] dark:text-[#ffb4a8]">{error}</p>}
          {openSurvey.pending_bonus_sfluv != null && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-sm dark:bg-amber-900/20">
              <span>
                Bonus raise requested: {openSurvey.bonus_sfluv} → {openSurvey.pending_bonus_sfluv} SFLUV per person.
                {isAdmin ? " Approving reserves the increase from the faucet." : " Waiting for an SFLuv admin."}
              </span>
              {isAdmin && (
                <span className="flex gap-2">
                  <Button size="sm" onClick={() => void reviewBonus(true)}>
                    Approve
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => void reviewBonus(false)}>
                    Reject
                  </Button>
                </span>
              )}
            </div>
          )}
          <div className="space-y-2">
            <p className="text-sm font-semibold">On {events.length} event{events.length === 1 ? "" : "s"}</p>
            {events.length === 0 ? (
              <p className="text-sm text-muted-foreground">
                Not on any event yet. Attach it from an event&apos;s form or its Survey button.
              </p>
            ) : (
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant={eventFilter === "" ? "default" : "outline"} onClick={() => setEventFilter("")}>
                  All events
                </Button>
                {events.map((e) => (
                  <Button
                    key={e.event_id}
                    size="sm"
                    variant={eventFilter === e.event_id ? "default" : "outline"}
                    onClick={() => setEventFilter(e.event_id)}
                  >
                    {e.title} · {new Date(e.start_at * 1000).toLocaleDateString()} ({e.response_count})
                  </Button>
                ))}
              </div>
            )}
          </div>
          <SurveyResponses
            key={`${openSurvey.id}:${eventFilter}`}
            surveyPath={`${surveysBase}/${openSurvey.id}`}
            eventId={eventFilter || undefined}
            fileName={`${openSurvey.title}${eventFilter && titles[eventFilter] ? `-${titles[eventFilter]}` : ""}`}
            eventTitles={titles}
          />
        </CardContent>
        {editor}
      </Card>
    )
  }

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-2 space-y-0">
        <div className="space-y-1">
          <CardTitle className="flex items-center gap-2">
            Surveys
            <InfoTip>
              Feedback surveys for volunteer events. Attach one to as many events as you like; people get it after
              redeeming the event&apos;s QR code.
            </InfoTip>
          </CardTitle>
        </div>
        <div className="flex gap-2">
          <Button size="sm" variant="outline" onClick={() => setShowArchived((v) => !v)}>
            {showArchived ? "Hide archived" : "Show archived"}
          </Button>
          <Button
            size="sm"
            onClick={() => {
              setEditing(null)
              setEditorOpen(true)
            }}
          >
            <Plus className="mr-2 h-3.5 w-3.5" />
            New survey
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-2">
        {error && <p className="text-sm text-[#b42318] dark:text-[#ffb4a8]">{error}</p>}
        {surveys === null ? (
          <div className="flex justify-center py-6">
            <Loader2 className="h-5 w-5 animate-spin" />
          </div>
        ) : surveys.length === 0 ? (
          <p className="text-sm text-muted-foreground">No surveys yet.</p>
        ) : (
          surveys.map((s) => (
            <button
              key={s.id}
              type="button"
              onClick={() => void open(s)}
              className="flex w-full flex-wrap items-center justify-between gap-2 rounded-md border p-3 text-left transition hover:border-[#eb6c6c]/60"
            >
              <div>
                <div className="font-semibold">{s.title}</div>
                <div className="text-xs text-muted-foreground">
                  {s.questions.length} question{s.questions.length === 1 ? "" : "s"} · on {s.event_count} event
                  {s.event_count === 1 ? "" : "s"} · {s.response_count} response{s.response_count === 1 ? "" : "s"}
                </div>
              </div>
              <div className="flex flex-wrap gap-1">
                {isAdmin && <Badge variant="outline">{s.organization_name || (s.organization_id ? "Affiliate" : "SFLuv")}</Badge>}
                {s.shared && <Badge variant="outline">{isAdmin ? "Shared with affiliates" : "From SFLuv"}</Badge>}
                {s.bonus_sfluv > 0 && <Badge variant="secondary">+{s.bonus_sfluv} SFLUV</Badge>}
                {s.pending_bonus_sfluv != null && <Badge variant="destructive">Bonus raise to +{s.pending_bonus_sfluv} pending</Badge>}
                {s.archived && <Badge variant="outline">Archived</Badge>}
              </div>
            </button>
          ))
        )}
      </CardContent>
      {editor}
    </Card>
  )
}
