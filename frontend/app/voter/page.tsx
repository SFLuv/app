"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useApp } from "@/context/AppProvider"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { PageHeader, pageTabsListClass } from "@/components/page-header"
import { WorkflowDetailsModal } from "@/components/workflows/workflow-details-modal"
import { formatStatusLabel } from "@/lib/status-labels"
import { formatWorkflowDisplayStatus } from "@/lib/workflow-status"
import {
  ActiveWorkflowListItem,
  Workflow,
  WorkflowDeletionProposal,
  WorkflowDeletionTargetType,
  WorkflowEditProposal,
} from "@/types/workflow"
import { Input } from "@/components/ui/input"
import { AlertTriangle, Clock3, Search, Vote } from "lucide-react"
import { usePathname, useRouter, useSearchParams } from "next/navigation"

function countdownText(finalizeAt?: number | null): string {
  if (!finalizeAt) return "Countdown not started"
  const remainingMs = finalizeAt * 1000 - Date.now()
  if (remainingMs <= 0) return "Finalization pending"

  const hours = Math.floor(remainingMs / (1000 * 60 * 60))
  const minutes = Math.floor((remainingMs % (1000 * 60 * 60)) / (1000 * 60))
  return `${hours}h ${minutes}m remaining`
}

type VoterTab = "workflow-votes" | "edit-votes" | "deletion-votes" | "active-workflows"
type DetailSource = "workflow-votes" | "edit-votes" | "deletion-votes" | "active-workflows"

const isVoterTab = (value: string | null): value is VoterTab => {
  return value === "workflow-votes" || value === "edit-votes" || value === "deletion-votes" || value === "active-workflows"
}

function buildPreviewOptionValue(label: string, optionIndex: number): string {
  const normalized = label
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "")
  return normalized || `option_${optionIndex + 1}`
}

function buildEditProposalPreviewWorkflow(proposal: WorkflowEditProposal): Workflow {
  const roles = (proposal.roles || []).map((role, roleIndex) => ({
    id: role.client_id || `preview-role-${roleIndex + 1}`,
    workflow_id: proposal.target_workflow_id || proposal.id,
    title: role.title,
    required_credentials: role.required_credentials || [],
  }))

  const steps = (proposal.steps || []).map((step, stepIndex) => ({
    id: `preview-step-${stepIndex + 1}`,
    workflow_id: proposal.target_workflow_id || proposal.id,
    step_order: stepIndex + 1,
    title: step.title,
    description: step.description,
    bounty: step.bounty,
    allow_step_not_possible: step.allow_step_not_possible,
    role_id: step.role_client_id || null,
    assigned_improver_id: null,
    assigned_improver_name: null,
    status: "locked" as const,
    started_at: null,
    completed_at: null,
    payout_error: null,
    payout_last_try_at: null,
    retry_requested_at: null,
    retry_requested_by: null,
    submission: null,
    work_items: step.work_items.map((item, itemIndex) => {
      const dropdownOptions = item.dropdown_options.map((option, optionIndex) => ({
        value: buildPreviewOptionValue(option.label, optionIndex),
        label: option.label,
        requires_written_response: option.requires_written_response,
        requires_photo_attachment: Boolean(option.requires_photo_attachment),
        camera_capture_only: Boolean(option.requires_photo_attachment) && Boolean(option.camera_capture_only),
        photo_instructions: option.photo_instructions || "",
        notify_emails: [],
        notify_email_count: option.notify_email_count ?? option.notify_emails.length,
      }))

      return {
        id: `preview-step-${stepIndex + 1}-item-${itemIndex + 1}`,
        step_id: `preview-step-${stepIndex + 1}`,
        item_order: itemIndex + 1,
        title: item.title,
        description: item.description,
        optional: item.optional,
        requires_photo: item.requires_photo,
        camera_capture_only: item.camera_capture_only,
        photo_required_count: item.photo_required_count,
        photo_allow_any_count: item.photo_allow_any_count,
        photo_aspect_ratio: item.photo_aspect_ratio,
        requires_written_response: item.requires_written_response,
        requires_dropdown: item.requires_dropdown,
        dropdown_options: dropdownOptions,
        dropdown_requires_written_response: Object.fromEntries(
          dropdownOptions.map((option) => [option.value, option.requires_written_response]),
        ),
      }
    }),
  }))

  return {
    id: proposal.target_workflow_id || `edit-proposal-${proposal.id}`,
    series_id: proposal.series_id,
    workflow_state_id: proposal.proposed_state_id,
    proposer_id: proposal.requested_by_user_id,
    title: proposal.workflow_title,
    description: proposal.workflow_description,
    recurrence: proposal.recurrence,
    recurrence_end_at: proposal.recurrence_end_at,
    start_at: proposal.workflow_start_at,
    status: proposal.status === "denied" ? "rejected" : proposal.status,
    is_start_blocked: false,
    blocked_by_workflow_id: null,
    total_bounty: proposal.total_bounty,
    weekly_bounty_requirement: proposal.weekly_bounty_requirement,
    budget_weekly_deducted: 0,
    budget_one_time_deducted: 0,
    vote_quorum_reached_at: proposal.vote_quorum_reached_at,
    vote_finalize_at: proposal.vote_finalize_at,
    vote_finalized_at: proposal.vote_finalized_at,
    vote_finalized_by_user_id: proposal.vote_finalized_by_user_id,
    vote_decision: proposal.vote_decision,
    supervisor_required: proposal.supervisor_required,
    supervisor_user_id: proposal.supervisor_user_id,
    supervisor_bounty: proposal.supervisor_bounty,
    supervisor_data_fields: [],
    supervisor_paid_out_at: null,
    supervisor_payout_error: null,
    supervisor_payout_last_try_at: null,
    supervisor_retry_requested_at: null,
    supervisor_retry_requested_by: null,
    supervisor_title: null,
    supervisor_organization: null,
    created_at: proposal.created_at,
    updated_at: proposal.updated_at,
    roles,
    steps,
    votes: proposal.votes,
  }
}

function buildDeletionProposalFallbackWorkflow(proposal: WorkflowDeletionProposal): Workflow {
  return {
    id: proposal.target_workflow_id || `deletion-proposal-${proposal.id}`,
    series_id: proposal.target_series_id || proposal.id,
    workflow_state_id: null,
    proposer_id: proposal.requested_by_user_id,
    title: proposal.target_workflow_title || "Workflow Deletion Proposal",
    description: "",
    recurrence: "one_time",
    recurrence_end_at: null,
    start_at: proposal.created_at,
    status: proposal.status === "denied" ? "rejected" : proposal.status,
    is_start_blocked: false,
    blocked_by_workflow_id: null,
    total_bounty: 0,
    weekly_bounty_requirement: 0,
    budget_weekly_deducted: 0,
    budget_one_time_deducted: 0,
    vote_quorum_reached_at: proposal.vote_quorum_reached_at,
    vote_finalize_at: proposal.vote_finalize_at,
    vote_finalized_at: proposal.vote_finalized_at,
    vote_finalized_by_user_id: proposal.vote_finalized_by_user_id,
    vote_decision: proposal.vote_decision,
    supervisor_required: false,
    supervisor_user_id: null,
    supervisor_bounty: 0,
    supervisor_data_fields: [],
    supervisor_paid_out_at: null,
    supervisor_payout_error: null,
    supervisor_payout_last_try_at: null,
    supervisor_retry_requested_at: null,
    supervisor_retry_requested_by: null,
    supervisor_title: null,
    supervisor_organization: null,
    created_at: proposal.created_at,
    updated_at: proposal.updated_at,
    roles: [],
    steps: [],
    votes: proposal.votes,
  }
}

export default function VoterPage() {
  const searchParams = useSearchParams()
  const pathname = usePathname()
  const router = useRouter()
  const tabFromQuery = searchParams.get("tab")
  const workflowSearchFromQuery = searchParams.get("workflow_search") || ""
  const editSearchFromQuery = searchParams.get("edit_search") || ""
  const deletionSearchFromQuery = searchParams.get("deletion_search") || ""
  const { authFetch, status, user } = useApp()
  const [workflows, setWorkflows] = useState<Workflow[]>([])
  const [editProposals, setEditProposals] = useState<WorkflowEditProposal[]>([])
  const [activeWorkflows, setActiveWorkflows] = useState<ActiveWorkflowListItem[]>([])
  const [deletionProposals, setDeletionProposals] = useState<WorkflowDeletionProposal[]>([])
  const [initialLoading, setInitialLoading] = useState<boolean>(true)
  const [error, setError] = useState<string>("")
  const [submittingId, setSubmittingId] = useState<string>("")
  const [detailWorkflow, setDetailWorkflow] = useState<Workflow | null>(null)
  const [detailOpen, setDetailOpen] = useState<boolean>(false)
  const [detailLoading, setDetailLoading] = useState<boolean>(false)
  const [detailSource, setDetailSource] = useState<DetailSource>("workflow-votes")
  const [detailEditProposal, setDetailEditProposal] = useState<WorkflowEditProposal | null>(null)
  const [detailDeletionProposal, setDetailDeletionProposal] = useState<WorkflowDeletionProposal | null>(null)
  const [activeTab, setActiveTab] = useState<VoterTab>(isVoterTab(tabFromQuery) ? tabFromQuery : "workflow-votes")
  const [workflowSearch, setWorkflowSearch] = useState<string>(workflowSearchFromQuery)
  const [editSearch, setEditSearch] = useState<string>(editSearchFromQuery)
  const [deletionSearch, setDeletionSearch] = useState<string>(deletionSearchFromQuery)

  const canVote = Boolean(user?.isVoter || user?.isAdmin)
  const hasLoadedDataRef = useRef(false)

  const loadWorkflows = useCallback(
    async (mode: "initial" | "tab" | "background" = "background") => {
      const isInitialFetch = !hasLoadedDataRef.current

      if (!canVote) {
        if (isInitialFetch || mode === "initial") {
          hasLoadedDataRef.current = true
          setInitialLoading(false)
        }
        return
      }

      if (isInitialFetch || mode === "initial") {
        setInitialLoading(true)
      }

      try {
        const [workflowRes, editRes, deletionRes, activeRes] = await Promise.all([
          authFetch("/voters/workflows"),
          authFetch("/voters/workflow-edit-proposals"),
          authFetch("/voters/workflow-deletion-proposals"),
          authFetch("/workflows/active"),
        ])
        if (!workflowRes.ok) throw new Error()

        const workflowData = (await workflowRes.json()) as Workflow[]
        setWorkflows(workflowData || [])

        if (editRes.ok) {
          const editData = (await editRes.json()) as WorkflowEditProposal[]
          setEditProposals(editData || [])
        } else {
          setEditProposals([])
        }

        if (deletionRes.ok) {
          const deletionData = (await deletionRes.json()) as WorkflowDeletionProposal[]
          setDeletionProposals(deletionData || [])
        } else {
          setDeletionProposals([])
        }

        if (activeRes.ok) {
          const activeData = (await activeRes.json()) as ActiveWorkflowListItem[]
          setActiveWorkflows(activeData || [])
        } else {
          setActiveWorkflows([])
        }
        setError("")
      } catch {
        setError("Unable to load workflows for voting right now.")
      } finally {
        if (isInitialFetch || mode === "initial") {
          hasLoadedDataRef.current = true
          setInitialLoading(false)
        }
      }
    },
    [authFetch, canVote],
  )

  useEffect(() => {
    const nextTab = searchParams.get("tab")
    if (isVoterTab(nextTab)) {
      setActiveTab((prev) => (nextTab === prev ? prev : nextTab))
    }
  }, [searchParams])

  const applySearchQueryParams = useCallback(
    (params: URLSearchParams) => {
      if (workflowSearch) params.set("workflow_search", workflowSearch)
      else params.delete("workflow_search")
      if (editSearch) params.set("edit_search", editSearch)
      else params.delete("edit_search")
      if (deletionSearch) params.set("deletion_search", deletionSearch)
      else params.delete("deletion_search")
    },
    [deletionSearch, editSearch, workflowSearch],
  )

  const handleTabChange = useCallback(
    (nextTab: VoterTab) => {
      setActiveTab(nextTab)

      const params = new URLSearchParams(searchParams.toString())
      params.set("tab", nextTab)
      applySearchQueryParams(params)
      const nextQuery = params.toString()
      if (nextQuery !== searchParams.toString()) {
        router.push(nextQuery ? `${pathname}?${nextQuery}` : pathname, { scroll: false })
      }
    },
    [applySearchQueryParams, pathname, router, searchParams],
  )

  useEffect(() => {
    const params = new URLSearchParams(searchParams.toString())
    applySearchQueryParams(params)
    const nextQuery = params.toString()
    if (nextQuery !== searchParams.toString()) {
      router.replace(nextQuery ? `${pathname}?${nextQuery}` : pathname, { scroll: false })
    }
  }, [applySearchQueryParams, pathname, router, searchParams])

  useEffect(() => {
    if (status === "loading") return
    void loadWorkflows("initial")
  }, [canVote, loadWorkflows, status])

  useEffect(() => {
    if (status !== "authenticated" || !canVote) return
    if (!hasLoadedDataRef.current) return
    void loadWorkflows("tab")
  }, [activeTab, canVote, loadWorkflows, status])

  useEffect(() => {
    if (status !== "authenticated" || !canVote) return
    const interval = setInterval(() => {
      loadWorkflows()
    }, 30000)
    return () => clearInterval(interval)
  }, [status, canVote, loadWorkflows])

  const voteWorkflow = async (workflowId: string, decision: "approve" | "deny") => {
    setSubmittingId(workflowId + decision)
    try {
      const res = await authFetch(`/workflows/${workflowId}/votes`, {
        method: "POST",
        body: JSON.stringify({ decision }),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to submit vote.")
      }
      await loadWorkflows()
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to submit vote right now.")
    } finally {
      setSubmittingId("")
    }
  }

  const voteDeletionProposal = async (proposalId: string, decision: "approve" | "deny") => {
    setSubmittingId(`deletion:${proposalId}:${decision}`)
    try {
      const res = await authFetch(`/workflow-deletion-proposals/${proposalId}/votes`, {
        method: "POST",
        body: JSON.stringify({ decision }),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to submit deletion vote.")
      }
      await loadWorkflows()
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to submit deletion vote right now.")
    } finally {
      setSubmittingId("")
    }
  }

  const voteEditProposal = async (proposalId: string, decision: "approve" | "deny") => {
    setSubmittingId(`edit:${proposalId}:${decision}`)
    try {
      const res = await authFetch(`/workflow-edit-proposals/${proposalId}/votes`, {
        method: "POST",
        body: JSON.stringify({ decision }),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to submit workflow edit vote.")
      }
      await loadWorkflows()
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to submit workflow edit vote right now.")
    } finally {
      setSubmittingId("")
    }
  }

  const forceApprove = async (workflowId: string) => {
    setSubmittingId(workflowId + "force")
    try {
      const res = await authFetch(`/admin/workflows/${workflowId}/force-approve`, {
        method: "POST",
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to force approve workflow.")
      }
      await loadWorkflows()
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to force approve workflow.")
    } finally {
      setSubmittingId("")
    }
  }

  const forceApproveEditProposal = async (proposalId: string) => {
    setSubmittingId(`edit:${proposalId}:force`)
    try {
      const res = await authFetch(`/admin/workflow-edit-proposals/${proposalId}/force-approve`, {
        method: "POST",
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to force approve workflow edit proposal.")
      }
      await loadWorkflows()
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to force approve workflow edit proposal.")
    } finally {
      setSubmittingId("")
    }
  }

  const forceApproveDeletionProposal = async (proposalId: string) => {
    setSubmittingId(`deletion:${proposalId}:force`)
    try {
      const res = await authFetch(`/admin/workflow-deletion-proposals/${proposalId}/force-approve`, {
        method: "POST",
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to force approve workflow deletion proposal.")
      }
      await loadWorkflows()
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to force approve workflow deletion proposal.")
    } finally {
      setSubmittingId("")
    }
  }

  const getDeletionTargetType = useCallback(
    (workflow: Workflow): WorkflowDeletionTargetType => {
      const appearsSeriesWorkflow =
        workflow.recurrence !== "one_time" ||
        activeWorkflows.some((candidate) => candidate.id !== workflow.id && candidate.series_id === workflow.series_id)
      return appearsSeriesWorkflow ? "series" : "workflow"
    },
    [activeWorkflows],
  )

  const hasPendingDeletionProposal = useCallback(
    (workflow: Workflow, targetType: WorkflowDeletionTargetType): boolean =>
      deletionProposals.some(
        (proposal) =>
          proposal.status === "pending" &&
          ((targetType === "series" &&
            proposal.target_type === "series" &&
            proposal.target_series_id === workflow.series_id) ||
            (targetType === "workflow" &&
              proposal.target_type === "workflow" &&
              proposal.target_workflow_id === workflow.id)),
      ),
    [deletionProposals],
  )

  const proposeDeletionFromActiveWorkflow = async (workflow: Workflow) => {
    const targetType = getDeletionTargetType(workflow)
    if (hasPendingDeletionProposal(workflow, targetType)) {
      setError(targetType === "series" ? "A pending deletion vote already exists for this series." : "A pending deletion vote already exists for this workflow.")
      return
    }

    setSubmittingId(`deletion:create:${workflow.id}`)
    try {
      const res = await authFetch("/voters/workflow-deletion-proposals", {
        method: "POST",
        body: JSON.stringify({
          workflow_id: workflow.id,
          target_type: targetType,
        }),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to create deletion proposal.")
      }
      await loadWorkflows()
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to create deletion proposal.")
    } finally {
      setSubmittingId("")
    }
  }

  const openWorkflowDetails = async (
    workflowId: string,
    workflow?: Workflow,
    source: DetailSource = "workflow-votes",
  ) => {
    setError("")
    setDetailSource(source)
    setDetailEditProposal(null)
    setDetailDeletionProposal(null)

    if (workflow) {
      setDetailWorkflow(workflow)
      setDetailLoading(false)
      setDetailOpen(true)
      return
    }

    const existing = workflows.find((item) => item.id === workflowId)
    if (existing) {
      setDetailWorkflow(existing)
      setDetailLoading(false)
      setDetailOpen(true)
      return
    }

    setDetailWorkflow(null)
    setDetailLoading(true)
    setDetailOpen(true)

    try {
      const res = await authFetch(`/voters/workflows/${workflowId}`)
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to load workflow details.")
      }
      const workflowDetails = (await res.json()) as Workflow
      setDetailWorkflow(workflowDetails)
    } catch (err) {
      setDetailOpen(false)
      setError(err instanceof Error ? err.message : "Unable to load workflow details.")
    } finally {
      setDetailLoading(false)
    }
  }

  const openEditProposalDetails = useCallback((proposal: WorkflowEditProposal) => {
    setError("")
    setDetailSource("edit-votes")
    setDetailEditProposal(proposal)
    setDetailDeletionProposal(null)
    setDetailWorkflow(buildEditProposalPreviewWorkflow(proposal))
    setDetailLoading(false)
    setDetailOpen(true)
  }, [])

  const openDeletionProposalDetails = useCallback(
    async (proposal: WorkflowDeletionProposal) => {
      setError("")
      setDetailSource("deletion-votes")
      setDetailEditProposal(null)
      setDetailDeletionProposal(proposal)
      setDetailWorkflow(null)
      setDetailLoading(true)
      setDetailOpen(true)

      if (!proposal.preview_workflow_id) {
        setDetailWorkflow(buildDeletionProposalFallbackWorkflow(proposal))
        setDetailLoading(false)
        return
      }

      try {
        const res = await authFetch(`/voters/workflows/${proposal.preview_workflow_id}`)
        if (!res.ok) {
          const text = await res.text()
          throw new Error(text || "Unable to load deletion proposal details.")
        }
        const workflowDetails = (await res.json()) as Workflow
        setDetailWorkflow(workflowDetails)
      } catch (err) {
        setDetailWorkflow(buildDeletionProposalFallbackWorkflow(proposal))
        setError(err instanceof Error ? err.message : "Unable to load deletion proposal details.")
      } finally {
        setDetailLoading(false)
      }
    },
    [authFetch],
  )

  const pendingCount = useMemo(() => workflows.filter((workflow) => workflow.status === "pending").length, [workflows])
  const pendingEditCount = useMemo(
    () => editProposals.filter((proposal) => proposal.status === "pending").length,
    [editProposals],
  )
  const pendingDeletionCount = useMemo(
    () => deletionProposals.filter((proposal) => proposal.status === "pending").length,
    [deletionProposals],
  )

  const filteredWorkflows = useMemo(() => {
    const s = workflowSearch.trim().toLowerCase()
    if (!s) return workflows
    return workflows.filter((w) => w.title.toLowerCase().includes(s))
  }, [workflows, workflowSearch])

  const filteredEditProposals = useMemo(() => {
    const s = editSearch.trim().toLowerCase()
    if (!s) return editProposals
    return editProposals.filter((proposal) =>
      proposal.workflow_title.toLowerCase().includes(s) ||
      (proposal.workflow_description || "").toLowerCase().includes(s) ||
      proposal.status.toLowerCase().includes(s)
    )
  }, [editProposals, editSearch])

  const filteredDeletionProposals = useMemo(() => {
    const s = deletionSearch.trim().toLowerCase()
    if (!s) return deletionProposals
    return deletionProposals.filter((p) =>
      (p.target_workflow_title || "").toLowerCase().includes(s) ||
      p.target_type.toLowerCase().includes(s) ||
      (p.reason || "").toLowerCase().includes(s)
    )
  }, [deletionProposals, deletionSearch])

  if (status === "loading" || initialLoading) {
    return (
      <div className="flex items-center justify-center min-h-[70vh]">
        <div className="animate-spin rounded-full h-12 w-12 border-t-2 border-b-2 border-[#eb6c6c]"></div>
      </div>
    )
  }

  if (!canVote) {
    return (
      <div className="container mx-auto space-y-4">
        <Card>
          <CardHeader className="pb-card">
            <CardTitle>Voter Access Required</CardTitle>
            <CardDescription>
              Your account is not approved for voter access yet. Admins can grant this in the admin panel.
            </CardDescription>
          </CardHeader>
        </Card>
      </div>
    )
  }

  return (
    <Tabs value={activeTab} onValueChange={(value) => handleTabChange(value as VoterTab)}>
      <PageHeader
        title="Voter Panel"
        tabs={
          <TabsList className={pageTabsListClass}>
            <TabsTrigger value="workflow-votes">Workflow Votes ({pendingCount})</TabsTrigger>
            <TabsTrigger value="edit-votes">Edit Votes ({pendingEditCount})</TabsTrigger>
            <TabsTrigger value="deletion-votes">Deletion Votes ({pendingDeletionCount})</TabsTrigger>
            <TabsTrigger value="active-workflows">Active Workflows</TabsTrigger>
          </TabsList>
        }
      />
      <div className="container mx-auto space-y-6">
        {error && (
          <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
            <AlertTriangle className="h-4 w-4 flex-shrink-0" />
            <span>{error}</span>
          </div>
        )}

        <TabsContent value="workflow-votes">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Vote className="h-5 w-5" />
                Workflow Votes
              </CardTitle>
              <CardDescription>
                Pending proposals: <span className="font-medium">{pendingCount}</span>
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="relative">
                <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                <Input
                  placeholder="Search proposals..."
                  value={workflowSearch}
                  onChange={(e) => setWorkflowSearch(e.target.value)}
                  className="pl-9"
                />
              </div>
              {filteredWorkflows.length === 0 ? (
                <p className="text-sm text-muted-foreground">No workflows available for voting.</p>
              ) : (
                <div className="space-y-4">
                  {filteredWorkflows.map((workflow) => {
                    const pending = workflow.status === "pending"
                    const myDecision = workflow.votes.my_decision

                    return (
                      <Card
                        key={workflow.id}
                        className="cursor-pointer transition-colors hover:bg-muted/30"
                        onClick={() => openWorkflowDetails(workflow.id, workflow, "workflow-votes")}
                      >
                        <CardContent className="p-4 space-y-3">
                          <div className="flex flex-wrap items-center justify-between gap-3">
                            <div>
                              <h3 className="font-semibold">{workflow.title}</h3>
                            </div>
                            <Badge variant={pending ? "outline" : workflow.status === "approved" || workflow.status === "blocked" ? "default" : "secondary"}>
                              {formatWorkflowDisplayStatus(workflow)}
                            </Badge>
                          </div>

                          <p className="text-sm text-muted-foreground">{workflow.description}</p>

                          <div className="grid gap-2 text-xs text-muted-foreground md:grid-cols-3">
                            <span>
                              Votes: {workflow.votes.approve} approve / {workflow.votes.deny} deny ({workflow.votes.votes_cast}/{workflow.votes.total_voters})
                            </span>
                            <span>Quorum threshold: {workflow.votes.quorum_threshold}</span>
                            <span>Start: {new Date(workflow.start_at * 1000).toLocaleString()}</span>
                            {workflow.supervisor_required && (
                              <span>Supervisor: {workflow.supervisor_title || workflow.supervisor_organization || "Assigned"}</span>
                            )}
                          </div>

                          {pending && workflow.votes.quorum_reached && (
                            <div className="flex items-center gap-2 text-xs text-muted-foreground">
                              <Clock3 className="h-3 w-3" />
                              <span>Countdown: {countdownText(workflow.votes.finalize_at)}</span>
                            </div>
                          )}

                          <div className="flex flex-wrap items-center gap-2">
                            {myDecision && <Badge variant="secondary">Your vote: {formatStatusLabel(myDecision)}</Badge>}
                            {workflow.votes.decision && <Badge variant="secondary">Decision: {formatStatusLabel(workflow.votes.decision)}</Badge>}
                          </div>

                          {pending && (
                            <div className="flex flex-wrap gap-2 pt-1">
                              <Button
                                className="w-full sm:w-auto"
                                size="sm"
                                onClick={(e) => {
                                  e.stopPropagation()
                                  void voteWorkflow(workflow.id, "approve")
                                }}
                                disabled={Boolean(submittingId)}
                              >
                                {submittingId === workflow.id + "approve" ? "Submitting..." : "Approve"}
                              </Button>
                              <Button
                                className="w-full sm:w-auto"
                                size="sm"
                                variant="outline"
                                onClick={(e) => {
                                  e.stopPropagation()
                                  void voteWorkflow(workflow.id, "deny")
                                }}
                                disabled={Boolean(submittingId)}
                              >
                                {submittingId === workflow.id + "deny" ? "Submitting..." : "Deny"}
                              </Button>
                              {user?.isAdmin && (
                                <Button
                                  className="w-full sm:w-auto"
                                  size="sm"
                                  variant="secondary"
                                  onClick={(e) => {
                                    e.stopPropagation()
                                    void forceApprove(workflow.id)
                                  }}
                                  disabled={Boolean(submittingId)}
                                >
                                  {submittingId === workflow.id + "force" ? "Submitting..." : "Force Approve"}
                                </Button>
                              )}
                            </div>
                          )}
                        </CardContent>
                      </Card>
                    )
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="edit-votes">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Vote className="h-5 w-5" />
                Workflow Edit Votes
              </CardTitle>
              <CardDescription>
                Pending edit proposals: <span className="font-medium">{pendingEditCount}</span>
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="relative">
                <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                <Input
                  placeholder="Search edit proposals..."
                  value={editSearch}
                  onChange={(e) => setEditSearch(e.target.value)}
                  className="pl-9"
                />
              </div>
              {filteredEditProposals.length === 0 ? (
                <p className="text-sm text-muted-foreground">No workflow edit proposals available.</p>
              ) : (
                <div className="space-y-4">
                  {filteredEditProposals.map((proposal) => {
                    const pending = proposal.status === "pending"

                    return (
                      <Card
                        key={proposal.id}
                        className="cursor-pointer transition-colors hover:bg-muted/30"
                        onClick={() => openEditProposalDetails(proposal)}
                      >
                        <CardContent className="p-4 space-y-3">
                          <div className="flex flex-wrap items-center justify-between gap-3">
                            <div>
                              <h3 className="font-semibold">{proposal.workflow_title}</h3>
                            </div>
                            <Badge variant={pending ? "outline" : proposal.status === "approved" ? "default" : "secondary"}>
                              {formatStatusLabel(proposal.status)}
                            </Badge>
                          </div>

                          <p className="text-sm text-muted-foreground">{proposal.workflow_description}</p>

                          <div className="grid gap-2 text-xs text-muted-foreground md:grid-cols-3">
                            <span>
                              Votes: {proposal.votes.approve} approve / {proposal.votes.deny} deny ({proposal.votes.votes_cast}/{proposal.votes.total_voters})
                            </span>
                            <span>Quorum threshold: {proposal.votes.quorum_threshold}</span>
                            <span>Recurrence: {proposal.recurrence}</span>
                          </div>
                          <div className="grid gap-2 text-xs text-muted-foreground md:grid-cols-3">
                            <span>Total bounty: {proposal.total_bounty}</span>
                            <span>Weekly requirement: {proposal.weekly_bounty_requirement}</span>
                            <span>Created: {new Date(proposal.created_at * 1000).toLocaleString()}</span>
                          </div>

                          {pending && proposal.votes.quorum_reached && (
                            <div className="flex items-center gap-2 text-xs text-muted-foreground">
                              <Clock3 className="h-3 w-3" />
                              <span>Countdown: {countdownText(proposal.votes.finalize_at)}</span>
                            </div>
                          )}

                          <div className="flex flex-wrap items-center gap-2">
                            {proposal.votes.my_decision && <Badge variant="secondary">Your vote: {formatStatusLabel(proposal.votes.my_decision)}</Badge>}
                            {proposal.votes.decision && <Badge variant="secondary">Decision: {formatStatusLabel(proposal.votes.decision)}</Badge>}
                          </div>

                          {pending && (
                            <div className="flex flex-wrap gap-2 pt-1">
                              <Button
                                className="w-full sm:w-auto"
                                size="sm"
                                onClick={(e) => {
                                  e.stopPropagation()
                                  void voteEditProposal(proposal.id, "approve")
                                }}
                                disabled={Boolean(submittingId)}
                              >
                                {submittingId === `edit:${proposal.id}:approve` ? "Submitting..." : "Approve"}
                              </Button>
                              <Button
                                className="w-full sm:w-auto"
                                size="sm"
                                variant="outline"
                                onClick={(e) => {
                                  e.stopPropagation()
                                  void voteEditProposal(proposal.id, "deny")
                                }}
                                disabled={Boolean(submittingId)}
                              >
                                {submittingId === `edit:${proposal.id}:deny` ? "Submitting..." : "Deny"}
                              </Button>
                              {user?.isAdmin && (
                                <Button
                                  className="w-full sm:w-auto"
                                  size="sm"
                                  variant="secondary"
                                  onClick={(e) => {
                                    e.stopPropagation()
                                    void forceApproveEditProposal(proposal.id)
                                  }}
                                  disabled={Boolean(submittingId)}
                                >
                                  {submittingId === `edit:${proposal.id}:force` ? "Submitting..." : "Force Approve"}
                                </Button>
                              )}
                            </div>
                          )}
                        </CardContent>
                      </Card>
                    )
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="deletion-votes">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Vote className="h-5 w-5" />
                Workflow Deletion Votes
              </CardTitle>
              <CardDescription>
                Pending deletion proposals: <span className="font-medium">{pendingDeletionCount}</span>
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="relative">
                <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                <Input
                  placeholder="Search deletion proposals..."
                  value={deletionSearch}
                  onChange={(e) => setDeletionSearch(e.target.value)}
                  className="pl-9"
                />
              </div>
              {filteredDeletionProposals.length === 0 ? (
                <p className="text-sm text-muted-foreground">No workflow deletion proposals available.</p>
              ) : (
                <div className="space-y-4">
                  {filteredDeletionProposals.map((proposal) => {
                    const pending = proposal.status === "pending"
                    return (
                      <Card
                        key={proposal.id}
                        className="cursor-pointer transition-colors hover:bg-muted/30"
                        onClick={() => void openDeletionProposalDetails(proposal)}
                      >
                        <CardContent className="p-4 space-y-3">
                          <div className="flex flex-wrap items-center justify-between gap-3">
                            <div>
                              <h3 className="font-semibold">
                                {proposal.target_workflow_title || (proposal.target_type === "series" ? "Series Deletion" : "Workflow Deletion")}
                              </h3>
                              <p className="text-xs text-muted-foreground">
                                {proposal.target_type === "series" ? "Entire Series" : "Single Workflow"}
                              </p>
                            </div>
                            <Badge variant={pending ? "outline" : proposal.status === "approved" ? "default" : "secondary"}>
                              {formatStatusLabel(proposal.status)}
                            </Badge>
                          </div>

                          {proposal.reason && (
                            <p className="text-sm text-muted-foreground">{proposal.reason}</p>
                          )}
                          <div className="grid gap-2 text-xs text-muted-foreground md:grid-cols-3">
                            <span>
                              Votes: {proposal.votes.approve} approve / {proposal.votes.deny} deny ({proposal.votes.votes_cast}/{proposal.votes.total_voters})
                            </span>
                            <span>Quorum threshold: {proposal.votes.quorum_threshold}</span>
                            <span>Created: {new Date(proposal.created_at * 1000).toLocaleString()}</span>
                          </div>

                          {pending && proposal.votes.quorum_reached && (
                            <div className="flex items-center gap-2 text-xs text-muted-foreground">
                              <Clock3 className="h-3 w-3" />
                              <span>Countdown: {countdownText(proposal.votes.finalize_at)}</span>
                            </div>
                          )}

                          <div className="flex flex-wrap items-center gap-2">
                            {proposal.votes.my_decision && <Badge variant="secondary">Your vote: {formatStatusLabel(proposal.votes.my_decision)}</Badge>}
                            {proposal.votes.decision && <Badge variant="secondary">Decision: {formatStatusLabel(proposal.votes.decision)}</Badge>}
                          </div>

                          {pending && (
                            <div className="flex flex-wrap gap-2 pt-1">
                              <Button
                                className="w-full sm:w-auto"
                                size="sm"
                                onClick={(e) => {
                                  e.stopPropagation()
                                  void voteDeletionProposal(proposal.id, "approve")
                                }}
                                disabled={Boolean(submittingId)}
                              >
                                {submittingId === `deletion:${proposal.id}:approve` ? "Submitting..." : "Approve"}
                              </Button>
                              <Button
                                className="w-full sm:w-auto"
                                size="sm"
                                variant="outline"
                                onClick={(e) => {
                                  e.stopPropagation()
                                  void voteDeletionProposal(proposal.id, "deny")
                                }}
                                disabled={Boolean(submittingId)}
                              >
                                {submittingId === `deletion:${proposal.id}:deny` ? "Submitting..." : "Deny"}
                              </Button>
                              {user?.isAdmin && (
                                <Button
                                  className="w-full sm:w-auto"
                                  size="sm"
                                  variant="secondary"
                                  onClick={(e) => {
                                    e.stopPropagation()
                                    void forceApproveDeletionProposal(proposal.id)
                                  }}
                                  disabled={Boolean(submittingId)}
                                >
                                  {submittingId === `deletion:${proposal.id}:force` ? "Submitting..." : "Force Approve"}
                                </Button>
                              )}
                            </div>
                          )}
                        </CardContent>
                      </Card>
                    )
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="active-workflows">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                Active Workflows
                <InfoTip>Active workflows that can be targeted by voter deletion proposals.</InfoTip>
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              {activeWorkflows.length === 0 ? (
                <p className="text-sm text-muted-foreground">No active workflows available right now.</p>
              ) : (
                activeWorkflows.map((workflow) => (
                  <Card
                    key={`active-${workflow.id}`}
                    className="cursor-pointer transition-colors hover:bg-muted/30"
                    onClick={() => openWorkflowDetails(workflow.id, undefined, "active-workflows")}
                  >
                    <CardContent className="p-4 space-y-2">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <h4 className="font-semibold">{workflow.title}</h4>
                        <Badge>{formatWorkflowDisplayStatus(workflow)}</Badge>
                      </div>
                      <p className="text-sm text-muted-foreground">{workflow.description}</p>
                      <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
                        <span>Start: {new Date(workflow.start_at * 1000).toLocaleString()}</span>
                      </div>
                    </CardContent>
                  </Card>
                ))
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <WorkflowDetailsModal
          workflow={detailWorkflow}
          open={detailOpen}
          onOpenChange={(open) => {
            setDetailOpen(open)
            if (!open) {
              setDetailEditProposal(null)
              setDetailDeletionProposal(null)
            }
          }}
          loading={detailLoading}
          hideSubmissionData={detailSource !== "active-workflows"}
          renderWorkflowActions={
            detailSource === "active-workflows"
              ? (workflow) => {
                  const targetType = getDeletionTargetType(workflow)
                  const pending = hasPendingDeletionProposal(workflow, targetType)
                  const createSubmitting = submittingId === `deletion:create:${workflow.id}`
                  return (
                    <div className="space-y-2 rounded-md border bg-secondary/30 p-3">
                      <p className="text-xs text-muted-foreground">
                        {targetType === "series"
                          ? "Deletion proposal will target the full workflow series."
                          : "Deletion proposal will target only this workflow."}
                      </p>
                      <Button
                        className="w-full sm:w-auto"
                        size="sm"
                        onClick={() => void proposeDeletionFromActiveWorkflow(workflow)}
                        disabled={Boolean(submittingId) || pending}
                      >
                        {createSubmitting
                          ? "Submitting..."
                          : pending
                            ? targetType === "series"
                              ? "Series Deletion Proposed"
                              : "Workflow Deletion Proposed"
                            : "Propose Deletion Vote"}
                      </Button>
                    </div>
                  )
                }
              : detailSource === "edit-votes" && detailEditProposal
                ? () => (
                    <div className="space-y-2 rounded-md border bg-secondary/30 p-3 text-sm">
                      <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                        <span>
                          Votes: {detailEditProposal.votes.approve} approve / {detailEditProposal.votes.deny} deny (
                          {detailEditProposal.votes.votes_cast}/{detailEditProposal.votes.total_voters})
                        </span>
                        <span>Created: {new Date(detailEditProposal.created_at * 1000).toLocaleString()}</span>
                      </div>
                      {detailEditProposal.reason ? (
                        <p className="whitespace-pre-wrap">{detailEditProposal.reason}</p>
                      ) : (
                        <p className="text-muted-foreground">No proposal reason provided.</p>
                      )}
                    </div>
                  )
                : detailSource === "deletion-votes" && detailDeletionProposal
                  ? () => (
                      <div className="space-y-2 rounded-md border bg-secondary/30 p-3 text-sm">
                        <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                          <span>Target: {detailDeletionProposal.target_type === "series" ? "Entire Series" : "Single Workflow"}</span>
                          <span>
                            Votes: {detailDeletionProposal.votes.approve} approve / {detailDeletionProposal.votes.deny} deny (
                            {detailDeletionProposal.votes.votes_cast}/{detailDeletionProposal.votes.total_voters})
                          </span>
                          <span>Created: {new Date(detailDeletionProposal.created_at * 1000).toLocaleString()}</span>
                        </div>
                        {detailDeletionProposal.reason ? (
                          <p className="whitespace-pre-wrap">{detailDeletionProposal.reason}</p>
                        ) : (
                          <p className="text-muted-foreground">No proposal reason provided.</p>
                        )}
                      </div>
                    )
                  : undefined
          }
        />
      </div>
    </Tabs>
  )
}
