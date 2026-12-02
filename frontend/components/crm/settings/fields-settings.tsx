"use client"

import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  AlignLeft,
  ArrowDown,
  ArrowUp,
  Calendar,
  CheckSquare,
  Hash,
  Link2,
  List,
  Loader2,
  Mail,
  Pencil,
  Phone,
  Plus,
  SlidersHorizontal,
  Trash2,
  Type,
  X,
} from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { CrmEmpty } from "@/components/crm/crm-shell"
import { toast } from "@/hooks/use-toast"
import { CRM_KINDS, kindLabel, useCrmWrite, type CrmKind, type CrmOption } from "@/lib/crm/api"
import { qs, useCrmApi, useCrmKey } from "@/lib/crm/client"
import { cn } from "@/lib/utils"
import {
  ConfirmDialog,
  ReadOnlyNote,
  SettingsError,
  SettingsLoading,
  ValidationList,
  moveItem,
  newLocalKey,
  toastFailure,
  useSettingsEditable,
} from "@/components/crm/settings/shared"

type CustomFieldType = "text" | "textarea" | "number" | "date" | "select" | "checkbox" | "url" | "email" | "phone"

/** A custom field definition as GET /crm/properties returns it. */
export interface CrmProperty {
  id: number
  object_kind: CrmKind
  key: string
  label: string
  field_type: CustomFieldType
  options: CrmOption[]
  position: number
}

const FIELD_TYPES: { value: CustomFieldType; label: string; icon: typeof Type }[] = [
  { value: "text", label: "Text", icon: Type },
  { value: "textarea", label: "Long text", icon: AlignLeft },
  { value: "number", label: "Number", icon: Hash },
  { value: "date", label: "Date", icon: Calendar },
  { value: "select", label: "Choice list", icon: List },
  { value: "checkbox", label: "Checkbox", icon: CheckSquare },
  { value: "url", label: "Link", icon: Link2 },
  { value: "email", label: "Email", icon: Mail },
  { value: "phone", label: "Phone", icon: Phone },
]

function typeInfo(type: string) {
  return FIELD_TYPES.find((t) => t.value === type) ?? FIELD_TYPES[0]
}

const MAX_LABEL = 80

function useCrmProperties(kind: CrmKind) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("properties", kind),
    queryFn: () => crm.get<CrmProperty[]>(`/crm/properties${qs({ kind })}`),
  })
}

/** Matches how the server turns a label into a key or choice value. */
function slug(label: string) {
  return label
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "")
}

export function FieldsSettings() {
  const editable = useSettingsEditable()
  const [kind, setKind] = useState<CrmKind>("contact")

  return (
    <div className="space-y-4">
      {!editable && <ReadOnlyNote />}
      <Tabs value={kind} onValueChange={(v) => setKind(v as CrmKind)}>
        <TabsList className="w-full sm:w-auto">
          {CRM_KINDS.map((k) => (
            <TabsTrigger key={k} value={k} className="flex-1 sm:flex-none">
              {kindLabel(k, true)}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
      <KindFields key={kind} kind={kind} editable={editable} />
    </div>
  )
}

function KindFields({ kind, editable }: { kind: CrmKind; editable: boolean }) {
  const props = useCrmProperties(kind)
  const [dialog, setDialog] = useState<CrmProperty | "new" | null>(null)
  const [deleting, setDeleting] = useState<CrmProperty | null>(null)
  const plural = kindLabel(kind, true).toLowerCase()

  const reorder = useCrmWrite(async (crm, list: CrmProperty[]) => {
    // Rewrites every position that changed, which also closes any gaps
    // deletions left. The PUT replaces label and choices too, so send them as
    // they are.
    for (let i = 0; i < list.length; i++) {
      const p = list[i]
      if (p.position === i) continue
      await crm.put(`/crm/properties/${p.id}`, { label: p.label, options: p.options, position: i })
    }
  })

  const del = useCrmWrite((crm, id: number) => crm.del(`/crm/properties/${id}`))

  if (props.isPending) return <SettingsLoading />
  if (props.isError) return <SettingsError error={props.error} onRetry={() => void props.refetch()} />

  const fields = props.data

  const move = async (from: number, to: number) => {
    try {
      await reorder.mutateAsync(moveItem(fields, from, to))
    } catch (err) {
      toastFailure("Couldn't reorder the fields", err)
    }
  }

  const confirmDelete = async () => {
    if (!deleting) return
    try {
      await del.mutateAsync(deleting.id)
      toast({ title: `Deleted ${deleting.label}` })
      setDeleting(null)
    } catch (err) {
      toastFailure("Couldn't delete the field", err)
    }
  }

  const addButton = editable ? (
    <Button size="sm" onClick={() => setDialog("new")}>
      <Plus className="mr-1.5 h-4 w-4" />
      Add field
    </Button>
  ) : null

  return (
    <div className="space-y-4">
      {fields.length === 0 ? (
        <CrmEmpty
          icon={SlidersHorizontal}
          title={`No custom fields on ${plural}`}
          body={
            editable
              ? "Add one to track something the built-in fields don't cover. It shows on every record of this kind."
              : "None have been added yet."
          }
          action={addButton}
        />
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-sm text-muted-foreground">
              {fields.length === 1 ? "1 custom field" : `${fields.length} custom fields`} on {plural}, shown in this order after the
              built-in ones.
            </p>
            {addButton}
          </div>
          <div className="divide-y rounded-lg border">
            {fields.map((f, index) => {
              const info = typeInfo(f.field_type)
              const Icon = info.icon
              return (
                <div key={f.id} className="flex flex-wrap items-center gap-3 p-3 sm:flex-nowrap sm:px-4">
                  <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
                    <Icon className="h-4 w-4" />
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium">{f.label}</p>
                    <p className="truncate text-xs text-muted-foreground">
                      {info.label} · <code className="font-mono">props.{f.key}</code>
                    </p>
                    {f.field_type === "select" && f.options.length > 0 && (
                      <div className="mt-1.5 flex flex-wrap gap-1">
                        {f.options.slice(0, 6).map((o) => (
                          <Badge key={o.value} variant="outline" className="font-normal">
                            {o.label}
                          </Badge>
                        ))}
                        {f.options.length > 6 && (
                          <Badge variant="outline" className="font-normal text-muted-foreground">
                            +{f.options.length - 6}
                          </Badge>
                        )}
                      </div>
                    )}
                  </div>
                  {editable && (
                    <div className="ml-11 flex shrink-0 items-center sm:ml-0">
                      <Button
                        size="icon"
                        variant="ghost"
                        className="h-8 w-8"
                        disabled={index === 0 || reorder.isPending}
                        onClick={() => void move(index, index - 1)}
                        aria-label={`Move ${f.label} up`}
                      >
                        <ArrowUp className="h-4 w-4" />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="h-8 w-8"
                        disabled={index === fields.length - 1 || reorder.isPending}
                        onClick={() => void move(index, index + 1)}
                        aria-label={`Move ${f.label} down`}
                      >
                        <ArrowDown className="h-4 w-4" />
                      </Button>
                      <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => setDialog(f)} aria-label={`Edit ${f.label}`}>
                        <Pencil className="h-4 w-4" />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        onClick={() => setDeleting(f)}
                        aria-label={`Delete ${f.label}`}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        </>
      )}

      {dialog && <FieldDialog kind={kind} property={dialog === "new" ? undefined : dialog} onClose={() => setDialog(null)} />}

      {deleting && (
        <ConfirmDialog
          open
          onOpenChange={(open) => !open && setDeleting(null)}
          title={`Delete ${deleting.label}?`}
          body={
            <p>
              Its values are removed from every {kindLabel(kind).toLowerCase()} record, including ones you can&apos;t see. This can&apos;t
              be undone.
            </p>
          }
          confirmLabel="Delete field"
          pending={del.isPending}
          onConfirm={() => void confirmDelete()}
        />
      )}
    </div>
  )
}

interface DraftChoice {
  key: string
  /** Set for choices that already exist; records hold this value. */
  value?: string
  label: string
}

type PropertyBody = {
  object_kind?: CrmKind
  label: string
  field_type?: CustomFieldType
  options: CrmOption[]
  position?: number
}

function FieldDialog({ kind, property, onClose }: { kind: CrmKind; property?: CrmProperty; onClose: () => void }) {
  const isNew = !property
  const [label, setLabel] = useState(property?.label ?? "")
  const [type, setType] = useState<CustomFieldType>(property?.field_type ?? "text")
  const [choices, setChoices] = useState<DraftChoice[]>(() =>
    property ? property.options.map((o) => ({ key: `opt-${o.value}`, value: o.value, label: o.label })) : [],
  )
  const [focusKey, setFocusKey] = useState<string | null>(null)
  const [showErrors, setShowErrors] = useState(false)

  const save = useCrmWrite((crm, body: PropertyBody) =>
    property ? crm.put(`/crm/properties/${property.id}`, body) : crm.post<{ id: number }>("/crm/properties", body),
  )

  const isSelect = type === "select"
  const filled = choices.filter((c) => c.label.trim())
  const removedChoices = property ? property.options.filter((o) => !choices.some((c) => c.value === o.value)) : []

  const problems: string[] = []
  const trimmedLabel = label.trim()
  if (!trimmedLabel) problems.push("Give the field a name.")
  else if (trimmedLabel.length > MAX_LABEL) problems.push(`The name can be at most ${MAX_LABEL} characters.`)
  if (isSelect) {
    if (filled.length === 0) problems.push("A choice list needs at least one choice.")
    const seen = new Set<string>()
    for (const c of filled) {
      const k = c.label.trim().toLowerCase()
      if (seen.has(k)) {
        problems.push(`"${c.label.trim()}" is listed twice.`)
        break
      }
      seen.add(k)
    }
  }

  const addChoice = (after?: number) => {
    const key = newLocalKey()
    setChoices((list) => {
      const next = list.slice()
      next.splice(after === undefined ? next.length : after + 1, 0, { key, label: "" })
      return next
    })
    setFocusKey(key)
  }

  const pickType = (next: CustomFieldType) => {
    setType(next)
    if (next === "select" && choices.length === 0) addChoice()
  }

  // Existing choices keep their value so records still match them; new ones
  // get a value from their label, made unique so a renamed choice and a new
  // one with its old name can't collide.
  const optionsForSave = (): CrmOption[] => {
    if (!isSelect) return []
    const taken = new Set(filled.filter((c) => c.value).map((c) => c.value as string))
    return filled.map((c) => {
      const text = c.label.trim()
      if (c.value) return { value: c.value, label: text }
      const base = slug(text) || "choice"
      let value = base
      for (let n = 2; taken.has(value); n++) value = `${base}_${n}`
      taken.add(value)
      return { value, label: text }
    })
  }

  const submit = async () => {
    if (problems.length > 0) {
      setShowErrors(true)
      return
    }
    const body: PropertyBody = property
      ? { label: label.trim(), options: optionsForSave(), position: property.position }
      : { object_kind: kind, label: label.trim(), field_type: type, options: optionsForSave() }
    try {
      await save.mutateAsync(body)
      toast({ title: isNew ? "Field added" : "Field saved" })
      onClose()
    } catch (err) {
      toastFailure(isNew ? "Couldn't add the field" : "Couldn't save the field", err)
    }
  }

  const pending = save.isPending
  const info = typeInfo(type)

  return (
    <Dialog open onOpenChange={(open) => !open && !pending && onClose()}>
      <DialogContent className="max-h-[90vh] max-w-[calc(100vw-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{isNew ? `New ${kindLabel(kind).toLowerCase()} field` : `Edit ${property.label}`}</DialogTitle>
          <DialogDescription>
            {isNew
              ? "Its type, and the key it's stored under, can't change once it's added."
              : "The type and key can't change: records already hold values under them."}
          </DialogDescription>
        </DialogHeader>

        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            void submit()
          }}
        >
          <div className="space-y-2">
            <Label htmlFor="crm-field-label">Name</Label>
            <Input
              id="crm-field-label"
              value={label}
              maxLength={MAX_LABEL}
              autoFocus
              placeholder="e.g. Preferred language"
              onChange={(e) => setLabel(e.target.value)}
              className={cn(showErrors && !label.trim() && "border-destructive")}
            />
          </div>

          <div className="space-y-2">
            <Label>Type</Label>
            {isNew ? (
              <Select value={type} onValueChange={(v) => pickType(v as CustomFieldType)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {FIELD_TYPES.map((t) => (
                    <SelectItem key={t.value} value={t.value}>
                      {t.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : (
              <p className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/40 px-3 py-2 text-sm">
                <info.icon className="h-4 w-4 text-muted-foreground" />
                <span>{info.label}</span>
                <code className="font-mono text-xs text-muted-foreground">props.{property.key}</code>
              </p>
            )}
          </div>

          {isSelect && (
            <div className="space-y-2">
              <Label>Choices</Label>
              <ol className="space-y-2">
                {choices.map((c, index) => (
                  <li key={c.key} className="flex items-center gap-1">
                    <Input
                      value={c.label}
                      autoFocus={focusKey === c.key}
                      placeholder={`Choice ${index + 1}`}
                      aria-label={`Choice ${index + 1}`}
                      className="h-9 min-w-0 flex-1"
                      onChange={(e) => setChoices((list) => list.map((x) => (x.key === c.key ? { ...x, label: e.target.value } : x)))}
                      onKeyDown={(e) => {
                        // Enter adds the next choice instead of submitting, so a
                        // list can be typed straight through.
                        if (e.key === "Enter") {
                          e.preventDefault()
                          addChoice(index)
                        }
                      }}
                    />
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      className="h-8 w-8 shrink-0"
                      disabled={index === 0}
                      onClick={() => setChoices((list) => moveItem(list, index, index - 1))}
                      aria-label={`Move choice ${index + 1} up`}
                    >
                      <ArrowUp className="h-4 w-4" />
                    </Button>
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      className="h-8 w-8 shrink-0"
                      disabled={index === choices.length - 1}
                      onClick={() => setChoices((list) => moveItem(list, index, index + 1))}
                      aria-label={`Move choice ${index + 1} down`}
                    >
                      <ArrowDown className="h-4 w-4" />
                    </Button>
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      className="h-8 w-8 shrink-0 text-muted-foreground hover:text-destructive"
                      onClick={() => setChoices((list) => list.filter((x) => x.key !== c.key))}
                      aria-label={`Remove choice ${index + 1}`}
                    >
                      <X className="h-4 w-4" />
                    </Button>
                  </li>
                ))}
              </ol>
              <Button type="button" size="sm" variant="outline" onClick={() => addChoice()}>
                <Plus className="mr-1.5 h-4 w-4" />
                Add choice
              </Button>
              {removedChoices.length > 0 && (
                <p className="text-xs text-amber-700 dark:text-amber-300">
                  Records that already have {removedChoices.map((o) => `"${o.label}"`).join(", ")} keep that value until someone changes it.
                </p>
              )}
            </div>
          )}

          {showErrors && <ValidationList problems={problems} />}

          <DialogFooter className="gap-2 sm:gap-2">
            <Button type="button" variant="outline" onClick={onClose} disabled={pending}>
              Cancel
            </Button>
            <Button type="submit" disabled={pending}>
              {pending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
              {isNew ? "Add field" : "Save field"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
