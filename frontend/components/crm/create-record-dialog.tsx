"use client"

import { useEffect, useMemo, useState } from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import { useQuery } from "@tanstack/react-query"
import { AlertTriangle, ChevronDown, Link as LinkIcon, Loader2, X } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Label } from "@/components/ui/label"
import { useToast } from "@/hooks/use-toast"
import { crmErrorMessage, FieldEditor, KindIcon } from "@/components/crm/parts"
import { RecordPicker, useDebounced } from "@/components/crm/record-picker"
import { PersonFinder, PersonPhoto, type PersonOption } from "@/components/crm/people-field"
import { qs, useCrmApi, useCrmKey } from "@/lib/crm/client"
import {
  kindLabel,
  PERSON_SOURCE_LABEL,
  recordHref,
  useCrmMeta,
  useCrmWrite,
  type CrmField,
  type CrmKind,
  type CrmRecord,
  type CrmRecordRef,
} from "@/lib/crm/api"

/** The fields a new record starts with; the rest are behind "More fields". */
const PRIMARY: Record<CrmKind, string[]> = {
  contact: ["first_name", "last_name", "emails", "phones", "job_title"],
  company: ["name", "domain", "website", "phone", "industry"],
  deal: ["name", "amount_cents", "pipeline_id", "stage_id", "close_date"],
}

const LINKABLE: Record<CrmKind, CrmKind[]> = {
  contact: ["company", "deal"],
  company: ["contact", "deal"],
  deal: ["company", "contact"],
}

/**
 * A new contact, organization or deal, owned by whoever makes it. `links`
 * starts it linked to records already (creating a contact from an
 * organization's page links the two).
 */
export function CreateRecordDialog({
  kind,
  open,
  onOpenChange,
  links: initialLinks = [],
  onCreated,
}: {
  kind: CrmKind
  open: boolean
  onOpenChange: (open: boolean) => void
  links?: CrmRecordRef[]
  /** Called with the new record; without it, the page opens it. */
  onCreated?: (record: CrmRecord) => void
}) {
  const meta = useCrmMeta().data
  const router = useRouter()
  const { toast } = useToast()
  const crm = useCrmApi()
  const key = useCrmKey()
  const [values, setValues] = useState<Record<string, unknown>>({})
  const [links, setLinks] = useState<CrmRecordRef[]>(initialLinks)
  const [more, setMore] = useState(false)
  // Someone found by name or address, filled in from Google, the directory or the team.
  const [found, setFound] = useState<PersonOption | null>(null)

  useEffect(() => {
    if (!open) return
    const start: Record<string, unknown> = {}
    if (kind === "deal") {
      const pipeline = meta?.pipelines[0]
      if (pipeline) {
        start.pipeline_id = pipeline.id
        start.stage_id = pipeline.stages.find((s) => s.outcome === "open")?.id
      }
    }
    setValues(start)
    setLinks(initialLinks)
    setMore(false)
    setFound(null)
  }, [open, kind]) // eslint-disable-line react-hooks/exhaustive-deps

  const fields = useMemo(() => (meta?.fields[kind] ?? []).filter((f) => f.editable && f.key !== "owner_id"), [meta, kind])
  const primary = fields.filter((f) => PRIMARY[kind].includes(f.key) || f.required)
  const rest = fields.filter((f) => !primary.includes(f))

  // Look-alikes the person can already see, while they type.
  const dupParams = useDebounced(
    kind === "contact"
      ? { email: String(values.emails ?? "").split(",").map((s) => s.trim()).filter(Boolean), first_name: values.first_name, last_name: values.last_name }
      : kind === "company"
        ? { name: values.name, domain: values.domain }
        : { name: values.name },
    400,
  )
  const dupQuery = useMemo(() => {
    const p = dupParams as Record<string, unknown>
    return qs({
      email: (p.email as string[] | undefined) ?? undefined,
      first_name: p.first_name as string,
      last_name: p.last_name as string,
      name: p.name as string,
      domain: p.domain as string,
    })
  }, [dupParams])
  const duplicates = useQuery({
    queryKey: key("duplicates", kind, dupQuery),
    queryFn: () => crm.get<{ items: CrmRecord[] }>(`/crm/records/${kind}/duplicates${dupQuery}`),
    enabled: open && dupQuery.length > 1,
  })

  const create = useCrmWrite((api, body: { values: Record<string, unknown>; links: CrmRecordRef[] }) =>
    api.post<CrmRecord>(`/crm/records/${kind}`, body),
  )

  const set = (field: CrmField, next: unknown) => {
    const updated = { ...values, [field.key]: next }
    // A new pipeline starts at its first open stage.
    if (field.key === "pipeline_id") {
      const pipeline = meta?.pipelines.find((p) => p.id === next)
      updated.stage_id = pipeline?.stages.find((s) => s.outcome === "open")?.id
    }
    setValues(updated)
  }

  /** Fills the form from a person found by name or address. */
  const fillFrom = (o: PersonOption) => {
    setFound(o)
    if (o.person?.contact_id) return
    const p = o.person
    let first = p?.first_name ?? ""
    let last = p?.last_name ?? ""
    if (!first && !last && o.name) {
      const parts = o.name.trim().split(/\s+/)
      first = parts[0] ?? ""
      last = parts.slice(1).join(" ")
    }
    const next: Record<string, unknown> = { ...values, emails: o.email }
    if (first) next.first_name = first
    if (last) next.last_name = last
    if (p?.phones?.length) next.phones = p.phones.join(", ")
    if (p?.title) next.job_title = p.title
    setValues(next)
  }

  const submit = async () => {
    try {
      const record = await create.mutateAsync({ values, links })
      toast({ title: `${kindLabel(kind)} created` })
      onOpenChange(false)
      if (onCreated) onCreated(record)
      else router.push(recordHref(kind, record.id))
    } catch (err) {
      toast({ title: `Couldn't create the ${kindLabel(kind).toLowerCase()}`, description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const row = (field: CrmField) => (
    <div key={field.key} className="space-y-1.5">
      <Label className="text-xs text-muted-foreground">
        {field.label}
        {field.required ? " *" : ""}
      </Label>
      <FieldEditor
        field={field}
        value={values[field.key]}
        meta={meta}
        record={{ pipeline_id: values.pipeline_id } as unknown as CrmRecord}
        onCommit={(next) => set(field, next)}
        live
      />
    </div>
  )

  const pickedExclude = links.map((l) => ({ kind: l.kind, id: l.id }))
  const dupes = duplicates.data?.items ?? []

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <KindIcon kind={kind} /> New {kindLabel(kind).toLowerCase()}
          </DialogTitle>
          <DialogDescription>It&apos;s yours: nobody else sees it until you share it.</DialogDescription>
        </DialogHeader>

        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            void submit()
          }}
        >
          {kind === "contact" && (
            <div className="space-y-2">
              <PersonFinder onPick={fillFrom} autoFocus />
              {found?.person?.contact_id ? (
                <p className="flex flex-wrap items-center gap-1.5 rounded-lg bg-yellow-50 p-2.5 text-sm text-yellow-800 dark:bg-yellow-900/20 dark:text-yellow-300">
                  <AlertTriangle className="h-4 w-4 shrink-0" /> {found.name || found.email} is in the CRM already.
                  <Link href={recordHref("contact", found.person.contact_id)} className="font-medium underline" onClick={() => onOpenChange(false)}>
                    Open them
                  </Link>
                </p>
              ) : found ? (
                <p className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                  <PersonPhoto name={found.name || found.email} photo={found.photo} className="h-5 w-5" />
                  Filled in from {found.source === "typed" ? "the address" : PERSON_SOURCE_LABEL[found.source].toLowerCase()}
                  {found.person?.organization ? `; works at ${found.person.organization}, which you can link below` : ""}.
                </p>
              ) : null}
            </div>
          )}

          <div className="grid gap-4 sm:grid-cols-2">{primary.map(row)}</div>

          {rest.length > 0 && (
            <div>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-ml-3 gap-1 text-muted-foreground"
                aria-expanded={more}
                onClick={() => setMore(!more)}
              >
                <ChevronDown className={`h-4 w-4 transition-transform ${more ? "rotate-180" : ""}`} />
                {more ? "Fewer fields" : `More fields (${rest.length})`}
              </Button>
              {more && <div className="mt-3 grid gap-4 sm:grid-cols-2">{rest.map(row)}</div>}
            </div>
          )}

          <div className="space-y-2">
            <Label className="text-xs text-muted-foreground">Linked to</Label>
            <div className="flex flex-wrap items-center gap-2">
              {links.map((l) => (
                <Badge key={`${l.kind}:${l.id}`} variant="outline" className="gap-1.5 font-medium">
                  <KindIcon kind={l.kind} className="h-3.5 w-3.5 text-muted-foreground" />
                  {l.title}
                  <button type="button" aria-label={`Unlink ${l.title}`} className="rounded-full hover:opacity-70" onClick={() => setLinks(links.filter((x) => x !== l))}>
                    <X className="h-3 w-3" />
                  </button>
                </Badge>
              ))}
              <RecordPicker
                kinds={LINKABLE[kind]}
                exclude={pickedExclude}
                onPick={(r) => setLinks([...links, r])}
                trigger={
                  <Button type="button" variant="outline" size="icon" className="h-8 w-8" aria-label="Link a record" title="Link a record">
                    <LinkIcon className="h-3.5 w-3.5" />
                  </Button>
                }
              />
            </div>
          </div>

          {dupes.length > 0 && (
            <div className="space-y-1.5 rounded-lg bg-yellow-50 p-3 text-sm text-yellow-800 dark:bg-yellow-900/20 dark:text-yellow-300">
              <p className="flex items-center gap-2 font-medium">
                <AlertTriangle className="h-4 w-4 flex-shrink-0" /> This might already be in your CRM
              </p>
              <ul className="space-y-1 pl-6">
                {dupes.map((d) => (
                  <li key={d.id}>
                    <Link href={recordHref(kind, d.id)} className="text-primary hover:underline" onClick={() => onOpenChange(false)}>
                      {d.title}
                    </Link>
                    {d.owner && <span className="opacity-80"> · {d.owner.name}</span>}
                  </li>
                ))}
              </ul>
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Create {kindLabel(kind).toLowerCase()}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
