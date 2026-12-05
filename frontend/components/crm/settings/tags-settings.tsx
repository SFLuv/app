"use client"

import { useState } from "react"
import { Loader2, Pencil, Plus, Search, Tag, Trash2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { CrmEmpty } from "@/components/crm/crm-shell"
import { TAG_COLOR_NAMES, TagChip } from "@/components/crm/parts"
import { toast } from "@/hooks/use-toast"
import { useCrmMeta, useCrmWrite, type CrmTag } from "@/lib/crm/api"
import { cn } from "@/lib/utils"
import {
  ConfirmDialog,
  ReadOnlyNote,
  SettingsError,
  SettingsLoading,
  ValidationList,
  toastFailure,
  useSettingsEditable,
} from "@/components/crm/settings/shared"

const MAX_NAME = 40

type TagBody = { name: string; color: string }

function usesText(uses: number) {
  if (uses === 0) return "Not on any record you can see"
  return uses === 1 ? "On 1 record you can see" : `On ${uses.toLocaleString()} records you can see`
}

/** Problems with a tag name; `selfId` is the tag being renamed, if any. */
function nameProblems(name: string, tags: CrmTag[], selfId?: number) {
  const trimmed = name.trim()
  if (!trimmed) return ["Give the tag a name."]
  if (trimmed.length > MAX_NAME) return [`A tag name can be at most ${MAX_NAME} characters.`]
  // Adding a name that exists would quietly recolor the existing tag, so it's
  // caught here rather than left to the server.
  const clash = tags.find((t) => t.id !== selfId && t.name.toLowerCase() === trimmed.toLowerCase())
  if (clash) return [`There's already a tag called "${clash.name}".`]
  return []
}

export function TagsSettings() {
  const meta = useCrmMeta()
  const editable = useSettingsEditable()
  const [filter, setFilter] = useState("")
  const [editing, setEditing] = useState<number | null>(null)
  const [deleting, setDeleting] = useState<CrmTag | null>(null)

  const del = useCrmWrite((crm, id: number) => crm.del(`/crm/tags/${id}`))

  if (meta.isPending) return <SettingsLoading />
  if (meta.isError) return <SettingsError error={meta.error} onRetry={() => void meta.refetch()} />

  const tags = meta.data.tags
  const q = filter.trim().toLowerCase()
  const shown = q ? tags.filter((t) => t.name.toLowerCase().includes(q)) : tags

  const confirmDelete = async () => {
    if (!deleting) return
    try {
      await del.mutateAsync(deleting.id)
      toast({ title: `Deleted ${deleting.name}` })
      setDeleting(null)
    } catch (err) {
      toastFailure("Couldn't delete the tag", err)
    }
  }

  return (
    <div className="space-y-4">
      {editable ? <AddTag tags={tags} /> : <ReadOnlyNote />}

      {tags.length === 0 ? (
        <CrmEmpty
          icon={Tag}
          title="No tags yet"
          body={editable ? "Add one above, or type a new tag on any record." : "Tags added on records will show here."}
        />
      ) : (
        <>
          {tags.length > 8 && (
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={filter}
                onChange={(e) => {
                  // An edit row the filter hides would leave every other row locked.
                  setEditing(null)
                  setFilter(e.target.value)
                }}
                placeholder={`Filter ${tags.length} tags`}
                aria-label="Filter tags"
                className="pl-9"
              />
            </div>
          )}
          {shown.length === 0 ? (
            <p className="text-sm text-muted-foreground">No tags match &ldquo;{filter.trim()}&rdquo;.</p>
          ) : (
            <div className="divide-y overflow-hidden rounded-lg border">
              {shown.map((t) =>
                editing === t.id ? (
                  <EditTag key={t.id} tag={t} tags={tags} onClose={() => setEditing(null)} />
                ) : (
                  <div key={t.id} className="flex items-center gap-3 px-3 py-2.5 sm:px-4">
                    <div className="min-w-0 flex-1">
                      <TagChip name={t.name} color={t.color} />
                      <p className="mt-1 text-xs text-muted-foreground">{usesText(t.uses)}</p>
                    </div>
                    {editable && (
                      <div className="flex shrink-0 items-center">
                        <Button
                          size="icon"
                          variant="ghost"
                          className="h-8 w-8"
                          onClick={() => setEditing(t.id)}
                          disabled={editing !== null}
                          aria-label={`Edit ${t.name}`}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="h-8 w-8 text-muted-foreground hover:text-destructive"
                          onClick={() => setDeleting(t)}
                          disabled={editing !== null}
                          aria-label={`Delete ${t.name}`}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </div>
                    )}
                  </div>
                ),
              )}
            </div>
          )}
        </>
      )}

      {deleting && (
        <ConfirmDialog
          open
          onOpenChange={(open) => !open && setDeleting(null)}
          title={`Delete the tag ${deleting.name}?`}
          body={
            <p>
              {deleting.uses === 0
                ? "It's removed from every record that has it, including ones you can't see."
                : `It's removed from every record that has it, not only the ${deleting.uses === 1 ? "one" : deleting.uses.toLocaleString()} you can see.`}{" "}
              This can&apos;t be undone.
            </p>
          }
          confirmLabel="Delete tag"
          pending={del.isPending}
          onConfirm={() => void confirmDelete()}
        />
      )}
    </div>
  )
}

function ColorPicker({ value, onChange, label }: { value: string; onChange: (color: string) => void; label: string }) {
  return (
    <div role="radiogroup" aria-label={label} className="flex flex-wrap gap-1.5">
      {TAG_COLOR_NAMES.map((c) => {
        const selected = value === c
        return (
          <button
            key={c}
            type="button"
            role="radio"
            aria-checked={selected}
            onClick={() => onChange(c)}
            className={cn(
              "rounded-full ring-offset-2 ring-offset-background transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              selected ? "ring-2 ring-primary" : "opacity-70 hover:opacity-100",
            )}
          >
            <TagChip name={c.charAt(0).toUpperCase() + c.slice(1)} color={c} />
          </button>
        )
      })}
    </div>
  )
}

function AddTag({ tags }: { tags: CrmTag[] }) {
  const [name, setName] = useState("")
  const [color, setColor] = useState("gray")
  const [showErrors, setShowErrors] = useState(false)
  const add = useCrmWrite((crm, body: TagBody) => crm.post<{ id: number }>("/crm/tags", body))
  const problems = nameProblems(name, tags)

  const submit = async () => {
    if (problems.length > 0) {
      setShowErrors(true)
      return
    }
    try {
      await add.mutateAsync({ name: name.trim(), color })
      toast({ title: `Added ${name.trim()}` })
      setName("")
      setColor("gray")
      setShowErrors(false)
    } catch (err) {
      toastFailure("Couldn't add the tag", err)
    }
  }

  return (
    <form
      className="space-y-3 rounded-lg border p-4"
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
        <div className="min-w-0 flex-1 space-y-2">
          <Label htmlFor="crm-new-tag">New tag</Label>
          <Input
            id="crm-new-tag"
            value={name}
            maxLength={MAX_NAME}
            placeholder="e.g. Volunteer"
            onChange={(e) => setName(e.target.value)}
            className={cn(showErrors && problems.length > 0 && "border-destructive")}
          />
        </div>
        <Button type="submit" disabled={add.isPending}>
          {add.isPending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Plus className="mr-1.5 h-4 w-4" />}
          Add tag
        </Button>
      </div>
      <ColorPicker value={color} onChange={setColor} label="New tag color" />
      {showErrors && <ValidationList problems={problems} />}
    </form>
  )
}

function EditTag({ tag, tags, onClose }: { tag: CrmTag; tags: CrmTag[]; onClose: () => void }) {
  const [name, setName] = useState(tag.name)
  const [color, setColor] = useState(TAG_COLOR_NAMES.includes(tag.color) ? tag.color : "gray")
  const [showErrors, setShowErrors] = useState(false)
  const save = useCrmWrite((crm, body: TagBody) => crm.put(`/crm/tags/${tag.id}`, body))
  const problems = nameProblems(name, tags, tag.id)
  const renamed = name.trim() !== tag.name

  const submit = async () => {
    if (problems.length > 0) {
      setShowErrors(true)
      return
    }
    try {
      await save.mutateAsync({ name: name.trim(), color })
      toast({ title: "Tag saved" })
      onClose()
    } catch (err) {
      toastFailure("Couldn't save the tag", err)
    }
  }

  return (
    <form
      className="space-y-3 bg-muted/30 p-3 sm:p-4"
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <div className="flex flex-wrap items-center gap-2">
        <Input
          value={name}
          maxLength={MAX_NAME}
          autoFocus
          aria-label="Tag name"
          onChange={(e) => setName(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") onClose()
          }}
          className={cn("h-9 min-w-0 flex-1 basis-48", showErrors && problems.length > 0 && "border-destructive")}
        />
        <TagChip name={name.trim() || tag.name} color={color} />
      </div>
      <ColorPicker value={color} onChange={setColor} label={`Color for ${tag.name}`} />
      {renamed && !problems.length && (
        <p className="text-xs text-muted-foreground">Renaming changes it on every record that has it, including ones you can&apos;t see.</p>
      )}
      {showErrors && <ValidationList problems={problems} />}
      <div className="flex justify-end gap-2">
        <Button type="button" size="sm" variant="outline" onClick={onClose} disabled={save.isPending}>
          Cancel
        </Button>
        <Button type="submit" size="sm" disabled={save.isPending}>
          {save.isPending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
          Save
        </Button>
      </div>
    </form>
  )
}
