"use client"

import { useCallback, useEffect, useRef, useState } from "react"

import { useApp } from "@/context/AppProvider"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { LibrarySurvey } from "@/types/event-survey"
import { SurveyEditorDialog } from "@/components/surveys/survey-editor-dialog"

const NEW = "__new__"
// The dropdown can't use "" as a value, so "no survey" has its own.
const NONE = "__none__"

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
  // authFetch is a new function on every render of the app context. Loaders
  // read it through a ref so they run when their inputs change, not on every
  // re-render (which reloaded this view, spinner and all, every few seconds).
  const authFetchRef = useRef(authFetch)
  authFetchRef.current = authFetch
  const [surveys, setSurveys] = useState<LibrarySurvey[]>([])
  const [loaded, setLoaded] = useState(false)
  const [editorOpen, setEditorOpen] = useState(false)

  const load = useCallback(async () => {
    try {
      const res = await authFetchRef.current(surveysBase)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { surveys: LibrarySurvey[] }
      setSurveys(body.surveys || [])
    } catch {
      setSurveys([])
    } finally {
      setLoaded(true)
    }
  }, [surveysBase])

  useEffect(() => {
    void load()
  }, [load])

  const selected = surveys.find((s) => s.id === value) ?? null

  return (
    <div className="space-y-1">
      <Select
        value={value || NONE}
        disabled={disabled || !loaded}
        onValueChange={(next) => {
          if (next === NEW) {
            setEditorOpen(true)
            return
          }
          const id = next === NONE ? "" : next
          onChange(id, surveys.find((s) => s.id === id) ?? null)
        }}
      >
        <SelectTrigger className="h-10 w-full text-sm">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={NONE}>No survey</SelectItem>
          {/* An archived survey already on the event stays selectable. */}
          {value && !selected && <SelectItem value={value}>Current survey</SelectItem>}
          {surveys.map((s) => (
            <SelectItem key={s.id} value={s.id}>
              {s.title}
              {s.bonus_sfluv > 0 ? ` (+${s.bonus_sfluv} SFLUV)` : ""}
              {s.shared && !surveysBase.startsWith("/admin") ? " · from SFLuv" : ""}
            </SelectItem>
          ))}
          <SelectItem value={NEW}>+ New survey…</SelectItem>
        </SelectContent>
      </Select>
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
        canShare={surveysBase.startsWith("/admin")}
        onSaved={(saved) => {
          setSurveys((list) => [saved, ...list])
          onChange(saved.id, saved)
        }}
      />
    </div>
  )
}
