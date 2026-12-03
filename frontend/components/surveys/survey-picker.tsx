"use client"

import { useCallback, useEffect, useState } from "react"

import { useApp } from "@/context/AppProvider"
import { LibrarySurvey } from "@/types/event-survey"
import { SurveyEditorDialog } from "@/components/surveys/survey-editor-dialog"

const NEW = "__new__"

interface SurveyPickerProps {
  /** "/admin/surveys" or "/affiliates/surveys". */
  surveysBase: string
  /** The chosen survey id, "" for none. */
  value: string
  onChange: (surveyId: string, survey: LibrarySurvey | null) => void
  disabled?: boolean
}

/**
 * "Attach survey": a dropdown of the caller's library surveys with a
 * "+ New survey" shortcut that creates one and selects it.
 */
export function SurveyPicker({ surveysBase, value, onChange, disabled }: SurveyPickerProps) {
  const { authFetch } = useApp()
  const [surveys, setSurveys] = useState<LibrarySurvey[]>([])
  const [loaded, setLoaded] = useState(false)
  const [editorOpen, setEditorOpen] = useState(false)

  const load = useCallback(async () => {
    try {
      const res = await authFetch(surveysBase)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { surveys: LibrarySurvey[] }
      setSurveys(body.surveys || [])
    } catch {
      setSurveys([])
    } finally {
      setLoaded(true)
    }
  }, [authFetch, surveysBase])

  useEffect(() => {
    void load()
  }, [load])

  const selected = surveys.find((s) => s.id === value) ?? null

  return (
    <div className="space-y-1">
      <select
        className="h-10 w-full rounded-md border bg-background px-3 text-sm"
        value={value}
        disabled={disabled || !loaded}
        onChange={(e) => {
          if (e.target.value === NEW) {
            setEditorOpen(true)
            return
          }
          onChange(e.target.value, surveys.find((s) => s.id === e.target.value) ?? null)
        }}
      >
        <option value="">No survey</option>
        {/* An archived survey already on the event stays selectable. */}
        {value && !selected && <option value={value}>Current survey</option>}
        {surveys.map((s) => (
          <option key={s.id} value={s.id}>
            {s.title}
            {s.bonus_sfluv > 0 ? ` (+${s.bonus_sfluv} SFLUV)` : ""}
          </option>
        ))}
        <option value={NEW}>+ New survey…</option>
      </select>
      {selected && (
        <p className="text-xs text-muted-foreground">
          {selected.questions.length} question{selected.questions.length === 1 ? "" : "s"}
          {selected.bonus_sfluv > 0 ? ` · pays ${selected.bonus_sfluv} SFLUV per person` : " · no bonus"}
        </p>
      )}
      <SurveyEditorDialog
        open={editorOpen}
        onOpenChange={setEditorOpen}
        surveysBase={surveysBase}
        survey={null}
        onSaved={(saved) => {
          setSurveys((list) => [saved, ...list])
          onChange(saved.id, saved)
        }}
      />
    </div>
  )
}
