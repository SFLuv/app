"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useApp } from "@/context/AppProvider"
import { keepStable } from "@/lib/keep-stable"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { AccessRequired } from "@/components/access-required"
import { PageHeader } from "@/components/page-header"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Checkbox } from "@/components/ui/checkbox"
import { Badge } from "@/components/ui/badge"
import { WorkflowDetailsModal } from "@/components/workflows/workflow-details-modal"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { formatWorkflowDisplayStatus } from "@/lib/workflow-status"
import { cn } from "@/lib/utils"
import { Supervisor } from "@/types/supervisor"
import { SupervisorWorkflowExportRequest, SupervisorWorkflowListItem, SupervisorWorkflowListResponse, Workflow } from "@/types/workflow"
import { ChevronLeft, ChevronRight, Download, Loader2, Search } from "lucide-react"

type DateField = "created_at" | "completed_at" | "start_at"
const SUPERVISOR_FILTER_ALL = "all"
const SUPERVISOR_FILTER_UNASSIGNED = "__unassigned"
const SUPERVISOR_STATUS_FILTERS = new Set([
  "all",
  "pending",
  "approved",
  "rejected",
  "blocked",
  "in_progress",
  "completed",
  "paid_out",
  "expired",
  "failed",
  "skipped",
  "deleted",
])

// Finalized (Partial) is part of Finalized now. Links saved with its old value
// open on Finalized rather than on All.
const readStatusParam = (value: string | null): string => (value === "paid_out_partial" ? "paid_out" : value || "all")

const toLocalDateBoundaryISO = (value: string, boundary: "start" | "end"): string => {
  const trimmed = value.trim()
  if (!trimmed) return ""

  const suffix = boundary === "start" ? "T00:00:00.000" : "T23:59:59.999"
  const local = new Date(`${trimmed}${suffix}`)
  if (Number.isNaN(local.getTime())) return ""
  return local.toISOString()
}

const toMMDDYYYY = (unixSeconds: number): string => {
  const date = new Date(unixSeconds * 1000)
  const month = String(date.getMonth() + 1).padStart(2, "0")
  const day = String(date.getDate()).padStart(2, "0")
  const year = String(date.getFullYear())
  return `${month}/${day}/${year}`
}

const formatSupervisorLabel = (supervisor: Supervisor): string => {
  const title = (supervisor.nickname || supervisor.organization || supervisor.email || supervisor.user_id).trim()
  const organization = (supervisor.organization || "").trim()
  if (title && organization && title !== organization) {
    return `${title} (${organization})`
  }
  return title || supervisor.user_id
}

const formatWorkflowSupervisorLabel = (item: SupervisorWorkflowListItem): string => {
  const title = (item.supervisor_title || "").trim()
  const organization = (item.supervisor_organization || "").trim()
  if (title && organization && title !== organization) {
    return `${title} (${organization})`
  }
  return title || organization || item.supervisor_user_id || "Unassigned"
}

export default function SupervisorPage() {
  const { authFetch, status, user } = useApp()
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()
  const pageFromQuery = Number(searchParams.get("page") || "0")
  const countFromQuery = Number(searchParams.get("count") || "20")
  const searchFromQuery = searchParams.get("search") || ""
  const statusFromQuery = readStatusParam(searchParams.get("status"))
  const supervisorFromQuery = searchParams.get("supervisor_id") || SUPERVISOR_FILTER_ALL
  const sortByFromQuery = searchParams.get("sort_by")
  const sortDirectionFromQuery = searchParams.get("sort_direction")
  const dateFieldFromQuery = searchParams.get("date_field")
  const dateFromQuery = searchParams.get("date_from") || ""
  const dateToQuery = searchParams.get("date_to") || ""

  const [items, setItems] = useState<SupervisorWorkflowListItem[]>([])
  const [total, setTotal] = useState<number>(0)
  const [page, setPage] = useState<number>(Number.isFinite(pageFromQuery) && pageFromQuery >= 0 ? pageFromQuery : 0)
  const [count, setCount] = useState<number>(countFromQuery === 10 || countFromQuery === 20 || countFromQuery === 50 ? countFromQuery : 20)
  const [search, setSearch] = useState<string>(searchFromQuery)
  const [statusFilter, setStatusFilter] = useState<string>(SUPERVISOR_STATUS_FILTERS.has(statusFromQuery) ? statusFromQuery : "all")
  const [supervisorFilter, setSupervisorFilter] = useState<string>(supervisorFromQuery.trim() || SUPERVISOR_FILTER_ALL)
  const [sortBy, setSortBy] = useState<DateField>(
    sortByFromQuery === "created_at" || sortByFromQuery === "completed_at" || sortByFromQuery === "start_at"
      ? sortByFromQuery
      : "created_at"
  )
  const [sortDirection, setSortDirection] = useState<"asc" | "desc">(sortDirectionFromQuery === "asc" ? "asc" : "desc")
  const [dateField, setDateField] = useState<DateField>(
    dateFieldFromQuery === "created_at" || dateFieldFromQuery === "completed_at" || dateFieldFromQuery === "start_at"
      ? dateFieldFromQuery
      : "start_at"
  )
  const [dateFrom, setDateFrom] = useState<string>(dateFromQuery)
  const [dateTo, setDateTo] = useState<string>(dateToQuery)
  const [selectMode, setSelectMode] = useState<boolean>(false)
  const [selectedIDs, setSelectedIDs] = useState<Set<string>>(new Set())
  // First-load-only spinner: background refreshes (the 15s/focus/visibility
  // user-record refresh re-creates authFetch and re-runs loadData) must not
  // blank the list. hasLoadedRef gates the placeholder; refreshing drives only
  // the manual Refresh button.
  const [initialLoading, setInitialLoading] = useState<boolean>(true)
  const [refreshing, setRefreshing] = useState<boolean>(false)
  const hasLoadedRef = useRef<boolean>(false)
  const [error, setError] = useState<string>("")
  const [notice, setNotice] = useState<string>("")
  const [exporting, setExporting] = useState<boolean>(false)
  const [supervisors, setSupervisors] = useState<Supervisor[]>([])

  const [detailOpen, setDetailOpen] = useState<boolean>(false)
  const [detailWorkflow, setDetailWorkflow] = useState<Workflow | null>(null)
  const [detailLoading, setDetailLoading] = useState<boolean>(false)

  const isAdmin = Boolean(user?.isAdmin)
  const canUsePanel = Boolean(user?.isSupervisor || isAdmin)

  const loadData = useCallback(async () => {
    if (!canUsePanel) {
      setInitialLoading(false)
      hasLoadedRef.current = true
      return
    }

    setError("")
    try {
      const params = new URLSearchParams({
        page: String(page),
        count: String(count),
        search,
        status: statusFilter,
        sort_by: sortBy,
        sort_direction: sortDirection,
        date_field: dateField,
      })
      if (isAdmin && supervisorFilter !== SUPERVISOR_FILTER_ALL) {
        params.set("supervisor_id", supervisorFilter)
      }
      const queryDateFrom = toLocalDateBoundaryISO(dateFrom, "start")
      const queryDateTo = toLocalDateBoundaryISO(dateTo, "end")
      if (queryDateFrom) params.set("date_from", queryDateFrom)
      if (queryDateTo) params.set("date_to", queryDateTo)

      const res = await authFetch(`/supervisors/workflows?${params.toString()}`)
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to load supervisor workflows.")
      }
      const data = (await res.json()) as SupervisorWorkflowListResponse
      // Reference-stable swaps: identical background-refresh data => no re-render.
      setItems((prev) => keepStable(prev, data.items || []))
      setTotal(data.total || 0)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to load supervisor workflows.")
      // Don't wipe already-shown data on a background-refresh error.
      if (!hasLoadedRef.current) {
        setItems([])
        setTotal(0)
      }
    } finally {
      setInitialLoading(false)
      hasLoadedRef.current = true
    }
  }, [authFetch, canUsePanel, count, dateField, dateFrom, dateTo, isAdmin, page, search, sortBy, sortDirection, statusFilter, supervisorFilter])

  useEffect(() => {
    if (status !== "authenticated") return
    void loadData()
  }, [status, loadData])

  useEffect(() => {
    if (status !== "authenticated" || !isAdmin) {
      setSupervisors([])
      return
    }

    let cancelled = false
    const loadSupervisors = async () => {
      try {
        const res = await authFetch("/supervisors/approved")
        if (!res.ok) return
        const data = (await res.json()) as Supervisor[] | null
        if (!cancelled) {
          setSupervisors(data || [])
        }
      } catch {
        if (!cancelled) {
          setSupervisors([])
        }
      }
    }

    void loadSupervisors()
    return () => {
      cancelled = true
    }
  }, [authFetch, isAdmin, status])

  useEffect(() => {
    const nextPage = Number(searchParams.get("page") || "0")
    const nextCount = Number(searchParams.get("count") || "20")
    const nextSearch = searchParams.get("search") || ""
    const nextStatus = readStatusParam(searchParams.get("status"))
    const nextSupervisor = searchParams.get("supervisor_id") || SUPERVISOR_FILTER_ALL
    const nextSortBy = searchParams.get("sort_by")
    const nextSortDirection = searchParams.get("sort_direction")
    const nextDateField = searchParams.get("date_field")
    const nextDateFrom = searchParams.get("date_from") || ""
    const nextDateTo = searchParams.get("date_to") || ""

    const normalizedPage = Number.isFinite(nextPage) && nextPage >= 0 ? nextPage : 0
    const normalizedCount = nextCount === 10 || nextCount === 20 || nextCount === 50 ? nextCount : 20
    const normalizedSortBy: DateField =
      nextSortBy === "created_at" || nextSortBy === "completed_at" || nextSortBy === "start_at" ? nextSortBy : "created_at"
    const normalizedSortDirection: "asc" | "desc" = nextSortDirection === "asc" ? "asc" : "desc"
    const normalizedDateField: DateField =
      nextDateField === "created_at" || nextDateField === "completed_at" || nextDateField === "start_at"
        ? nextDateField
        : "start_at"

    setPage((prev) => (normalizedPage === prev ? prev : normalizedPage))
    setCount((prev) => (normalizedCount === prev ? prev : normalizedCount))
    setSearch((prev) => (nextSearch === prev ? prev : nextSearch))
    const normalizedStatus = SUPERVISOR_STATUS_FILTERS.has(nextStatus) ? nextStatus : "all"
    setStatusFilter((prev) => (normalizedStatus === prev ? prev : normalizedStatus))
    const normalizedSupervisor = nextSupervisor.trim() || SUPERVISOR_FILTER_ALL
    setSupervisorFilter((prev) => (normalizedSupervisor === prev ? prev : normalizedSupervisor))
    setSortBy((prev) => (normalizedSortBy === prev ? prev : normalizedSortBy))
    setSortDirection((prev) => (normalizedSortDirection === prev ? prev : normalizedSortDirection))
    setDateField((prev) => (normalizedDateField === prev ? prev : normalizedDateField))
    setDateFrom((prev) => (nextDateFrom === prev ? prev : nextDateFrom))
    setDateTo((prev) => (nextDateTo === prev ? prev : nextDateTo))
  }, [searchParams])

  useEffect(() => {
    if (status !== "authenticated") return

    const params = new URLSearchParams(searchParams.toString())
    if (page > 0) params.set("page", String(page))
    else params.delete("page")
    if (count !== 20) params.set("count", String(count))
    else params.delete("count")
    if (search) params.set("search", search)
    else params.delete("search")
    if (statusFilter !== "all") params.set("status", statusFilter)
    else params.delete("status")
    if (isAdmin && supervisorFilter !== SUPERVISOR_FILTER_ALL) params.set("supervisor_id", supervisorFilter)
    else params.delete("supervisor_id")
    if (sortBy !== "created_at") params.set("sort_by", sortBy)
    else params.delete("sort_by")
    if (sortDirection !== "desc") params.set("sort_direction", sortDirection)
    else params.delete("sort_direction")
    if (dateField !== "start_at") params.set("date_field", dateField)
    else params.delete("date_field")
    if (dateFrom) params.set("date_from", dateFrom)
    else params.delete("date_from")
    if (dateTo) params.set("date_to", dateTo)
    else params.delete("date_to")

    const nextQuery = params.toString()
    if (nextQuery !== searchParams.toString()) {
      router.replace(nextQuery ? `${pathname}?${nextQuery}` : pathname, { scroll: false })
    }
  }, [count, dateField, dateFrom, dateTo, isAdmin, page, pathname, router, search, searchParams, sortBy, sortDirection, status, statusFilter, supervisorFilter])

  const totalPages = useMemo(() => {
    if (count <= 0) return 1
    return Math.max(1, Math.ceil(total / count))
  }, [count, total])

  const toggleSelected = (workflowID: string, checked: boolean) => {
    setSelectedIDs((prev) => {
      const next = new Set(prev)
      if (checked) next.add(workflowID)
      else next.delete(workflowID)
      return next
    })
  }

  const clearSelection = () => setSelectedIDs(new Set())

  const openDetails = async (workflowID: string) => {
    setDetailOpen(true)
    setDetailLoading(true)
    setDetailWorkflow(null)
    try {
      const res = await authFetch(`/workflows/${workflowID}?include_supervisor_data=true`)
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to load workflow details.")
      }
      const workflow = (await res.json()) as Workflow
      setDetailWorkflow(workflow)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to load workflow details.")
      setDetailOpen(false)
    } finally {
      setDetailLoading(false)
    }
  }

  const renderSupervisorDataFields = (workflow: Workflow) => {
    const fields = (workflow.supervisor_data_fields || []).filter(
      (field) => (field.key || "").trim() !== "" || (field.value || "").trim() !== "",
    )
    if (fields.length === 0) return null

    return (
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            Supervisor Data Fields
            <InfoTip>Workflow metadata tags included in supervisor exports.</InfoTip>
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          {fields.map((field, index) => (
            <div key={`${field.key}-${index}`} className="grid gap-1 sm:grid-cols-[180px_1fr]">
              <p className="text-xs font-medium text-muted-foreground break-words">{field.key}</p>
              <p className="text-sm break-words">{field.value}</p>
            </div>
          ))}
        </CardContent>
      </Card>
    )
  }

  const runExport = async () => {
    if (!canUsePanel || exporting) return

    setExporting(true)
    setError("")
    setNotice("")
    try {
      const exportTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC"
      const payload: SupervisorWorkflowExportRequest = {
        workflow_ids: Array.from(selectedIDs),
        search: search.trim(),
        status: statusFilter,
        supervisor_user_id: isAdmin && supervisorFilter !== SUPERVISOR_FILTER_ALL ? supervisorFilter : "",
        date_field: dateField,
        date_from: toLocalDateBoundaryISO(dateFrom, "start"),
        date_to: toLocalDateBoundaryISO(dateTo, "end"),
        timezone: exportTimezone,
      }
      const res = await authFetch("/supervisors/workflows/export", {
        method: "POST",
        body: JSON.stringify(payload),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to export workflow data.")
      }

      const blob = await res.blob()
      const url = window.URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = url
      anchor.download = "supervisor_workflow_export.zip"
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      window.URL.revokeObjectURL(url)

      setNotice("Export generated.")
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to export workflow data.")
    } finally {
      setExporting(false)
    }
  }

  if (status === "loading") {
    return (
      <div className="flex items-center justify-center min-h-[70vh]">
        <div className="h-12 w-12 animate-spin rounded-full border-b-2 border-t-2 border-[#eb6c6c]" />
      </div>
    )
  }

  if (!canUsePanel) {
    return <AccessRequired page="Supervisor Panel" role="supervisor" requestable />
  }

  return (
    <div className="container mx-auto space-y-6">
      <PageHeader title="Supervisor Panel" />
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            Filter and export
            <InfoTip>
              Export the workflows you pick with Select Multiple or, with none picked, every workflow in the date range.
            </InfoTip>
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-4">
          {/* Five columns with the admin's supervisor filter, four without, so no column sits empty. */}
          <div className={cn("grid gap-4 md:grid-cols-2", isAdmin ? "xl:grid-cols-5" : "xl:grid-cols-4")}>
            <div className="space-y-2">
              <Label>Search Title</Label>
              <div className="relative">
                <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                <Input value={search} onChange={(e) => setSearch(e.target.value)} className="pl-9" placeholder="Workflow title" />
              </div>
            </div>
            <div className="space-y-2">
              <Label>Status</Label>
              <Select value={statusFilter} onValueChange={setStatusFilter}>
                <SelectTrigger><SelectValue placeholder="All statuses" /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">All</SelectItem>
                  <SelectItem value="pending">Pending</SelectItem>
                  <SelectItem value="approved">Approved</SelectItem>
                  <SelectItem value="rejected">Rejected</SelectItem>
                  <SelectItem value="blocked">Blocked</SelectItem>
                  <SelectItem value="in_progress">In Progress</SelectItem>
                  <SelectItem value="completed">Completed</SelectItem>
                  <SelectItem value="paid_out">Finalized</SelectItem>
                  <SelectItem value="expired">Expired</SelectItem>
                  <SelectItem value="failed">Failed</SelectItem>
                  <SelectItem value="skipped">Skipped</SelectItem>
                  <SelectItem value="deleted">Archived</SelectItem>
                </SelectContent>
              </Select>
            </div>
            {isAdmin ? (
              <div className="space-y-2">
                <Label>Supervisor</Label>
                <Select value={supervisorFilter} onValueChange={setSupervisorFilter}>
                  <SelectTrigger><SelectValue placeholder="All supervisors" /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value={SUPERVISOR_FILTER_ALL}>All</SelectItem>
                    <SelectItem value={SUPERVISOR_FILTER_UNASSIGNED}>Unassigned</SelectItem>
                    {supervisors.map((supervisor) => (
                      <SelectItem key={supervisor.user_id} value={supervisor.user_id}>
                        {formatSupervisorLabel(supervisor)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : null}
            <div className="space-y-2">
              <Label>Sort By</Label>
              <Select value={sortBy} onValueChange={(value) => setSortBy(value as DateField)}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="created_at">Date Created</SelectItem>
                  <SelectItem value="completed_at">Date Completed</SelectItem>
                  <SelectItem value="start_at">Start Time</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-2">
              <Label>Sort Direction</Label>
              <Select value={sortDirection} onValueChange={(value) => setSortDirection(value as "asc" | "desc")}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="desc">Newest First</SelectItem>
                  <SelectItem value="asc">Oldest First</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className="grid gap-4 md:grid-cols-3">
            <div className="space-y-2">
              <Label>Date Field</Label>
              <Select value={dateField} onValueChange={(value) => setDateField(value as DateField)}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="created_at">Date Created</SelectItem>
                  <SelectItem value="completed_at">Date Completed</SelectItem>
                  <SelectItem value="start_at">Start Time</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-2">
              <Label>Date From</Label>
              <Input type="date" value={dateFrom} onChange={(e) => setDateFrom(e.target.value)} />
            </div>
            <div className="space-y-2">
              <Label>Date To</Label>
              <Input type="date" value={dateTo} onChange={(e) => setDateTo(e.target.value)} />
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button
              onClick={() => {
                setPage(0)
                setRefreshing(true)
                void loadData().finally(() => setRefreshing(false))
              }}
              disabled={refreshing || initialLoading}
            >
              {refreshing ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
              Refresh
            </Button>
            <Button
              variant={selectMode ? "secondary" : "outline"}
              onClick={() => {
                setSelectMode((prev) => !prev)
                if (selectMode) clearSelection()
              }}
            >
              {selectMode ? "Exit Select Mode" : "Select Multiple"}
            </Button>
            <Button onClick={runExport} disabled={exporting || (selectedIDs.size === 0 && !dateFrom && !dateTo)}>
              {exporting ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Download className="mr-2 h-4 w-4" />}
              Export
            </Button>
            <Badge variant="outline">
              {selectedIDs.size > 0 ? `${selectedIDs.size} selected` : "Date-range export mode"}
            </Badge>
          </div>

          {error && <p className="text-sm text-red-600">{error}</p>}
          {notice && <p className="text-sm text-green-600">{notice}</p>}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-lg">{isAdmin ? "Workflows" : "Assigned Workflows"}</CardTitle>
          <CardDescription>
            Showing {items.length} of {total}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          {initialLoading ? (
            <div className="flex items-center gap-2 text-sm text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" />
              Loading workflows...
            </div>
          ) : items.length === 0 ? (
            <p className="text-sm text-muted-foreground">No workflows match the current filters.</p>
          ) : (
            items.map((item) => {
              const isChecked = selectedIDs.has(item.id)
              return (
                <div
                  key={item.id}
                  className={cn("rounded-md border p-3 space-y-2", isChecked ? "border-primary bg-primary/5" : "border-border")}
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="space-y-1">
                      <p className="font-medium">
                        {item.title} - {toMMDDYYYY(item.start_at)}
                      </p>
                      <div className="text-xs text-muted-foreground space-y-1">
                        <p>Status: {formatWorkflowDisplayStatus(item)}</p>
                        {isAdmin ? <p>Supervisor: {formatWorkflowSupervisorLabel(item)}</p> : null}
                        <p>Start: {new Date(item.start_at * 1000).toLocaleString()}</p>
                        <p>Created: {new Date(item.created_at * 1000).toLocaleString()}</p>
                        {item.completed_at ? <p>Completed: {new Date(item.completed_at * 1000).toLocaleString()}</p> : null}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      {selectMode ? (
                        <Checkbox checked={isChecked} onCheckedChange={(checked) => toggleSelected(item.id, Boolean(checked))} />
                      ) : null}
                      <Button size="sm" variant="outline" onClick={() => void openDetails(item.id)}>
                        Open
                      </Button>
                    </div>
                  </div>
                </div>
              )
            })
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
            <div className="text-xs text-muted-foreground">
              Page {page + 1} of {totalPages}
            </div>
            <div className="flex items-center gap-2">
              <Select value={String(count)} onValueChange={(value) => { setCount(Number(value)); setPage(0) }}>
                <SelectTrigger className="w-24"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="10">10</SelectItem>
                  <SelectItem value="20">20</SelectItem>
                  <SelectItem value="50">50</SelectItem>
                </SelectContent>
              </Select>
              <Button variant="outline" size="sm" onClick={() => setPage((prev) => Math.max(0, prev - 1))} disabled={page <= 0}>
                <ChevronLeft className="h-4 w-4" />
              </Button>
              <Button variant="outline" size="sm" onClick={() => setPage((prev) => Math.min(totalPages - 1, prev + 1))} disabled={page >= totalPages - 1}>
                <ChevronRight className="h-4 w-4" />
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>

      <WorkflowDetailsModal
        workflow={detailWorkflow}
        open={detailOpen}
        onOpenChange={setDetailOpen}
        loading={detailLoading}
        renderWorkflowActions={renderSupervisorDataFields}
      />
    </div>
  )
}
