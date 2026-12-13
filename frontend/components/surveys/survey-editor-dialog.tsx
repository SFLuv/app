"use client"

import { useEffect, useRef, useState } from "react"
import { ArrowDown, ArrowUp, Loader2, Plus, Trash2, X } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { InfoTip } from "@/components/ui/info-tip"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { useApp } from "@/context/AppProvider"
import { EventSurveyQuestion, LibrarySurvey, SurveyQuestionKind } from "@/types/event-survey"

// A question being edited: options as one line each.
interface DraftQuestion {
  key: string
  id: string
  kind: SurveyQuestionKind
  prompt: string
  /** A multiple-choice question's answers, one field each. */
  options: string[]
  /** A rating question's top score; the scale runs 1 to this. */
  scaleMax: number
  required: boolean
}

const DEFAULT_BONUS = 3
const DEFAULT_SCALE_MAX = 5
// The backend accepts 2 to 10 (SurveyRatingMinMax / SurveyRatingMaxMax).
const SCALE_CHOICES = [2, 3, 4, 5, 6, 7, 8, 9, 10]
const MAX_QUESTIONS = 12

let draftCounter = 0
const newKey = () => `q${Date.now()}_${draftCounter++}`

const toDraft = (q: EventSurveyQuestion): DraftQuestion => ({
  key: newKey(),
  id: q.id,
  kind: q.kind,
  prompt: q.prompt,
  options: q.options && q.options.length > 0 ? [...q.options] : [],
  scaleMax: q.scale_max || DEFAULT_SCALE_MAX,
  required: q.required,
})

/** A starting point for the common case: feedback on a volunteer shift. */
export const volunteerFeedbackTemplate = (): DraftQuestion[] => [
  { key: newKey(), id: "", kind: "rating", prompt: "How was your experience volunteering today?", options: [], scaleMax: DEFAULT_SCALE_MAX, required: true },
  { key: newKey(), id: "", kind: "choice", prompt: "Would you volunteer with us again?", options: ["Yes", "Maybe", "No"], scaleMax: DEFAULT_SCALE_MAX, required: true },
  { key: newKey(), id: "", kind: "text", prompt: "What could we do better?", options: [], scaleMax: DEFAULT_SCALE_MAX, required: false },
  { key: newKey(), id: "", kind: "text", prompt: "Anything else you'd like to share?", options: [], scaleMax: DEFAULT_SCALE_MAX, required: false },
]

const kindLabel: Record<SurveyQuestionKind, string> = {
  rating: "Rating",
  choice: "Multiple choice",
  multi: "Pick all that apply",
  text: "Short answer",
}

interface SurveyEditorDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** "/admin/surveys" or "/affiliates/surveys". */
  surveysBase: string
  /** The survey to edit, or null to create one. */
  survey: LibrarySurvey | null
  onSaved: (survey: LibrarySurvey) => void
  /** Admins: offer the "share with all affiliates" switch on SFLuv's own surveys. */
  canShare?: boolean
}

/**
 * Creates or edits a library survey. Shared by the admin and affiliate Surveys
 * tabs and the event form's "+ New survey" shortcut. Messages are inline: this
 * app has no toast host mounted.
 */
export function SurveyEditorDialog({ open, onOpenChange, surveysBase, survey, onSaved, canShare }: SurveyEditorDialogProps) {
  const { authFetch } = useApp()
  const [title, setTitle] = useState("")
  const [intro, setIntro] = useState("")
  const [shared, setShared] = useState(false)
  // Only SFLuv's own surveys can be shared, never an affiliate's.
  const showShare = Boolean(canShare) && (survey === null || survey.organization_id === null)
  const [bonus, setBonus] = useState(String(DEFAULT_BONUS))
  const [questions, setQuestions] = useState<DraftQuestion[]>([])
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")

  useEffect(() => {
    if (!open) return
    setError("")
    if (survey) {
      setTitle(survey.title)
      setIntro(survey.intro)
      setShared(survey.shared)
      setBonus(String(survey.bonus_sfluv))
      setQuestions(survey.questions.map(toDraft))
    } else {
      setTitle("")
      setIntro("")
      setShared(false)
      setBonus(String(DEFAULT_BONUS))
      setQuestions(volunteerFeedbackTemplate())
    }
  }, [open, survey])

  const update = (key: string, patch: Partial<DraftQuestion>) =>
    setQuestions((qs) => qs.map((q) => (q.key === key ? { ...q, ...patch } : q)))
  const move = (index: number, delta: number) =>
    setQuestions((qs) => {
      const target = index + delta
      if (target < 0 || target >= qs.length) return qs
      const next = [...qs]
      ;[next[index], next[target]] = [next[target], next[index]]
      return next
    })

  const save = async () => {
    setError("")
    const bonusNumber = Number(bonus)
    if (!title.trim()) {
      setError("Give the survey a name.")
      return
    }
    if (!Number.isInteger(bonusNumber) || bonusNumber < 0) {
      setError("The bonus must be a whole number of SFLUV.")
      return
    }
    setSaving(true)
    try {
      const res = await authFetch(survey ? `${surveysBase}/${survey.id}` : surveysBase, {
        method: survey ? "PUT" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          title: title.trim(),
          intro,
          bonus_sfluv: bonusNumber,
          ...(showShare ? { shared } : {}),
          questions: questions.map((q) => ({
            id: q.id,
            kind: q.kind,
            prompt: q.prompt,
            required: q.required,
            options: q.kind === "choice" || q.kind === "multi" ? q.options.map((o) => o.trim()).filter(Boolean) : undefined,
            scale_max: q.kind === "rating" ? q.scaleMax : undefined,
          })),
        }),
      })
      if (!res.ok) {
        const text = (await res.text()).trim()
        setError(text ? text.charAt(0).toUpperCase() + text.slice(1) + "." : "Couldn't save the survey.")
        return
      }
      const body = (await res.json()) as { survey: LibrarySurvey; notice?: string }
      onSaved(body.survey)
      if (body.notice) window.alert(body.notice)
      onOpenChange(false)
    } catch {
      setError("Couldn't save the survey.")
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
              {survey ? "Edit survey" : "New survey"}
              <InfoTip>
                People who redeem an event&apos;s QR code get its survey right after redeeming, or when they scan the
                code again. Answering pays the bonus once per person per event.
                {survey && survey.response_count > 0
                  ? " Answers already given keep the questions as they were asked."
                  : ""}
              </InfoTip>
            </span>
          </DialogTitle>
          <DialogDescription className="sr-only">The survey&apos;s name, bonus and questions.</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-[1fr_140px]">
            <label className="space-y-1 text-sm">
              <span className="font-medium">Name</span>
              <Input value={title} maxLength={120} placeholder="e.g. Breakfast shift feedback" onChange={(e) => setTitle(e.target.value)} />
            </label>
            <label className="space-y-1 text-sm">
              <span className="font-medium">Bonus (SFLUV)</span>
              <Input type="number" min={0} max={100} step={1} value={bonus} onChange={(e) => setBonus(e.target.value)} />
            </label>
          </div>
          <label className="block space-y-1 text-sm">
            <span className="font-medium">Introduction (optional)</span>
            <Textarea rows={2} value={intro} maxLength={1000} onChange={(e) => setIntro(e.target.value)} />
          </label>
          {showShare && (
            <label className="flex items-start gap-2 rounded-md border p-3 text-sm">
              <input type="checkbox" className="mt-0.5" checked={shared} onChange={(e) => setShared(e.target.checked)} />
              <span>
                <span className="font-medium">Share with all affiliates</span>
                <span className="block text-xs text-muted-foreground">
                  Every affiliate can attach it to their own events, but can&apos;t edit it. Each one sees only the
                  responses from their own events; SFLuv sees them all.
                </span>
              </span>
            </label>
          )}

          <div className="space-y-3">
            {questions.map((q, i) => (
              <div key={q.key} className="space-y-2 rounded-md border p-3">
                <div className="flex items-center gap-2">
                  <span className="text-sm font-semibold">{i + 1}.</span>
                  <Select
                    value={q.kind}
                    onValueChange={(value) => {
                      const kind = value as SurveyQuestionKind
                      // A new choice question starts with two empty answers to fill in.
                      const hasOptions = kind === "choice" || kind === "multi"
                      update(q.key, hasOptions && q.options.length === 0 ? { kind, options: ["", ""] } : { kind })
                    }}
                  >
                    <SelectTrigger className="h-9 w-44 text-sm">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {(Object.keys(kindLabel) as SurveyQuestionKind[]).map((k) => (
                        <SelectItem key={k} value={k}>
                          {kindLabel[k]}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {q.kind === "rating" && (
                    <Select value={String(q.scaleMax)} onValueChange={(value) => update(q.key, { scaleMax: Number(value) })}>
                      <SelectTrigger className="h-9 w-28 text-sm" aria-label="Rating scale">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {SCALE_CHOICES.map((n) => (
                          <SelectItem key={n} value={String(n)}>
                            1 to {n}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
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
                {(q.kind === "choice" || q.kind === "multi") && (
                  <ChoiceOptionsEditor options={q.options} onChange={(options) => update(q.key, { options })} />
                )}
              </div>
            ))}
            {questions.length < MAX_QUESTIONS && (
              <Button
                variant="outline"
                size="sm"
                onClick={() => setQuestions((qs) => [...qs, { key: newKey(), id: "", kind: "rating", prompt: "", options: [], scaleMax: DEFAULT_SCALE_MAX, required: false }])}
              >
                <Plus className="mr-2 h-3.5 w-3.5" />
                Add question
              </Button>
            )}
          </div>

          {error && <p className="text-sm text-[#b42318] dark:text-[#ffb4a8]">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>
              Cancel
            </Button>
            <Button onClick={save} disabled={saving || questions.length === 0}>
              {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              {survey ? "Save changes" : "Create survey"}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

const MAX_OPTIONS = 8

/**
 * A multiple-choice question's answers: one field each, a remove button on
 * each, and "+ Add answer" (or Enter in the last field) to add the next one
 * with the cursor already in it.
 */
function ChoiceOptionsEditor({ options, onChange }: { options: string[]; onChange: (options: string[]) => void }) {
  const inputs = useRef<(HTMLInputElement | null)[]>([])
  const [focusIndex, setFocusIndex] = useState<number | null>(null)

  useEffect(() => {
    if (focusIndex === null) return
    inputs.current[focusIndex]?.focus()
    setFocusIndex(null)
  }, [focusIndex, options.length])

  const add = (after = options.length - 1) => {
    if (options.length >= MAX_OPTIONS) return
    const next = [...options]
    next.splice(after + 1, 0, "")
    onChange(next)
    setFocusIndex(after + 1)
  }

  return (
    <div className="space-y-2 pl-1">
      <p className="text-xs font-medium text-muted-foreground">Answers to choose from</p>
      {options.map((option, index) => (
        <div key={index} className="flex items-center gap-2">
          <span className="h-3.5 w-3.5 shrink-0 rounded-full border border-muted-foreground/60" aria-hidden />
          <Input
            ref={(el) => {
              inputs.current[index] = el
            }}
            value={option}
            maxLength={120}
            placeholder={`Answer ${index + 1}`}
            onChange={(e) => onChange(options.map((o, i) => (i === index ? e.target.value : o)))}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault()
                add(index)
              }
            }}
          />
          <Button
            size="icon"
            variant="ghost"
            className="h-8 w-8 shrink-0"
            onClick={() => onChange(options.filter((_, i) => i !== index))}
            aria-label={`Remove answer ${index + 1}`}
          >
            <X className="h-4 w-4" />
          </Button>
        </div>
      ))}
      {options.length < MAX_OPTIONS && (
        <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={() => add()}>
          <Plus className="mr-2 h-3.5 w-3.5" />
          Add answer
        </Button>
      )}
    </div>
  )
}
