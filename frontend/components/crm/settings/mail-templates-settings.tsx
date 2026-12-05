"use client"

import { useRef, useState } from "react"
import { ChevronDown, FileText, Loader2, Lock, Pencil, Plus, Trash2, Users } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { CrmEmpty, useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { ConfirmDialog, SettingsError, SettingsLoading, ValidationList, toastFailure } from "@/components/crm/settings/shared"
import { toast } from "@/hooks/use-toast"
import { timeAgo, useCrmWrite } from "@/lib/crm/api"
import { MERGE_FIELDS, useCrmMailTemplates, type CrmMailTemplate } from "@/lib/crm/mail"
import { cn } from "@/lib/utils"

/**
 * Email templates: each person's own, and shared ones everyone can use.
 * Sharing (and changing a shared template) needs CRM settings access.
 */

const FIELD_HINTS: Record<string, string> = {
  "contact.first_name": "The contact's first name",
  "contact.last_name": "The contact's last name",
  "contact.full_name": "First and last name together",
  "contact.email": "The address it's sent to, or the contact's first",
  "organization.name": "The organization's name",
  "deal.name": "The deal's name",
  "deal.amount": "The deal's amount, with its currency",
  "me.name": "Your name",
  "me.email": "The address you send from",
}

const MAX_NAME = 120
const MAX_SUBJECT = 500
const MAX_BODY = 50_000

type TemplateBody = { name: string; subject: string; body: string; shared: boolean }

export function MailTemplatesSettings() {
  const can = useCrmCan()
  const templates = useCrmMailTemplates()
  const [editing, setEditing] = useState<CrmMailTemplate | "new" | null>(null)
  const [deleting, setDeleting] = useState<CrmMailTemplate | null>(null)
  const del = useCrmWrite((crm, id: number) => crm.del(`/crm/mail/templates/${id}`))

  if (templates.isPending) return <SettingsLoading rows={3} />
  if (templates.isError) return <SettingsError error={templates.error} onRetry={() => void templates.refetch()} />

  const list = templates.data ?? []
  const mine = list.filter((t) => t.mine)
  const others = list.filter((t) => !t.mine)
  // A shared template is everyone's, so only settings access changes it, even for its author.
  const canEdit = (t: CrmMailTemplate) => can.settings || (t.mine && !t.shared)
  const canDelete = (t: CrmMailTemplate) => t.mine || (t.shared && can.settings)

  const confirmDelete = async () => {
    if (!deleting) return
    try {
      await del.mutateAsync(deleting.id)
      toast({ title: `Deleted ${deleting.name}` })
      setDeleting(null)
    } catch (err) {
      toastFailure("Couldn't delete the template", err)
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-muted-foreground">
          Pick one while writing an email and its merge fields are filled in from the record you&apos;re writing from.
        </p>
        <Button onClick={() => setEditing("new")}>
          <Plus className="mr-1.5 h-4 w-4" /> New template
        </Button>
      </div>

      {list.length === 0 ? (
        <CrmEmpty icon={FileText} title="No templates yet" body="Templates you make show here. Ones shared with everyone show here too." />
      ) : (
        <>
          <TemplateGroup
            title="Yours"
            empty="You haven't made any templates."
            templates={mine}
            canEdit={canEdit}
            canDelete={canDelete}
            onEdit={setEditing}
            onDelete={setDeleting}
          />
          {others.length > 0 && (
            <TemplateGroup
              title="Shared with everyone"
              note={can.settings ? undefined : "Only people with CRM settings access can change shared templates."}
              templates={others}
              canEdit={canEdit}
              canDelete={canDelete}
              onEdit={setEditing}
              onDelete={setDeleting}
            />
          )}
        </>
      )}

      <MergeFieldReference />

      {editing && <TemplateDialog template={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}

      {deleting && (
        <ConfirmDialog
          open
          onOpenChange={(open) => !open && setDeleting(null)}
          title={`Delete ${deleting.name}?`}
          body={
            <p>
              {deleting.shared ? "It's shared, so it's gone for everyone. " : ""}Emails already sent with it aren&apos;t affected. This can&apos;t
              be undone.
            </p>
          }
          confirmLabel="Delete template"
          pending={del.isPending}
          onConfirm={() => void confirmDelete()}
        />
      )}
    </div>
  )
}

function TemplateGroup({
  title,
  note,
  empty,
  templates,
  canEdit,
  canDelete,
  onEdit,
  onDelete,
}: {
  title: string
  note?: string
  empty?: string
  templates: CrmMailTemplate[]
  canEdit: (t: CrmMailTemplate) => boolean
  canDelete: (t: CrmMailTemplate) => boolean
  onEdit: (t: CrmMailTemplate) => void
  onDelete: (t: CrmMailTemplate) => void
}) {
  return (
    <section className="space-y-2">
      <h3 className="text-sm font-medium">{title}</h3>
      {note && (
        <p className="flex items-center gap-2 text-xs text-muted-foreground">
          <Lock className="h-3.5 w-3.5 shrink-0" /> {note}
        </p>
      )}
      {templates.length === 0 ? (
        <p className="text-sm text-muted-foreground">{empty}</p>
      ) : (
        <div className="divide-y rounded-lg border">
          {templates.map((t) => (
            <TemplateRow key={t.id} template={t} editable={canEdit(t)} deletable={canDelete(t)} onEdit={() => onEdit(t)} onDelete={() => onDelete(t)} />
          ))}
        </div>
      )}
    </section>
  )
}

function TemplateRow({
  template: t,
  editable,
  deletable,
  onEdit,
  onDelete,
}: {
  template: CrmMailTemplate
  editable: boolean
  deletable: boolean
  onEdit: () => void
  onDelete: () => void
}) {
  const [open, setOpen] = useState(false)
  return (
    <div className="px-3 py-2.5 sm:px-4">
      <div className="flex items-start gap-2">
        <button type="button" className="min-w-0 flex-1 text-left" onClick={() => setOpen(!open)} aria-expanded={open}>
          <span className="flex flex-wrap items-center gap-2">
            <ChevronDown className={cn("h-4 w-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-180")} />
            <span className="truncate text-sm font-medium">{t.name}</span>
            {t.shared && (
              <Badge variant="secondary" className="gap-1">
                <Users className="h-3 w-3" /> Shared
              </Badge>
            )}
          </span>
          <span className="mt-0.5 block truncate pl-6 text-xs text-muted-foreground">
            {t.subject || "No subject"} · {!t.mine && t.owner ? `by ${t.owner.name} · ` : ""}updated {timeAgo(t.updated_at)}
          </span>
        </button>
        <div className="flex shrink-0 items-center">
          {editable && (
            <Button size="icon" variant="ghost" className="h-8 w-8" onClick={onEdit} aria-label={`Edit ${t.name}`}>
              <Pencil className="h-4 w-4" />
            </Button>
          )}
          {deletable && (
            <Button
              size="icon"
              variant="ghost"
              className="h-8 w-8 text-muted-foreground hover:text-destructive"
              onClick={onDelete}
              aria-label={`Delete ${t.name}`}
            >
              <Trash2 className="h-4 w-4" />
            </Button>
          )}
        </div>
      </div>
      {open && (
        <div className="mt-2 space-y-1 rounded-md border bg-muted/30 p-3 pl-6 text-sm">
          {t.subject && <p className="font-medium">{t.subject}</p>}
          <p className="whitespace-pre-wrap break-words text-muted-foreground">{t.body || "No text."}</p>
        </div>
      )}
    </div>
  )
}

function TemplateDialog({ template, onClose }: { template: CrmMailTemplate | null; onClose: () => void }) {
  const can = useCrmCan()
  const [form, setForm] = useState<TemplateBody>({
    name: template?.name ?? "",
    subject: template?.subject ?? "",
    body: template?.body ?? "",
    shared: template?.shared ?? false,
  })
  const [showErrors, setShowErrors] = useState(false)
  const [serverError, setServerError] = useState<string | null>(null)
  const subjectRef = useRef<HTMLInputElement>(null)
  const bodyRef = useRef<HTMLTextAreaElement>(null)
  const lastFocus = useRef<"subject" | "body">("body")

  const save = useCrmWrite((crm, body: TemplateBody) =>
    template ? crm.put<{ id: number }>(`/crm/mail/templates/${template.id}`, body) : crm.post<{ id: number }>("/crm/mail/templates", body),
  )

  const problems: string[] = []
  if (!form.name.trim()) problems.push("Give the template a name.")
  if (form.name.trim().length > MAX_NAME) problems.push(`A name can be at most ${MAX_NAME} characters.`)
  if (form.subject.length > MAX_SUBJECT) problems.push(`A subject can be at most ${MAX_SUBJECT} characters.`)
  if (form.body.length > MAX_BODY) problems.push("The text is too long.")

  const set = (patch: Partial<TemplateBody>) => {
    setServerError(null)
    setForm((f) => ({ ...f, ...patch }))
  }

  /** Puts {{field}} where the cursor was in the subject or the text. */
  const insert = (field: string) => {
    const token = `{{${field}}}`
    const target = lastFocus.current === "subject" ? subjectRef.current : bodyRef.current
    const key = lastFocus.current
    const current = form[key]
    const start = target?.selectionStart ?? current.length
    const end = target?.selectionEnd ?? current.length
    const next = current.slice(0, start) + token + current.slice(end)
    set(key === "subject" ? { subject: next } : { body: next })
    requestAnimationFrame(() => {
      target?.focus()
      target?.setSelectionRange(start + token.length, start + token.length)
    })
  }

  const submit = async () => {
    if (problems.length > 0) {
      setShowErrors(true)
      return
    }
    try {
      await save.mutateAsync({ ...form, name: form.name.trim(), shared: can.settings ? form.shared : (template?.shared ?? false) })
      toast({ title: template ? `Saved ${form.name.trim()}` : `Added ${form.name.trim()}` })
      onClose()
    } catch (err) {
      setServerError(crmErrorMessage(err))
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !save.isPending && onClose()}>
      <DialogContent className="max-h-[calc(100dvh-1rem)] max-w-[calc(100vw-1rem)] overflow-y-auto sm:max-w-xl">
        <DialogHeader className="text-left">
          <DialogTitle>{template ? "Edit template" : "New template"}</DialogTitle>
          <DialogDescription>Merge fields fill in from the record you write from. Add a fallback after a bar for when there&apos;s nothing to fill.</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="crm-template-name">Name</Label>
            <Input
              id="crm-template-name"
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
              placeholder="Follow-up after a meeting"
              maxLength={MAX_NAME + 20}
              autoFocus
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="crm-template-subject">Subject</Label>
            <Input
              id="crm-template-subject"
              ref={subjectRef}
              value={form.subject}
              onChange={(e) => set({ subject: e.target.value })}
              onFocus={() => (lastFocus.current = "subject")}
              placeholder="Good to meet you, {{contact.first_name | there}}"
            />
            <p className="text-xs text-muted-foreground">A reply keeps its own &ldquo;Re:&rdquo; subject; this is used for new emails.</p>
          </div>
          <div className="space-y-2">
            <Label htmlFor="crm-template-body">Text</Label>
            <Textarea
              id="crm-template-body"
              ref={bodyRef}
              value={form.body}
              onChange={(e) => set({ body: e.target.value })}
              onFocus={() => (lastFocus.current = "body")}
              rows={9}
              className="resize-y"
              placeholder={"Hi {{contact.first_name | there}},\n\n…\n\n{{me.name}}"}
            />
          </div>
          <div className="space-y-2">
            <p className="text-xs font-medium text-muted-foreground">Insert a merge field</p>
            <div className="flex flex-wrap gap-1">
              {MERGE_FIELDS.map((f) => (
                <Button
                  key={f}
                  type="button"
                  size="sm"
                  variant="outline"
                  title={FIELD_HINTS[f]}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => insert(f)}
                  className="h-7 px-2 font-mono text-xs font-normal"
                >
                  {f}
                </Button>
              ))}
            </div>
          </div>

          {can.settings ? (
            <div className="flex items-start justify-between gap-4 rounded-lg border p-3">
              <div className="min-w-0">
                <Label htmlFor="crm-template-shared">Share with everyone</Label>
                <p className="text-xs text-muted-foreground">Everyone who uses the CRM&apos;s mail can use it. Only people with settings access can change it.</p>
              </div>
              <Switch id="crm-template-shared" checked={form.shared} onCheckedChange={(shared) => set({ shared })} />
            </div>
          ) : (
            <p className="flex items-center gap-2 text-xs text-muted-foreground">
              <Lock className="h-3.5 w-3.5 shrink-0" /> Only you can use this template. Sharing one needs CRM settings access.
            </p>
          )}

          {showErrors && <ValidationList problems={problems} />}
          {serverError && <ValidationList problems={[serverError]} />}
        </div>

        <DialogFooter className="gap-2 sm:gap-2">
          <Button variant="outline" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button onClick={() => void submit()} disabled={save.isPending}>
            {save.isPending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : null}
            {template ? "Save" : "Add template"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function MergeFieldReference() {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg">Merge fields</CardTitle>
        <CardDescription>
          Write them in double braces. A fallback after a bar is used when there&apos;s nothing to fill:{" "}
          <code className="rounded bg-muted px-1 py-0.5 font-mono text-xs text-foreground">{"{{contact.first_name | there}}"}</code>.
          Without one, an empty field is left blank.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <dl className="grid gap-x-4 gap-y-1.5 text-sm sm:grid-cols-[auto_minmax(0,1fr)]">
          {MERGE_FIELDS.map((f) => (
            <div key={f} className="contents">
              <dt>
                <code className="font-mono text-xs">{`{{${f}}}`}</code>
              </dt>
              <dd className="text-muted-foreground">{FIELD_HINTS[f] ?? ""}</dd>
            </div>
          ))}
        </dl>
        <p className="text-xs text-muted-foreground">
          From an organization or a deal, the contact fields come from the linked contact the email is addressed to, or the only linked contact.
          From the inbox there&apos;s no record, so only your own fields fill in.
        </p>
      </CardContent>
    </Card>
  )
}
