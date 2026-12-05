"use client"

import { useEffect, useMemo, useRef, useState } from "react"
import { ArrowDown, ArrowUp, GripVertical, Handshake, Loader2, Pencil, Plus, Trash2, Undo2, X } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { CrmEmpty } from "@/components/crm/crm-shell"
import { toast } from "@/hooks/use-toast"
import { useCrmMeta, useCrmWrite, type CrmPipeline, type CrmStage } from "@/lib/crm/api"
import { cn } from "@/lib/utils"
import {
  ConfirmDialog,
  ReadOnlyNote,
  SettingsAlert,
  SettingsError,
  SettingsLoading,
  ValidationList,
  moveItem,
  newLocalKey,
  toastFailure,
  useSettingsEditable,
} from "@/components/crm/settings/shared"

type Outcome = CrmStage["outcome"]

const OUTCOMES: { value: Outcome; label: string }[] = [
  { value: "open", label: "Open" },
  { value: "won", label: "Received" },
  { value: "lost", label: "Declined" },
]

// The same rules the server enforces (backend/db/crm_settings.go), checked
// here so a save fails before the round trip rather than after it.
const MAX_STAGES = 30
const MAX_PIPELINE_NAME = 120
const MAX_STAGE_NAME = 80

// A new pipeline starts from the same shape the CRM seeds its first one with.
const DEFAULT_STAGES: { name: string; probability: number; outcome: Outcome }[] = [
  { name: "Identified", probability: 10, outcome: "open" },
  { name: "Cultivating", probability: 25, outcome: "open" },
  { name: "Ask made", probability: 50, outcome: "open" },
  { name: "Pledged", probability: 90, outcome: "open" },
  { name: "Received", probability: 100, outcome: "won" },
  { name: "Declined", probability: 0, outcome: "lost" },
]

interface DraftStage {
  key: string
  id?: number
  name: string
  /** Kept as typed so the field can be cleared mid-edit. */
  probability: string
  outcome: Outcome
}

type PipelineBody = {
  name: string
  stages: { id?: number; name: string; probability: number; outcome: Outcome }[]
}

function OutcomeBadge({ outcome }: { outcome: Outcome }) {
  if (outcome === "won") return <Badge variant="success">Received</Badge>
  if (outcome === "lost") return <Badge variant="destructive">Declined</Badge>
  return <Badge variant="secondary">Open</Badge>
}

export function PipelinesSettings() {
  const meta = useCrmMeta()
  const editable = useSettingsEditable()
  const [editing, setEditing] = useState<number | "new" | null>(null)
  const [deleting, setDeleting] = useState<CrmPipeline | null>(null)

  if (meta.isPending) return <SettingsLoading />
  if (meta.isError) return <SettingsError error={meta.error} onRetry={() => void meta.refetch()} />

  const pipelines = meta.data.pipelines

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        {editable ? (
          <p className="text-sm text-muted-foreground">
            {pipelines.length === 1 ? "1 pipeline" : `${pipelines.length} pipelines`}. Every deal sits in one pipeline&apos;s stage.
          </p>
        ) : (
          <ReadOnlyNote />
        )}
        {editable && (
          <Button size="sm" onClick={() => setEditing("new")} disabled={editing !== null}>
            <Plus className="mr-1.5 h-4 w-4" />
            Add pipeline
          </Button>
        )}
      </div>

      {editing === "new" && <PipelineEditor onClose={() => setEditing(null)} />}

      {pipelines.length === 0 && editing !== "new" ? (
        <CrmEmpty icon={Handshake} title="No pipelines yet" body="Add one to start tracking deals through stages." />
      ) : (
        pipelines.map((p) =>
          editing === p.id ? (
            <PipelineEditor key={p.id} pipeline={p} onClose={() => setEditing(null)} />
          ) : (
            <PipelineCard
              key={p.id}
              pipeline={p}
              editable={editable}
              busy={editing !== null}
              canDelete={pipelines.length > 1}
              onEdit={() => setEditing(p.id)}
              onDelete={() => setDeleting(p)}
            />
          ),
        )
      )}

      {deleting && (
        <DeletePipelineDialog
          pipeline={deleting}
          others={pipelines.filter((p) => p.id !== deleting.id)}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  )
}

function PipelineCard({
  pipeline,
  editable,
  busy,
  canDelete,
  onEdit,
  onDelete,
}: {
  pipeline: CrmPipeline
  editable: boolean
  busy: boolean
  canDelete: boolean
  onEdit: () => void
  onDelete: () => void
}) {
  const open = pipeline.stages.filter((s) => s.outcome === "open").length
  return (
    <Card>
      <CardHeader className="flex-row items-start justify-between gap-3">
        <div className="min-w-0 space-y-1.5">
          <CardTitle className="truncate text-lg leading-snug">{pipeline.name}</CardTitle>
          <CardDescription>
            {pipeline.stages.length === 1 ? "1 stage" : `${pipeline.stages.length} stages`} · {open} open
          </CardDescription>
        </div>
        {editable && (
          <div className="flex shrink-0 gap-1.5">
            <Button size="sm" variant="outline" onClick={onEdit} disabled={busy}>
              <Pencil className="mr-1.5 h-3.5 w-3.5" />
              Edit
            </Button>
            {canDelete && (
              <Button
                size="icon"
                variant="ghost"
                className="h-9 w-9 text-muted-foreground hover:text-destructive"
                onClick={onDelete}
                disabled={busy}
                aria-label={`Delete ${pipeline.name}`}
              >
                <Trash2 className="h-4 w-4" />
              </Button>
            )}
          </div>
        )}
      </CardHeader>
      {pipeline.stages.length > 0 && (
        <CardContent>
          <ol className="divide-y rounded-lg border">
            {pipeline.stages.map((s, i) => (
              <li key={s.id} className="flex items-center gap-3 px-3 py-2 text-sm">
                <span className="w-5 shrink-0 text-xs tabular-nums text-muted-foreground">{i + 1}</span>
                <span className="min-w-0 flex-1 truncate">{s.name}</span>
                <span className="shrink-0 tabular-nums text-muted-foreground">{s.probability}%</span>
                <span className="w-14 shrink-0 text-right">
                  <OutcomeBadge outcome={s.outcome} />
                </span>
              </li>
            ))}
          </ol>
        </CardContent>
      )}
    </Card>
  )
}

function draftFrom(pipeline?: CrmPipeline): DraftStage[] {
  if (!pipeline) {
    return DEFAULT_STAGES.map((s) => ({ key: newLocalKey(), name: s.name, probability: String(s.probability), outcome: s.outcome }))
  }
  return pipeline.stages.map((s) => ({
    key: `stage-${s.id}`,
    id: s.id,
    name: s.name,
    probability: String(s.probability),
    outcome: s.outcome,
  }))
}

function validProbability(text: string) {
  if (text.trim() === "") return false
  const n = Number(text)
  return Number.isInteger(n) && n >= 0 && n <= 100
}

function PipelineEditor({ pipeline, onClose }: { pipeline?: CrmPipeline; onClose: () => void }) {
  const [name, setName] = useState(pipeline?.name ?? "")
  const [stages, setStages] = useState<DraftStage[]>(() => draftFrom(pipeline))
  // Existing stages taken out of the list, kept so the removal can be undone
  // and so the save can say where their deals will go.
  const [removed, setRemoved] = useState<{ stage: DraftStage; index: number }[]>([])
  const [showErrors, setShowErrors] = useState(false)

  const save = useCrmWrite((crm, body: PipelineBody) =>
    pipeline ? crm.put(`/crm/pipelines/${pipeline.id}`, body) : crm.post<{ id: number }>("/crm/pipelines", body),
  )

  const check = useMemo(() => {
    const problems: string[] = []
    const badName = new Set<string>()
    const badProbability = new Set<string>()
    const trimmed = name.trim()
    if (!trimmed) problems.push("Give the pipeline a name.")
    else if (trimmed.length > MAX_PIPELINE_NAME) problems.push(`The pipeline name can be at most ${MAX_PIPELINE_NAME} characters.`)
    if (stages.length === 0) problems.push("A pipeline needs at least one stage.")
    if (stages.length > MAX_STAGES) problems.push(`A pipeline can have at most ${MAX_STAGES} stages.`)
    for (const s of stages) {
      const n = s.name.trim()
      if (!n || n.length > MAX_STAGE_NAME) badName.add(s.key)
      if (!validProbability(s.probability)) badProbability.add(s.key)
    }
    if (badName.size > 0) problems.push(`Every stage needs a name (at most ${MAX_STAGE_NAME} characters).`)
    if (badProbability.size > 0) problems.push("Probability is a whole number from 0 to 100.")
    if (stages.length > 0 && !stages.some((s) => s.outcome === "open")) {
      problems.push("A pipeline needs at least one open stage, where new deals start.")
    }
    return { problems, badName, badProbability }
  }, [name, stages])

  const firstOpen = stages.find((s) => s.outcome === "open")

  const update = (key: string, patch: Partial<DraftStage>) =>
    setStages((list) => list.map((s) => (s.key === key ? { ...s, ...patch } : s)))

  const setOutcome = (stage: DraftStage, outcome: Outcome) => {
    // Received and declined are certainties; nudge the probability to match.
    const probability = outcome === "won" ? "100" : outcome === "lost" ? "0" : stage.probability
    update(stage.key, { outcome, probability })
  }

  const remove = (index: number) => {
    const stage = stages[index]
    if (stage.id) setRemoved((r) => [...r, { stage, index }])
    setStages((list) => list.filter((_, i) => i !== index))
  }

  const undoRemove = (key: string) => {
    const entry = removed.find((r) => r.stage.key === key)
    if (!entry) return
    setRemoved((r) => r.filter((x) => x.stage.key !== key))
    setStages((list) => {
      const next = list.slice()
      next.splice(Math.min(entry.index, next.length), 0, entry.stage)
      return next
    })
  }

  const addStage = () => {
    // New stages go before the first closed one, which is where a working
    // stage usually belongs.
    setStages((list) => {
      const at = list.findIndex((s) => s.outcome !== "open")
      const stage: DraftStage = { key: newLocalKey(), name: "", probability: "50", outcome: "open" }
      const next = list.slice()
      next.splice(at === -1 ? next.length : at, 0, stage)
      return next
    })
  }

  const submit = async () => {
    if (check.problems.length > 0) {
      setShowErrors(true)
      return
    }
    const body: PipelineBody = {
      name: name.trim(),
      stages: stages.map((s) => ({
        ...(s.id ? { id: s.id } : {}),
        name: s.name.trim(),
        probability: Number(s.probability),
        outcome: s.outcome,
      })),
    }
    try {
      await save.mutateAsync(body)
      toast({ title: pipeline ? "Pipeline saved" : "Pipeline added" })
      onClose()
    } catch (err) {
      toastFailure(pipeline ? "Couldn't save the pipeline" : "Couldn't add the pipeline", err)
    }
  }

  // Drag to reorder, started only from a row's handle so dragging inside a
  // text field still selects text.
  const [armed, setArmed] = useState<string | null>(null)
  const dragFrom = useRef<number | null>(null)
  useEffect(() => {
    if (!armed) return
    const release = () => {
      if (dragFrom.current === null) setArmed(null)
    }
    window.addEventListener("pointerup", release)
    return () => window.removeEventListener("pointerup", release)
  }, [armed])

  const pending = save.isPending

  return (
    <Card className="border-primary/40">
      <CardHeader className="flex-row items-start justify-between gap-3">
        <CardTitle className="text-lg leading-snug">{pipeline ? `Edit ${pipeline.name}` : "New pipeline"}</CardTitle>
        <Button size="icon" variant="ghost" className="-mr-2 -mt-2 h-8 w-8" onClick={onClose} disabled={pending} aria-label="Cancel">
          <X className="h-4 w-4" />
        </Button>
      </CardHeader>

      <CardContent className="space-y-4">
        <div className="space-y-2">
          <Label htmlFor={`pipeline-name-${pipeline?.id ?? "new"}`}>Name</Label>
          <Input
            id={`pipeline-name-${pipeline?.id ?? "new"}`}
            value={name}
            autoFocus={!pipeline}
            maxLength={MAX_PIPELINE_NAME}
            placeholder="e.g. Partnerships"
            onChange={(e) => setName(e.target.value)}
            className={cn(showErrors && !name.trim() && "border-destructive")}
          />
        </div>

        <div className="space-y-2">
          <div className="flex items-baseline justify-between gap-3">
            <Label>Stages</Label>
            <span className="text-xs text-muted-foreground">
              {stages.length}/{MAX_STAGES} · drag or use the arrows to reorder
            </span>
          </div>

          <ol className="space-y-2">
            {stages.map((s, index) => (
              <li
                key={s.key}
                draggable={armed === s.key}
                onDragStart={(e) => {
                  dragFrom.current = index
                  e.dataTransfer.effectAllowed = "move"
                  e.dataTransfer.setData("text/plain", s.key)
                }}
                onDragEnter={() => {
                  const from = dragFrom.current
                  if (from === null || from === index) return
                  setStages((list) => moveItem(list, from, index))
                  dragFrom.current = index
                }}
                onDragOver={(e) => {
                  if (dragFrom.current !== null) e.preventDefault()
                }}
                onDrop={(e) => e.preventDefault()}
                onDragEnd={() => {
                  dragFrom.current = null
                  setArmed(null)
                }}
                className={cn(
                  "flex flex-wrap items-center gap-2 rounded-lg border bg-background/60 p-2 sm:flex-nowrap",
                  armed === s.key && "border-primary/50 bg-primary/5",
                )}
              >
                <span
                  onPointerDown={() => setArmed(s.key)}
                  className="hidden cursor-grab touch-none text-muted-foreground hover:text-foreground sm:inline-flex"
                  aria-hidden
                >
                  <GripVertical className="h-4 w-4" />
                </span>
                <span className="w-5 shrink-0 text-center text-xs tabular-nums text-muted-foreground">{index + 1}</span>
                <Input
                  value={s.name}
                  maxLength={MAX_STAGE_NAME}
                  placeholder="Stage name"
                  aria-label={`Stage ${index + 1} name`}
                  onChange={(e) => update(s.key, { name: e.target.value })}
                  className={cn("h-9 min-w-0 flex-1", showErrors && check.badName.has(s.key) && "border-destructive")}
                />
                <div className="flex w-full items-center gap-2 pl-7 sm:w-auto sm:pl-0">
                  <div className="flex items-center gap-1">
                    <Input
                      type="number"
                      min={0}
                      max={100}
                      step={1}
                      inputMode="numeric"
                      value={s.probability}
                      aria-label={`Stage ${index + 1} probability, percent`}
                      onChange={(e) => update(s.key, { probability: e.target.value })}
                      className={cn("h-9 w-[4.5rem]", showErrors && check.badProbability.has(s.key) && "border-destructive")}
                    />
                    <span className="text-xs text-muted-foreground">%</span>
                  </div>
                  <Select value={s.outcome} onValueChange={(v) => setOutcome(s, v as Outcome)}>
                    <SelectTrigger className="h-9 w-[6.5rem]" aria-label={`Stage ${index + 1} outcome`}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {OUTCOMES.map((o) => (
                        <SelectItem key={o.value} value={o.value}>
                          {o.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <div className="ml-auto flex items-center sm:ml-0">
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      className="h-8 w-8"
                      disabled={index === 0}
                      onClick={() => setStages((list) => moveItem(list, index, index - 1))}
                      aria-label={`Move stage ${index + 1} up`}
                    >
                      <ArrowUp className="h-4 w-4" />
                    </Button>
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      className="h-8 w-8"
                      disabled={index === stages.length - 1}
                      onClick={() => setStages((list) => moveItem(list, index, index + 1))}
                      aria-label={`Move stage ${index + 1} down`}
                    >
                      <ArrowDown className="h-4 w-4" />
                    </Button>
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      className="h-8 w-8 text-muted-foreground hover:text-destructive"
                      disabled={stages.length <= 1}
                      onClick={() => remove(index)}
                      aria-label={`Remove stage ${index + 1}`}
                    >
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  </div>
                </div>
              </li>
            ))}
          </ol>

          <Button type="button" size="sm" variant="outline" onClick={addStage} disabled={stages.length >= MAX_STAGES}>
            <Plus className="mr-1.5 h-4 w-4" />
            Add stage
          </Button>
        </div>

        {removed.length > 0 && (
          <SettingsAlert tone="warning">
            <div className="space-y-2">
              <p>
                Deals in a removed stage move to {firstOpen?.name.trim() ? <strong>{firstOpen.name.trim()}</strong> : "the pipeline's first open stage"}{" "}
                when you save.
              </p>
              <ul className="flex flex-wrap gap-2">
                {removed.map(({ stage }) => (
                  <li key={stage.key}>
                    <Button type="button" size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => undoRemove(stage.key)}>
                      <Undo2 className="mr-1 h-3 w-3" />
                      Keep {stage.name.trim() || "unnamed stage"}
                    </Button>
                  </li>
                ))}
              </ul>
            </div>
          </SettingsAlert>
        )}

        {showErrors && <ValidationList problems={check.problems} />}

        <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
          <Button variant="outline" onClick={onClose} disabled={pending}>
            Cancel
          </Button>
          <Button onClick={() => void submit()} disabled={pending}>
            {pending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
            {pipeline ? "Save pipeline" : "Add pipeline"}
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}

function DeletePipelineDialog({
  pipeline,
  others,
  onClose,
}: {
  pipeline: CrmPipeline
  others: CrmPipeline[]
  onClose: () => void
}) {
  const [moveTo, setMoveTo] = useState(others[0] ? String(others[0].id) : "")
  const del = useCrmWrite((crm, args: { id: number; moveTo: string }) => crm.del(`/crm/pipelines/${args.id}?move_to=${args.moveTo}`))

  const confirm = async () => {
    if (!moveTo) return
    try {
      await del.mutateAsync({ id: pipeline.id, moveTo })
      toast({ title: `Deleted ${pipeline.name}` })
      onClose()
    } catch (err) {
      toastFailure("Couldn't delete the pipeline", err)
    }
  }

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={`Delete ${pipeline.name}?`}
      body={<p>Its stages are removed. Every deal in it, including ones you can&apos;t see, moves to the first open stage of the pipeline you pick.</p>}
      confirmLabel="Delete pipeline"
      pending={del.isPending}
      onConfirm={() => void confirm()}
    >
      <div className="space-y-2">
        <Label>Move its deals to</Label>
        <Select value={moveTo} onValueChange={setMoveTo}>
          <SelectTrigger>
            <SelectValue placeholder="Pick a pipeline" />
          </SelectTrigger>
          <SelectContent>
            {others.map((p) => (
              <SelectItem key={p.id} value={String(p.id)}>
                {p.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </ConfirmDialog>
  )
}
