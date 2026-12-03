"use client"

import { useEffect, useMemo, useState, type ReactNode } from "react"
import Link from "next/link"
import {
  ArrowRight,
  Building2,
  CalendarClock,
  CheckSquare,
  CircleAlert,
  Handshake,
  History,
  Kanban,
  Plus,
  RotateCw,
  Trophy,
  TriangleAlert,
  Users,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { CrmEmpty, CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import { OutcomeIcon } from "@/components/crm/deals-board"
import { Avatar, RecordLink, StageBadge, crmErrorMessage } from "@/components/crm/parts"
import { TaskRow, useTaskDone } from "@/components/crm/tasks-page"
import {
  CRM_LEVELS,
  formatAmounts,
  formatDate,
  formatMoney,
  timeAgo,
  useCrmDashboard,
  useCrmMeta,
  type CrmDashboard as CrmDashboardData,
  type CrmEvent,
  type CrmKind,
  type CrmRecordRef,
  type CrmStageTotal,
} from "@/lib/crm/api"
import { CrmError } from "@/lib/crm/client"
import { cn } from "@/lib/utils"

/**
 * The CRM's front page: headline counts, one pipeline's shape, what's
 * closing, the person's own tasks, and what changed lately — all from
 * records they can see.
 */
export function CrmDashboard() {
  const can = useCrmCan()
  const meta = useCrmMeta()
  const [pipelineId, setPipelineId] = useState<number | undefined>()
  const dashboard = useCrmDashboard(pipelineId)

  // Picking another pipeline refetches the whole dashboard; keep showing the
  // last one meanwhile instead of flashing every section back to a skeleton.
  const [last, setLast] = useState<CrmDashboardData>()
  useEffect(() => {
    if (dashboard.data) setLast(dashboard.data)
  }, [dashboard.data])
  const data = dashboard.data ?? (dashboard.isError ? undefined : last)
  const switching = !dashboard.data && !!last && dashboard.isFetching

  const { isDone, setDone } = useTaskDone(dashboard.dataUpdatedAt)

  return (
    <div className="space-y-6">
      {can.edit && (
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" asChild>
            <Link href="/crm/contacts?new=1">
              <Plus className="mr-1.5 h-4 w-4" /> New contact
            </Link>
          </Button>
          <Button variant="outline" size="sm" asChild>
            <Link href="/crm/organizations?new=1">
              <Plus className="mr-1.5 h-4 w-4" /> New organization
            </Link>
          </Button>
          <Button variant="outline" size="sm" asChild>
            <Link href="/crm/deals?new=1">
              <Plus className="mr-1.5 h-4 w-4" /> New deal
            </Link>
          </Button>
        </div>
      )}

      {!data ? (
        dashboard.isError ? (
          dashboard.error instanceof CrmError && dashboard.error.status === 403 ? (
            <CrmNoAccess what="the dashboard" />
          ) : (
            <CrmEmpty
              icon={TriangleAlert}
              title="The dashboard couldn't load"
              body={crmErrorMessage(dashboard.error)}
              action={
                <Button variant="outline" onClick={() => void dashboard.refetch()}>
                  <RotateCw className="mr-2 h-4 w-4" /> Try again
                </Button>
              }
            />
          )
        ) : (
          <DashboardSkeleton />
        )
      ) : (
        <>
          <StatTiles counts={data.counts} />

          <div className="grid gap-6 lg:grid-cols-3">
            <PipelineSummary
              className={cn("lg:col-span-2", switching && "opacity-60 transition-opacity")}
              data={data}
              pipelines={meta.data?.pipelines ?? []}
              selected={pipelineId ?? data.pipeline_id}
              onPipeline={setPipelineId}
            />
            <div className="flex flex-col gap-6">
              <WonThisMonth amounts={data.won_this_month} />
              <ClosingThisMonth deals={data.closing} />
            </div>
          </div>

          <div className="grid gap-6 lg:grid-cols-2">
            <Section
              title="My open tasks"
              icon={CheckSquare}
              action={
                <Link href="/crm/tasks" className="inline-flex items-center gap-1 text-sm font-medium text-primary hover:underline">
                  All tasks <ArrowRight className="h-3.5 w-3.5" />
                </Link>
              }
            >
              {data.tasks.length === 0 ? (
                <p className="text-sm text-muted-foreground">You&apos;re all caught up.</p>
              ) : (
                <ul className="-my-2.5 divide-y divide-border/70">
                  {data.tasks.map((task) => (
                    <TaskRow
                      key={task.id}
                      task={task}
                      done={isDone(task)}
                      onDone={(t, d) => void setDone(t, d)}
                      me={meta.data?.me}
                      compact
                      showAssignee={false}
                    />
                  ))}
                </ul>
              )}
            </Section>

            <Section title="Recent activity" icon={History} subtitle="Last 30 days">
              {data.recent.length === 0 ? (
                <p className="text-sm text-muted-foreground">Nothing has changed in the last 30 days.</p>
              ) : (
                <ul className="-my-2.5 divide-y divide-border/70">
                  {data.recent.map((event) => (
                    <EventRow key={event.id} event={event} />
                  ))}
                </ul>
              )}
            </Section>
          </div>
        </>
      )}
    </div>
  )
}

// ── Pieces ───────────────────────────────────────────────────────────────────

function Section({
  title,
  icon: Icon,
  iconClassName,
  subtitle,
  action,
  className,
  children,
}: {
  title: string
  icon: typeof Users
  iconClassName?: string
  subtitle?: string
  action?: ReactNode
  className?: string
  children: ReactNode
}) {
  return (
    <Card className={cn("flex min-w-0 flex-col", className)}>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
          <div className="min-w-0 space-y-1.5">
            <CardTitle role="heading" aria-level={2} className="flex items-center gap-2">
              <Icon className={cn("h-5 w-5 shrink-0", iconClassName)} aria-hidden />
              {title}
            </CardTitle>
            {subtitle && <CardDescription>{subtitle}</CardDescription>}
          </div>
          {action}
        </div>
      </CardHeader>
      <CardContent className="flex-1 space-y-4">{children}</CardContent>
    </Card>
  )
}

function StatTiles({ counts }: { counts: CrmDashboardData["counts"] }) {
  const tiles: { label: string; value: number; icon: typeof Users; href?: string; alert?: boolean }[] = [
    { label: "Contacts", value: counts.contacts, icon: Users, href: "/crm/contacts" },
    { label: "Organizations", value: counts.organizations, icon: Building2, href: "/crm/organizations" },
    { label: "Open deals", value: counts.open_deals, icon: Handshake, href: "/crm/deals" },
    { label: "Shared with me", value: counts.shared_with_me, icon: Users },
    { label: "Tasks overdue", value: counts.tasks_overdue, icon: CircleAlert, href: "/crm/tasks?due=overdue", alert: counts.tasks_overdue > 0 },
    { label: "Tasks due today", value: counts.tasks_today, icon: CalendarClock, href: "/crm/tasks?due=today" },
  ]
  return (
    <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 xl:grid-cols-6">
      {tiles.map((tile) => {
        const Icon = tile.icon
        const body = (
          <CardContent className="p-4">
            <div className="flex items-center justify-between gap-2 text-sm text-muted-foreground">
              <span className="truncate">{tile.label}</span>
              <Icon className={cn("h-4 w-4 shrink-0", tile.alert && "text-red-600 dark:text-red-400")} aria-hidden />
            </div>
            <p className={cn("mt-2 text-2xl font-semibold tabular-nums", tile.alert && "text-red-600 dark:text-red-400")}>
              {tile.value.toLocaleString()}
            </p>
          </CardContent>
        )
        const cardClass = cn("h-full", tile.alert && "border-red-500/30")
        return tile.href ? (
          <Link
            key={tile.label}
            href={tile.href}
            className="block rounded-xl focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <Card className={cn(cardClass, "transition-colors hover:bg-muted/30")}>{body}</Card>
          </Link>
        ) : (
          <Card key={tile.label} className={cardClass}>
            {body}
          </Card>
        )
      })}
    </div>
  )
}

function countLabel(n: number) {
  return n === 1 ? "1 deal" : `${n.toLocaleString()} deals`
}

function sumAmounts(stages: CrmStageTotal[], weight?: (s: CrmStageTotal) => number) {
  const sum: Record<string, number> = {}
  for (const s of stages) {
    for (const [currency, cents] of Object.entries(s.amounts ?? {})) {
      sum[currency] = (sum[currency] ?? 0) + Math.round(cents * (weight ? weight(s) : 1))
    }
  }
  return sum
}

function PipelineSummary({
  data,
  pipelines,
  selected,
  onPipeline,
  className,
}: {
  data: CrmDashboardData
  pipelines: { id: number; name: string }[]
  /** The picker shows the pick at once, while its figures are still loading. */
  selected: number
  onPipeline: (id: number) => void
  className?: string
}) {
  const [measure, setMeasure] = useState<"amount" | "count">("amount")
  const stages = data.stages

  // Amounts in different currencies can't share a bar, so bars use the
  // currency with the most money in it; the figures beside them list every one.
  const primary = useMemo(() => {
    const totals = Object.entries(sumAmounts(stages)).filter(([, cents]) => cents > 0)
    totals.sort((a, b) => b[1] - a[1])
    return totals[0]?.[0]
  }, [stages])
  const multiCurrency = useMemo(() => Object.values(sumAmounts(stages)).filter((c) => c > 0).length > 1, [stages])
  const mode = primary ? measure : "count"
  const valueOf = (s: CrmStageTotal) => (mode === "amount" && primary ? (s.amounts?.[primary] ?? 0) : s.count)
  const max = Math.max(0, ...stages.map(valueOf))

  const open = stages.filter((s) => s.outcome === "open")
  const openCount = open.reduce((n, s) => n + s.count, 0)

  const header = (
    <div className="flex flex-wrap items-center gap-2">
      {pipelines.length > 1 && (
        <Select value={String(selected)} onValueChange={(v) => onPipeline(Number(v))}>
          <SelectTrigger className="h-9 w-44" aria-label="Pipeline">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {pipelines.map((p) => (
              <SelectItem key={p.id} value={String(p.id)}>
                {p.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
      {primary && (
        <Tabs value={mode} onValueChange={(v) => setMeasure(v as "amount" | "count")}>
          <TabsList className="h-9" aria-label="Bar length shows">
            <TabsTrigger value="amount" className="px-2.5 py-1 text-xs">
              Amount
            </TabsTrigger>
            <TabsTrigger value="count" className="px-2.5 py-1 text-xs">
              Count
            </TabsTrigger>
          </TabsList>
        </Tabs>
      )}
      {data.pipeline_id > 0 && (
        <Button variant="outline" size="sm" asChild>
          <Link href={`/crm/deals/board?pipeline=${data.pipeline_id}`}>
            <Kanban className="mr-1.5 h-4 w-4" /> Board
          </Link>
        </Button>
      )}
    </div>
  )

  return (
    <Section
      title="Pipeline"
      icon={Handshake}
      subtitle={data.pipeline_id > 0 && pipelines.length <= 1 ? data.pipeline_name : undefined}
      action={header}
      className={className}
    >
      {data.pipeline_id === 0 || stages.length === 0 ? (
        <p className="text-sm text-muted-foreground">No pipeline is set up yet.</p>
      ) : (
        <div className="space-y-4">
          <dl className="grid max-w-md grid-cols-2 gap-3">
            <div>
              <dt className="text-xs text-muted-foreground">Open</dt>
              <dd className="mt-0.5 break-words text-lg font-semibold tabular-nums">
                {formatAmounts(sumAmounts(open))}
              </dd>
              <dd className="text-xs text-muted-foreground">{countLabel(openCount)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground" title="Each open stage's amount times its likelihood of giving">
                Weighted forecast
              </dt>
              <dd className="mt-0.5 break-words text-lg font-semibold tabular-nums">
                {formatAmounts(sumAmounts(open, (s) => s.probability / 100))}
              </dd>
            </div>
          </dl>

          {max === 0 ? (
            <p className="text-sm text-muted-foreground">No deals in {data.pipeline_name} yet.</p>
          ) : (
            <ul className="space-y-3">
              {stages.map((s) => {
                const value = valueOf(s)
                const pct = max > 0 ? (value / max) * 100 : 0
                const amountText = formatAmounts(s.amounts)
                return (
                  <li key={s.stage_id} title={`${s.name}: ${countLabel(s.count)} · ${amountText}`}>
                    <div className="flex items-baseline justify-between gap-3 text-sm">
                      <span className="flex min-w-0 items-center gap-1.5">
                        <OutcomeIcon outcome={s.outcome} className="h-3.5 w-3.5 shrink-0" />
                        <span className="truncate">{s.name}</span>
                        <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{s.probability}%</span>
                      </span>
                      <span className="shrink-0 text-right tabular-nums text-muted-foreground">
                        <span className="font-medium text-foreground">
                          {mode === "amount" ? amountText : countLabel(s.count)}
                        </span>
                        <span className="hidden sm:inline"> · {mode === "amount" ? countLabel(s.count) : amountText}</span>
                      </span>
                    </div>
                    {/* Square at the baseline, rounded at the value's end. */}
                    <div className="mt-1.5 h-3 w-full overflow-hidden rounded-r-[4px] bg-muted/70" aria-hidden>
                      <div
                        className={cn(
                          "h-full rounded-r-[4px] transition-[width] duration-300",
                          s.outcome === "won"
                            ? "bg-green-600 dark:bg-green-500"
                            : s.outcome === "lost"
                              ? "bg-muted-foreground/40"
                              : "bg-primary",
                        )}
                        style={{ width: value > 0 ? `max(${pct}%, 3px)` : "0%" }}
                      />
                    </div>
                  </li>
                )
              })}
            </ul>
          )}
          {mode === "amount" && multiCurrency && primary && (
            <p className="text-xs text-muted-foreground">Bars show {primary} amounts; the figures list every currency.</p>
          )}
        </div>
      )}
    </Section>
  )
}

function WonThisMonth({ amounts }: { amounts: Record<string, number> }) {
  const none = Object.values(amounts ?? {}).every((cents) => cents <= 0)
  return (
    <Section title="Received this month" icon={Trophy} iconClassName="text-green-600 dark:text-green-400">
      <div className="space-y-1">
        <p className="break-words text-2xl font-semibold tabular-nums">{formatAmounts(amounts)}</p>
        {none && <p className="text-sm text-muted-foreground">No gifts received yet this month.</p>}
      </div>
    </Section>
  )
}

function ClosingThisMonth({ deals }: { deals: CrmDashboardData["closing"] }) {
  return (
    <Section title="Closing this month" icon={CalendarClock} className="flex-1">
      {deals.length === 0 ? (
        <p className="text-sm text-muted-foreground">No open deals are set to close this month.</p>
      ) : (
        <ul className="-my-2 divide-y divide-border/70">
          {deals.map((deal) => {
            const cents = typeof deal.amount_cents === "number" ? deal.amount_cents : null
            const currency = typeof deal.currency === "string" && deal.currency ? deal.currency : "USD"
            return (
              <li key={deal.id} className="flex items-start justify-between gap-3 py-2">
                <div className="min-w-0 space-y-1">
                  <RecordLink record={{ kind: "deal", id: deal.id, title: deal.title || "Untitled deal" }} className="max-w-full text-sm" />
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                    {deal.company?.title && <span className="truncate">{deal.company.title}</span>}
                    <StageBadge name={deal.stage_name} outcome={deal.stage_outcome} />
                  </div>
                </div>
                <div className="shrink-0 text-right">
                  {cents !== null && (
                    <div className="text-sm font-medium tabular-nums">{formatMoney(cents, currency)}</div>
                  )}
                  <div className="text-xs text-muted-foreground">{formatDate(deal.close_date)}</div>
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </Section>
  )
}

// ── Recent activity ──────────────────────────────────────────────────────────

function text(value: unknown) {
  return typeof value === "string" ? value : ""
}

function nameOf(value: unknown) {
  return value && typeof value === "object" ? text((value as Record<string, unknown>).name) : ""
}

function levelLabel(value: unknown) {
  return CRM_LEVELS.find((l) => l.value === value)?.label.toLowerCase() ?? ""
}

/** "Amount", "Amount and Stage", "Amount, Stage and Owner", "Amount, Stage and 2 more". */
function changedFields(changes: unknown) {
  if (!Array.isArray(changes)) return ""
  const labels = [...new Set(changes.map((c) => text((c as Record<string, unknown>)?.label)).filter(Boolean))]
  if (labels.length === 0) return ""
  if (labels.length === 1) return labels[0]
  if (labels.length <= 3) return `${labels.slice(0, -1).join(", ")} and ${labels[labels.length - 1]}`
  return `${labels.slice(0, 2).join(", ")} and ${labels.length - 2} more`
}

const KINDS: CrmKind[] = ["company", "contact", "deal"]

function Strong({ children }: { children: ReactNode }) {
  // Sits inside muted sentences, so it takes the foreground colour to stand out.
  return <span className="font-medium text-foreground">{children}</span>
}

function EventSentence({ event }: { event: CrmEvent }) {
  const d = event.detail ?? {}
  const record = event.record?.title ? (
    <RecordLink record={event.record} className="max-w-full align-bottom" />
  ) : (
    <span>a record</span>
  )
  const subject = <Strong>{text(d.subject) || "someone"}</Strong>
  const level = levelLabel(d.level)

  const otherKind = d.kind as CrmKind
  const other: ReactNode =
    KINDS.includes(otherKind) && typeof d.id === "number" && text(d.title) ? (
      <RecordLink record={{ kind: otherKind, id: d.id, title: text(d.title) } satisfies CrmRecordRef} className="max-w-full align-bottom" />
    ) : (
      <Strong>{text(d.title) || (d.hidden ? "a record you can't see" : "a record")}</Strong>
    )

  switch (event.kind) {
    case "created":
      return <>created {record}</>
    case "updated": {
      const fields = changedFields(d.changes)
      return fields ? (
        <>
          updated <Strong>{fields}</Strong> on {record}
        </>
      ) : (
        <>updated {record}</>
      )
    }
    case "stage_changed":
      return (
        <>
          moved {record} from <Strong>{nameOf(d.from) || "?"}</Strong> → <Strong>{nameOf(d.to) || "?"}</Strong>
        </>
      )
    case "shared":
      return (
        <>
          shared {record} with {subject}
          {level ? ` (${level})` : ""}
        </>
      )
    case "unshared":
      return (
        <>
          stopped sharing {record} with {subject}
        </>
      )
    case "share_changed":
      return (
        <>
          changed sharing on {record}: {subject} {level || "has new access"}
        </>
      )
    case "linked":
      return (
        <>
          linked {other} to {record}
        </>
      )
    case "unlinked":
      return (
        <>
          unlinked {other} from {record}
        </>
      )
    case "deleted":
      return <>deleted {record}</>
    default:
      return <>changed {record}</>
  }
}

function EventRow({ event }: { event: CrmEvent }) {
  const actor = event.actor?.name || (event.via === "agent" ? "An agent" : "Someone")
  return (
    <li className="flex gap-3 py-2.5">
      <Avatar name={actor} />
      <div className="min-w-0 flex-1">
        <p className="break-words text-sm text-muted-foreground">
          <Strong>{actor}</Strong>
          {event.acting_as && (
            <>
              {" "}
              (admin) as <Strong>{event.acting_as.name}</Strong>
            </>
          )}{" "}
          <EventSentence event={event} />
        </p>
        <p className="mt-0.5 text-xs text-muted-foreground">
          {timeAgo(event.created_at)}
          {event.via === "agent" && " · via an agent"}
        </p>
      </div>
    </li>
  )
}

function DashboardSkeleton() {
  return (
    <div className="space-y-6" aria-busy="true" aria-label="Loading the dashboard">
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 xl:grid-cols-6">
        {[0, 1, 2, 3, 4, 5].map((i) => (
          <Card key={i}>
            <CardContent className="space-y-3 p-4">
              <Skeleton className="h-3.5 w-2/3" />
              <Skeleton className="h-7 w-1/3" />
            </CardContent>
          </Card>
        ))}
      </div>
      <div className="grid gap-6 lg:grid-cols-3">
        <Card className="lg:col-span-2">
          <CardHeader>
            <Skeleton className="h-5 w-24" />
          </CardHeader>
          <CardContent className="space-y-4">
            {[0, 1, 2, 3, 4].map((i) => (
              <div key={i} className="space-y-1.5">
                <Skeleton className="h-3.5 w-1/3" />
                <Skeleton className="h-3" style={{ width: `${90 - i * 15}%` }} />
              </div>
            ))}
          </CardContent>
        </Card>
        <div className="flex flex-col gap-6">
          <Card>
            <CardHeader>
              <Skeleton className="h-5 w-1/2" />
            </CardHeader>
            <CardContent>
              <Skeleton className="h-7 w-2/3" />
            </CardContent>
          </Card>
          <Card className="flex-1">
            <CardHeader>
              <Skeleton className="h-5 w-1/2" />
            </CardHeader>
            <CardContent className="space-y-3">
              <Skeleton className="h-3.5 w-full" />
              <Skeleton className="h-3.5 w-5/6" />
            </CardContent>
          </Card>
        </div>
      </div>
      <div className="grid gap-6 lg:grid-cols-2">
        {[0, 1].map((i) => (
          <Card key={i}>
            <CardHeader>
              <Skeleton className="h-5 w-1/3" />
            </CardHeader>
            <CardContent className="space-y-3">
              <Skeleton className="h-3.5 w-full" />
              <Skeleton className="h-3.5 w-4/5" />
              <Skeleton className="h-3.5 w-2/3" />
            </CardContent>
          </Card>
        ))}
      </div>
    </div>
  )
}
