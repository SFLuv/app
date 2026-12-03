"use client"

import { useEffect, useMemo, useState, type DragEvent } from "react"
import Link from "next/link"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { useQueryClient } from "@tanstack/react-query"
import { Building2, CalendarDays, Check, CircleX, Ellipsis, Handshake, List, Lock, Plus, RotateCw, Search, Trophy, TriangleAlert } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { CrmEmpty, CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import { Avatar, SharedBadge, TagList, crmErrorMessage } from "@/components/crm/parts"
import { useToast } from "@/hooks/use-toast"
import {
  LEVEL,
  formatAmounts,
  formatDate,
  formatMoney,
  recordHref,
  useCrmBoard,
  useCrmMeta,
  useCrmWrite,
  type CrmBoard,
  type CrmMeta,
  type CrmRecord,
  type CrmStage,
} from "@/lib/crm/api"
import { CrmError, useCrmKey } from "@/lib/crm/client"
import { cn } from "@/lib/utils"

/**
 * One pipeline's deals as columns by stage. A deal moves by dragging it to
 * another column, or from its card's menu where dragging isn't possible
 * (touch, keyboard). Moves show at once and are undone if the server refuses.
 */

const DRAG_TYPE = "application/x-crm-deal"

type Owner = "all" | "me" | "others"
type Column = CrmBoard["columns"][number]

function useDebounced<T>(value: T, ms: number) {
  const [debounced, setDebounced] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), ms)
    return () => clearTimeout(timer)
  }, [value, ms])
  return debounced
}

function dealCurrency(deal: CrmRecord) {
  return typeof deal.currency === "string" && deal.currency ? deal.currency : "USD"
}

function dealCents(deal: CrmRecord) {
  const cents = typeof deal.amount_cents === "number" ? deal.amount_cents : Number(deal.amount_cents)
  return Number.isFinite(cents) && cents !== 0 ? cents : null
}

function shiftAmounts(amounts: Record<string, number>, deal: CrmRecord, sign: 1 | -1) {
  const cents = dealCents(deal)
  if (cents === null) return amounts
  // Keyed as the server keys it, so the column's total and a refetch agree.
  const currency = typeof deal.currency === "string" ? deal.currency : ""
  return { ...amounts, [currency]: (amounts[currency] ?? 0) + sign * cents }
}

/** The board as it will look once the server has moved the deal. */
function withDealMoved(board: CrmBoard, dealId: number, stageId: number): CrmBoard {
  const from = board.columns.find((c) => c.deals.some((d) => d.id === dealId))
  const target = board.columns.find((c) => c.stage.id === stageId)
  const deal = from?.deals.find((d) => d.id === dealId)
  if (!from || !target || !deal || from === target) return board
  const moved: CrmRecord = {
    ...deal,
    stage_id: stageId,
    stage_name: target.stage.name,
    stage_outcome: target.stage.outcome,
    stage_probability: target.stage.probability,
  }
  return {
    ...board,
    columns: board.columns.map((c) => {
      if (c === from) return { ...c, deals: c.deals.filter((d) => d.id !== dealId), amounts: shiftAmounts(c.amounts, deal, -1) }
      // The board lists most recently updated first, and a move updates the deal.
      if (c === target) return { ...c, deals: [moved, ...c.deals], amounts: shiftAmounts(c.amounts, moved, 1) }
      return c
    }),
  }
}

function todayLocal() {
  const d = new Date()
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`
}

export function CrmDealsBoard() {
  const can = useCrmCan()
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()
  const { toast } = useToast()
  const client = useQueryClient()
  const key = useCrmKey()
  const meta = useCrmMeta()

  // The pipeline is in the URL so the dashboard can open a given one.
  const pipelineParam = Number(searchParams.get("pipeline")) || undefined
  const [search, setSearch] = useState("")
  const q = useDebounced(search.trim(), 250)
  const [owner, setOwner] = useState<Owner>("all")
  const params = useMemo(() => ({ q: q || undefined, owner: owner === "all" ? undefined : owner }), [q, owner])
  const board = useCrmBoard(pipelineParam, params)

  const [drag, setDrag] = useState<{ id: number; from: number } | null>(null)
  const [over, setOver] = useState<number | null>(null)

  const move = useCrmWrite<{ id: number; stageId: number }>((crm, { id, stageId }) =>
    crm.post(`/crm/records/deal/${id}/stage`, { stage_id: stageId }),
  )

  const moveDeal = async (deal: CrmRecord, stageId: number) => {
    if (Number(deal.stage_id) === stageId) return
    const boardKey = key("board", pipelineParam ?? 0, params)
    // A fetch already in flight would land on top of the move and put the card back.
    await client.cancelQueries({ queryKey: boardKey })
    client.setQueryData<CrmBoard>(boardKey, (current) => (current ? withDealMoved(current, deal.id, stageId) : current))
    try {
      await move.mutateAsync({ id: deal.id, stageId })
    } catch (err) {
      toast({ title: `Couldn't move "${deal.title}"`, description: crmErrorMessage(err), variant: "destructive" })
      void client.invalidateQueries({ queryKey: key("board") })
    }
  }

  const setPipeline = (id: string) => {
    const next = new URLSearchParams(searchParams.toString())
    next.set("pipeline", id)
    router.replace(`${pathname}?${next.toString()}`, { scroll: false })
  }

  const data = board.data
  const pipelines = data?.pipelines ?? meta.data?.pipelines ?? []
  const filtered = !!q || owner !== "all"
  const openAmounts = useMemo(() => {
    const sum: Record<string, number> = {}
    for (const c of data?.columns ?? []) {
      if (c.stage.outcome !== "open") continue
      for (const [currency, cents] of Object.entries(c.amounts)) sum[currency] = (sum[currency] ?? 0) + cents
    }
    return sum
  }, [data])

  const findDeal = (id: number) => {
    for (const c of data?.columns ?? []) {
      const deal = c.deals.find((d) => d.id === id)
      if (deal) return deal
    }
    return undefined
  }

  const onDrop = (e: DragEvent, stageId: number) => {
    e.preventDefault()
    const id = Number(e.dataTransfer.getData(DRAG_TYPE)) || drag?.id
    setDrag(null)
    setOver(null)
    const deal = id ? findDeal(id) : undefined
    if (deal) void moveDeal(deal, stageId)
  }

  let content
  if (board.isPending) {
    content = <BoardSkeleton />
  } else if (board.isError) {
    const status = board.error instanceof CrmError ? board.error.status : 0
    content =
      status === 403 ? (
        <CrmNoAccess what="deals" />
      ) : status === 404 ? (
        pipelineParam ? (
          <CrmEmpty
            icon={Handshake}
            title="That pipeline is gone"
            body="It may have been deleted. The first pipeline is still here."
            action={
              <Button variant="outline" onClick={() => router.replace(pathname)}>
                Show the first pipeline
              </Button>
            }
          />
        ) : (
          <CrmEmpty
            icon={Handshake}
            title="No pipelines yet"
            body={can.settings ? "Add a pipeline and its stages in CRM settings." : "A CRM admin can add one in CRM settings."}
            action={
              can.settings ? (
                <Button variant="outline" asChild>
                  <Link href="/crm/settings">Open settings</Link>
                </Button>
              ) : undefined
            }
          />
        )
      ) : (
        <CrmEmpty
          icon={TriangleAlert}
          title="The board couldn't load"
          body={crmErrorMessage(board.error)}
          action={
            <Button variant="outline" onClick={() => void board.refetch()}>
              <RotateCw className="mr-2 h-4 w-4" /> Try again
            </Button>
          }
        />
      )
  } else if (data && data.total === 0) {
    content = filtered ? (
      <CrmEmpty
        icon={Search}
        title="No deals match"
        body="Try another search, or show everyone's deals."
        action={
          <Button
            variant="outline"
            onClick={() => {
              setSearch("")
              setOwner("all")
            }}
          >
            Clear filters
          </Button>
        }
      />
    ) : (
      <CrmEmpty
        icon={Handshake}
        title={`No deals in ${data.pipeline.name} yet`}
        body="Deals you create or are shared with you show here by stage."
        action={
          can.edit ? (
            <Button asChild>
              <Link href="/crm/deals?new=1">
                <Plus className="mr-2 h-4 w-4" /> New deal
              </Link>
            </Button>
          ) : undefined
        }
      />
    )
  } else if (data) {
    content = (
      <>
        <div className={cn("overflow-x-auto pb-3 transition-opacity", board.isPlaceholderData && "opacity-60")}>
          <div className="flex items-start gap-3">
            {data.columns.map((column) => (
              <BoardColumn
                key={column.stage.id}
                column={column}
                stages={data.pipeline.stages}
                meta={meta.data}
                draggingId={drag?.id ?? null}
                isOver={over === column.stage.id}
                onDragOver={(e) => {
                  if (!drag || drag.from === column.stage.id) return
                  e.preventDefault()
                  e.dataTransfer.dropEffect = "move"
                  if (over !== column.stage.id) setOver(column.stage.id)
                }}
                onDragLeave={(e) => {
                  if (e.currentTarget.contains(e.relatedTarget as Node | null)) return
                  setOver((current) => (current === column.stage.id ? null : current))
                }}
                onDrop={(e) => onDrop(e, column.stage.id)}
                onDragStart={(deal) => setDrag({ id: deal.id, from: column.stage.id })}
                onDragEnd={() => {
                  setDrag(null)
                  setOver(null)
                }}
                onMove={(deal, stageId) => void moveDeal(deal, stageId)}
              />
            ))}
          </div>
        </div>
        {data.truncated && (
          <p className="text-sm text-muted-foreground">
            Showing the {data.columns.reduce((n, c) => n + c.deals.length, 0).toLocaleString()} most recently updated of{" "}
            {data.total.toLocaleString()} deals. Search or narrow by owner to find the rest, or use the{" "}
            <Link href="/crm/deals" className="font-medium text-primary hover:underline">
              list
            </Link>
            .
          </p>
        )}
      </>
    )
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-3 lg:flex-row lg:items-center">
        <div className="flex flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center">
          {pipelines.length > 1 && (
            <Select value={String(data?.pipeline.id ?? pipelineParam ?? "")} onValueChange={setPipeline}>
              <SelectTrigger className="w-full sm:w-52" aria-label="Pipeline">
                <SelectValue placeholder="Pipeline" />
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
          <div className="relative w-full sm:w-64">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              type="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search deals"
              aria-label="Search deals"
              className="pl-9"
            />
          </div>
          <Tabs value={owner} onValueChange={(v) => setOwner(v as Owner)}>
            <TabsList className="w-full sm:w-auto" aria-label="Whose deals">
              <TabsTrigger value="all" className="flex-1 sm:flex-none">
                All
              </TabsTrigger>
              <TabsTrigger value="me" className="flex-1 sm:flex-none">
                Mine
              </TabsTrigger>
              <TabsTrigger value="others" className="flex-1 sm:flex-none">
                Shared with me
              </TabsTrigger>
            </TabsList>
          </Tabs>
        </div>
        <div className="flex gap-2 lg:ml-auto">
          <Button variant="outline" asChild className="flex-1 sm:flex-none">
            <Link href="/crm/deals">
              <List className="mr-2 h-4 w-4" /> List
            </Link>
          </Button>
          {can.edit && (
            <Button asChild className="flex-1 sm:flex-none">
              <Link href="/crm/deals?new=1">
                <Plus className="mr-2 h-4 w-4" /> New deal
              </Link>
            </Button>
          )}
        </div>
      </div>

      <div className="space-y-4">
        {data && data.total > 0 && (
          <p className="text-sm text-muted-foreground">
            {data.total === 1 ? "1 deal" : `${data.total.toLocaleString()} deals`} in {data.pipeline.name} ·{" "}
            <span className="font-medium text-foreground">{formatAmounts(openAmounts)}</span> open
          </p>
        )}

        {content}
      </div>
    </div>
  )
}

/** Marks won and lost stages, quietly; open stages carry no icon. */
export function OutcomeIcon({ outcome, className }: { outcome: CrmStage["outcome"]; className?: string }) {
  if (outcome === "won") return <Trophy className={cn("h-4 w-4 text-green-600 dark:text-green-400", className)} aria-hidden />
  if (outcome === "lost") return <CircleX className={cn("h-4 w-4 text-muted-foreground", className)} aria-hidden />
  return null
}

function BoardColumn({
  column,
  stages,
  meta,
  draggingId,
  isOver,
  onDragOver,
  onDragLeave,
  onDrop,
  onDragStart,
  onDragEnd,
  onMove,
}: {
  column: Column
  stages: CrmStage[]
  meta?: CrmMeta
  draggingId: number | null
  isOver: boolean
  onDragOver: (e: DragEvent<HTMLElement>) => void
  onDragLeave: (e: DragEvent<HTMLElement>) => void
  onDrop: (e: DragEvent<HTMLElement>) => void
  onDragStart: (deal: CrmRecord) => void
  onDragEnd: () => void
  onMove: (deal: CrmRecord, stageId: number) => void
}) {
  const { stage, deals } = column
  return (
    // Each stage is a named region, so a screen reader can jump between columns.
    <Card
      role="region"
      aria-label={`${stage.name}, ${deals.length} ${deals.length === 1 ? "deal" : "deals"}`}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
      className={cn(
        "flex w-[280px] shrink-0 flex-col transition-colors",
        stage.outcome === "won" && "border-green-600/30 bg-green-500/[0.05] dark:bg-green-400/[0.05]",
        stage.outcome === "lost" && "bg-muted/30",
        isOver && "border-primary/50 bg-primary/[0.06] ring-2 ring-primary/30",
      )}
    >
      <CardHeader>
        <div className="flex items-center gap-2">
          <OutcomeIcon outcome={stage.outcome} className="shrink-0" />
          <CardTitle role="heading" aria-level={3} className="min-w-0 truncate text-lg">
            {stage.name}
          </CardTitle>
          <Badge variant="secondary" className="tabular-nums">
            {deals.length}
          </Badge>
          <span className="ml-auto shrink-0 text-xs tabular-nums text-muted-foreground" title="Likelihood of giving">
            {stage.probability}%
          </span>
        </div>
        <CardDescription className="truncate text-xs font-medium tabular-nums">{formatAmounts(column.amounts)}</CardDescription>
      </CardHeader>
      <CardContent className="flex min-h-24 flex-1 flex-col gap-2 p-2 [[data-card-header]+&]:pt-2">
        {deals.length === 0 ? (
          <p className="flex flex-1 items-center justify-center p-4 text-center text-sm text-muted-foreground">
            {draggingId !== null ? "Drop here" : "No deals"}
          </p>
        ) : (
          deals.map((deal) => (
            <DealCard
              key={deal.id}
              deal={deal}
              stages={stages}
              meta={meta}
              dragging={draggingId === deal.id}
              onDragStart={() => onDragStart(deal)}
              onDragEnd={onDragEnd}
              onMove={(stageId) => onMove(deal, stageId)}
            />
          ))
        )}
      </CardContent>
    </Card>
  )
}

function DealCard({
  deal,
  stages,
  meta,
  dragging,
  onDragStart,
  onDragEnd,
  onMove,
}: {
  deal: CrmRecord
  stages: CrmStage[]
  meta?: CrmMeta
  dragging: boolean
  onDragStart: () => void
  onDragEnd: () => void
  onMove: (stageId: number) => void
}) {
  const editable = deal.level >= LEVEL.edit
  const title = deal.title || (typeof deal.name === "string" ? deal.name : "") || "Untitled deal"
  const cents = dealCents(deal)
  const closeDate = typeof deal.close_date === "string" ? deal.close_date : ""
  const lateToClose = !!closeDate && deal.stage_outcome === "open" && closeDate.slice(0, 10) < todayLocal()
  const me = meta?.me
  const sharedWithMe = !!me && deal.owner_id !== me.id
  const shared = sharedWithMe || deal.is_shared

  return (
    <Card
      role="article"
      draggable={editable}
      onDragStart={(e) => {
        e.dataTransfer.setData(DRAG_TYPE, String(deal.id))
        e.dataTransfer.effectAllowed = "move"
        onDragStart()
      }}
      onDragEnd={onDragEnd}
      className={cn(
        "transition-[opacity,background-color]",
        editable && "cursor-grab hover:bg-muted/30 active:cursor-grabbing",
        dragging && "opacity-40",
      )}
    >
      <CardContent className="p-3">
        <div className="flex items-start gap-1">
          {/* Links drag themselves by default; turning that off lets the card drag from anywhere. */}
          <Link
            href={recordHref("deal", deal.id)}
            draggable={false}
            className="line-clamp-2 min-w-0 flex-1 break-words text-sm font-medium leading-snug hover:underline"
          >
            {title}
          </Link>
          {editable ? (
            <MoveMenu title={title} stages={stages} current={Number(deal.stage_id)} onMove={onMove} />
          ) : (
            <span className="-mr-0.5 mt-0.5 shrink-0 text-muted-foreground" title="You can view this deal but not move it">
              <Lock className="h-3.5 w-3.5" aria-hidden />
              <span className="sr-only">View only</span>
            </span>
          )}
        </div>

        {cents !== null && (
          <p className="mt-1 text-sm font-semibold tabular-nums">{formatMoney(cents, dealCurrency(deal))}</p>
        )}

        {deal.company?.title && (
          <Link
            href={recordHref("company", deal.company.id)}
            draggable={false}
            className="mt-1 flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground hover:underline"
          >
            <Building2 className="h-3.5 w-3.5 shrink-0" aria-hidden />
            <span className="truncate">{deal.company.title}</span>
          </Link>
        )}

        {(closeDate || shared || deal.owner) && (
          <div className="mt-2 flex items-center gap-2">
            {closeDate && (
              <span
                className={cn(
                  "inline-flex items-center gap-1 whitespace-nowrap text-xs",
                  lateToClose ? "font-medium text-amber-700 dark:text-amber-300" : "text-muted-foreground",
                )}
                title={lateToClose ? "The expected gift date has passed" : "Expected gift date"}
              >
                <CalendarDays className="h-3.5 w-3.5" aria-hidden />
                {formatDate(closeDate)}
              </span>
            )}
            {shared && (
              <div title={sharedWithMe ? `Shared with you${deal.owner ? ` by ${deal.owner.name}` : ""}` : "You've shared this deal"}>
                <SharedBadge />
              </div>
            )}
            {deal.owner && (
              <span className="ml-auto" title={`Owner: ${deal.owner.name}`}>
                <Avatar name={deal.owner.name} />
                <span className="sr-only">Owner: {deal.owner.name}</span>
              </span>
            )}
          </div>
        )}

        {(deal.tags?.length ?? 0) > 0 && (
          <div className="mt-2">
            <TagList tags={deal.tags} meta={meta} />
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function MoveMenu({
  title,
  stages,
  current,
  onMove,
}: {
  title: string
  stages: CrmStage[]
  current: number
  onMove: (stageId: number) => void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className="-mr-1.5 -mt-1 h-7 w-7 shrink-0 text-muted-foreground"
          aria-label={`Move "${title}" to another stage`}
        >
          <Ellipsis className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuLabel>Move to…</DropdownMenuLabel>
        {stages.map((stage) => {
          const here = stage.id === current
          return (
            <DropdownMenuItem key={stage.id} disabled={here} onSelect={() => onMove(stage.id)}>
              <span className="flex h-4 w-4 items-center justify-center">
                {here ? <Check /> : <OutcomeIcon outcome={stage.outcome} />}
              </span>
              <span className="min-w-0 flex-1 truncate">{stage.name}</span>
              <span className="text-xs tabular-nums text-muted-foreground">{stage.probability}%</span>
            </DropdownMenuItem>
          )
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function BoardSkeleton() {
  return (
    <div className="overflow-x-auto pb-3" aria-busy="true" aria-label="Loading the board">
      <div className="flex items-start gap-3">
        {[3, 2, 3, 1].map((cards, i) => (
          <Card key={i} className="w-[280px] shrink-0">
            <CardContent className="space-y-2 p-3">
              <Skeleton className="h-4 w-1/2" />
              <Skeleton className="h-3 w-1/3" />
              {Array.from({ length: cards }, (_, j) => (
                <Card key={j}>
                  <CardContent className="space-y-2 p-3">
                    <Skeleton className="h-4 w-3/4" />
                    <Skeleton className="h-3 w-1/3" />
                    <Skeleton className="h-3 w-1/2" />
                  </CardContent>
                </Card>
              ))}
            </CardContent>
          </Card>
        ))}
      </div>
    </div>
  )
}
