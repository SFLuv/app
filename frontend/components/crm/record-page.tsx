"use client"

import { useEffect, useMemo, useState, type ReactNode } from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import {
  ArrowLeft,
  Check,
  Combine,
  EllipsisVertical,
  Globe,
  Link as LinkIcon,
  Loader2,
  Lock,
  Plus,
  Share2,
  Star,
  Trash2,
  Users,
  X,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useToast } from "@/hooks/use-toast"
import { CrmEmpty, useCrmCan } from "@/components/crm/crm-shell"
import { CreateRecordDialog } from "@/components/crm/create-record-dialog"
import {
  crmErrorMessage,
  FieldDisplay,
  FieldEditor,
  KindIcon,
  LevelBadge,
  PersonChip,
  RecordLink,
  SharedBadge,
  StageBadge,
} from "@/components/crm/parts"
import { RecordPicker } from "@/components/crm/record-picker"
import { ShareDialog } from "@/components/crm/share-dialog"
import { Timeline } from "@/components/crm/timeline"
import { meetingContacts, type MeetingRecord } from "@/components/crm/meeting-dialog"
import {
  EmailsSection,
  MeetingsSection,
  NotesSection,
  OverviewSection,
  RecordAddDialogs,
  RecordAddMenu,
  TasksSection,
  type AddKind,
  type SectionProps,
  type SectionTab,
} from "@/components/crm/record-sections"
import { SaveToGoogleItem } from "@/components/crm/google-contact"
import { RecordMailActions } from "@/components/crm/mail-compose"
import { SfluvLinksPanel } from "@/components/crm/sfluv-links"
import { EmailGroupsPanel } from "@/components/crm/email-groups-panel"
import { MergeDialog } from "@/components/crm/merge-dialog"
import {
  CRM_KINDS,
  fieldValue,
  formatDateTime,
  formatMoney,
  kindLabel,
  kindSegment,
  useCrmMeta,
  useCrmRecord,
  useCrmRecordSummary,
  useCrmWrite,
  type CrmField,
  type CrmKind,
  type CrmMeta,
  type CrmRecord,
  type CrmRecordDetail,
  type CrmRecordRef,
} from "@/lib/crm/api"
import { cn } from "@/lib/utils"

function PropertyRow({
  field,
  record,
  meta,
  canEdit,
  onSave,
}: {
  field: CrmField
  record: CrmRecord
  meta?: CrmMeta
  canEdit: boolean
  onSave: (key: string, value: unknown) => Promise<boolean>
}) {
  const [editing, setEditing] = useState(false)
  const [saving, setSaving] = useState(false)
  const value = fieldValue(record, field)
  const commit = async (next: unknown) => {
    setSaving(true)
    const ok = await onSave(field.key, next)
    setSaving(false)
    // Choices and dates close at once; text closes on blur, which commits.
    if (ok && !["tags"].includes(field.type)) setEditing(false)
  }
  return (
    <div className="group space-y-1 py-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-muted-foreground">{field.label}</span>
        {saving && <Loader2 className="h-3 w-3 animate-spin text-muted-foreground" />}
        {editing && field.type === "tags" && (
          <Button type="button" variant="link" size="sm" className="h-auto p-0 text-xs" onClick={() => setEditing(false)}>
            Done
          </Button>
        )}
      </div>
      {editing ? (
        <div
          onKeyDown={(e) => {
            if (e.key === "Escape") setEditing(false)
          }}
        >
          <FieldEditor field={field} value={value} meta={meta} record={record} onCommit={(next) => void commit(next)} autoFocus />
        </div>
      ) : (
        <button
          type="button"
          disabled={!canEdit}
          onClick={() => setEditing(true)}
          className={cn(
            "block w-full min-w-0 rounded-md text-left text-sm [overflow-wrap:anywhere]",
            canEdit && "-mx-1.5 px-1.5 py-0.5 hover:bg-muted/60",
            !canEdit && "cursor-default",
          )}
        >
          <FieldDisplay field={field} value={value} record={record} meta={meta} />
        </button>
      )}
    </div>
  )
}

function PropertiesPanel({ record, meta, onSave }: { record: CrmRecordDetail; meta?: CrmMeta; onSave: (key: string, value: unknown) => Promise<boolean> }) {
  const fields = (meta?.fields[record.kind] ?? []).filter((f) => f.type !== "datetime" && f.key !== "stage_id")
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg">About</CardTitle>
      </CardHeader>
      <CardContent>
        <div className="divide-y">
          {fields.map((f) => (
            <PropertyRow
              key={f.key}
              field={f}
              record={record}
              meta={meta}
              canEdit={f.editable && (f.type === "owner" ? record.level >= 4 : record.level >= 3)}
              onSave={onSave}
            />
          ))}
        </div>
        <div className="mt-2 space-y-0.5 border-t pt-3 text-xs text-muted-foreground">
          <p>Created {formatDateTime(record.created_at)}</p>
          <p>Updated {formatDateTime(record.updated_at)}</p>
          {record.kind === "deal" && Boolean(record.stage_entered_at) && <p>In this stage since {formatDateTime(record.stage_entered_at)}</p>}
        </div>
      </CardContent>
    </Card>
  )
}

function StageBar({ record, meta }: { record: CrmRecordDetail; meta?: CrmMeta }) {
  const { toast } = useToast()
  const pipeline = meta?.pipelines.find((p) => p.id === record.pipeline_id)
  const move = useCrmWrite((crm, stageId: number) => crm.post(`/crm/records/deal/${record.id}/stage`, { stage_id: stageId }))
  if (!pipeline) return null
  const current = pipeline.stages.findIndex((s) => s.id === record.stage_id)
  const canMove = record.level >= 3
  return (
    <div className="overflow-x-auto">
      <div className="flex min-w-max gap-2">
        {pipeline.stages.map((s, i) => {
          const active = s.id === record.stage_id
          const passed = i < current && s.outcome === "open"
          return (
            <Button
              key={s.id}
              type="button"
              size="sm"
              variant={active ? (s.outcome === "lost" ? "destructive" : "default") : "outline"}
              aria-current={active ? "step" : undefined}
              disabled={!canMove || active || move.isPending}
              onClick={() =>
                void move.mutateAsync(s.id).catch((err) => toast({ title: "Couldn't move the deal", description: crmErrorMessage(err), variant: "destructive" }))
              }
              className={cn(
                // The bar is read as well as used, so a stage that can't be
                // clicked (the current one, or all of them without edit) stays
                // at full strength.
                "h-8 gap-1 px-3 text-xs disabled:opacity-100",
                active && s.outcome === "won" && "bg-green-600 text-white",
                !active && passed && "border-primary/40 bg-primary/10 text-primary",
                !active && !passed && "text-muted-foreground",
              )}
            >
              {passed && <Check className="h-3 w-3" />}
              {s.name}
            </Button>
          )
        })}
      </div>
    </div>
  )
}

function linkedSubtitle(r: CrmRecord) {
  if (r.kind === "contact") return (r.emails as string[] | undefined)?.[0] ?? (r.job_title as string)
  if (r.kind === "company") return r.domain as string
  return [r.stage_name, formatMoney(r.amount_cents as number | undefined, (r.currency as string) || "USD")].filter(Boolean).join(" · ")
}

function LinkedPanel({ record, otherKind }: { record: CrmRecordDetail; otherKind: CrmKind }) {
  const can = useCrmCan()
  const { toast } = useToast()
  const [creating, setCreating] = useState(false)
  const linked = record.linked?.[otherKind] ?? { items: [], hidden: 0 }
  const canEdit = record.level >= 3
  const link = useCrmWrite((crm, other: CrmRecordRef) =>
    crm.post(`/crm/records/${record.kind}/${record.id}/links`, { kind: other.kind, id: other.id }),
  )
  const unlink = useCrmWrite((crm, other: CrmRecordRef) =>
    crm.post(`/crm/records/${record.kind}/${record.id}/links/remove`, { kind: other.kind, id: other.id }),
  )
  const primary = useCrmWrite((crm, companyId: number) => crm.post(`/crm/records/contact/${record.id}/primary-company`, { kind: "company", id: companyId }))
  const fail = (err: unknown) => toast({ title: "That didn't work", description: crmErrorMessage(err), variant: "destructive" })

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0">
        <CardTitle className="flex min-w-0 items-center gap-2 text-lg">
          <KindIcon kind={otherKind} className="shrink-0 text-muted-foreground" />
          <span className="truncate">{kindLabel(otherKind, true)}</span>
          <span className="shrink-0 text-sm font-normal text-muted-foreground">{linked.items.length + linked.hidden}</span>
        </CardTitle>
        {canEdit && (
          <div className="flex shrink-0 items-center gap-0.5">
            <RecordPicker
              kinds={[otherKind]}
              exclude={linked.items.map((i) => ({ kind: otherKind, id: i.id }))}
              align="end"
              onPick={(r) => void link.mutateAsync(r).catch(fail)}
              trigger={
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  aria-label={`Link a ${kindLabel(otherKind).toLowerCase()}`}
                  title={`Link a ${kindLabel(otherKind).toLowerCase()}`}
                >
                  <LinkIcon className="h-3.5 w-3.5" />
                </Button>
              }
            />
            {can.edit && (
              <Button
                variant="ghost"
                size="icon"
                className="h-7 w-7"
                aria-label={`New ${kindLabel(otherKind).toLowerCase()}`}
                title={`New ${kindLabel(otherKind).toLowerCase()}`}
                onClick={() => setCreating(true)}
              >
                <Plus className="h-3.5 w-3.5" />
              </Button>
            )}
          </div>
        )}
      </CardHeader>
      <CardContent className="space-y-3">
        {linked.items.length === 0 && linked.hidden === 0 ? (
          <p className="text-sm text-muted-foreground">None linked.</p>
        ) : (
          <ul className="space-y-2">
            {linked.items.map((item) => (
              <li key={item.id} className="group flex items-start justify-between gap-2">
                <span className="min-w-0 flex-1">
                  <RecordLink record={{ kind: otherKind, id: item.id, title: item.title }} className="max-w-full text-sm" />
                  {linkedSubtitle(item) ? <span className="block truncate pl-5 text-xs text-muted-foreground">{linkedSubtitle(item)}</span> : null}
                </span>
                <span className="flex shrink-0 items-center gap-0.5">
                  {record.kind === "contact" && otherKind === "company" && canEdit && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      title={record.company?.id === item.id ? "Primary organization" : "Make primary"}
                      aria-label="Make primary organization"
                      onClick={() => void primary.mutateAsync(item.id).catch(fail)}
                      className={cn(
                        "h-7 w-7",
                        record.company?.id === item.id
                          ? "text-amber-500"
                          : "text-muted-foreground opacity-0 hover:text-amber-500 focus-visible:opacity-100 group-hover:opacity-100",
                      )}
                    >
                      <Star className="h-3.5 w-3.5" fill={record.company?.id === item.id ? "currentColor" : "none"} />
                    </Button>
                  )}
                  {canEdit && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={`Unlink ${item.title}`}
                      onClick={() => void unlink.mutateAsync({ kind: otherKind, id: item.id, title: item.title }).catch(fail)}
                      className="h-7 w-7 text-muted-foreground opacity-0 hover:text-red-600 focus-visible:opacity-100 group-hover:opacity-100"
                    >
                      <X className="h-3.5 w-3.5" />
                    </Button>
                  )}
                </span>
              </li>
            ))}
          </ul>
        )}
        {linked.hidden > 0 && (
          <p className="flex items-center gap-1 text-xs text-muted-foreground">
            <Lock className="h-3 w-3" /> {linked.hidden} more linked that you don&apos;t have access to
          </p>
        )}
      </CardContent>
      <CreateRecordDialog
        kind={otherKind}
        open={creating}
        onOpenChange={setCreating}
        links={[{ kind: record.kind, id: record.id, title: record.title }]}
        onCreated={() => undefined}
      />
    </Card>
  )
}

function SharingSummary({ record, onOpen }: { record: CrmRecordDetail; onOpen: () => void }) {
  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0">
        <CardTitle className="flex min-w-0 items-center gap-2 text-lg">
          <Share2 className="h-4 w-4 shrink-0 text-muted-foreground" />
          <span className="truncate">Who can see this</span>
        </CardTitle>
        <Button variant="ghost" size="sm" className="h-7 px-2" onClick={onOpen}>
          {record.level >= 4 ? "Manage" : "View"}
        </Button>
      </CardHeader>
      <CardContent>
        <ul className="space-y-2 text-sm">
          <li className="flex items-center justify-between gap-2">
            {record.owner ? <PersonChip name={record.owner.name} /> : <span className="text-muted-foreground">No owner</span>}
            <span className="text-xs text-muted-foreground">Owner</span>
          </li>
          {record.shares.map((s) => (
            <li key={s.id} className="flex items-center justify-between gap-2">
              {s.subject_kind === "everyone" ? (
                <span className="flex items-center gap-1.5">
                  <Globe className="h-4 w-4 text-muted-foreground" /> Everyone in the CRM
                </span>
              ) : s.subject_kind === "team" ? (
                <span className="flex items-center gap-1.5">
                  <Users className="h-4 w-4 text-muted-foreground" /> {s.team?.name}
                </span>
              ) : (
                <PersonChip name={s.user?.name ?? ""} />
              )}
              <span className="text-xs capitalize text-muted-foreground">{s.level}</span>
            </li>
          ))}
          {record.shares.length === 0 && <li className="text-sm text-muted-foreground">Only the owner{record.level >= 4 ? " (you)" : ""}.</li>}
        </ul>
      </CardContent>
    </Card>
  )
}

/** One record's page. */
export function RecordPage({ kind, id }: { kind: CrmKind; id: number }) {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const query = useCrmRecord(kind, id)
  const router = useRouter()
  const { toast } = useToast()
  const [sharing, setSharing] = useState(false)
  const [merging, setMerging] = useState(false)
  const [tab, setTab] = useState<SectionTab | "details">("overview")
  const [adding, setAdding] = useState<AddKind | null>(null)
  const summary = useCrmRecordSummary(kind, id)
  const save = useCrmWrite((crm, values: Record<string, unknown>) => crm.patch(`/crm/records/${kind}/${id}`, values))
  const remove = useCrmWrite((crm) => crm.del(`/crm/records/${kind}/${id}`))

  // Details is only a tab on a narrow screen; widened, its columns are beside the sections.
  useEffect(() => {
    if (tab !== "details") return
    const wide = window.matchMedia("(min-width: 1024px)")
    const back = () => wide.matches && setTab("overview")
    back()
    wide.addEventListener("change", back)
    return () => wide.removeEventListener("change", back)
  }, [tab])

  const record = query.data
  const related = useMemo<CrmRecordRef[]>(() => {
    if (!record?.linked) return []
    return CRM_KINDS.filter((k) => k !== kind).flatMap((k) =>
      (record.linked[k]?.items ?? []).map((r) => ({ kind: k, id: r.id, title: r.title })),
    )
  }, [record, kind])

  if (query.isPending) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-28 w-full rounded-xl" />
        <div className="grid gap-6 lg:grid-cols-[280px_minmax(0,1fr)_300px]">
          <Skeleton className="h-96 rounded-xl" />
          <Skeleton className="h-96 rounded-xl" />
          <Skeleton className="h-64 rounded-xl" />
        </div>
      </div>
    )
  }
  if (query.isError || !record) {
    return (
      <CrmEmpty
        icon={Lock}
        title={`This ${kindLabel(kind).toLowerCase()} isn't available`}
        body={`It may have been deleted, or it hasn't been shared with you. ${crmErrorMessage(query.error)}`}
        action={
          <Button variant="outline" asChild>
            <Link href={`/crm/${kindSegment(kind)}`}>Back to {kindLabel(kind, true).toLowerCase()}</Link>
          </Button>
        }
      />
    )
  }

  const onSave = async (key: string, value: unknown) => {
    try {
      const res = (await save.mutateAsync({ [key]: value })) as { level?: number } | null
      if (key === "owner_id" && res && res.level === 0) {
        toast({ title: "Given away", description: "It's theirs now, and no longer shared with you." })
        router.push(`/crm/${kindSegment(kind)}`)
      }
      return true
    } catch (err) {
      toast({ title: "Couldn't save", description: crmErrorMessage(err), variant: "destructive" })
      return false
    }
  }

  const subtitle =
    kind === "contact"
      ? [record.job_title, record.company?.title].filter(Boolean).join(" at ")
      : kind === "company"
        ? (record.domain as string)
        : formatMoney(record.amount_cents as number | undefined, (record.currency as string) || "USD")
  const mine = record.owner_id === meta?.me.id

  const about = (
    <div className="space-y-6">
      <PropertiesPanel record={record} meta={meta} onSave={onSave} />
    </div>
  )
  const relatedPanel = (
    <div className="space-y-6">
      {CRM_KINDS.filter((k) => k !== kind).map((k) => (
        <LinkedPanel key={k} record={record} otherKind={k} />
      ))}
      <SfluvLinksPanel kind={kind} id={id} level={record.level} />
      {kind === "contact" && <EmailGroupsPanel contactId={id} />}
      <SharingSummary record={record} onOpen={() => setSharing(true)} />
    </div>
  )

  const meetingRecord: MeetingRecord = {
    kind,
    id,
    title: record.title,
    level: record.level,
    contacts: meetingContacts(record),
  }
  const sectionProps: SectionProps = { record, meetingRecord, onAdd: setAdding, onTab: setTab }
  const counts = summary.data
  const sectionTabs: { value: SectionTab; label: string; count?: number }[] = [
    { value: "overview", label: "Overview" },
    { value: "emails", label: "Emails", count: counts?.emails },
    { value: "meetings", label: "Meetings", count: counts?.meetings },
    { value: "tasks", label: "Tasks", count: counts?.open_tasks },
    { value: "notes", label: "Notes", count: counts?.notes },
    { value: "timeline", label: "Timeline" },
  ]
  const sectionBody = (value: SectionTab): ReactNode => {
    switch (value) {
      case "overview":
        return <OverviewSection {...sectionProps} />
      case "emails":
        return <EmailsSection {...sectionProps} />
      case "meetings":
        return <MeetingsSection {...sectionProps} />
      case "tasks":
        return <TasksSection {...sectionProps} />
      case "notes":
        return <NotesSection {...sectionProps} />
      case "timeline":
        return <Timeline kind={kind} id={id} meetingRecord={meetingRecord} />
    }
  }
  // The section tabs; on a narrow screen a Details tab holds what the side columns would.
  const activity = (
    <Tabs value={tab} onValueChange={(v) => setTab(v as SectionTab | "details")} className="min-w-0 space-y-4">
      <div className="-mx-1 overflow-x-auto px-1 pb-0.5">
        <TabsList className="w-max min-w-full justify-start">
          {sectionTabs.map((t) => (
            <TabsTrigger key={t.value} value={t.value} className="gap-1.5 px-2.5">
              {t.label}
              {t.count ? <span className="rounded-full bg-muted-foreground/15 px-1.5 text-[11px] font-medium tabular-nums">{t.count}</span> : null}
            </TabsTrigger>
          ))}
          <TabsTrigger value="details" className="px-2.5 lg:hidden">
            Details
          </TabsTrigger>
        </TabsList>
      </div>
      {sectionTabs.map((t) => (
        <TabsContent key={t.value} value={t.value} className="mt-0">
          {tab === t.value ? sectionBody(t.value) : null}
        </TabsContent>
      ))}
      <TabsContent value="details" className="mt-0 space-y-6 lg:hidden">
        {tab === "details" && (
          <>
            {about}
            {relatedPanel}
          </>
        )}
      </TabsContent>
    </Tabs>
  )
  return (
    <div className="space-y-6">
      <Card>
        <CardHeader className="gap-4 sm:flex-row sm:items-start sm:justify-between">
          <div className="min-w-0 space-y-2">
            <Link
              href={`/crm/${kindSegment(kind)}`}
              className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground"
            >
              <ArrowLeft className="h-3 w-3" /> {kindLabel(kind, true)}
            </Link>
            <CardTitle role="heading" aria-level={2} className="flex items-center gap-2 text-3xl">
              <KindIcon kind={kind} className="h-7 w-7 shrink-0 text-muted-foreground" />
              <span className="truncate">{record.title}</span>
            </CardTitle>
            <CardDescription className="flex flex-wrap items-center gap-2">
              {subtitle ? <span>{subtitle}</span> : null}
              {kind === "deal" && <StageBadge name={record.stage_name} outcome={record.stage_outcome} />}
              {record.owner && !mine && <span>Owned by {record.owner.name}</span>}
              {!mine && <LevelBadge level={record.level} />}
              {mine && record.is_shared && <SharedBadge />}
            </CardDescription>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <RecordMailActions record={record} />
            <Button variant="outline" size="sm" onClick={() => setSharing(true)}>
              <Share2 className="mr-1.5 h-4 w-4" /> Share
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" className="h-9 w-9" aria-label="More options">
                  <EllipsisVertical className="h-4 w-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem
                  onSelect={() => {
                    void navigator.clipboard?.writeText(window.location.href)
                    toast({ title: "Link copied", description: "Only people it's shared with can open it." })
                  }}
                >
                  <LinkIcon /> Copy link
                </DropdownMenuItem>
                {kind === "contact" && <SaveToGoogleItem contactId={id} />}
                {can.delete && record.level >= 4 && (
                  <>
                    <DropdownMenuItem onSelect={() => setMerging(true)}>
                      <Combine /> Merge a duplicate…
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      destructive
                      onSelect={() => {
                        if (!window.confirm(`Delete ${record.title}? Everyone it's shared with loses it too.`)) return
                        void remove
                          .mutateAsync(undefined)
                          .then(() => {
                            toast({ title: `${kindLabel(kind)} deleted` })
                            router.push(`/crm/${kindSegment(kind)}`)
                          })
                          .catch((err) => toast({ title: "Couldn't delete", description: crmErrorMessage(err), variant: "destructive" }))
                      }}
                    >
                      <Trash2 /> Delete
                    </DropdownMenuItem>
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </CardHeader>
        {kind === "deal" && (
          <CardContent>
            <StageBar record={record} meta={meta} />
          </CardContent>
        )}
      </Card>

      <div className="grid gap-6 lg:grid-cols-[280px_minmax(0,1fr)_300px]">
        <div className="hidden lg:block">{about}</div>
        {activity}
        <div className="hidden lg:block">{relatedPanel}</div>
      </div>

      <RecordAddMenu record={record} onAdd={(k) => setAdding(k)} />
      <RecordAddDialogs adding={adding} onClose={() => setAdding(null)} record={record} meetingRecord={meetingRecord} related={related} />
      <ShareDialog open={sharing} onOpenChange={setSharing} record={record} />
      <MergeDialog open={merging} onOpenChange={setMerging} record={record} />
    </div>
  )
}
