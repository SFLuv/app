"use client"

import React, { useEffect, useMemo, useRef, useState } from "react"
import { SfluvQRCode, type SfluvQRCodeHandle } from "@/components/ui/sfluv-qr-code"
import { EditMerchantLocationModal } from "@/components/admin/edit-merchant-location-modal"
import { BalancesPanel } from "@/components/admin/balances-panel"
import { buildMerchantSendQrValue } from "@/lib/redeem-link"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { useApp } from "@/context/AppProvider"
import { useMerchants } from "@/hooks/api/use-merchants"
import { useToast } from "@/hooks/use-toast"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { PageHeader, pageTabsListClass } from "@/components/page-header"
import { Badge, badgeVariants } from "@/components/ui/badge"
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { buildCredentialBadgeDataUrl, buildCredentialLabelMap, formatCredentialLabel } from "@/lib/credential-labels"
import { CredentialPicker, credentialDescendants } from "@/components/credentials/credential-picker"
import { formatStatusLabel } from "@/lib/status-labels"
import { formatWorkflowDisplayStatus } from "@/lib/workflow-status"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Calendar } from "@/components/ui/calendar"
import { cn } from "@/lib/utils"
import {
  Coins,
  ArrowUpDown,
  ArrowUp,
  ArrowDown,
  Users,
  FileCheck,
  Building2,
  Mail,
  Phone,
  MapPin,
  Check,
  X,
  Loader2,
  CreditCard,
  Wallet,
  Plus,
  Eye,
  EyeOff,
  QrCode,
  Download,
  CalendarIcon,
  Leaf,
  AlertTriangle,
  Search,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Copy,
  BarChart3,
  FlaskConical,
  ShieldCheck,
  Server,
} from "lucide-react"
import { useLocation } from "@/context/LocationProvider"
import { AuthedLocation, UpdateLocationApprovalRequest } from "@/types/location"
import { AppWallet } from "@/lib/wallets/wallets"
import { useChainConfig } from "@/context/ChainConfigProvider"
import { Affiliate } from "@/types/affiliate"
import { Proposer } from "@/types/proposer"
import { Improver } from "@/types/improver"
import { Supervisor } from "@/types/supervisor"
import { IssuerRecord, IssuerWithScopes } from "@/types/issuer"
import {
  AdminWorkflowListItem,
  AdminWorkflowListResponse,
  CredentialVisibility,
  CredentialType,
  GlobalCredentialType,
  Workflow,
  WorkflowSeriesClaimant,
  WorkflowSeriesClaimRevokeResult,
} from "@/types/workflow"
import { Event, EventsStatus } from "@/types/event"
import { AddVolunteerEventModal, type VolunteerEventDraft, type WaiverOption } from "@/components/events/add-volunteer-event-modal"
import { VolunteerEventsManager, type ManagedVolunteerEvent } from "@/components/events/volunteer-events-manager"
import { SurveysManager } from "@/components/surveys/surveys-manager"
import { DrainFaucetModal } from "@/components/events/drain-faucet-modal"
import { OrganizationManagement } from "@/components/admin/organization-management"
import { WorkflowDetailsModal } from "@/components/workflows/workflow-details-modal"
import { AdminAnalyticsPanel } from "@/components/admin/admin-analytics-panel"
import { MerchantPayoutsPanel } from "@/components/admin/merchant-payouts-panel"
import { BetaFeaturesPanel } from "@/components/admin/beta-features-panel"
import { ProtocolPanel } from "@/components/admin/protocol-panel"
import type { W9AdminOverview } from "@/types/w9"
import { UserW9Section } from "@/components/admin/user-w9-section"
import { EscrowBreakdown } from "@/components/admin/escrow-breakdown"
import { AdminSectionTabs } from "@/components/admin/admin-section-tabs"
import { MerchantPinReset } from "@/components/admin/merchant-pin-reset"
import type { ClientVersionUserCountResponse, UserResponse } from "@/types/server"

// Mock PayPal accounts
const mockPaypalAccounts = [
  {
    id: "paypal-1",
    email: "admin@sfluv.com",
    name: "SFLuv Admin Account",
    isVerified: true,
    isDefault: true,
  },
  {
    id: "paypal-2",
    email: "business@sfluv.com",
    name: "SFLuv Business Account",
    isVerified: true,
    isDefault: false,
  },
]

// Setup is approval with the listing held back: everything an approved
// merchant has, but off the map and public lists until they are ready.
type ApprovalStatus = "pending" | "setup" | "approved" | "rejected"

const approvalToStatus = (location: Pick<AuthedLocation, "approval" | "in_setup">): ApprovalStatus => {
  if (location.approval === true) return location.in_setup ? "setup" : "approved"
  if (location.approval === false) return "rejected"
  return "pending"
}

const statusToApproval = (status: ApprovalStatus): boolean | null => {
  if (status === "approved" || status === "setup") return true
  if (status === "rejected") return false
  return null
}

type AdminWorkflowSeriesGroup = {
  seriesId: string
  workflows: AdminWorkflowListItem[]
}

/** The Admin Panel's tabs. */
const ADMIN_TABS = ["events", "users", "analytics", "merchants", "organizations", "workflows", "infrastructure"]

/** The sections (sub-tabs) inside a tab; the first is where the tab opens. */
const ADMIN_SECTIONS: Record<string, string[]> = {
  users: ["all", "improvers"],
  merchants: ["locations", "payouts"],
  workflows: ["workflows", "credential-types"],
  events: ["events", "surveys"],
  infrastructure: ["balances", "protocol", "beta"],
}

/**
 * Tabs that were folded into others, so old links and bookmarks still land in
 * the right place. (Partners moved out to the Website page.)
 */
const FOLDED_ADMIN_TABS: Record<string, { tab: string; section?: string }> = {
  improvers: { tab: "users", section: "improvers" },
  w9: { tab: "analytics" },
  payouts: { tab: "merchants", section: "payouts" },
  "credential-types": { tab: "workflows", section: "credential-types" },
  balances: { tab: "infrastructure", section: "balances" },
  protocol: { tab: "infrastructure", section: "protocol" },
  beta: { tab: "infrastructure", section: "beta" },
}

const resolveAdminTab = (tab: string | null, section?: string | null): { tab: string; section?: string } | null => {
  if (!tab) return null
  if (FOLDED_ADMIN_TABS[tab]) return FOLDED_ADMIN_TABS[tab]
  if (!ADMIN_TABS.includes(tab)) return null
  return { tab, section: section && ADMIN_SECTIONS[tab]?.includes(section) ? section : undefined }
}

type AdminUsersResponse = {
  users: UserResponse[]
  total: number
  page: number
  count: number
  client_version_options?: string[]
  client_version_counts?: ClientVersionUserCountResponse[]
}

type AdminUserRoleFlag =
  | "is_admin"
  | "is_merchant"
  | "is_organizer"
  | "is_improver"
  | "is_proposer"
  | "is_voter"
  | "is_issuer"
  | "is_supervisor"
  | "is_affiliate"

const adminUserRoleFields: Array<{ flag: AdminUserRoleFlag; label: string }> = [
  { flag: "is_admin", label: "Admin" },
  { flag: "is_merchant", label: "Merchant" },
  { flag: "is_organizer", label: "Organizer" },
  { flag: "is_improver", label: "Improver" },
  { flag: "is_proposer", label: "Proposer" },
  { flag: "is_voter", label: "Voter" },
  { flag: "is_issuer", label: "Issuer" },
  { flag: "is_supervisor", label: "Supervisor" },
  { flag: "is_affiliate", label: "Affiliate" },
]

const getAdminUserRoleLabels = (adminUser: UserResponse): string[] =>
  adminUserRoleFields
    .filter(({ flag }) => Boolean(adminUser[flag]))
    .map(({ label }) => label)

const formatAdminUserDateTime = (value?: string | null): string => {
  if (!value) return "Not set"
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return "Not set"
  return date.toLocaleString()
}

const splitAdminUserVersionFilter = (value: string): string[] =>
  value
    .split(",")
    .map((entry) => entry.trim())
    .filter(Boolean)

const getAdminUserLatestClientDevice = (adminUser: UserResponse) =>
  [...(adminUser.client_devices || [])].sort((a, b) => {
    const aTime = new Date(a.last_seen_at).getTime()
    const bTime = new Date(b.last_seen_at).getTime()
    return (Number.isFinite(bTime) ? bTime : 0) - (Number.isFinite(aTime) ? aTime : 0)
  })[0]

const getAdminUserClientVersionSummary = (adminUser: UserResponse): string => {
  const latest = getAdminUserLatestClientDevice(adminUser)
  if (!latest) return "Unknown"
  return latest.version_label || latest.version || "Unknown"
}

const getAdminUsersVersionFilterValue = (count: ClientVersionUserCountResponse): string =>
  count.unknown ? "" : count.version_label || count.version || ""

const maxCredentialBadgeUploadBytes = 2 * 1024 * 1024
const maxCredentialBadgeUploadLabel = "2MB"
const credentialTypesPageSize = 5

const credentialVisibilityOptions: Array<{
  value: CredentialVisibility
  label: string
  description: string
}> = [
  {
    value: "public",
    label: "Public",
    description: "Any improver can request this credential at any time.",
  },
  {
    value: "unlisted",
    label: "Unlisted",
    description: "Only requestable via a direct /improvers/join link.",
  },
  {
    value: "private",
    label: "Private",
    description: "Never requestable by improvers.",
  },
]

const normalizeCredentialVisibility = (value?: string | null): CredentialVisibility => {
  if (value === "private" || value === "unlisted") return value
  return "public"
}

const getCredentialVisibilityLabel = (value?: string | null): string => {
  const visibility = normalizeCredentialVisibility(value)
  const option = credentialVisibilityOptions.find((candidate) => candidate.value === visibility)
  return option?.label || "Public"
}

const getCredentialVisibilityBadgeClassName = (value?: string | null): string => {
  const visibility = normalizeCredentialVisibility(value)
  if (visibility === "private") return "border-red-300 text-red-700 bg-red-50 dark:border-red-900/60 dark:text-red-300 dark:bg-red-950/30"
  if (visibility === "unlisted") return "border-amber-300 text-amber-700 bg-amber-50 dark:border-amber-900/60 dark:text-amber-300 dark:bg-amber-950/30"
  return "border-emerald-300 text-emerald-700 bg-emerald-50 dark:border-emerald-900/60 dark:text-emerald-300 dark:bg-emerald-950/30"
}

export default function AdminPage() {
  const { user, wallets, authFetch, status } = useApp()
  const { getAuthedMapLocations, authedMapLocations} = useLocation()
  const chainConfig = useChainConfig()
  const tokenSymbol = chainConfig.tokenSymbol
  const hasByusdToken = Boolean(chainConfig.byusdTokenAddress)
  const canUseZapper = Boolean(chainConfig.zapperContractAddress)
  const { toast } = useToast()
  const pathname = usePathname()
  const router = useRouter()
  const searchParams = useSearchParams()

  const readQueryNumber = (key: string, fallback: number) => {
    const rawValue = searchParams.get(key)
    if (rawValue === null || rawValue.trim() === "") return fallback
    const raw = Number(rawValue)
    if (!Number.isFinite(raw)) return fallback
    return raw >= 0 ? raw : fallback
  }

  const readQueryBoolean = (key: string, fallback: boolean) => {
    const raw = searchParams.get(key)
    if (raw === "true") return true
    if (raw === "false") return false
    return fallback
  }

  const readQueryText = (key: string, fallback: string) => {
    const raw = searchParams.get(key)
    return raw === null ? fallback : raw
  }

  const tabFromQuery = resolveAdminTab(searchParams.get("tab"), searchParams.get("section"))

  // Global wallet selection
  const [selectedWallet, setSelectedWallet] = useState<AppWallet | null>(null)
  const [selectedWalletBYUSDBalance, setSelectedWalletBYUSDBalance] = useState<number>(0)
  const [selectedWalletSFLUVBalance, setSelectedWalletSFLUVBalance] = useState<number>(0)


  const [w9Overview, setW9Overview] = useState<W9AdminOverview | null>(null)
  const [w9Loading, setW9Loading] = useState<boolean>(false)


  // Token management state
  const [amount, setAmount] = useState("")
  const [conversionType, setConversionType] = useState<"wrap" | "unwrap">("wrap")
  const [isProcessing, setIsProcessing] = useState(false)

  // PayPal conversion state
  const [paypalAmount, setPaypalAmount] = useState("")
  const [selectedPaypalAccount, setSelectedPaypalAccount] = useState<string>("")
  const [isConvertingToPaypal, setIsConvertingToPaypal] = useState(false)
  const [paypalAccounts, setPaypalAccounts] = useState(mockPaypalAccounts)

  // PayPal account modal state
  const [isPaypalModalOpen, setIsPaypalModalOpen] = useState(false)
  const [newPaypalEmail, setNewPaypalEmail] = useState("")
  const [newPaypalPassword, setNewPaypalPassword] = useState("")
  const [newPaypalFirstName, setNewPaypalFirstName] = useState("")
  const [newPaypalLastName, setNewPaypalLastName] = useState("")
  const [newPaypalPhone, setNewPaypalPhone] = useState("")
  const [newPaypalAccountName, setNewPaypalAccountName] = useState("")
  const [showPassword, setShowPassword] = useState(false)
  const [isConnectingPaypal, setIsConnectingPaypal] = useState(false)

  // Merchant review modal state
  const [selectedLocationForReview, setselectedLocationForReview] = useState<any>(null)
  const [isLocationReviewModalOpen, setisLocationReviewModalOpen] = useState(false)
  const [merchantStatusFilter, setMerchantStatusFilter] = useState<string>(readQueryText("merchant_status", "all"))
  const [merchantSearch, setMerchantSearch] = useState<string>(readQueryText("merchant_search", ""))
  const [merchantStatusDraft, setMerchantStatusDraft] = useState<ApprovalStatus>("pending")
  const [merchantModalSaving, setMerchantModalSaving] = useState<boolean>(false)
  const [merchantModalError, setMerchantModalError] = useState<string>("")
  const merchantQrRefs = useRef<Map<number, SfluvQRCodeHandle | null>>(new Map())
  const [openMerchantQrCardIds, setOpenMerchantQrCardIds] = useState<Set<number>>(new Set())

  // QR code generation state
  const [eventStartDate, setEventStartDate] = useState<Date>()
  const [eventEndDate, setEventEndDate] = useState<Date>()
  const [eventStartTime, setEventStartTime] = useState("")
  const [eventEndTime, setEventEndTime] = useState("")
  const [sfluvPerCode, setSfluvPerCode] = useState("")
  const [numberOfCodes, setNumberOfCodes] = useState("")
  const [isGeneratingCodes, setIsGeneratingCodes] = useState(false)
  const [generatedCodes, setGeneratedCodes] = useState<any[]>([])
  const [pendingLocations, setPendingLocations] = useState<AuthedLocation[]>([])
  const [faucetBalance, setFaucetBalance] = useState<string | bigint>("-")
  const [unallocatedBalance, setUnallocatedBalance] = useState<number | undefined>(undefined)
  const [activeTab, setActiveTab] = useState<string>(tabFromQuery?.tab ?? "merchants")
  const [adminSections, setAdminSections] = useState<Record<string, string>>(() =>
    tabFromQuery?.section ? { [tabFromQuery.tab]: tabFromQuery.section } : {},
  )
  const sectionOf = (tab: string) => adminSections[tab] ?? ADMIN_SECTIONS[tab]?.[0] ?? ""
  const setSectionOf = (tab: string, section: string) => setAdminSections((prev) => ({ ...prev, [tab]: section }))

  // Users
  const [adminUsers, setAdminUsers] = useState<UserResponse[]>([])
  const [adminUsersTotal, setAdminUsersTotal] = useState<number>(0)
  const [adminUsersPage, setAdminUsersPage] = useState<number>(readQueryNumber("users_page", 0))
  const [adminUsersCount] = useState<number>(20)
  const [adminUsersSearch, setAdminUsersSearch] = useState<string>(readQueryText("users_search", ""))
  const [adminUsersVersionFilter, setAdminUsersVersionFilter] = useState<string>(readQueryText("users_versions", ""))
  const [debouncedAdminUsersSearch, setDebouncedAdminUsersSearch] = useState<string>(adminUsersSearch)
  const [debouncedAdminUsersVersionFilter, setDebouncedAdminUsersVersionFilter] = useState<string>(adminUsersVersionFilter)
  const [adminUsersVersionOptions, setAdminUsersVersionOptions] = useState<string[]>([])
  const [adminUsersVersionCounts, setAdminUsersVersionCounts] = useState<ClientVersionUserCountResponse[]>([])
  const [adminUsersLoading, setAdminUsersLoading] = useState<boolean>(false)
  const [adminUsersError, setAdminUsersError] = useState<string>("")
  const [adminEmailExporting, setAdminEmailExporting] = useState<boolean>(false)
  const [selectedAdminUser, setSelectedAdminUser] = useState<UserResponse | null>(null)
  const [adminUserModalOpen, setAdminUserModalOpen] = useState<boolean>(false)

  // Events
  const [events, setEvents] = useState<Event[]>([])
  const [eventsStatus, setEventsStatus] = useState<EventsStatus>("loading")
  const [eventsError, setEventsError] = useState<string>("")
  const [eventsSearch, setEventsSearch] = useState<string>(readQueryText("events_search", ""))
  const [eventsPage, setEventsPage] = useState<number>(readQueryNumber("events_page", 0))
  const [eventsCount, setEventsCount] = useState<number>(readQueryNumber("events_count", 10))
  const [eventsExpired, setEventsExpired] = useState<boolean>(readQueryBoolean("events_expired", false))
  const [volunteerEventsReload, setVolunteerEventsReload] = useState(0)
  const [editingVolunteerEvent, setEditingVolunteerEvent] = useState<ManagedVolunteerEvent | null>(null)
  const [eventsModalOpen, setEventsModalOpen] = useState<boolean>(false)
  const [eventDetailModalOpen, setEventDetailModalOpen] = useState<boolean>(false)
  const [deleteEventError, setDeleteEventError] = useState<string | undefined>(undefined)
  const [eventDetailsEvent, setEventDetailsEvent] = useState<Event | undefined>(undefined)
  const [drainFaucetModalOpen, setDrainFaucetModalOpen] = useState<boolean>(false)
  const [drainFaucetError, setDrainFaucetError] = useState<boolean>(false)

  // Affiliates
  const [affiliates, setAffiliates] = useState<Affiliate[]>([])
  const [affiliatesError, setAffiliatesError] = useState<string>("")
  const [affiliateModalOpen, setAffiliateModalOpen] = useState<boolean>(false)
  // Sidebar badge: organizations with any pending role approval. Loaded once
  // for the badge count; the Organizations tab component owns the full list.
  const [orgPendingCount, setOrgPendingCount] = useState<number>(0)
  const [pendingEventCount, setPendingEventCount] = useState<number>(0)
  const [selectedAffiliate, setSelectedAffiliate] = useState<Affiliate | null>(null)
  const [affiliateNickname, setAffiliateNickname] = useState<string>("")
  const [affiliateWeeklyBalance, setAffiliateWeeklyBalance] = useState<string>("")
  const [affiliateBonus, setAffiliateBonus] = useState<string>("")
  const [affiliateUpdating, setAffiliateUpdating] = useState<boolean>(false)
  const [affiliateModalError, setAffiliateModalError] = useState<string>("")
  const [eventsOwnerFilter, setEventsOwnerFilter] = useState<string>(readQueryText("events_owner", "all"))
  const [affiliateStatusFilter, setAffiliateStatusFilter] = useState<string>(readQueryText("affiliate_status", "all"))
  const [affiliateStatusDraft, setAffiliateStatusDraft] = useState<Affiliate["status"]>("pending")
  const [affiliateSearch, setAffiliateSearch] = useState<string>(readQueryText("affiliate_search", ""))
  const [affiliatePage, setAffiliatePage] = useState<number>(readQueryNumber("affiliate_page", 0))

  // Proposers
  const [proposers, setProposers] = useState<Proposer[]>([])
  const [proposersError, setProposersError] = useState<string>("")
  const [proposerModalOpen, setProposerModalOpen] = useState<boolean>(false)
  const [selectedProposer, setSelectedProposer] = useState<Proposer | null>(null)
  const [proposerNickname, setProposerNickname] = useState<string>("")
  const [proposerUpdating, setProposerUpdating] = useState<boolean>(false)
  const [proposerModalError, setProposerModalError] = useState<string>("")
  const [proposerStatusFilter, setProposerStatusFilter] = useState<string>(readQueryText("proposer_status", "all"))
  const [proposerStatusDraft, setProposerStatusDraft] = useState<Proposer["status"]>("pending")
  const [proposerSearch, setProposerSearch] = useState<string>(readQueryText("proposer_search", ""))
  const [proposerPage, setProposerPage] = useState<number>(readQueryNumber("proposer_page", 0))

  // Improvers
  const [improvers, setImprovers] = useState<Improver[]>([])
  const [improversError, setImproversError] = useState<string>("")
  const [improverStatusFilter, setImproverStatusFilter] = useState<string>(readQueryText("improver_status", "all"))
  const [improverLookupLoading, setImproverLookupLoading] = useState<boolean>(false)
  const [pendingImproverCount, setPendingImproverCount] = useState<number>(0)
  // Which user's window is open, so a slow lookup for someone else is ignored.
  const adminUserModalIdRef = useRef<string | null>(null)
  const [selectedImprover, setSelectedImprover] = useState<Improver | null>(null)
  const [improverStatusDraft, setImproverStatusDraft] = useState<Improver["status"]>("pending")
  const [improverModalUpdating, setImproverModalUpdating] = useState<boolean>(false)
  const [improverModalError, setImproverModalError] = useState<string>("")
  const [improverCredentialDraft, setImproverCredentialDraft] = useState<string>("")
  const [credentialActionBusy, setCredentialActionBusy] = useState<string | null>(null)
  const [improverSearch, setImproverSearch] = useState<string>(readQueryText("improver_search", ""))
  const [improverPage, setImproverPage] = useState<number>(readQueryNumber("improver_page", 0))

  // Supervisors
  const [supervisors, setSupervisors] = useState<Supervisor[]>([])
  const [supervisorsError, setSupervisorsError] = useState<string>("")
  const [supervisorStatusFilter, setSupervisorStatusFilter] = useState<string>(readQueryText("supervisor_status", "all"))
  const [supervisorModalOpen, setSupervisorModalOpen] = useState<boolean>(false)
  const [selectedSupervisor, setSelectedSupervisor] = useState<Supervisor | null>(null)
  const [supervisorNickname, setSupervisorNickname] = useState<string>("")
  const [supervisorStatusDraft, setSupervisorStatusDraft] = useState<Supervisor["status"]>("pending")
  const [supervisorModalUpdating, setSupervisorModalUpdating] = useState<boolean>(false)
  const [supervisorModalError, setSupervisorModalError] = useState<string>("")
  const [supervisorSearch, setSupervisorSearch] = useState<string>(readQueryText("supervisor_search", ""))
  const [supervisorPage, setSupervisorPage] = useState<number>(readQueryNumber("supervisor_page", 0))

  // Issuer requests
  const [issuerRequests, setIssuerRequests] = useState<IssuerRecord[]>([])
  const [issuerRequestsError, setIssuerRequestsError] = useState<string>("")
  const [issuerRequestSaving, setIssuerRequestSaving] = useState<Record<string, boolean>>({})
  const [issuerRequestModalOpen, setIssuerRequestModalOpen] = useState<boolean>(false)
  const [selectedIssuerRequest, setSelectedIssuerRequest] = useState<IssuerRecord | null>(null)
  const [issuerRequestNickname, setIssuerRequestNickname] = useState<string>("")
  const [issuerRequestStatusDraft, setIssuerRequestStatusDraft] = useState<string>("pending")
  const [issuerRequestModalError, setIssuerRequestModalError] = useState<string>("")
  const [issuerStatusFilter, setIssuerStatusFilter] = useState<string>(readQueryText("issuer_status", "all"))
  const [issuerRequestSearch, setIssuerRequestSearch] = useState<string>(readQueryText("issuer_search", ""))
  const [issuerRequestPage, setIssuerRequestPage] = useState<number>(readQueryNumber("issuer_page", 0))

  // Issuer credential scopes
  const [issuers, setIssuers] = useState<IssuerWithScopes[]>([])
  const [issuersError, setIssuersError] = useState<string>("")
  const [issuerScopes, setIssuerScopes] = useState<CredentialType[]>([])
  const [issuerScopePicker, setIssuerScopePicker] = useState<string>("")
  const [issuerSaving, setIssuerSaving] = useState<boolean>(false)

  // Credential types
  const [credentialTypes, setCredentialTypes] = useState<GlobalCredentialType[]>([])
  const [credentialTypesError, setCredentialTypesError] = useState<string>("")
  const [newCredentialValue, setNewCredentialValue] = useState<string>("")
  const [newCredentialLabel, setNewCredentialLabel] = useState<string>("")
  const [newCredentialVisibility, setNewCredentialVisibility] = useState<CredentialVisibility>("public")
  const [newCredentialParent, setNewCredentialParent] = useState<string>("")
  const [credentialTypeSaving, setCredentialTypeSaving] = useState<boolean>(false)
  const [credentialTypeSearch, setCredentialTypeSearch] = useState<string>("")
  const [credentialTypePage, setCredentialTypePage] = useState<number>(0)
  const [credentialTypeModalOpen, setCredentialTypeModalOpen] = useState<boolean>(false)
  const [selectedCredentialType, setSelectedCredentialType] = useState<GlobalCredentialType | null>(null)
  const [credentialTypeDraftLabel, setCredentialTypeDraftLabel] = useState<string>("")
  const [credentialTypeDraftVisibility, setCredentialTypeDraftVisibility] = useState<CredentialVisibility>("public")
  const [credentialTypeDraftParent, setCredentialTypeDraftParent] = useState<string>("")
  const [credentialTypeDraftBadgeDataBase64, setCredentialTypeDraftBadgeDataBase64] = useState<string>("")
  const [credentialTypeDraftBadgeContentType, setCredentialTypeDraftBadgeContentType] = useState<string>("")
  const [credentialTypeDraftClearBadge, setCredentialTypeDraftClearBadge] = useState<boolean>(false)
  const [credentialTypeModalSaving, setCredentialTypeModalSaving] = useState<boolean>(false)
  const [credentialTypeModalError, setCredentialTypeModalError] = useState<string>("")

  // Workflows (admin)
  const [adminWorkflows, setAdminWorkflows] = useState<AdminWorkflowListItem[]>([])
  const [adminWorkflowsTotal, setAdminWorkflowsTotal] = useState<number>(0)
  const [adminWorkflowsPage, setAdminWorkflowsPage] = useState<number>(readQueryNumber("workflow_page", 0))
  const [adminWorkflowsCount] = useState<number>(20)
  const [adminWorkflowsSearch, setAdminWorkflowsSearch] = useState<string>(readQueryText("workflow_search", ""))
  const [adminWorkflowsIncludeArchived, setAdminWorkflowsIncludeArchived] = useState<boolean>(readQueryBoolean("workflow_include_archived", false))
  const [adminWorkflowsError, setAdminWorkflowsError] = useState<string>("")
  const [adminWorkflowDetail, setAdminWorkflowDetail] = useState<Workflow | null>(null)
  const [adminWorkflowDetailOpen, setAdminWorkflowDetailOpen] = useState<boolean>(false)
  const [adminWorkflowDetailLoading, setAdminWorkflowDetailLoading] = useState<boolean>(false)
  const [adminSeriesCardIndexById, setAdminSeriesCardIndexById] = useState<Record<string, number>>({})
  const [adminDetailSeriesContext, setAdminDetailSeriesContext] = useState<{
    seriesId: string
    workflowIds: string[]
    index: number
  } | null>(null)
  const [adminRevokeModalOpen, setAdminRevokeModalOpen] = useState<boolean>(false)
  const [adminRevokeClaimants, setAdminRevokeClaimants] = useState<WorkflowSeriesClaimant[]>([])
  const [adminRevokeLoading, setAdminRevokeLoading] = useState<boolean>(false)
  const [adminRevokeSeriesId, setAdminRevokeSeriesId] = useState<string>("")
  const [adminRevokeImproverId, setAdminRevokeImproverId] = useState<string>("")
  const [adminRevokeError, setAdminRevokeError] = useState<string>("")
  const [adminRevokeSubmitting, setAdminRevokeSubmitting] = useState<boolean>(false)

  const credentialLabelMap = useMemo(
    () => buildCredentialLabelMap(credentialTypes),
    [credentialTypes],
  )

  const toggleNewEventModal = () => {
    setEventsModalOpen(!eventsModalOpen)
  }

  const toggleEventDetailModal = () => {
    setEventDetailModalOpen(!eventDetailModalOpen)
  }

  const toggleDrainFaucetModal = () => {
    setDrainFaucetModalOpen(!drainFaucetModalOpen)
  }

  const handleDrainFaucet = async () => {
    if(BigInt(unallocatedBalance || 0) != faucetBalance) {
      setEventsError("Delete active events before draining faucet balance.")
      return
    }
    const url = "/drain"
    try {
      const res = await authFetch(url, {
        method: "POST"
      })
      if(res.status !== 201) throw new Error()
      setDrainFaucetError(false)
      getFaucetBalance()
    }
    catch {
      setDrainFaucetError(true)
      setEventsError("")
    }
  }

  const handleDeleteEvent = async (id: string) => {
    const url = "/events/" + id
    try {
      const res = await authFetch(url, {
        method: "DELETE",
      })
      if(res.status !== 200) throw new Error()
    }
    catch {
      setEventsStatus("error")
      setEventsError("Error adding event. Please try again later.")
    }

    await getEvents()
    toggleEventDetailModal()
    getUnallocatedBalance()
  }

  // Volunteer event creation. Times are submitted as wall clock plus the
  // event's timezone; the backend owns the conversion to an instant so the
  // three clients cannot each derive it differently.
  const handleCreateVolunteerEvent = async (draft: VolunteerEventDraft): Promise<string | null> => {
    try {
      const res = await authFetch("/admin/volunteer-events", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(draft),
      })
      if (!res.ok) {
        const message = (await res.text()).trim()
        throw new Error(message || "Error creating event. Please try again later.")
      }
      const created = await res.json().catch(() => null)
      const id = typeof created?.id === "string" ? created.id.trim() : ""
      setEventsError("")
      await getEvents()
      getUnallocatedBalance()
      if (id === "") {
        // A 2xx with no id means the event exists but photos cannot be
        // attached to it. Reporting a plain failure would be wrong.
        throw new Error(
          "The event was created, but the server did not return its id, so photos could not be attached. Close this and open the event to add them.",
        )
      }
      return id
    } catch (error) {
      const message = error instanceof Error ? error.message : "Error creating event. Please try again later."
      setEventsStatus("error")
      setEventsError(message)
      // Rethrown so the modal can show it too: eventsError renders on the page
      // behind the dialog, where the person who just pressed Create cannot see
      // it until they close the very form they are waiting on.
      throw error instanceof Error ? error : new Error(message)
    }
  }

  /**
   * Uploads a cover photo before its event exists and returns the staged id.
   *
   * Throws rather than returning a flag: the message is shown against the
   * specific thumbnail that failed, and a silent false would leave the author
   * guessing which file the modal was unhappy about.
   */
  /**
   * Save an edit. Admins do not queue for their own approval, so this applies
   * immediately — the server still enforces the faucet rule on any increase.
   */
  const saveVolunteerEventEdit = async (eventId: string, draft: VolunteerEventDraft): Promise<string | null> => {
    const { photo_ids: heldIds = [], ...details } = draft
    const res = await authFetch(`/admin/volunteer-events/${eventId}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(details),
    })
    if (!res.ok) {
      throw new Error((await res.text()).trim() || "Unable to save the changes.")
    }

    // Each held photo is forgotten once it is on the event, so pressing Save
    // again after a failure retries only the ones that did not make it.
    const failed: string[] = []
    for (const placeholder of heldIds) {
      const file = heldEditPhotos.current.get(placeholder)
      if (!file) continue
      try {
        await uploadPhotoToEvent(eventId, file)
        heldEditPhotos.current.delete(placeholder)
      } catch (uploadError) {
        failed.push(`${file.name} (${uploadError instanceof Error ? uploadError.message : "upload failed"})`)
      }
    }

    await getEvents()
    getUnallocatedBalance()
    setVolunteerEventsReload((token) => token + 1)
    if (failed.length > 0) {
      throw new Error(`Changes saved, but these photos could not be added: ${failed.join(", ")}. Press Save to try them again, or remove them.`)
    }
    return eventId
  }

  const stageVolunteerEventPhoto = async (file: File): Promise<string> => {
    const form = new FormData()
    form.append("photo", file)
    const res = await authFetch("/volunteer-events/staged-photos", { method: "POST", body: form })
    if (!res.ok) {
      throw new Error((await res.text()).trim() || "Could not upload that photo.")
    }
    const staged = await res.json().catch(() => null)
    const id = typeof staged?.id === "string" ? staged.id.trim() : ""
    if (id === "") {
      throw new Error("Could not upload that photo.")
    }
    return id
  }

  /** Drops a staged photo the author removed. Failure is not worth surfacing:
   *  the server sweeps anything never attached. */
  const discardVolunteerEventPhoto = async (photoId: string): Promise<void> => {
    await authFetch(`/volunteer-events/staged-photos/${photoId}`, { method: "DELETE" }).catch(() => undefined)
  }

  /*
   * Photos picked while editing an event that already exists are held here,
   * in the browser, and uploaded onto the event only when Save is pressed. The
   * edit save (PUT) itself ignores staged photo ids, which is why a photo
   * staged while editing used to be dropped. Keyed by a local placeholder id
   * the form treats like a staged id.
   */
  const heldEditPhotos = useRef<Map<string, File>>(new Map())

  const holdPhotoForEdit = async (file: File): Promise<string> => {
    const placeholder = `held-${crypto.randomUUID()}`
    heldEditPhotos.current.set(placeholder, file)
    return placeholder
  }

  const dropHeldPhoto = async (placeholder: string): Promise<void> => {
    heldEditPhotos.current.delete(placeholder)
  }

  const uploadPhotoToEvent = async (eventId: string, file: File): Promise<void> => {
    const form = new FormData()
    form.append("photo", file)
    const res = await authFetch(`/admin/volunteer-events/${eventId}/photos`, { method: "POST", body: form })
    if (!res.ok) {
      throw new Error((await res.text()).trim() || "upload failed")
    }
  }

  const deleteEventPhoto = async (photoId: string): Promise<void> => {
    const res = await authFetch(`/admin/volunteer-events/photos/${photoId}`, { method: "DELETE" })
    if (!res.ok && res.status !== 404) {
      throw new Error((await res.text()).trim() || "Could not remove that photo.")
    }
    getEvents()
  }

  // Read from the backend, which follows the faucet wherever it lives (its Safe
  // after the cutover). The faucet address in /config goes stale when it moves.
  const getFaucetBalance = async () => {
    try {
      const res = await authFetch("/faucet/balance")
      if (!res.ok) throw new Error(String(res.status))
      const bal = BigInt((await res.text()).trim())
      setFaucetBalance(bal / BigInt(10 ** chainConfig.tokenDecimals))
    } catch {
      setFaucetBalance("-")
    }
    getUnallocatedBalance()
  }



  const getEvents = async () => {
    const url = "/events"
      + "?page=" + eventsPage
      + "&count=" + eventsCount
      + "&expired=" + eventsExpired
      + (eventsSearch ? "&search=" + eventsSearch : "")
    try {
      const res = await authFetch(url)

      const e = await res.json()
      console.log(e)
      setEvents(e)
    }
    catch {
      setEventsStatus("error")
      setEventsError("Error fetching events. Please try again later.")
    }
  }

  const getUnallocatedBalance = async () => {
    try {
      const res = await authFetch("/balance")
      const bal = await res.json()
      const decimals = 10 ** chainConfig.tokenDecimals
      setUnallocatedBalance(Number((BigInt(bal) / BigInt(decimals))))
    }
    catch {
      setEventsError("Error getting unallocated faucet balance.")
    }
  }

  const affiliateLabelMap = useMemo(() => {
    const map = new Map<string, string>()
    affiliates.forEach((affiliate) => {
      map.set(affiliate.user_id, affiliate.nickname || affiliate.organization)
    })
    return map
  }, [affiliates])

  const getOwnerLabel = (owner?: string) => {
    if (!owner) return "Admin"
    const label = affiliateLabelMap.get(owner)
    if (label) return label
    return `Admin`
  }

  const ownerOptions = useMemo(() => {
    const owners = new Map<string, string>()
    events.forEach((event) => {
      if (event.owner) {
        owners.set(event.owner, getOwnerLabel(event.owner))
      }
    })
    return Array.from(owners.entries())
      .map(([value, label]) => ({ value, label }))
      .sort((a, b) => a.label.localeCompare(b.label))
  }, [events, affiliateLabelMap])

  const filteredEvents = useMemo(() => {
    if (eventsOwnerFilter === "all") return events
    return events.filter((event) => event.owner === eventsOwnerFilter)
  }, [events, eventsOwnerFilter])

  const filteredMerchants = useMemo(() => {
    const s = merchantSearch.trim().toLowerCase()
    return authedMapLocations
      .filter((location) => {
        const matchesStatus = merchantStatusFilter === "all" || approvalToStatus(location) === merchantStatusFilter
        const matchesSearch = !s || location.name.toLowerCase().includes(s) || (location.city || "").toLowerCase().includes(s)
        return matchesStatus && matchesSearch
      })
      // Pending first. This tab is a review queue as well as a directory, and
      // an application waiting on an admin was previously wherever the map
      // happened to return it — which on a list of every approved shop means
      // out of sight. Approved and rejected keep their existing order relative
      // to each other; the sort is stable, so nothing else moves.
      .sort((a, b) => {
        const aPending = approvalToStatus(a) === "pending" ? 0 : 1
        const bPending = approvalToStatus(b) === "pending" ? 0 : 1
        return aPending - bPending
      })
  }, [authedMapLocations, merchantStatusFilter, merchantSearch])

  const filteredAffiliates = useMemo(() => {
    if (affiliateStatusFilter === "all") return affiliates
    return affiliates.filter((affiliate) => affiliate.status === affiliateStatusFilter)
  }, [affiliates, affiliateStatusFilter])

  const canLoadPreviousEventsPage = eventsPage > 0
  const canLoadNextEventsPage = events.length >= eventsCount
  const canLoadPreviousAffiliatePage = affiliatePage > 0
  const canLoadNextAffiliatePage = affiliates.length >= 20
  const canLoadPreviousAdminUsersPage = adminUsersPage > 0
  const canLoadNextAdminUsersPage = (adminUsersPage + 1) * adminUsersCount < adminUsersTotal
  const selectedAdminUserVersions = splitAdminUserVersionFilter(adminUsersVersionFilter)
  const adminUsersVersionCountsTotal = adminUsersVersionCounts.reduce(
    (sum, count) => sum + (Number.isFinite(count.user_count) ? count.user_count : 0),
    0,
  )

  const filteredProposers = useMemo(() => {
    if (proposerStatusFilter === "all") return proposers
    return proposers.filter((proposer) => proposer.status === proposerStatusFilter)
  }, [proposers, proposerStatusFilter])

  const filteredImprovers = useMemo(() => {
    if (improverStatusFilter === "all") return improvers
    return improvers.filter((improver) => improver.status === improverStatusFilter)
  }, [improvers, improverStatusFilter])

  const filteredSupervisors = useMemo(() => {
    if (supervisorStatusFilter === "all") return supervisors
    return supervisors.filter((supervisor) => supervisor.status === supervisorStatusFilter)
  }, [supervisors, supervisorStatusFilter])

  const filteredIssuerRequests = useMemo(() => {
    if (issuerStatusFilter === "all") return issuerRequests
    return issuerRequests.filter((issuer) => issuer.status === issuerStatusFilter)
  }, [issuerRequests, issuerStatusFilter])

  const filteredCredentialTypes = useMemo(() => {
    const search = credentialTypeSearch.trim().toLowerCase()
    if (!search) return credentialTypes
    return credentialTypes.filter((credentialType) => {
      const label = credentialType.label.toLowerCase()
      const slug = credentialType.value.toLowerCase()
      return label.includes(search) || slug.includes(search)
    })
  }, [credentialTypeSearch, credentialTypes])

  const credentialTypesTotalPages = useMemo(
    () => Math.max(1, Math.ceil(filteredCredentialTypes.length / credentialTypesPageSize)),
    [filteredCredentialTypes.length],
  )

  const paginatedCredentialTypes = useMemo(() => {
    const start = credentialTypePage * credentialTypesPageSize
    return filteredCredentialTypes.slice(start, start + credentialTypesPageSize)
  }, [credentialTypePage, filteredCredentialTypes])

  const credentialTypeDraftBadgePreview = useMemo(() => {
    if (credentialTypeDraftClearBadge) return null
    if (credentialTypeDraftBadgeDataBase64 && credentialTypeDraftBadgeContentType) {
      return `data:${credentialTypeDraftBadgeContentType};base64,${credentialTypeDraftBadgeDataBase64}`
    }
    return buildCredentialBadgeDataUrl(selectedCredentialType)
  }, [
    credentialTypeDraftBadgeContentType,
    credentialTypeDraftBadgeDataBase64,
    credentialTypeDraftClearBadge,
    selectedCredentialType,
  ])

  const groupedAdminWorkflows = useMemo<AdminWorkflowSeriesGroup[]>(() => {
    const groups = new Map<string, AdminWorkflowSeriesGroup>()
    adminWorkflows.forEach((workflow) => {
      const existing = groups.get(workflow.series_id)
      if (!existing) {
        groups.set(workflow.series_id, {
          seriesId: workflow.series_id,
          workflows: [workflow],
        })
        return
      }
      groups.set(workflow.series_id, {
        ...existing,
        workflows: [...existing.workflows, workflow],
      })
    })

    return Array.from(groups.values())
      .map((group) => ({
        ...group,
        workflows: [...group.workflows].sort((a, b) => a.start_at - b.start_at),
      }))
      .sort((a, b) => {
        const aStart = a.workflows[0]?.start_at || 0
        const bStart = b.workflows[0]?.start_at || 0
        return bStart - aStart
      })
  }, [adminWorkflows])

  const getAdminUsers = async (
    page = adminUsersPage,
    search = adminUsersSearch,
    versionFilter = adminUsersVersionFilter,
  ) => {
    setAdminUsersLoading(true)
    try {
      const params = new URLSearchParams({
        page: String(page),
        count: String(adminUsersCount),
      })
      if (search.trim()) params.set("search", search.trim())
      splitAdminUserVersionFilter(versionFilter).forEach((version) => params.append("version", version))
      const res = await authFetch(`/admin/users?${params}`)
      if (!res.ok) throw new Error()
      const data = await res.json()
      if (Array.isArray(data)) {
        setAdminUsers(data)
        setAdminUsersTotal(page * adminUsersCount + data.length)
        setAdminUsersVersionOptions([])
        setAdminUsersVersionCounts([])
      } else {
        const response = data as AdminUsersResponse
        setAdminUsers(response.users || [])
        setAdminUsersTotal(response.total || 0)
        setAdminUsersVersionOptions(response.client_version_options || [])
        setAdminUsersVersionCounts(response.client_version_counts || [])
      }
      setAdminUsersError("")
    } catch {
      setAdminUsersError("Error fetching users. Please try again later.")
    } finally {
      setAdminUsersLoading(false)
    }
  }

  const toggleAdminUsersVersionFilter = (version: string) => {
    const normalized = version.trim()
    if (!normalized) return
    const current = splitAdminUserVersionFilter(adminUsersVersionFilter)
    const exists = current.some((entry) => entry.toLowerCase() === normalized.toLowerCase())
    const next = exists
      ? current.filter((entry) => entry.toLowerCase() !== normalized.toLowerCase())
      : [...current, normalized]
    setAdminUsersPage(0)
    setAdminUsersVersionFilter(next.join(", "))
  }

  const exportAdminEmailList = async () => {
    setAdminEmailExporting(true)
    try {
      const res = await authFetch("/admin/users/email-list.csv")
      if (!res.ok) throw new Error()

      const blob = await res.blob()
      const url = window.URL.createObjectURL(blob)
      const link = document.createElement("a")
      link.href = url
      link.download = `sfluv-email-list-${new Date().toISOString().slice(0, 10)}.csv`
      document.body.appendChild(link)
      link.click()
      link.remove()
      window.URL.revokeObjectURL(url)

      toast({
        title: "Email list exported",
        description: "The opted-in email list CSV is downloading.",
      })
    } catch {
      toast({
        title: "Export failed",
        description: "Unable to export the email list right now.",
        variant: "destructive",
      })
    } finally {
      setAdminEmailExporting(false)
    }
  }

  const getAffiliates = async (search = affiliateSearch, page = affiliatePage) => {
    try {
      const params = new URLSearchParams({ page: String(page), count: "20" })
      if (search) params.set("search", search)
      const res = await authFetch(`/admin/affiliates?${params}`)
      if (!res.ok) throw new Error()
      const data = await res.json()
      setAffiliates(data || [])
      setAffiliatesError("")
    } catch {
      setAffiliatesError("Error fetching affiliates. Please try again later.")
    }
  }

  const openAffiliateModal = (affiliate: Affiliate) => {
    setSelectedAffiliate(affiliate)
    setAffiliateNickname(affiliate.nickname || "")
    setAffiliateWeeklyBalance(String(affiliate.weekly_allocation ?? affiliate.weekly_balance ?? 0))
    setAffiliateBonus(String(affiliate.one_time_balance ?? 0))
    setAffiliateStatusDraft(affiliate.status)
    setAffiliateModalError("")
    setAffiliateModalOpen(true)
  }

  const submitAffiliateUpdate = async (payload: Record<string, unknown>) => {
    setAffiliateUpdating(true)
    setAffiliateModalError("")
    try {
      const res = await authFetch("/admin/affiliates", {
        method: "PUT",
        body: JSON.stringify(payload),
      })
      if (!res.ok) throw new Error()

      const updated = await res.json()
      setAffiliates((prev) =>
        prev.map((affiliate) => (affiliate.user_id === updated.user_id ? updated : affiliate)),
      )
      setSelectedAffiliate(updated)
      setAffiliateBonus(String(updated?.one_time_balance ?? 0))
      setAffiliateStatusDraft(updated.status)
    } catch {
      setAffiliateModalError("Unable to update affiliate right now. Please try again.")
    } finally {
      setAffiliateUpdating(false)
    }
  }

  const handleAffiliateSave = async () => {
    if (!selectedAffiliate) return

    const payload: Record<string, unknown> = {
      user_id: selectedAffiliate.user_id,
      status: affiliateStatusDraft,
    }

    const weekly = Number(affiliateWeeklyBalance)
    if (!Number.isNaN(weekly)) {
      payload.weekly_balance = weekly
    }

    payload.nickname = affiliateNickname

    const bonusValue = affiliateBonus.trim()
    if (bonusValue !== "") {
      const bonus = Number(bonusValue)
      if (!Number.isNaN(bonus)) {
        payload.one_time_balance = bonus
      }
    }

    await submitAffiliateUpdate(payload)
  }

  const getProposers = async (search = proposerSearch, page = proposerPage) => {
    try {
      const params = new URLSearchParams({ page: String(page), count: "20" })
      if (search) params.set("search", search)
      const res = await authFetch(`/admin/proposers?${params}`)
      if (!res.ok) throw new Error()
      const data = await res.json()
      setProposers(data || [])
      setProposersError("")
    } catch {
      setProposersError("Error fetching proposers. Please try again later.")
    }
  }

  const openProposerModal = (proposer: Proposer) => {
    setSelectedProposer(proposer)
    setProposerNickname(proposer.nickname || "")
    setProposerStatusDraft(proposer.status)
    setProposerModalError("")
    setProposerModalOpen(true)
  }

  const submitProposerUpdate = async (payload: Record<string, unknown>) => {
    setProposerUpdating(true)
    setProposerModalError("")
    try {
      const res = await authFetch("/admin/proposers", {
        method: "PUT",
        body: JSON.stringify(payload),
      })
      if (!res.ok) throw new Error()

      const updated = await res.json()
      setProposers((prev) =>
        prev.map((proposer) => (proposer.user_id === updated.user_id ? updated : proposer)),
      )
      setSelectedProposer(updated)
      setProposerStatusDraft(updated.status)
    } catch {
      setProposerModalError("Unable to update proposer right now. Please try again.")
    } finally {
      setProposerUpdating(false)
    }
  }

  const handleProposerSave = async () => {
    if (!selectedProposer) return

    const payload: Record<string, unknown> = {
      user_id: selectedProposer.user_id,
      nickname: proposerNickname,
      status: proposerStatusDraft,
    }

    await submitProposerUpdate(payload)
  }

  const getImprovers = async (search = improverSearch, page = improverPage, statusFilter = improverStatusFilter) => {
    try {
      const params = new URLSearchParams({ page: String(page), count: "20" })
      if (search) params.set("search", search)
      if (statusFilter !== "all") params.set("status", statusFilter)
      const res = await authFetch(`/admin/improvers?${params}`)
      if (!res.ok) throw new Error()
      const data = await res.json()
      setImprovers(data || [])
      setImproversError("")
    } catch {
      setImproversError("Error fetching improvers. Please try again later.")
    }
  }

  // Improver requests waiting on an admin, for the Users tab's badge. The list
  // is capped at 100, which the badge shows as 99+.
  const getPendingImproverCount = async () => {
    try {
      const res = await authFetch("/admin/improvers?status=pending&count=100")
      if (!res.ok) return
      const data = await res.json()
      setPendingImproverCount(Array.isArray(data) ? data.length : 0)
    } catch {
      /* the badge is a convenience */
    }
  }

  const fetchAdminUser = async (userId: string): Promise<UserResponse | null> => {
    const params = new URLSearchParams({ page: "0", count: "5", search: userId })
    const res = await authFetch(`/admin/users?${params}`)
    if (!res.ok) return null
    const data = await res.json()
    const list: UserResponse[] = Array.isArray(data) ? data : (data as AdminUsersResponse).users || []
    return list.find((candidate) => candidate.id === userId) ?? null
  }

  // A user's improver record, if they have one, for their user window.
  const loadImproverFor = async (userId: string) => {
    setImproverLookupLoading(true)
    try {
      const params = new URLSearchParams({ user_id: userId, count: "1" })
      const res = await authFetch(`/admin/improvers?${params}`)
      if (!res.ok) throw new Error()
      const data = ((await res.json()) || []) as Improver[]
      if (adminUserModalIdRef.current !== userId) return
      const found = data.find((improver) => improver.user_id === userId) ?? null
      setSelectedImprover(found)
      if (found) setImproverStatusDraft(found.status)
    } catch {
      if (adminUserModalIdRef.current === userId) setImproverModalError("Couldn't load their improver details.")
    } finally {
      if (adminUserModalIdRef.current === userId) setImproverLookupLoading(false)
    }
  }

  /** Opens a user's window: their profile, improver record, W-9 and app versions. */
  const openAdminUser = (adminUser: UserResponse, improver?: Improver) => {
    adminUserModalIdRef.current = adminUser.id
    setSelectedAdminUser(adminUser)
    setAdminUserModalOpen(true)
    setImproverModalError("")
    setImproverCredentialDraft("")
    if (improver) {
      setSelectedImprover(improver)
      setImproverStatusDraft(improver.status)
      setImproverLookupLoading(false)
    } else {
      setSelectedImprover(null)
      void loadImproverFor(adminUser.id)
    }
  }

  const openAdminUserById = async (userId: string, improver?: Improver) => {
    try {
      const found = await fetchAdminUser(userId)
      if (!found) throw new Error()
      openAdminUser(found, improver)
    } catch {
      toast({ title: "Couldn't open that user", description: "Try again in a moment.", variant: "destructive" })
    }
  }

  const openImproverModal = (improver: Improver) => {
    void openAdminUserById(improver.user_id, improver)
  }

  const updateImproverStatus = async (user_id: string, status: Improver["status"]) => {
    setImproverModalUpdating(true)
    setImproversError("")
    setImproverModalError("")
    try {
      const res = await authFetch("/admin/improvers", {
        method: "PUT",
        body: JSON.stringify({ user_id, status }),
      })
      if (!res.ok) throw new Error()
      const updated = await res.json()
      setImprovers((prev) => prev.map((improver) => (improver.user_id === updated.user_id ? updated : improver)))
      setSelectedImprover((prev) => (prev?.user_id === updated.user_id ? updated : prev))
      return true
    } catch {
      setImproversError("Unable to update improver right now. Please try again.")
      setImproverModalError("Unable to update improver right now. Please try again.")
      return false
    } finally {
      setImproverModalUpdating(false)
    }
  }

  const saveImproverStatus = async () => {
    if (!selectedImprover) return
    const userId = selectedImprover.user_id
    const ok = await updateImproverStatus(userId, improverStatusDraft)
    if (!ok) return
    void getPendingImproverCount()
    void getImprovers(improverSearch, improverPage, improverStatusFilter)
    // Approval changes their roles, so refresh the user and the list.
    void getAdminUsers(adminUsersPage, debouncedAdminUsersSearch, debouncedAdminUsersVersionFilter)
    const refreshed = await fetchAdminUser(userId).catch(() => null)
    if (refreshed && adminUserModalIdRef.current === userId) setSelectedAdminUser(refreshed)
  }

  // Admins can grant/revoke credentials directly (no improver request needed).
  // The /issuers/credentials endpoints admit admins and bypass issuer scopes.
  const setImproverCredential = async (credentialType: string, grant: boolean) => {
    if (!selectedImprover) return
    const userId = selectedImprover.user_id
    setCredentialActionBusy(credentialType)
    setImproverModalError("")
    try {
      const res = await authFetch("/issuers/credentials", {
        method: grant ? "POST" : "DELETE",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ user_id: userId, credential_type: credentialType }),
      })
      if (!res.ok) throw new Error((await res.text()) || "Credential update failed")
      // Optimistically reflect the change, then refresh the list in the
      // background so the improver row stays in sync.
      setSelectedImprover((prev) =>
        prev && prev.user_id === userId
          ? {
              ...prev,
              active_credentials: grant
                ? Array.from(new Set([...prev.active_credentials, credentialType]))
                : prev.active_credentials.filter((c) => c !== credentialType),
            }
          : prev,
      )
      if (grant) setImproverCredentialDraft("")
      void getImprovers(improverSearch, improverPage, improverStatusFilter)
    } catch (err) {
      setImproverModalError(
        err instanceof Error && err.message ? err.message : "Unable to update credential right now.",
      )
    } finally {
      setCredentialActionBusy(null)
    }
  }

  const getSupervisors = async (search = supervisorSearch, page = supervisorPage) => {
    try {
      const params = new URLSearchParams({ page: String(page), count: "20" })
      if (search) params.set("search", search)
      const res = await authFetch(`/admin/supervisors?${params}`)
      if (!res.ok) throw new Error()
      const data = await res.json()
      setSupervisors(data || [])
      setSupervisorsError("")
    } catch {
      setSupervisorsError("Error fetching supervisors. Please try again later.")
    }
  }

  const openSupervisorModal = (supervisor: Supervisor) => {
    setSelectedSupervisor(supervisor)
    setSupervisorNickname(supervisor.nickname || "")
    setSupervisorStatusDraft(supervisor.status)
    setSupervisorModalError("")
    setSupervisorModalOpen(true)
  }

  const updateSupervisor = async (payload: { user_id: string; status: Supervisor["status"]; nickname: string }) => {
    setSupervisorModalUpdating(true)
    setSupervisorsError("")
    setSupervisorModalError("")
    try {
      const res = await authFetch("/admin/supervisors", {
        method: "PUT",
        body: JSON.stringify(payload),
      })
      if (!res.ok) throw new Error()
      const updated = await res.json()
      setSupervisors((prev) => prev.map((supervisor) => (supervisor.user_id === updated.user_id ? updated : supervisor)))
      setSelectedSupervisor((prev) => (prev?.user_id === updated.user_id ? updated : prev))
      return true
    } catch {
      setSupervisorsError("Unable to update supervisor right now. Please try again.")
      setSupervisorModalError("Unable to update supervisor right now. Please try again.")
      return false
    } finally {
      setSupervisorModalUpdating(false)
    }
  }

  const saveSupervisorModal = async () => {
    if (!selectedSupervisor) return
    const ok = await updateSupervisor({
      user_id: selectedSupervisor.user_id,
      status: supervisorStatusDraft,
      nickname: supervisorNickname,
    })
    if (ok) setSupervisorModalOpen(false)
  }

  const getIssuers = async () => {
    try {
      const res = await authFetch("/admin/issuers")
      if (!res.ok) throw new Error()
      const data = await res.json()
      setIssuers(data || [])
      setIssuersError("")
    } catch {
      setIssuersError("Error fetching issuers. Please try again later.")
    }
  }

  const getIssuerRequests = async (search = issuerRequestSearch, page = issuerRequestPage) => {
    try {
      const params = new URLSearchParams({ page: String(page), count: "20" })
      if (search) params.set("search", search)
      const res = await authFetch(`/admin/issuer-requests?${params}`)
      if (!res.ok) throw new Error()
      const data = await res.json()
      setIssuerRequests(data || [])
      setIssuerRequestsError("")
    } catch {
      setIssuerRequestsError("Error fetching issuer requests. Please try again later.")
    }
  }

  const updateIssuerRequest = async (user_id: string, payload: { status?: string; nickname?: string }) => {
    setIssuerRequestSaving((prev) => ({ ...prev, [user_id]: true }))
    setIssuerRequestsError("")
    try {
      const res = await authFetch("/admin/issuer-requests", {
        method: "PUT",
        body: JSON.stringify({ user_id, ...payload }),
      })
      if (!res.ok) throw new Error()
      const updated = await res.json() as IssuerRecord
      setIssuerRequests((prev) => prev.map((r) => (r.user_id === updated.user_id ? updated : r)))
      setSelectedIssuerRequest((prev) => (prev?.user_id === updated.user_id ? updated : prev))
      await getIssuers()
      return true
    } catch {
      setIssuerRequestsError("Unable to update issuer request right now. Please try again.")
      return false
    } finally {
      setIssuerRequestSaving((prev) => ({ ...prev, [user_id]: false }))
    }
  }

  const openIssuerRequestModal = (req: IssuerRecord) => {
    setSelectedIssuerRequest(req)
    setIssuerRequestNickname(req.nickname || "")
    setIssuerRequestStatusDraft(req.status || "pending")
    const issuer = issuers.find((candidate) => candidate.user_id === req.user_id)
    setIssuerScopes(issuer?.allowed_credentials || [])
    setIssuerScopePicker("")
    setIssuerRequestModalError("")
    setIssuerRequestModalOpen(true)
  }

  const getCredentialTypes = async () => {
    try {
      const res = await authFetch("/admin/credential-types")
      if (!res.ok) throw new Error()
      const data = await res.json()
      setCredentialTypes(data || [])
      setCredentialTypesError("")
    } catch {
      setCredentialTypesError("Error fetching credential types. Please try again later.")
    }
  }

  const fileToBase64 = (file: File) =>
    new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => {
        const result = reader.result
        if (typeof result !== "string") {
          reject(new Error("Unable to process selected image."))
          return
        }
        const commaIndex = result.indexOf(",")
        resolve(commaIndex >= 0 ? result.slice(commaIndex + 1) : result)
      }
      reader.onerror = () => reject(new Error("Unable to read selected image."))
      reader.readAsDataURL(file)
    })

  const createCredentialType = async (e: React.FormEvent) => {
    e.preventDefault()
    const value = newCredentialValue.trim()
    const label = newCredentialLabel.trim()
    const visibility = normalizeCredentialVisibility(newCredentialVisibility)
    if (!value || !label) return
    setCredentialTypeSaving(true)
    setCredentialTypesError("")
    try {
      const res = await authFetch("/admin/credential-types", {
        method: "POST",
        body: JSON.stringify({ value, label, visibility, parent_value: newCredentialParent }),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to create credential type.")
      }
      const created = await res.json() as GlobalCredentialType
      setCredentialTypes((prev) => [...prev, created])
      setNewCredentialValue("")
      setNewCredentialLabel("")
      setNewCredentialVisibility("public")
      setNewCredentialParent("")
      setCredentialTypeSearch("")
      setCredentialTypePage(0)
    } catch (err) {
      setCredentialTypesError(err instanceof Error ? err.message : "Unable to create credential type.")
    } finally {
      setCredentialTypeSaving(false)
    }
  }

  const openCredentialTypeModal = (credentialType: GlobalCredentialType) => {
    setSelectedCredentialType(credentialType)
    setCredentialTypeDraftLabel(credentialType.label)
    setCredentialTypeDraftVisibility(normalizeCredentialVisibility(credentialType.visibility))
    setCredentialTypeDraftParent(credentialType.parent_value ?? "")
    setCredentialTypeDraftBadgeDataBase64("")
    setCredentialTypeDraftBadgeContentType("")
    setCredentialTypeDraftClearBadge(false)
    setCredentialTypeModalError("")
    setCredentialTypeModalOpen(true)
  }

  const closeCredentialTypeModal = () => {
    setCredentialTypeModalOpen(false)
    setCredentialTypeModalSaving(false)
    setCredentialTypeModalError("")
    setCredentialTypeDraftVisibility("public")
    setCredentialTypeDraftBadgeDataBase64("")
    setCredentialTypeDraftBadgeContentType("")
    setCredentialTypeDraftClearBadge(false)
  }

  const uploadCredentialBadge = async (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ""
    if (!file) return

    if (!file.type.startsWith("image/")) {
      setCredentialTypeModalError("Please upload an image file.")
      return
    }

    if (file.size > maxCredentialBadgeUploadBytes) {
      setCredentialTypeModalError(`Badge image must be ${maxCredentialBadgeUploadLabel} or smaller.`)
      return
    }

    try {
      const base64 = await fileToBase64(file)
      setCredentialTypeDraftBadgeDataBase64(base64)
      setCredentialTypeDraftBadgeContentType(file.type || "image/jpeg")
      setCredentialTypeDraftClearBadge(false)
      setCredentialTypeModalError("")
    } catch (err) {
      setCredentialTypeModalError(err instanceof Error ? err.message : "Unable to read selected image.")
    }
  }

  const clearCredentialBadge = () => {
    setCredentialTypeDraftBadgeDataBase64("")
    setCredentialTypeDraftBadgeContentType("")
    setCredentialTypeDraftClearBadge(true)
    setCredentialTypeModalError("")
  }

  const copyCredentialSlug = async () => {
    if (!selectedCredentialType) return
    try {
      await navigator.clipboard.writeText(selectedCredentialType.value)
      toast({
        title: "Copied",
        description: "Credential slug copied to clipboard.",
      })
    } catch {
      setCredentialTypeModalError("Unable to copy slug automatically.")
    }
  }

  const saveCredentialTypeModal = async () => {
    if (!selectedCredentialType) return

    const label = credentialTypeDraftLabel.trim()
    if (!label) {
      setCredentialTypeModalError("Credential title is required.")
      return
    }

    setCredentialTypeModalSaving(true)
    setCredentialTypeModalError("")
    setCredentialTypesError("")
    try {
      const payload: {
        label: string
        visibility: CredentialVisibility
        badge_content_type?: string
        badge_data_base64?: string
        clear_badge?: boolean
        parent_value: string
      } = {
        label,
        visibility: normalizeCredentialVisibility(credentialTypeDraftVisibility),
        parent_value: credentialTypeDraftParent,
      }

      if (credentialTypeDraftClearBadge) payload.clear_badge = true
      if (credentialTypeDraftBadgeDataBase64 && credentialTypeDraftBadgeContentType) {
        payload.badge_data_base64 = credentialTypeDraftBadgeDataBase64
        payload.badge_content_type = credentialTypeDraftBadgeContentType
      }

      const res = await authFetch(`/admin/credential-types/${encodeURIComponent(selectedCredentialType.value)}`, {
        method: "PUT",
        body: JSON.stringify(payload),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to update credential type.")
      }

      const updated = await res.json() as GlobalCredentialType
      setCredentialTypes((prev) => prev.map((credentialType) => (
        credentialType.value === updated.value ? updated : credentialType
      )))
      setSelectedCredentialType(updated)
      setCredentialTypeDraftLabel(updated.label)
      setCredentialTypeDraftVisibility(normalizeCredentialVisibility(updated.visibility))
      setCredentialTypeDraftParent(updated.parent_value ?? "")
      setCredentialTypeDraftBadgeDataBase64("")
      setCredentialTypeDraftBadgeContentType("")
      setCredentialTypeDraftClearBadge(false)
      toast({
        title: "Credential updated",
        description: "Credential type changes were saved.",
      })
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unable to update credential type."
      setCredentialTypeModalError(message)
      setCredentialTypesError(message)
    } finally {
      setCredentialTypeModalSaving(false)
    }
  }

  const deleteCredentialType = async (credentialType: GlobalCredentialType) => {
    if (!window.confirm(`Delete credential type "${credentialType.label}"? This does not revoke existing grants.`)) return
    setCredentialTypesError("")
    setCredentialTypeModalError("")
    try {
      const res = await authFetch(`/admin/credential-types/${encodeURIComponent(credentialType.value)}`, { method: "DELETE" })
      if (!res.ok) throw new Error()
      setCredentialTypes((prev) => prev.filter((ct) => ct.value !== credentialType.value))
      if (selectedCredentialType?.value === credentialType.value) {
        setSelectedCredentialType(null)
        closeCredentialTypeModal()
      }
      toast({
        title: "Credential deleted",
        description: `${credentialType.label} was deleted.`,
      })
    } catch {
      const message = "Unable to delete credential type right now. Please try again."
      setCredentialTypesError(message)
      setCredentialTypeModalError(message)
    }
  }

  const addIssuerScope = (credential: CredentialType) => {
    setIssuerScopes((prev) => (prev.includes(credential) ? prev : [...prev, credential]))
    setIssuerScopePicker("")
  }

  const removeIssuerScope = (credential: CredentialType) => {
    setIssuerScopes((prev) => prev.filter((value) => value !== credential))
  }

  const saveIssuerScopes = async (user_id: string, allowedCredentials: CredentialType[], makeIssuer: boolean) => {
    const normalizedUserId = user_id.trim()
    if (!normalizedUserId) {
      setIssuersError("User ID is required.")
      return false
    }

    setIssuersError("")
    setIssuerRequestModalError("")

    setIssuerSaving(true)
    try {
      const res = await authFetch("/admin/issuers", {
        method: "PUT",
        body: JSON.stringify({
          user_id: normalizedUserId,
          allowed_credentials: allowedCredentials,
          make_issuer: makeIssuer,
        }),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to update issuer scopes.")
      }

      const updated = (await res.json()) as IssuerWithScopes
      setIssuers((prev) => {
        const existingIndex = prev.findIndex((issuer) => issuer.user_id === updated.user_id)
        if (existingIndex === -1) return [updated, ...prev]
        const next = [...prev]
        next[existingIndex] = updated
        return next
      })
      setIssuersError("")
      return true
    } catch (error) {
      if (error instanceof Error && error.message) {
        setIssuersError(error.message)
      } else {
        setIssuersError("Unable to update issuer scopes right now. Please try again.")
      }
      return false
    } finally {
      setIssuerSaving(false)
    }
  }

  const saveIssuerRequestModal = async () => {
    if (!selectedIssuerRequest) return
    setIssuerRequestModalError("")

    const userId = selectedIssuerRequest.user_id
    const nextStatus = issuerRequestStatusDraft

    const requestSaved = await updateIssuerRequest(userId, {
      nickname: issuerRequestNickname,
      status: nextStatus,
    })
    if (!requestSaved) {
      setIssuerRequestModalError("Unable to save issuer request changes.")
      return
    }

    const scopesSaved = await saveIssuerScopes(userId, issuerScopes, nextStatus === "approved")
    if (!scopesSaved) {
      setIssuerRequestModalError("Issuer details were saved, but credential scopes could not be updated.")
      return
    }

    setIssuerRequestModalOpen(false)
  }

  const getAdminWorkflows = async (
    search = adminWorkflowsSearch,
    page = adminWorkflowsPage,
    includeArchived = adminWorkflowsIncludeArchived,
  ) => {
    try {
      const params = new URLSearchParams({
        search,
        page: String(page),
        count: String(adminWorkflowsCount),
      })
      if (includeArchived) {
        params.set("include_archived", "true")
      }
      const res = await authFetch(`/admin/workflows?${params}`)
      if (!res.ok) throw new Error()
      const data = (await res.json()) as AdminWorkflowListResponse
      setAdminWorkflows(data.items || [])
      setAdminWorkflowsTotal(data.total || 0)
      setAdminWorkflowsError("")
    } catch {
      setAdminWorkflowsError("Unable to load workflows right now. Please try again.")
    }
  }

  const openAdminWorkflowDetails = async (
    workflowId: string,
    workflow?: Workflow,
    seriesContext?: { seriesId: string; workflowIds: string[]; index: number } | null,
  ) => {
    setAdminWorkflowsError("")
    setAdminDetailSeriesContext(seriesContext || null)

    if (workflow) {
      setAdminWorkflowDetail(workflow)
      setAdminWorkflowDetailLoading(false)
      setAdminWorkflowDetailOpen(true)
      return
    }

    setAdminWorkflowDetail(null)
    setAdminWorkflowDetailLoading(true)
    setAdminWorkflowDetailOpen(true)
    try {
      const res = await authFetch(`/workflows/${workflowId}`)
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to load workflow details.")
      }
      const data = (await res.json()) as Workflow
      setAdminWorkflowDetail(data)
    } catch (err) {
      setAdminWorkflowDetailOpen(false)
      setAdminWorkflowsError(err instanceof Error ? err.message : "Unable to load workflow details.")
    } finally {
      setAdminWorkflowDetailLoading(false)
    }
  }

  const loadAdminSeriesClaimants = async (seriesId: string) => {
    setAdminRevokeLoading(true)
    setAdminRevokeError("")
    try {
      const res = await authFetch(`/admin/workflow-series/${encodeURIComponent(seriesId)}/claimants`)
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to load claimants.")
      }
      const data = (await res.json()) as WorkflowSeriesClaimant[]
      setAdminRevokeClaimants(data || [])
      setAdminRevokeImproverId((current) => current || data?.[0]?.user_id || "")
    } catch (err) {
      setAdminRevokeClaimants([])
      setAdminRevokeImproverId("")
      setAdminRevokeError(err instanceof Error ? err.message : "Unable to load claimants.")
    } finally {
      setAdminRevokeLoading(false)
    }
  }

  const openAdminRevokeModal = async (seriesId: string) => {
    setAdminRevokeSeriesId(seriesId)
    setAdminRevokeClaimants([])
    setAdminRevokeImproverId("")
    setAdminRevokeError("")
    setAdminRevokeModalOpen(true)
    await loadAdminSeriesClaimants(seriesId)
  }

  const revokeAdminSeriesClaim = async () => {
    if (!adminRevokeSeriesId || !adminRevokeImproverId) {
      setAdminRevokeError("Select an improver to revoke.")
      return
    }
    setAdminRevokeSubmitting(true)
    setAdminRevokeError("")
    try {
      const res = await authFetch(`/admin/workflow-series/${encodeURIComponent(adminRevokeSeriesId)}/revoke-claim`, {
        method: "POST",
        body: JSON.stringify({
          improver_user_id: adminRevokeImproverId,
        }),
      })
      if (!res.ok) {
        const text = await res.text()
        throw new Error(text || "Unable to revoke claim.")
      }
      const result = (await res.json()) as WorkflowSeriesClaimRevokeResult
      const skipped =
        result.skipped_count > 0 ? ` ${result.skipped_count} started assignment(s) were not revoked.` : ""
      toast({
        title: "Claims revoked",
        description: `Released ${result.released_count} assignment(s).${skipped}`,
      })
      setAdminRevokeModalOpen(false)
      await getAdminWorkflows(adminWorkflowsSearch, adminWorkflowsPage, adminWorkflowsIncludeArchived)
      if (adminWorkflowDetail?.id) {
        const resWorkflow = await authFetch(`/workflows/${adminWorkflowDetail.id}`)
        if (resWorkflow.ok) {
          const refreshed = (await resWorkflow.json()) as Workflow
          setAdminWorkflowDetail(refreshed)
        }
      }
    } catch (err) {
      setAdminRevokeError(err instanceof Error ? err.message : "Unable to revoke claim.")
    } finally {
      setAdminRevokeSubmitting(false)
    }
  }

  useEffect(() => {
    setCredentialTypePage((prev) => {
      const maxPage = Math.max(0, credentialTypesTotalPages - 1)
      return prev > maxPage ? maxPage : prev
    })
  }, [credentialTypesTotalPages])

  useEffect(() => {
    if (!selectedCredentialType) return
    const current = credentialTypes.find((credentialType) => credentialType.value === selectedCredentialType.value)
    if (!current) {
      setSelectedCredentialType(null)
      setCredentialTypeModalOpen(false)
      setCredentialTypeModalSaving(false)
      setCredentialTypeModalError("")
      setCredentialTypeDraftVisibility("public")
      setCredentialTypeDraftBadgeDataBase64("")
      setCredentialTypeDraftBadgeContentType("")
      setCredentialTypeDraftClearBadge(false)
      return
    }
    if (
      current.label !== selectedCredentialType.label
      || current.visibility !== selectedCredentialType.visibility
      || (current.parent_value ?? "") !== (selectedCredentialType.parent_value ?? "")
      || current.badge_content_type !== selectedCredentialType.badge_content_type
      || current.badge_data_base64 !== selectedCredentialType.badge_data_base64
    ) {
      setSelectedCredentialType(current)
    }
    if (!credentialTypeModalSaving) {
      setCredentialTypeDraftLabel(current.label)
      setCredentialTypeDraftVisibility(normalizeCredentialVisibility(current.visibility))
      setCredentialTypeDraftParent(current.parent_value ?? "")
    }
  }, [credentialTypeModalSaving, credentialTypes, selectedCredentialType])

  useEffect(() => {
    if (searchParams.get("tab") === "partners") {
      // Partners live with the rest of the website tools now.
      router.replace("/website?section=partners")
      return
    }
    const next = resolveAdminTab(searchParams.get("tab"), searchParams.get("section"))
    if (next) {
      if (next.tab !== activeTab) setActiveTab(next.tab)
      if (next.section && next.section !== sectionOf(next.tab)) setSectionOf(next.tab, next.section)
    }

    const nextAdminUsersPage = readQueryNumber("users_page", 0)
    if (nextAdminUsersPage !== adminUsersPage) setAdminUsersPage(nextAdminUsersPage)
    const nextAdminUsersSearch = readQueryText("users_search", "")
    if (nextAdminUsersSearch !== adminUsersSearch) setAdminUsersSearch(nextAdminUsersSearch)
    const nextAdminUsersVersions = readQueryText("users_versions", "")
    if (nextAdminUsersVersions !== adminUsersVersionFilter) setAdminUsersVersionFilter(nextAdminUsersVersions)

    const nextMerchantSearch = readQueryText("merchant_search", "")
    if (nextMerchantSearch !== merchantSearch) setMerchantSearch(nextMerchantSearch)
    const nextMerchantStatus = readQueryText("merchant_status", "all")
    if (nextMerchantStatus !== merchantStatusFilter) setMerchantStatusFilter(nextMerchantStatus)

    const nextEventsSearch = readQueryText("events_search", "")
    if (nextEventsSearch !== eventsSearch) setEventsSearch(nextEventsSearch)
    const nextEventsPage = readQueryNumber("events_page", 0)
    if (nextEventsPage !== eventsPage) setEventsPage(nextEventsPage)
    const nextEventsCount = readQueryNumber("events_count", 10)
    if (nextEventsCount !== eventsCount) setEventsCount(nextEventsCount)
    const nextEventsExpired = readQueryBoolean("events_expired", false)
    if (nextEventsExpired !== eventsExpired) setEventsExpired(nextEventsExpired)
    const nextEventsOwner = readQueryText("events_owner", "all")
    if (nextEventsOwner !== eventsOwnerFilter) setEventsOwnerFilter(nextEventsOwner)

    const nextAffiliateSearch = readQueryText("affiliate_search", "")
    if (nextAffiliateSearch !== affiliateSearch) setAffiliateSearch(nextAffiliateSearch)
    const nextAffiliatePage = readQueryNumber("affiliate_page", 0)
    if (nextAffiliatePage !== affiliatePage) setAffiliatePage(nextAffiliatePage)
    const nextAffiliateStatus = readQueryText("affiliate_status", "all")
    if (nextAffiliateStatus !== affiliateStatusFilter) setAffiliateStatusFilter(nextAffiliateStatus)

    const nextProposerSearch = readQueryText("proposer_search", "")
    if (nextProposerSearch !== proposerSearch) setProposerSearch(nextProposerSearch)
    const nextProposerPage = readQueryNumber("proposer_page", 0)
    if (nextProposerPage !== proposerPage) setProposerPage(nextProposerPage)
    const nextProposerStatus = readQueryText("proposer_status", "all")
    if (nextProposerStatus !== proposerStatusFilter) setProposerStatusFilter(nextProposerStatus)

    const nextImproverSearch = readQueryText("improver_search", "")
    if (nextImproverSearch !== improverSearch) setImproverSearch(nextImproverSearch)
    const nextImproverPage = readQueryNumber("improver_page", 0)
    if (nextImproverPage !== improverPage) setImproverPage(nextImproverPage)
    const nextImproverStatus = readQueryText("improver_status", "all")
    if (nextImproverStatus !== improverStatusFilter) setImproverStatusFilter(nextImproverStatus)

    const nextSupervisorSearch = readQueryText("supervisor_search", "")
    if (nextSupervisorSearch !== supervisorSearch) setSupervisorSearch(nextSupervisorSearch)
    const nextSupervisorPage = readQueryNumber("supervisor_page", 0)
    if (nextSupervisorPage !== supervisorPage) setSupervisorPage(nextSupervisorPage)
    const nextSupervisorStatus = readQueryText("supervisor_status", "all")
    if (nextSupervisorStatus !== supervisorStatusFilter) setSupervisorStatusFilter(nextSupervisorStatus)

    const nextIssuerSearch = readQueryText("issuer_search", "")
    if (nextIssuerSearch !== issuerRequestSearch) setIssuerRequestSearch(nextIssuerSearch)
    const nextIssuerPage = readQueryNumber("issuer_page", 0)
    if (nextIssuerPage !== issuerRequestPage) setIssuerRequestPage(nextIssuerPage)
    const nextIssuerStatus = readQueryText("issuer_status", "all")
    if (nextIssuerStatus !== issuerStatusFilter) setIssuerStatusFilter(nextIssuerStatus)

    const nextWorkflowSearch = readQueryText("workflow_search", "")
    if (nextWorkflowSearch !== adminWorkflowsSearch) setAdminWorkflowsSearch(nextWorkflowSearch)
    const nextWorkflowPage = readQueryNumber("workflow_page", 0)
    if (nextWorkflowPage !== adminWorkflowsPage) setAdminWorkflowsPage(nextWorkflowPage)
    const nextWorkflowIncludeArchived = readQueryBoolean("workflow_include_archived", false)
    if (nextWorkflowIncludeArchived !== adminWorkflowsIncludeArchived) setAdminWorkflowsIncludeArchived(nextWorkflowIncludeArchived)
  }, [searchParams])

  useEffect(() => {
    const params = new URLSearchParams(searchParams.toString())

    params.set("tab", activeTab)
    const activeSection = adminSections[activeTab]
    if (activeSection && activeSection !== ADMIN_SECTIONS[activeTab]?.[0]) params.set("section", activeSection)
    else params.delete("section")

    if (adminUsersPage > 0) params.set("users_page", String(adminUsersPage))
    else params.delete("users_page")
    if (adminUsersSearch) params.set("users_search", adminUsersSearch)
    else params.delete("users_search")
    if (adminUsersVersionFilter) params.set("users_versions", adminUsersVersionFilter)
    else params.delete("users_versions")

    if (merchantSearch) params.set("merchant_search", merchantSearch)
    else params.delete("merchant_search")
    if (merchantStatusFilter !== "all") params.set("merchant_status", merchantStatusFilter)
    else params.delete("merchant_status")

    if (eventsSearch) params.set("events_search", eventsSearch)
    else params.delete("events_search")
    if (eventsPage > 0) params.set("events_page", String(eventsPage))
    else params.delete("events_page")
    if (eventsCount !== 10) params.set("events_count", String(eventsCount))
    else params.delete("events_count")
    if (eventsExpired) params.set("events_expired", "true")
    else params.delete("events_expired")
    if (eventsOwnerFilter !== "all") params.set("events_owner", eventsOwnerFilter)
    else params.delete("events_owner")

    if (affiliateSearch) params.set("affiliate_search", affiliateSearch)
    else params.delete("affiliate_search")
    if (affiliatePage > 0) params.set("affiliate_page", String(affiliatePage))
    else params.delete("affiliate_page")
    if (affiliateStatusFilter !== "all") params.set("affiliate_status", affiliateStatusFilter)
    else params.delete("affiliate_status")

    if (proposerSearch) params.set("proposer_search", proposerSearch)
    else params.delete("proposer_search")
    if (proposerPage > 0) params.set("proposer_page", String(proposerPage))
    else params.delete("proposer_page")
    if (proposerStatusFilter !== "all") params.set("proposer_status", proposerStatusFilter)
    else params.delete("proposer_status")

    if (improverSearch) params.set("improver_search", improverSearch)
    else params.delete("improver_search")
    if (improverPage > 0) params.set("improver_page", String(improverPage))
    else params.delete("improver_page")
    if (improverStatusFilter !== "all") params.set("improver_status", improverStatusFilter)
    else params.delete("improver_status")

    if (supervisorSearch) params.set("supervisor_search", supervisorSearch)
    else params.delete("supervisor_search")
    if (supervisorPage > 0) params.set("supervisor_page", String(supervisorPage))
    else params.delete("supervisor_page")
    if (supervisorStatusFilter !== "all") params.set("supervisor_status", supervisorStatusFilter)
    else params.delete("supervisor_status")

    if (issuerRequestSearch) params.set("issuer_search", issuerRequestSearch)
    else params.delete("issuer_search")
    if (issuerRequestPage > 0) params.set("issuer_page", String(issuerRequestPage))
    else params.delete("issuer_page")
    if (issuerStatusFilter !== "all") params.set("issuer_status", issuerStatusFilter)
    else params.delete("issuer_status")

    if (adminWorkflowsSearch) params.set("workflow_search", adminWorkflowsSearch)
    else params.delete("workflow_search")
    if (adminWorkflowsPage > 0) params.set("workflow_page", String(adminWorkflowsPage))
    else params.delete("workflow_page")
    if (adminWorkflowsIncludeArchived) params.set("workflow_include_archived", "true")
    else params.delete("workflow_include_archived")

    const nextQuery = params.toString()
    if (nextQuery !== searchParams.toString()) {
      router.replace(nextQuery ? `${pathname}?${nextQuery}` : pathname, { scroll: false })
    }
  }, [
    activeTab,
    adminSections,
    adminUsersPage,
    adminUsersSearch,
    adminUsersVersionFilter,
    merchantSearch,
    merchantStatusFilter,
    eventsSearch,
    eventsPage,
    eventsCount,
    eventsExpired,
    eventsOwnerFilter,
    affiliateSearch,
    affiliatePage,
    affiliateStatusFilter,
    proposerSearch,
    proposerPage,
    proposerStatusFilter,
    improverSearch,
    improverPage,
    improverStatusFilter,
    supervisorSearch,
    supervisorPage,
    supervisorStatusFilter,
    issuerRequestSearch,
    issuerRequestPage,
    issuerStatusFilter,
    adminWorkflowsSearch,
    adminWorkflowsPage,
    adminWorkflowsIncludeArchived,
    pathname,
    router,
    searchParams,
  ])

  useEffect(() => {
    if(wallets.length) {
      getFaucetBalance()
    }
  }, [wallets])

  useEffect(() => {
    getAuthedMapLocations()
    getIssuers()
    getCredentialTypes()
    void getPendingImproverCount()
  }, [])

  useEffect(() => {
    if (status !== "authenticated") return
    void getEvents()
  }, [status, eventsSearch, eventsPage, eventsCount, eventsExpired])

  useEffect(() => { getAffiliates(affiliateSearch, affiliatePage) }, [affiliateSearch, affiliatePage])

  // Organizations sidebar badge: count orgs with a pending role approval.
  useEffect(() => {
    let cancelled = false
    void (async () => {
      try {
        const res = await authFetch("/admin/organizations")
        if (!res.ok) return
        const views = (await res.json()) as Array<{ roles?: Array<{ status: string }> }>
        if (cancelled) return
        setOrgPendingCount(
          (views || []).filter((v) => (v.roles || []).some((r) => r.status === "pending")).length,
        )
      } catch {
        // Non-fatal: badge just stays at 0.
      }
    })()
    return () => {
      cancelled = true
    }
  }, [authFetch])
  /*
   * Events sidebar badge: volunteer events waiting on approval.
   *
   * Its own request rather than a count lifted from the events panel, because
   * that panel only exists while its tab is open — a badge that appears only
   * once you have already navigated to the thing it is pointing at is no use.
   * count=1 keeps it to a header read; the total is what is wanted.
   */
  useEffect(() => {
    if (status !== "authenticated") return
    let cancelled = false

    const loadPendingEvents = async () => {
      try {
        const res = await authFetch("/admin/volunteer-events?review_status=pending&count=1")
        if (!res.ok) return
        const data = (await res.json()) as { total?: number }
        if (cancelled) return
        setPendingEventCount(typeof data.total === "number" ? data.total : 0)
      } catch {
        // Non-fatal: the badge just stays where it is.
      }
    }

    void loadPendingEvents()
    // Matches the events panel's own poll, so the badge and the list never
    // disagree for longer than one interval.
    const timer = setInterval(loadPendingEvents, 30_000)
    return () => {
      cancelled = true
      clearInterval(timer)
    }
  }, [authFetch, status])

  useEffect(() => { getProposers(proposerSearch, proposerPage) }, [proposerSearch, proposerPage])
  useEffect(() => { getImprovers(improverSearch, improverPage, improverStatusFilter) }, [improverSearch, improverPage, improverStatusFilter])
  useEffect(() => { getSupervisors(supervisorSearch, supervisorPage) }, [supervisorSearch, supervisorPage])
  useEffect(() => { getIssuerRequests(issuerRequestSearch, issuerRequestPage) }, [issuerRequestSearch, issuerRequestPage])
  useEffect(() => { getAdminWorkflows(adminWorkflowsSearch, adminWorkflowsPage, adminWorkflowsIncludeArchived) }, [adminWorkflowsSearch, adminWorkflowsPage, adminWorkflowsIncludeArchived])

  useEffect(() => {
    const timeout = window.setTimeout(() => {
      setDebouncedAdminUsersSearch(adminUsersSearch)
      setDebouncedAdminUsersVersionFilter(adminUsersVersionFilter)
    }, 300)

    return () => window.clearTimeout(timeout)
  }, [adminUsersSearch, adminUsersVersionFilter])

  useEffect(() => {
    if (status !== "authenticated") return

    switch (activeTab) {
      case "merchants":
        void getAuthedMapLocations()
        break
      case "users":
        void getAdminUsers(adminUsersPage, debouncedAdminUsersSearch, debouncedAdminUsersVersionFilter)
        void getPendingImproverCount()
        break
      case "analytics":
        void fetchW9Overview()
        break
      case "events":
        void getUnallocatedBalance()
        break
      case "affiliates":
        void getAffiliates(affiliateSearch, affiliatePage)
        break
      case "proposers":
        void getProposers(proposerSearch, proposerPage)
        break
      case "supervisors":
        void getSupervisors(supervisorSearch, supervisorPage)
        break
      case "workflows":
        void getAdminWorkflows(adminWorkflowsSearch, adminWorkflowsPage, adminWorkflowsIncludeArchived)
        void getCredentialTypes()
        break
      case "issuers":
        void getIssuerRequests(issuerRequestSearch, issuerRequestPage)
        void getIssuers()
        break
      default:
        break
    }
  }, [
    activeTab,
    status,
    adminUsersPage,
    debouncedAdminUsersSearch,
    debouncedAdminUsersVersionFilter,
    affiliateSearch,
    affiliatePage,
    proposerSearch,
    proposerPage,
    improverSearch,
    improverPage,
    supervisorSearch,
    supervisorPage,
    adminWorkflowsSearch,
    adminWorkflowsPage,
    adminWorkflowsIncludeArchived,
    issuerRequestSearch,
    issuerRequestPage,
  ])

  // Escrow (Analytics) and each person's W-9 (their user window). No approve
  // or reject any more: the vendor validates the form
  // and holds the tax identification number, so an admin eyeballing a wallet
  // address added delay without adding assurance.
  //
  // What an admin does now is the part only a human can — approve back pay for
  // money whose escrow window lapsed, after topping the faucet up if it does
  // not cover what is owed.
  const fetchW9Overview = async () => {
    if (!user?.isAdmin) return
    setW9Loading(true)
    try {
      const res = await authFetch("/admin/w9/overview")
      if (res.status !== 200) {
        throw new Error("failed to fetch tax overview")
      }
      setW9Overview(await res.json())
    } catch {
      toast({
        title: "Error",
        description: "Failed to load the tax and escrow overview.",
        variant: "destructive",
      })
    } finally {
      setW9Loading(false)
    }
  }

  useEffect(() => {
    if (status === "authenticated" && user?.isAdmin) {
      void fetchW9Overview()
    }
  }, [status, user?.isAdmin])

  // Waivers an event can require: open waivers from Website → Forms & waivers.
  // Reloaded each time an event form opens, so a waiver opened a moment ago
  // in another tab is there to pick.
  const [waiverOptions, setWaiverOptions] = useState<WaiverOption[]>([])
  const loadWaiverOptions = async () => {
    try {
      const res = await authFetch("/admin/site/forms")
      if (!res.ok) return
      const body = (await res.json()) as { forms?: { id: string; kind: string; status: string; title: string }[] }
      setWaiverOptions(
        (body.forms ?? [])
          .filter((form) => form.kind === "waiver" && form.status === "open")
          .map((form) => ({ id: form.id, title: form.title })),
      )
    } catch {
      // The picker says there are none; nothing else depends on this.
    }
  }
  useEffect(() => {
    if (user?.isAdmin && (eventsModalOpen || editingVolunteerEvent !== null)) void loadWaiverOptions()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- reload on open only
  }, [eventsModalOpen, editingVolunteerEvent?.id, user?.isAdmin])

  useEffect(() => {
      setPendingLocations(authedMapLocations.filter((location) => location.approval === null))
  }, [authedMapLocations])

  useEffect(() => {
    setSelectedWalletBalances()
  }, [hasByusdToken, selectedWallet])




  async function setSelectedWalletBalances() {
    if (selectedWallet !== null) {
      const SFLuvPromise = selectedWallet.getSFLUVBalanceFormatted()
      const BYUSDPromise = hasByusdToken ? selectedWallet.getBYUSDBalanceFormatted() : Promise.resolve(null)

      const SFLuvBalance = await SFLuvPromise
      if (SFLuvBalance != null) {
        setSelectedWalletSFLUVBalance(SFLuvBalance)
      }

      const BYUSDBalance = await BYUSDPromise
      if (BYUSDBalance != null) {
        setSelectedWalletBYUSDBalance(BYUSDBalance)
      } else {
        setSelectedWalletBYUSDBalance(0)
      }
    }
  }


  // Get selected PayPal account data
  const getSelectedPaypalAccount = () => {
    if (!selectedPaypalAccount) return null
    return paypalAccounts.find((account) => account.id === selectedPaypalAccount)
  }

  const selectedPaypalData = getSelectedPaypalAccount()

  // Format number to 2 decimal places and prevent negative values
  const formatAmount = (value: string): string => {
    // Remove any non-numeric characters except decimal point
    let cleaned = value.replace(/[^0-9.]/g, "")

    // Prevent multiple decimal points
    const parts = cleaned.split(".")
    if (parts.length > 2) {
      cleaned = parts[0] + "." + parts.slice(1).join("")
    }

    // Limit to 2 decimal places
    if (parts[1] && parts[1].length > 2) {
      cleaned = parts[0] + "." + parts[1].substring(0, 2)
    }

    // Prevent negative values
    if (cleaned.startsWith("-")) {
      cleaned = cleaned.substring(1)
    }

    return cleaned
  }

  const handleAmountChange = (value: string) => {
    const formatted = formatAmount(value)
    setAmount(formatted)
  }

  const handlePaypalAmountChange = (value: string) => {
    const formatted = formatAmount(value)
    setPaypalAmount(formatted)
  }

  const handleTokenConversion = async () => {
    const convertAmount = Number.parseFloat(amount)

    if (!convertAmount || convertAmount <= 0) {
      toast({
        title: "Invalid Amount",
        description: "Please enter a valid amount to convert.",
        variant: "destructive",
      })
      return
    }

    if (!selectedWallet) {
      toast({
        title: "No Wallet Selected",
        description: "Please select a wallet to perform the conversion.",
        variant: "destructive",
      })
      return
    }

    const walletData = selectedWallet
    if (!walletData) {
      toast({
        title: "Wallet Not Found",
        description: "Selected wallet could not be found.",
        variant: "destructive",
      })
      return
    }

    if (!canUseZapper || (conversionType === "wrap" && !hasByusdToken)) {
      toast({
        title: "Conversion Unavailable",
        description: "Conversion contracts are not configured for this community.",
        variant: "destructive",
      })
      return
    }

    if (conversionType === "wrap" && convertAmount > selectedWalletBYUSDBalance) {
      toast({
        title: "Insufficient Balance",
        description: "You don't have enough BYUSD in this wallet to wrap this amount.",
        variant: "destructive",
      })
      return
    }

    if (conversionType === "unwrap" && convertAmount > selectedWalletSFLUVBalance) {
      toast({
        title: "Insufficient Balance",
        description: `You don't have enough ${tokenSymbol} in this wallet to unwrap this amount.`,
        variant: "destructive",
      })
      return
    }

    setIsProcessing(true)
    try {
      //Token conversion call goes here
      console.log("Token Conversion")
    } catch (error) {
      toast({
        title: "Conversion Failed",
        description: "Failed to convert tokens. Please try again.",
        variant: "destructive",
      })
    } finally {
      setIsProcessing(false)
    }
  }

  const handlePaypalConversion = async () => {
    const convertAmount = Number.parseFloat(paypalAmount)
    if (!convertAmount || convertAmount <= 0) {
      toast({
        title: "Invalid Amount",
        description: "Please enter a valid amount to convert.",
        variant: "destructive",
      })
      return
    }

    if (!selectedWallet) {
      toast({
        title: "No Wallet Selected",
        description: "Please select a wallet to cash out from.",
        variant: "destructive",
      })
      return
    }

    if (!selectedPaypalAccount) {
      toast({
        title: "No PayPal Account Selected",
        description: "Please select a PayPal account to cash out to.",
        variant: "destructive",
      })
      return
    }

    const walletData = selectedWallet
    if (!walletData) {
      toast({
        title: "Wallet Not Found",
        description: "Selected wallet could not be found.",
        variant: "destructive",
      })
      return
    }

    if (!canUseZapper || !hasByusdToken) {
      toast({
        title: "Conversion Unavailable",
        description: "Cash conversion contracts are not configured for this community.",
        variant: "destructive",
      })
      return
    }

    if (convertAmount > selectedWalletBYUSDBalance) {
      toast({
        title: "Insufficient Balance",
        description: "You don't have enough BYUSD in this wallet to convert to cash.",
        variant: "destructive",
      })
      return
    }

    const selectedAccount = paypalAccounts.find((account) => account.id === selectedPaypalAccount)

    setIsConvertingToPaypal(true)
    try {
      // PayPal offload called here
      console.log("PayPal offload")
    } catch (error) {
      toast({
        title: "PayPal Conversion Failed",
        description: "Failed to convert to PayPal cash. Please try again.",
        variant: "destructive",
      })
    } finally {
      setIsConvertingToPaypal(false)
    }
  }

  const handleConnectPaypalAccount = async () => {
    if (!newPaypalEmail || !newPaypalPassword || !newPaypalFirstName || !newPaypalLastName || !newPaypalAccountName) {
      toast({
        title: "Missing Information",
        description: "Please fill in all required PayPal account details.",
        variant: "destructive",
      })
      return
    }

    // Basic email validation
    const emailRegex = /^[^\s@]+@[^\s@]+\.[^\s@]+$/
    if (!emailRegex.test(newPaypalEmail)) {
      toast({
        title: "Invalid Email",
        description: "Please enter a valid email address.",
        variant: "destructive",
      })
      return
    }

    // Basic phone validation (if provided)
    if (newPaypalPhone && !/^\+?[\d\s\-$$$$]+$/.test(newPaypalPhone)) {
      toast({
        title: "Invalid Phone Number",
        description: "Please enter a valid phone number.",
        variant: "destructive",
      })
      return
    }

    // Check if account already exists
    const existingAccount = paypalAccounts.find((account) => account.email === newPaypalEmail)
    if (existingAccount) {
      toast({
        title: "Account Already Exists",
        description: "This PayPal account is already connected.",
        variant: "destructive",
      })
      return
    }

    setIsConnectingPaypal(true)
    try {
      // Simulate PayPal authentication and connection API call
      await new Promise((resolve) => setTimeout(resolve, 3000))

      const newAccount = {
        id: `paypal-${Date.now()}`,
        email: newPaypalEmail,
        name: newPaypalAccountName,
        isVerified: true, // In real implementation, this would be false initially
        isDefault: paypalAccounts.length === 0, // First account becomes default
      }

      setPaypalAccounts((prev) => [...prev, newAccount])
      setSelectedPaypalAccount(newAccount.id)

      toast({
        title: "PayPal Account Connected",
        description: `Successfully connected ${newPaypalEmail} to your account.`,
      })

      // Reset form and close modal
      setNewPaypalEmail("")
      setNewPaypalPassword("")
      setNewPaypalFirstName("")
      setNewPaypalLastName("")
      setNewPaypalPhone("")
      setNewPaypalAccountName("")
      setIsPaypalModalOpen(false)
    } catch (error) {
      toast({
        title: "Connection Failed",
        description: "Failed to connect PayPal account. Please try again.",
        variant: "destructive",
      })
    } finally {
      setIsConnectingPaypal(false)
    }
  }

  const openMerchantModal = (location: AuthedLocation) => {
    setselectedLocationForReview(location)
    setMerchantStatusDraft(approvalToStatus(location))
    setMerchantModalError("")
    setOpenMerchantQrCardIds(new Set())
    merchantQrRefs.current = new Map()
    setisLocationReviewModalOpen(true)
  }

  const [editMerchantModalOpen, setEditMerchantModalOpen] = useState(false)

  // Merchant listings change under the panel — the nightly hours sync, another
  // admin, a merchant editing their own record. Poll while the tab is visible so
  // the list does not go stale, and skip it while a modal is open so the data
  // being edited cannot shift underneath.
  useEffect(() => {
    const busy = () => isLocationReviewModalOpen || editMerchantModalOpen
    const tick = () => {
      if (document.visibilityState !== "visible" || busy()) return
      void getAuthedMapLocations()
    }
    const interval = window.setInterval(tick, 60000)
    document.addEventListener("visibilitychange", tick)
    return () => {
      window.clearInterval(interval)
      document.removeEventListener("visibilitychange", tick)
    }
  }, [isLocationReviewModalOpen, editMerchantModalOpen, getAuthedMapLocations])

  const saveMerchantModal = async () => {
    if (!selectedLocationForReview) return

    setMerchantModalSaving(true)
    setMerchantModalError("")
    const update: UpdateLocationApprovalRequest = {
      id: selectedLocationForReview.id,
      approval: statusToApproval(merchantStatusDraft),
      setup: merchantStatusDraft === "setup",
    }

    try {
      const res = await authFetch("/admin/locations", {
        method: "PUT",
        headers: {
          "Content-Type": "application/json",
        },
        body: JSON.stringify(update),
      })
      if (res.status !== 201) {
        throw new Error("Unable to update merchant status")
      }

      await getAuthedMapLocations()
      toast({
        title: "Merchant Updated",
        description: `Status set to ${formatStatusLabel(merchantStatusDraft)}.`,
      })
      setisLocationReviewModalOpen(false)
    } catch {
      setMerchantModalError("Unable to update merchant right now. Please try again.")
    } finally {
      setMerchantModalSaving(false)
    }
  }

  // All locations belonging to the same merchant (owner) as the one being
  // reviewed. We render one collapsible QR card per location so admins can
  // download a payment QR for every storefront the merchant operates.
  const merchantOwnerLocations: AuthedLocation[] = useMemo(() => {
    if (!selectedLocationForReview) return []
    // Only the location under review, and only once it is approved. A pending
    // listing's wallet is not settled yet, so a QR for it is a promise nobody
    // should print. And the owner-wide list this used to build matched rows by
    // owner_id — a field these rows do not always carry — so undefined ===
    // undefined swept every ownerless location in the city into one modal.
    // One location, one wallet, one QR.
    if ((selectedLocationForReview as AuthedLocation).approval !== true) return []
    return [selectedLocationForReview as AuthedLocation]
  }, [selectedLocationForReview])

  const buildMerchantQrForLocation = (location: AuthedLocation): string => {
    const payTo = (location.pay_to_address || "").trim()
    if (!payTo) return ""
    const tipTo = (location.tip_to_address || "").trim()
    return buildMerchantSendQrValue({
      to: payTo,
      tipTo: tipTo || null,
      locationId: location.id,
      appOrigin: chainConfig.appOrigin,
      cwAlias: chainConfig.alias,
    })
  }

  const handleDownloadMerchantQrForLocation = (location: AuthedLocation) => {
    const ref = merchantQrRefs.current.get(location.id)
    if (!ref) return
    const rawName: string = (location.name || "merchant").toString()
    const snakeName =
      rawName
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, "_")
        .replace(/^_+|_+$/g, "") || "merchant"
    const now = new Date()
    const mm = String(now.getMonth() + 1).padStart(2, "0")
    const dd = String(now.getDate()).padStart(2, "0")
    const yyyy = String(now.getFullYear())
    const qrName = `${snakeName}_${mm}_${dd}_${yyyy}`
    void ref.download("png", qrName)
  }

  const toggleMerchantQrCard = (locationId: number, open: boolean) => {
    setOpenMerchantQrCardIds((prev) => {
      const next = new Set(prev)
      if (open) next.add(locationId)
      else next.delete(locationId)
      return next
    })
  }

  const handleGenerateQRCodes = async () => {
    if (!eventStartDate || !eventEndDate || !eventStartTime || !eventEndTime || !sfluvPerCode || !numberOfCodes) {
      toast({
        title: "Missing Information",
        description: "Please fill in all required fields to generate QR codes.",
        variant: "destructive",
      })
      return
    }

    const sfluvAmount = Number.parseFloat(sfluvPerCode)
    const codeCount = Number.parseInt(numberOfCodes)

    if (sfluvAmount <= 0 || codeCount <= 0 || codeCount > 1000) {
      toast({
        title: "Invalid Values",
        description: "Please enter valid amounts. Maximum 1000 QR codes per event.",
        variant: "destructive",
      })
      return
    }

    if (eventStartDate >= eventEndDate) {
      toast({
        title: "Invalid Date Range",
        description: "Event end date must be after start date.",
        variant: "destructive",
      })
      return
    }

    setIsGeneratingCodes(true)
    try {
      // Simulate QR code generation
      await new Promise((resolve) => setTimeout(resolve, 2000))

      const codes = Array.from({ length: codeCount }, (_, index) => ({
        id: `qr-${Date.now()}-${index}`,
        eventId: `event-${Date.now()}`,
        codeNumber: index + 1,
        sfluvAmount,
        startDate: eventStartDate,
        endDate: eventEndDate,
        startTime: eventStartTime,
        endTime: eventEndTime,
        isRedeemed: false,
        qrData: `sfluv://redeem?event=${Date.now()}&code=${index + 1}&amount=${sfluvAmount}`,
      }))

      setGeneratedCodes(codes)

      toast({
        title: "QR Codes Generated",
        description: `Successfully generated ${codeCount} QR codes.`,
      })
    } catch (error) {
      toast({
        title: "Generation Failed",
        description: "Failed to generate QR codes. Please try again.",
        variant: "destructive",
      })
    } finally {
      setIsGeneratingCodes(false)
    }
  }

  const handleDownloadQRCodes = () => {
    if (generatedCodes.length === 0) {
      toast({
        title: "No QR Codes",
        description: "Please generate QR codes first before downloading.",
        variant: "destructive",
      })
      return
    }

    // Create CSV content
    const csvContent = [
      `Code Number,${tokenSymbol} Amount,QR Data,Start Date,End Date,Start Time,End Time`,
      ...generatedCodes.map(
        (code) =>
          `${code.codeNumber},${code.sfluvAmount},"${code.qrData}","${code.startDate.toLocaleDateString()}","${code.endDate.toLocaleDateString()}","${code.startTime}","${code.endTime}"`,
      ),
    ].join("\n")

    // Create and download file
    const blob = new Blob([csvContent], { type: "text/csv" })
    const url = window.URL.createObjectURL(blob)
    const link = document.createElement("a")
    link.href = url
    link.download = `QR_Codes_${new Date().toISOString().split("T")[0]}.csv`
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    window.URL.revokeObjectURL(url)

    toast({
      title: "Download Started",
      description: `QR codes have been downloaded as CSV.`,
    })
  }

  // Get available balance for conversion type
  const getAvailableBalance = () => {
    if (selectedWallet == null) return "No wallet selected"

    if (conversionType === "wrap") {
      return `$${selectedWalletBYUSDBalance.toLocaleString()} BYUSD`
    } else {
      return `${selectedWalletSFLUVBalance.toLocaleString()} ${tokenSymbol}`
    }
  }

  // Get available balance for PayPal conversion
  const getPaypalAvailableBalance = () => {
    if (selectedWallet == null) return "No wallet selected"
    return `$${selectedWalletBYUSDBalance.toLocaleString()} BYUSD`
  }

  const getAdminSeriesCardIndex = (group: AdminWorkflowSeriesGroup) => {
    if (group.workflows.length === 0) return 0
    const defaultIndex = group.workflows.length - 1
    const currentIndex = adminSeriesCardIndexById[group.seriesId] ?? defaultIndex
    return Math.max(0, Math.min(group.workflows.length - 1, currentIndex))
  }

  const shiftAdminSeriesCardIndex = (group: AdminWorkflowSeriesGroup, direction: number) => {
    if (group.workflows.length <= 1) return
    setAdminSeriesCardIndexById((prev) => {
      const defaultIndex = group.workflows.length - 1
      const currentIndex = prev[group.seriesId] ?? defaultIndex
      const nextIndex = Math.max(0, Math.min(group.workflows.length - 1, currentIndex + direction))
      if (nextIndex === currentIndex) return prev
      return {
        ...prev,
        [group.seriesId]: nextIndex,
      }
    })
  }

  const openAdminSeriesWorkflowDetails = async (group: AdminWorkflowSeriesGroup, index: number) => {
    if (group.workflows.length === 0) return
    const safeIndex = Math.max(0, Math.min(group.workflows.length - 1, index))
    const selectedWorkflow = group.workflows[safeIndex]
    await openAdminWorkflowDetails(selectedWorkflow.id, undefined, {
      seriesId: group.seriesId,
      workflowIds: group.workflows.map((workflow) => workflow.id),
      index: safeIndex,
    })
  }

  const shiftAdminDetailSeriesWorkflow = async (direction: number) => {
    if (!adminDetailSeriesContext || adminDetailSeriesContext.workflowIds.length <= 1) return
    const nextIndex = adminDetailSeriesContext.index + direction
    if (nextIndex < 0 || nextIndex >= adminDetailSeriesContext.workflowIds.length) return
    const nextWorkflowId = adminDetailSeriesContext.workflowIds[nextIndex]
    await openAdminWorkflowDetails(nextWorkflowId, undefined, {
      ...adminDetailSeriesContext,
      index: nextIndex,
    })
  }

  if(status === "loading") {
    return (
      <div className="flex items-center justify-center min-h-[70vh]">
        <div className="animate-spin rounded-full h-12 w-12 border-t-2 border-b-2 border-[#eb6c6c]"></div>
      </div>
    )
  }

  return (
    <div>
      <Tabs value={activeTab} onValueChange={setActiveTab}>
        <PageHeader
          title="Admin Panel"
          tabs={
            <TabsList className={pageTabsListClass}>
              <TabsTrigger value="events" className="gap-2">
                <span>Events</span>
                {pendingEventCount > 0 && (
                  <Badge variant="destructive" className="h-5 min-w-5 rounded-full px-1.5 text-xs">
                    {pendingEventCount}
                  </Badge>
                )}
              </TabsTrigger>
              <TabsTrigger value="users" className="gap-2">
                <span>Users</span>
                {pendingImproverCount > 0 && (
                  <Badge
                    variant="destructive"
                    className="h-5 min-w-5 rounded-full px-1.5 text-xs"
                    title="Improver requests waiting"
                  >
                    {pendingImproverCount > 99 ? "99+" : pendingImproverCount}
                  </Badge>
                )}
              </TabsTrigger>
              <TabsTrigger value="analytics" className="gap-2">
                <span>Analytics</span>
                <BarChart3 className="h-4 w-4 text-muted-foreground" />
                {(w9Overview?.rows?.length ?? 0) > 0 && (
                  <Badge
                    variant="destructive"
                    className="h-5 min-w-5 rounded-full px-1.5 text-xs"
                    title="People with money held until their W-9 clears"
                  >
                    {w9Overview?.rows?.length ?? 0}
                  </Badge>
                )}
              </TabsTrigger>
              <TabsTrigger value="merchants" className="gap-2">
                <span>Merchants</span>
                {pendingLocations.length > 0 && (
                  <Badge variant="destructive" className="h-5 min-w-5 rounded-full px-1.5 text-xs">
                    {pendingLocations.length}
                  </Badge>
                )}
              </TabsTrigger>
              {/* Affiliates, Proposers, Supervisors, and Issuers are owned by
                  organizations now — their legacy tabs are hidden and their
                  functionality lives in the Organizations tab (role approvals,
                  allocations, events, issuer settings). */}
              <TabsTrigger value="organizations" className="gap-2">
                <span>Organizations</span>
                {orgPendingCount > 0 && (
                  <Badge variant="destructive" className="h-5 min-w-5 rounded-full px-1.5 text-xs">
                    {orgPendingCount}
                  </Badge>
                )}
              </TabsTrigger>
              <TabsTrigger value="workflows" className="gap-2">
                <span>Workflows</span>
              </TabsTrigger>
              <TabsTrigger value="infrastructure" className="gap-2">
                <span>Infrastructure</span>
                <Server className="h-4 w-4 text-muted-foreground" />
              </TabsTrigger>
            </TabsList>
          }
        />
        <div className="container mx-auto">
          <div className="min-w-0">

        {/* A user's window: opened from Users, from the improvers list, and
            from escrow in Analytics. */}
        <Dialog
          open={adminUserModalOpen}
          onOpenChange={(open) => {
            setAdminUserModalOpen(open)
            if (!open) {
              setSelectedAdminUser(null)
              adminUserModalIdRef.current = null
            }
          }}
        >
          <DialogContent className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-3xl">
            <DialogHeader>
              <DialogTitle>{selectedAdminUser?.contact_name || "User"}</DialogTitle>
              <DialogDescription className="break-all font-mono text-xs">
                {selectedAdminUser?.id}
              </DialogDescription>
            </DialogHeader>
            {selectedAdminUser && (
              <div className="space-y-6">
                <div className="grid gap-4 md:grid-cols-2">
                  <div className="space-y-1">
                    <p className="text-xs font-medium uppercase text-muted-foreground">Contact</p>
                    <p className="break-all text-sm">{selectedAdminUser.contact_email || "No email on profile"}</p>
                    <p className="text-sm text-muted-foreground">{selectedAdminUser.contact_phone || "No phone on profile"}</p>
                  </div>
                  <div className="space-y-1">
                    <p className="text-xs font-medium uppercase text-muted-foreground">Primary wallet</p>
                    <p className="break-all font-mono text-xs text-muted-foreground">
                      {selectedAdminUser.primary_wallet_address || "No primary wallet"}
                    </p>
                  </div>
                  <div className="space-y-2">
                    <p className="text-xs font-medium uppercase text-muted-foreground">Roles</p>
                    <div className="flex flex-wrap gap-1">
                      {getAdminUserRoleLabels(selectedAdminUser).length === 0 ? (
                        <Badge variant="outline">User</Badge>
                      ) : (
                        getAdminUserRoleLabels(selectedAdminUser).map((role) => (
                          <Badge key={`modal-${selectedAdminUser.id}-${role}`} variant={role === "Admin" ? "default" : "secondary"}>
                            {role}
                          </Badge>
                        ))
                      )}
                    </div>
                  </div>
                  <div className="space-y-1">
                    <p className="text-xs font-medium uppercase text-muted-foreground">Email opt-in</p>
                    <Badge variant={selectedAdminUser.mailing_list_opt_in ? "default" : "outline"}>
                      {selectedAdminUser.mailing_list_opt_in ? "Opted in" : "Not opted in"}
                    </Badge>
                    <p className="text-xs text-muted-foreground">
                      {formatAdminUserDateTime(selectedAdminUser.mailing_list_opt_in_at)}
                    </p>
                  </div>
                </div>

                {(improverLookupLoading || improverModalError || selectedImprover?.user_id === selectedAdminUser.id) && (
                  <section className="space-y-3">
                    <div className="flex items-center justify-between gap-3">
                      <h4 className="flex items-center gap-1.5 text-sm font-semibold">
                        Improver
                        <InfoTip>Their request to do paid workflow steps, and the credentials that let them claim them.</InfoTip>
                      </h4>
                      {selectedImprover && (
                        <Badge
                          variant={
                            selectedImprover.status === "approved"
                              ? "default"
                              : selectedImprover.status === "rejected"
                                ? "destructive"
                                : "outline"
                          }
                        >
                          {formatStatusLabel(selectedImprover.status)}
                        </Badge>
                      )}
                    </div>
                    {!selectedImprover ? (
                      improverLookupLoading ? (
                        <div className="flex items-center gap-2 rounded-md border p-4 text-sm text-muted-foreground">
                          <Loader2 className="h-4 w-4 animate-spin" />
                          Loading their improver details…
                        </div>
                      ) : null
                    ) : (
                      <div className="space-y-4 rounded-md border p-4">
                        <div className="grid gap-4 sm:grid-cols-2">
                          <div className="space-y-1">
                            <p className="text-xs font-medium uppercase text-muted-foreground">On their request</p>
                            <p className="text-sm">
                              {selectedImprover.first_name} {selectedImprover.last_name}
                            </p>
                            <p className="break-all text-sm text-muted-foreground">{selectedImprover.email}</p>
                          </div>
                          <div className="space-y-1">
                            <p className="text-xs font-medium uppercase text-muted-foreground">Payout wallet</p>
                            <p className="break-all font-mono text-xs text-muted-foreground">
                              {selectedImprover.primary_rewards_account || "No payout wallet set"}
                            </p>
                          </div>
                        </div>

                        <div className="space-y-2">
                          <p className="text-xs font-medium uppercase text-muted-foreground">Credentials</p>
                          {selectedImprover.active_credentials.length === 0 ? (
                            <div className="rounded-md border border-dashed px-3 py-2 text-sm text-muted-foreground">
                              No active credentials
                            </div>
                          ) : (
                            <div className="flex flex-wrap gap-2">
                              {selectedImprover.active_credentials.map((credential) => (
                                <Badge key={credential} variant="outline" className="gap-1 pr-1">
                                  {formatCredentialLabel(credential, credentialLabelMap)}
                                  <button
                                    type="button"
                                    aria-label={`Revoke ${formatCredentialLabel(credential, credentialLabelMap)}`}
                                    className="rounded-full p-0.5 text-muted-foreground hover:bg-destructive/10 hover:text-destructive disabled:opacity-50"
                                    disabled={credentialActionBusy !== null}
                                    onClick={() => void setImproverCredential(credential, false)}
                                  >
                                    {credentialActionBusy === credential ? (
                                      <Loader2 className="h-3 w-3 animate-spin" />
                                    ) : (
                                      <X className="h-3 w-3" />
                                    )}
                                  </button>
                                </Badge>
                              ))}
                            </div>
                          )}
                          {/* Grant a credential directly — no request needed. */}
                          {(() => {
                            const grantable = credentialTypes.filter(
                              (ct) => !selectedImprover.active_credentials.includes(ct.value),
                            )
                            return (
                              <div className="flex flex-col gap-2 pt-1 sm:flex-row">
                                <CredentialPicker
                                  className="flex-1"
                                  types={credentialTypes}
                                  value={improverCredentialDraft}
                                  onChange={setImproverCredentialDraft}
                                  isDisabled={(value) => selectedImprover.active_credentials.includes(value)}
                                  labelOf={(ct) => formatCredentialLabel(ct.value, credentialLabelMap)}
                                  placeholder={grantable.length === 0 ? "All credentials granted" : "Grant a credential…"}
                                  disabled={credentialActionBusy !== null || grantable.length === 0}
                                />
                                <Button
                                  type="button"
                                  variant="outline"
                                  className="shrink-0"
                                  disabled={!improverCredentialDraft || credentialActionBusy !== null}
                                  onClick={() => void setImproverCredential(improverCredentialDraft, true)}
                                >
                                  {credentialActionBusy === improverCredentialDraft ? (
                                    <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                                  ) : (
                                    <Plus className="mr-2 h-4 w-4" />
                                  )}
                                  Grant
                                </Button>
                              </div>
                            )
                          })()}
                        </div>

                        <div className="space-y-2">
                          <Label htmlFor="admin-user-improver-status">Approval</Label>
                          <div className="flex flex-col gap-2 sm:flex-row">
                            <Select
                              value={improverStatusDraft}
                              onValueChange={(value) => setImproverStatusDraft(value as Improver["status"])}
                            >
                              <SelectTrigger id="admin-user-improver-status" className="sm:max-w-[220px]">
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectItem value="pending">Pending</SelectItem>
                                <SelectItem value="approved">Approved</SelectItem>
                                <SelectItem value="rejected">Rejected</SelectItem>
                              </SelectContent>
                            </Select>
                            <Button
                              type="button"
                              className="shrink-0"
                              onClick={() => void saveImproverStatus()}
                              disabled={improverModalUpdating || improverStatusDraft === selectedImprover.status}
                            >
                              {improverModalUpdating ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
                              Save approval
                            </Button>
                          </div>
                        </div>
                      </div>
                    )}
                    {improverModalError && (
                      <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
                        <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                        <span>{improverModalError}</span>
                      </div>
                    )}
                  </section>
                )}

                <UserW9Section
                  key={selectedAdminUser.id}
                  userId={selectedAdminUser.id}
                  name={selectedAdminUser.contact_name || selectedAdminUser.contact_email || "this person"}
                  hold={w9Overview?.rows?.find((row) => row.user_id === selectedAdminUser.id) ?? null}
                  onRequested={() => void fetchW9Overview()}
                />

                <div className="space-y-3">
                  <div className="flex items-center justify-between gap-3">
                    <h4 className="text-sm font-semibold">Client versions</h4>
                    <Badge variant="outline">{selectedAdminUser.client_devices?.length || 0}</Badge>
                  </div>
                  {(selectedAdminUser.client_devices || []).length === 0 ? (
                    <p className="rounded-md border px-3 py-6 text-center text-sm text-muted-foreground">
                      No client version observations recorded.
                    </p>
                  ) : (
                    <div className="overflow-x-auto rounded-md border">
                      <table className="w-full min-w-[680px] text-sm">
                        <thead className="bg-muted/60 text-left text-xs uppercase text-muted-foreground">
                          <tr>
                            <th className="px-3 py-2 font-medium">Platform</th>
                            <th className="px-3 py-2 font-medium">Version</th>
                            <th className="px-3 py-2 font-medium">Source</th>
                            <th className="px-3 py-2 font-medium">First seen</th>
                            <th className="px-3 py-2 font-medium">Last seen</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y">
                          {(selectedAdminUser.client_devices || []).map((device) => (
                            <tr key={device.id}>
                              <td className="px-3 py-2 capitalize">{device.platform || "unknown"}</td>
                              <td className="px-3 py-2">
                                <div className="flex flex-wrap items-center gap-2">
                                  <Badge variant={device.legacy_inferred ? "destructive" : "secondary"}>
                                    {device.version_label || "Unknown"}
                                  </Badge>
                                  {device.legacy_inferred && <span className="text-xs text-muted-foreground">inferred</span>}
                                </div>
                              </td>
                              <td className="px-3 py-2 text-xs text-muted-foreground">{device.source || "unknown"}</td>
                              <td className="px-3 py-2 text-xs text-muted-foreground">
                                {formatAdminUserDateTime(device.first_seen_at)}
                              </td>
                              <td className="px-3 py-2 text-xs text-muted-foreground">
                                {formatAdminUserDateTime(device.last_seen_at)}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </div>

                {selectedAdminUser.is_merchant && (
                  <p className="text-xs text-muted-foreground">
                    To reset this merchant&apos;s merchant mode PIN, open their location in the Merchants tab.
                  </p>
                )}
              </div>
            )}
          </DialogContent>
        </Dialog>

        <TabsContent value="analytics" className="space-y-6">
          <AdminAnalyticsPanel
            afterSummary={
              <EscrowBreakdown
                overview={w9Overview}
                loading={w9Loading}
                onOpenUser={(userId) => void openAdminUserById(userId)}
              />
            }
          />
        </TabsContent>

        <TabsContent value="infrastructure" className="space-y-6">
          <Tabs
            value={sectionOf("infrastructure")}
            onValueChange={(value) => setSectionOf("infrastructure", value)}
            className="space-y-6"
          >
            <AdminSectionTabs
              label="Infrastructure sections"
              sections={[
                { value: "balances", label: "Balances", icon: Wallet },
                { value: "protocol", label: "Protocol", icon: ShieldCheck },
                { value: "beta", label: "Beta features", icon: FlaskConical },
              ]}
            />
            <TabsContent value="balances" className="mt-0 space-y-6">
              <BalancesPanel />
            </TabsContent>
            <TabsContent value="protocol" className="mt-0 space-y-6">
              <ProtocolPanel />
            </TabsContent>
            <TabsContent value="beta" className="mt-0 space-y-6">
              <BetaFeaturesPanel />
            </TabsContent>
          </Tabs>
        </TabsContent>

        <TabsContent value="tokens" className="space-y-6">
          {/* Global Wallet Selection */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Wallet className="h-5 w-5" />
                Select Wallet
                <InfoTip>Choose which wallet to use for all operations</InfoTip>
              </CardTitle>
            </CardHeader>
            <CardContent>
              <Select value={selectedWallet ? String(selectedWallet?.id) : ""} onValueChange={(id) => {
                const wallet = wallets.find((w) => String(w.id) === id)
                if (wallet) {
                setSelectedWallet(wallet)
                }
              }}>
                <SelectTrigger className="w-full">
                  <SelectValue placeholder="Choose a wallet to manage" />
                </SelectTrigger>
                <SelectContent>
                  {wallets.map((wallet) => (
                    <SelectItem key={wallet.name} value={String(wallet.id)}>
                      <div className="flex items-center gap-3">
                        <Wallet className="h-4 w-4" />
                        <div className="flex flex-col">
                          <span className="font-medium">{wallet.name}</span>
                          <span className="text-xs text-muted-foreground">{wallet.address}</span>
                        </div>
                      </div>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CardContent>
          </Card>

          {/* Balance Overview */}
          <div className="grid gap-4 sm:gap-6 md:grid-cols-2">
            <Card>
              <CardHeader className="flex flex-row items-center justify-between space-y-0">
                <CardTitle className="text-base font-medium">
                  {selectedWallet ? `${selectedWallet.name} BYUSD Balance` : "BYUSD Balance"}
                </CardTitle>
                <Coins className="h-4 w-4 text-blue-600" />
              </CardHeader>
              <CardContent>
                <div className="text-2xl font-bold">
                  ${selectedWallet ? selectedWalletBYUSDBalance.toLocaleString() + " BYUSD" : "0"}
                </div>
                <p className="text-xs text-muted-foreground">
                  {selectedWallet ? "Available in selected wallet" : "Select a wallet to view balance"}
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="flex flex-row items-center justify-between space-y-0">
                <CardTitle className="text-base font-medium">
                  {selectedWallet ? `${selectedWallet.name} ${tokenSymbol} Balance` : `${tokenSymbol} Balance`}
                </CardTitle>
                <Coins className="h-4 w-4 text-green-600" />
              </CardHeader>
              <CardContent>
                <div className="text-2xl font-bold">
                  {selectedWallet ? `${selectedWalletSFLUVBalance.toLocaleString()} ${tokenSymbol}` : "0"}
                </div>
                <p className="text-xs text-muted-foreground">
                  {selectedWallet ? "Available in selected wallet" : "Select a wallet to view balance"}
                </p>
              </CardContent>
            </Card>
          </div>

          {/* Token Conversion Interface */}
          <div className="grid gap-4 sm:gap-6 md:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <ArrowUpDown className="h-5 w-5 text-green-600" />
                  Token Conversion
                  <InfoTip>Convert between BYUSD stablecoins and {tokenSymbol} tokens</InfoTip>
                </CardTitle>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="space-y-2">
                  <Label htmlFor="conversion-type">Conversion Type</Label>
                  <Select value={conversionType} onValueChange={(value: "wrap" | "unwrap") => setConversionType(value)}>
                    <SelectTrigger>
                      <SelectValue placeholder="Select conversion type" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="wrap">
                        <div className="flex items-center gap-2">
                          <ArrowUp className="h-4 w-4 text-green-600" />
                          Wrap
                        </div>
                      </SelectItem>
                      <SelectItem value="unwrap">
                        <div className="flex items-center gap-2">
                          <ArrowDown className="h-4 w-4 text-blue-600" />
                          Unwrap
                        </div>
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <div className="space-y-2">
                  <Label htmlFor="conversion-amount">Amount to {conversionType === "wrap" ? "Wrap" : "Unwrap"}</Label>
                  <Input
                    id="conversion-amount"
                    type="text"
                    placeholder={`Enter ${conversionType === "wrap" ? "BYUSD" : tokenSymbol} amount`}
                    value={amount}
                    onChange={(e) => handleAmountChange(e.target.value)}
                    disabled={isProcessing}
                  />
                  <p className="text-sm text-muted-foreground">Available: {getAvailableBalance()}</p>
                </div>

                <Button
                  onClick={handleTokenConversion}
                  disabled={isProcessing || !amount || !selectedWallet}
                  className="w-full"
                >
                  {isProcessing ? (
                    <>
                      <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                      {conversionType === "wrap" ? "Wrapping..." : "Unwrapping..."}
                    </>
                  ) : (
                    <>
                      {conversionType === "wrap" ? (
                        <ArrowUp className="mr-2 h-4 w-4" />
                      ) : (
                        <ArrowDown className="mr-2 h-4 w-4" />
                      )}
                      {conversionType === "wrap" ? `Wrap to ${tokenSymbol}` : "Unwrap to BYUSD"}
                    </>
                  )}
                </Button>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <CreditCard className="h-5 w-5 text-purple-600" />
                  PayPal Cash Conversion
                  <InfoTip>Convert BYUSD stablecoins to cash in your PayPal account</InfoTip>
                </CardTitle>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="space-y-2">
                  <Label htmlFor="paypal-account">PayPal Account</Label>
                  <div className="flex gap-2">
                    <Select value={selectedPaypalAccount} onValueChange={setSelectedPaypalAccount}>
                      <SelectTrigger className="flex-1">
                        <SelectValue placeholder="Select PayPal account">
                          {selectedPaypalData && (
                            <div className="flex items-center gap-2 truncate">
                              <CreditCard className="h-4 w-4 flex-shrink-0" />
                              <span className="truncate">{selectedPaypalData.name}</span>
                            </div>
                          )}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        {paypalAccounts.map((account) => (
                          <SelectItem key={account.id} value={account.id}>
                            <div className="flex items-center gap-2">
                              <CreditCard className="h-4 w-4" />
                              <div className="flex flex-col">
                                <span className="font-medium">{account.name}</span>
                                <span className="text-xs text-muted-foreground">{account.email}</span>
                              </div>
                              {account.isDefault && (
                                <Badge variant="secondary" className="ml-2 text-xs">
                                  Default
                                </Badge>
                              )}
                            </div>
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <Dialog open={isPaypalModalOpen} onOpenChange={setIsPaypalModalOpen}>
                      <DialogTrigger asChild>
                        <Button variant="outline" size="icon" className="shrink-0">
                          <Plus className="h-4 w-4" />
                        </Button>
                      </DialogTrigger>
                      <DialogContent
                        className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-[500px]"
                        aria-describedby={undefined}
                      >
                        <DialogHeader>
                          <DialogTitle>Connect PayPal Account</DialogTitle>
                        </DialogHeader>
                        <div className="grid gap-4 max-h-[60vh] overflow-y-auto">
                          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                            <div className="space-y-2">
                              <Label htmlFor="paypal-first-name">
                                First Name <span className="text-red-500">*</span>
                              </Label>
                              <Input
                                id="paypal-first-name"
                                type="text"
                                placeholder="John"
                                value={newPaypalFirstName}
                                onChange={(e) => setNewPaypalFirstName(e.target.value)}
                                disabled={isConnectingPaypal}
                              />
                            </div>
                            <div className="space-y-2">
                              <Label htmlFor="paypal-last-name">
                                Last Name <span className="text-red-500">*</span>
                              </Label>
                              <Input
                                id="paypal-last-name"
                                type="text"
                                placeholder="Doe"
                                value={newPaypalLastName}
                                onChange={(e) => setNewPaypalLastName(e.target.value)}
                                disabled={isConnectingPaypal}
                              />
                            </div>
                          </div>
                          <div className="space-y-2">
                            <Label htmlFor="paypal-email">
                              PayPal Email Address <span className="text-red-500">*</span>
                            </Label>
                            <Input
                              id="paypal-email"
                              type="email"
                              placeholder="your-email@example.com"
                              value={newPaypalEmail}
                              onChange={(e) => setNewPaypalEmail(e.target.value)}
                              disabled={isConnectingPaypal}
                            />
                          </div>
                          <div className="space-y-2">
                            <Label htmlFor="paypal-password">
                              PayPal Password <span className="text-red-500">*</span>
                            </Label>
                            <div className="relative">
                              <Input
                                id="paypal-password"
                                type={showPassword ? "text" : "password"}
                                placeholder="Enter your PayPal password"
                                value={newPaypalPassword}
                                onChange={(e) => setNewPaypalPassword(e.target.value)}
                                disabled={isConnectingPaypal}
                                className="pr-10"
                              />
                              <Button
                                type="button"
                                variant="ghost"
                                size="sm"
                                className="absolute right-0 top-0 h-full px-3 py-2 hover:bg-transparent"
                                onClick={() => setShowPassword(!showPassword)}
                                disabled={isConnectingPaypal}
                              >
                                {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                              </Button>
                            </div>
                          </div>
                          <div className="space-y-2">
                            <Label htmlFor="paypal-phone">Phone Number (Optional)</Label>
                            <Input
                              id="paypal-phone"
                              type="tel"
                              placeholder="+1 (555) 123-4567"
                              value={newPaypalPhone}
                              onChange={(e) => setNewPaypalPhone(e.target.value)}
                              disabled={isConnectingPaypal}
                            />
                          </div>
                          <div className="space-y-2">
                            <Label htmlFor="paypal-account-name">
                              Account Display Name <span className="text-red-500">*</span>
                            </Label>
                            <Input
                              id="paypal-account-name"
                              type="text"
                              placeholder="My PayPal Account"
                              value={newPaypalAccountName}
                              onChange={(e) => setNewPaypalAccountName(e.target.value)}
                              disabled={isConnectingPaypal}
                            />
                            <p className="text-xs text-muted-foreground">
                              This name will be displayed in the account selection dropdown.
                            </p>
                          </div>
                          <div className="p-4 bg-blue-50 dark:bg-blue-950 rounded-lg">
                            <div className="flex items-start gap-2">
                              <CreditCard className="h-4 w-4 text-blue-600 mt-0.5 flex-shrink-0" />
                              <div className="text-xs text-blue-700 dark:text-blue-300">
                                <p className="font-medium mb-1">Secure Connection</p>
                                <p>
                                  Your PayPal credentials are encrypted and securely transmitted. We use PayPal's
                                  official API to verify and connect your account.
                                </p>
                              </div>
                            </div>
                          </div>
                        </div>
                        <DialogFooter>
                          <Button
                            className="w-full sm:w-auto"
                            variant="outline"
                            onClick={() => {
                              setIsPaypalModalOpen(false)
                              // Reset form when closing
                              setNewPaypalEmail("")
                              setNewPaypalPassword("")
                              setNewPaypalFirstName("")
                              setNewPaypalLastName("")
                              setNewPaypalPhone("")
                              setNewPaypalAccountName("")
                              setShowPassword(false)
                            }}
                            disabled={isConnectingPaypal}
                          >
                            Cancel
                          </Button>
                          <Button className="w-full sm:w-auto" onClick={handleConnectPaypalAccount} disabled={isConnectingPaypal}>
                            {isConnectingPaypal ? (
                              <>
                                <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                                Connecting...
                              </>
                            ) : (
                              <>
                                <CreditCard className="mr-2 h-4 w-4" />
                                Connect Account
                              </>
                            )}
                          </Button>
                        </DialogFooter>
                      </DialogContent>
                    </Dialog>
                  </div>
                </div>

                <div className="space-y-2">
                  <Label htmlFor="paypal-amount">Amount to Convert</Label>
                  <Input
                    id="paypal-amount"
                    type="text"
                    placeholder="0.00"
                    value={paypalAmount}
                    onChange={(e) => handlePaypalAmountChange(e.target.value)}
                    disabled={isConvertingToPaypal}
                  />
                  <p className="text-sm text-muted-foreground">Available: {getPaypalAvailableBalance()}</p>
                </div>

                <div className="p-3 bg-blue-50 dark:bg-blue-950 rounded-lg">
                  <p className="text-xs text-blue-700 dark:text-blue-300">
                    <strong>Note:</strong> Funds will be transferred to your selected PayPal account. Processing may
                    take 1-3 business days.
                  </p>
                </div>

                <Button
                  onClick={handlePaypalConversion}
                  disabled={isConvertingToPaypal || !paypalAmount || !selectedWallet || !selectedPaypalAccount}
                  variant="outline"
                  className="w-full bg-transparent border-purple-200 hover:bg-purple-50"
                >
                  {isConvertingToPaypal ? (
                    <>
                      <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                      Converting to PayPal...
                    </>
                  ) : (
                    <>
                      <CreditCard className="mr-2 h-4 w-4" />
                      Convert to PayPal Cash
                    </>
                  )}
                </Button>
              </CardContent>
            </Card>
          </div>
        </TabsContent>

        <TabsContent value="users" className="space-y-6">
          <Tabs value={sectionOf("users")} onValueChange={(value) => setSectionOf("users", value)} className="space-y-6">
            <AdminSectionTabs
              label="User sections"
              sections={[
                { value: "all", label: "All users" },
                { value: "improvers", label: "Improvers", badge: pendingImproverCount },
              ]}
            />
            <TabsContent value="all" className="mt-0 space-y-6">
              {adminUsersError && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{adminUsersError}</span>
                </div>
              )}

              <Card>
                <CardHeader>
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                    <div>
                      <CardTitle className="flex items-center gap-2 text-2xl">
                        <Users className="h-5 w-5" />
                        Users
                        <InfoTip>
                          Accounts created in SFLUV. Open someone for their improver status and credentials, their W-9, and
                          their app versions. Export lists the people who opted in to email.
                        </InfoTip>
                      </CardTitle>
                    </div>
                    <Button
                      variant="outline"
                      className="w-full sm:w-auto"
                      onClick={() => void exportAdminEmailList()}
                      disabled={adminEmailExporting}
                    >
                      {adminEmailExporting ? (
                        <Loader2 className="h-4 w-4 animate-spin" />
                      ) : (
                        <Download className="h-4 w-4" />
                      )}
                      Export email list
                    </Button>
                  </div>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="grid gap-3 lg:grid-cols-[minmax(0,1fr)_minmax(280px,360px)]">
                    <div className="space-y-2">
                      <Label htmlFor="admin-users-search">Search users</Label>
                      <div className="relative">
                        <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                        <Input
                          id="admin-users-search"
                          value={adminUsersSearch}
                          onChange={(event) => {
                            setAdminUsersPage(0)
                            setAdminUsersSearch(event.target.value)
                          }}
                          className="pl-9"
                          placeholder="Name, email, phone, wallet, DID"
                        />
                      </div>
                    </div>
                    <div className="space-y-2">
                      <Label htmlFor="admin-users-version-filter">App versions</Label>
                      <Input
                        id="admin-users-version-filter"
                        value={adminUsersVersionFilter}
                        onChange={(event) => {
                          setAdminUsersPage(0)
                          setAdminUsersVersionFilter(event.target.value)
                        }}
                        placeholder="Version or build"
                      />
                    </div>
                  </div>

                  {adminUsersVersionCounts.length > 0 && (
                    <div className="rounded-lg border bg-muted/20 p-4">
                      <div className="mb-3 flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between">
                        <div>
                          <h4 className="flex items-center gap-1.5 text-sm font-semibold">
                            App version breakdown
                            <InfoTip>Latest recorded app version across {adminUsersVersionCountsTotal} active users</InfoTip>
                          </h4>
                        </div>
                        <Badge variant="outline">{adminUsersVersionCounts.length} buckets</Badge>
                      </div>
                      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                        {adminUsersVersionCounts.map((count) => {
                          const filterValue = getAdminUsersVersionFilterValue(count)
                          const selected = filterValue
                            ? selectedAdminUserVersions.some((entry) => entry.toLowerCase() === filterValue.toLowerCase())
                            : false
                          return (
                            <button
                              key={`${count.version_label}-${count.unknown ? "unknown" : "known"}-${count.legacy_inferred ? "legacy" : "current"}`}
                              type="button"
                              disabled={!filterValue}
                              onClick={() => filterValue && toggleAdminUsersVersionFilter(filterValue)}
                              className={cn(
                                "flex min-h-[72px] items-center justify-between gap-3 rounded-md border bg-background px-3 py-2 text-left transition-colors",
                                filterValue ? "hover:bg-muted/60" : "cursor-default opacity-80",
                                selected && "border-primary bg-primary/5",
                              )}
                            >
                              <div className="min-w-0">
                                <p className="truncate text-sm font-medium">
                                  {count.version_label || "Unknown / no version"}
                                </p>
                                <div className="mt-1 flex flex-wrap items-center gap-1">
                                  {count.legacy_inferred && <Badge variant="destructive">Inferred legacy</Badge>}
                                  {count.unknown && <Badge variant="outline">No backend version</Badge>}
                                </div>
                              </div>
                              <span className="text-2xl font-semibold tabular-nums">{count.user_count}</span>
                            </button>
                          )
                        })}
                      </div>
                    </div>
                  )}

                  <div className="flex flex-wrap items-center gap-2">
                    {adminUsersVersionOptions.map((version) => {
                      const selected = selectedAdminUserVersions.some((entry) => entry.toLowerCase() === version.toLowerCase())
                      return (
                        <Button
                          key={version}
                          type="button"
                          variant={selected ? "default" : "outline"}
                          size="sm"
                          onClick={() => toggleAdminUsersVersionFilter(version)}
                        >
                          {version}
                        </Button>
                      )
                    })}
                    {(adminUsersSearch || adminUsersVersionFilter) && (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={() => {
                          setAdminUsersPage(0)
                          setAdminUsersSearch("")
                          setAdminUsersVersionFilter("")
                        }}
                      >
                        <X className="h-4 w-4" />
                        Clear
                      </Button>
                    )}
                  </div>

                  <div className="text-sm text-muted-foreground">
                    Showing{" "}
                    {adminUsersTotal === 0
                      ? "0"
                      : `${adminUsersPage * adminUsersCount + 1}-${Math.min((adminUsersPage + 1) * adminUsersCount, adminUsersTotal)}`}{" "}
                    of {adminUsersTotal} users
                  </div>

                  {adminUsersLoading ? (
                    <div className="flex items-center justify-center gap-2 py-10 text-sm text-muted-foreground">
                      <Loader2 className="h-4 w-4 animate-spin" />
                      Loading users...
                    </div>
                  ) : adminUsers.length === 0 ? (
                    <div className="text-center py-8">
                      <Users className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
                      <h3 className="text-lg font-medium">No Users Found</h3>
                    </div>
                  ) : (
                    <div className="overflow-x-auto rounded-lg border">
                      <table className="w-full min-w-[1100px] text-sm">
                        <thead className="bg-muted/60 text-left text-xs uppercase text-muted-foreground">
                          <tr>
                            <th className="px-4 py-3 font-medium">User</th>
                            <th className="px-4 py-3 font-medium">Contact</th>
                            <th className="px-4 py-3 font-medium">Roles</th>
                            <th className="px-4 py-3 font-medium">App version</th>
                            <th className="px-4 py-3 font-medium">Email opt-in</th>
                            <th className="px-4 py-3 font-medium">Primary wallet</th>
                            <th className="px-4 py-3 font-medium">Actions</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y">
                          {adminUsers.map((adminUser) => {
                            const roleLabels = getAdminUserRoleLabels(adminUser)
                            const latestDevice = getAdminUserLatestClientDevice(adminUser)
                            return (
                              <tr key={adminUser.id} className="align-top">
                                <td className="px-4 py-3">
                                  <p className="font-medium text-black dark:text-white">
                                    {adminUser.contact_name || "Unnamed user"}
                                  </p>
                                  <p className="break-all font-mono text-xs text-muted-foreground">{adminUser.id}</p>
                                </td>
                                <td className="px-4 py-3">
                                  <p className="break-all">{adminUser.contact_email || "No email on profile"}</p>
                                  {adminUser.contact_phone && (
                                    <p className="mt-1 text-xs text-muted-foreground">{adminUser.contact_phone}</p>
                                  )}
                                </td>
                                <td className="px-4 py-3">
                                  {roleLabels.length === 0 ? (
                                    <Badge variant="outline">User</Badge>
                                  ) : (
                                    <div className="flex max-w-[260px] flex-wrap gap-1">
                                      {roleLabels.map((role) => (
                                        <Badge key={`${adminUser.id}-${role}`} variant={role === "Admin" ? "default" : "secondary"}>
                                          {role}
                                        </Badge>
                                      ))}
                                    </div>
                                  )}
                                </td>
                                <td className="px-4 py-3">
                                  <Badge variant={latestDevice?.legacy_inferred ? "destructive" : latestDevice ? "secondary" : "outline"}>
                                    {getAdminUserClientVersionSummary(adminUser)}
                                  </Badge>
                                  {latestDevice && (
                                    <p className="mt-1 text-xs text-muted-foreground">
                                      {latestDevice.platform || "unknown"} · {formatAdminUserDateTime(latestDevice.last_seen_at)}
                                    </p>
                                  )}
                                </td>
                                <td className="px-4 py-3">
                                  <Badge variant={adminUser.mailing_list_opt_in ? "default" : "outline"}>
                                    {adminUser.mailing_list_opt_in ? "Opted in" : "Not opted in"}
                                  </Badge>
                                  {adminUser.mailing_list_opt_in && (
                                    <p className="mt-1 text-xs text-muted-foreground">
                                      {formatAdminUserDateTime(adminUser.mailing_list_opt_in_at)}
                                    </p>
                                  )}
                                </td>
                                <td className="px-4 py-3">
                                  <p className="max-w-[260px] break-all font-mono text-xs text-muted-foreground">
                                    {adminUser.primary_wallet_address || "No primary wallet"}
                                  </p>
                                </td>
                                <td className="px-4 py-3">
                                  <Button
                                    type="button"
                                    variant="outline"
                                    size="sm"
                                    onClick={() => openAdminUser(adminUser)}
                                  >
                                    <Eye className="h-4 w-4" />
                                    View
                                  </Button>
                                </td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  )}

                  <div className="flex items-center justify-between pt-2">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setAdminUsersPage((page) => Math.max(0, page - 1))}
                      disabled={!canLoadPreviousAdminUsersPage || adminUsersLoading}
                    >
                      <ChevronLeft className="h-4 w-4" />
                      Previous
                    </Button>
                    <span className="text-sm text-muted-foreground">Page {adminUsersPage + 1}</span>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setAdminUsersPage((page) => page + 1)}
                      disabled={!canLoadNextAdminUsersPage || adminUsersLoading}
                    >
                      Next
                      <ChevronRight className="h-4 w-4" />
                    </Button>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>
            <TabsContent value="improvers" className="mt-0 space-y-6">
              {improversError && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{improversError}</span>
                </div>
              )}

              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2 text-2xl">
                    <Users className="h-5 w-5" />
                    Improvers
                    <InfoTip>
                      Requests to become an improver, and everyone who has been. Open someone to approve or reject them and
                      to grant or revoke credentials.
                    </InfoTip>
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                    <div className="relative flex-1">
                      <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                      <Input
                        placeholder="Search improvers..."
                        value={improverSearch}
                        onChange={(e) => { setImproverSearch(e.target.value); setImproverPage(0) }}
                        className="pl-9"
                      />
                    </div>
                    <div className="w-full sm:w-[220px] space-y-2">
                      <Label className="text-xs text-muted-foreground">Filter by status</Label>
                      <Select
                        value={improverStatusFilter}
                        onValueChange={(value) => {
                          setImproverStatusFilter(value)
                          setImproverPage(0)
                        }}
                      >
                        <SelectTrigger>
                          <SelectValue placeholder="All statuses" />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="all">All</SelectItem>
                          <SelectItem value="approved">Approved</SelectItem>
                          <SelectItem value="pending">Pending</SelectItem>
                          <SelectItem value="rejected">Rejected</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                  </div>
                  {filteredImprovers.length === 0 ? (
                    <div className="text-center py-8">
                      <Users className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
                      <h3 className="text-lg font-medium">No Improvers Found</h3>
                    </div>
                  ) : (
                    <div className="space-y-4">
                      {filteredImprovers.map((improver) => (
                        <Card
                          key={improver.user_id}
                          className="cursor-pointer hover:shadow-md transition-shadow"
                          onClick={() => openImproverModal(improver)}
                        >
                          <CardContent className="p-4">
                            <div className="flex flex-col items-start gap-3 md:flex-row md:items-center md:justify-between">
                              <div>
                                <p className="font-medium text-black dark:text-white">
                                  {improver.first_name} {improver.last_name}
                                </p>
                                <p className="text-sm text-muted-foreground">{improver.email}</p>
                                <p className="text-xs text-muted-foreground break-all">User: {improver.user_id}</p>
                              </div>
                              <Badge variant={improver.status === "approved" ? "default" : improver.status === "rejected" ? "destructive" : "outline"}>
                                {formatStatusLabel(improver.status)}
                              </Badge>
                            </div>
                          </CardContent>
                        </Card>
                      ))}
                    </div>
                  )}
                  <div className="flex items-center justify-between pt-2">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setImproverPage((p) => Math.max(0, p - 1))}
                      disabled={improverPage === 0}
                    >
                      <ChevronLeft className="h-4 w-4" />
                      Previous
                    </Button>
                    <span className="text-sm text-muted-foreground">Page {improverPage + 1}</span>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setImproverPage((p) => p + 1)}
                      disabled={improvers.length < 20}
                    >
                      Next
                      <ChevronRight className="h-4 w-4" />
                    </Button>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>
          </Tabs>
        </TabsContent>

        <TabsContent value="merchants" className="space-y-6">
          <Tabs value={sectionOf("merchants")} onValueChange={(value) => setSectionOf("merchants", value)} className="space-y-6">
            <AdminSectionTabs
              label="Merchant sections"
              sections={[
                { value: "locations", label: "Locations", badge: pendingLocations.length },
                { value: "payouts", label: "Payouts" },
              ]}
            />
            <TabsContent value="locations" className="mt-0 space-y-6">
              <Card>
                <CardHeader className="gap-3">
                  <CardTitle className="flex items-center gap-2 text-2xl">
                    <Users className="h-6 w-6" />
                    Manage Merchants
                  </CardTitle>
                  <div className="flex flex-col gap-3">
                    <div className="relative">
                      <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                      <Input
                        placeholder="Search merchants..."
                        value={merchantSearch}
                        onChange={(e) => setMerchantSearch(e.target.value)}
                        className="pl-9"
                      />
                    </div>
                    <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                      <div className="text-sm text-muted-foreground">
                        Showing {filteredMerchants.length} of {authedMapLocations.length} merchant applications
                      </div>
                      <div className="w-full sm:w-[220px] space-y-2">
                        <Label className="text-xs text-muted-foreground">Filter by status</Label>
                        <Select value={merchantStatusFilter} onValueChange={setMerchantStatusFilter}>
                          <SelectTrigger>
                            <SelectValue placeholder="All statuses" />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="all">All</SelectItem>
                            <SelectItem value="approved">Approved</SelectItem>
                            <SelectItem value="setup">Setup</SelectItem>
                            <SelectItem value="pending">Pending</SelectItem>
                            <SelectItem value="rejected">Rejected</SelectItem>
                          </SelectContent>
                        </Select>
                      </div>
                    </div>
                  </div>
                </CardHeader>
                <CardContent>
                  {filteredMerchants.length === 0 ? (
                    <div className="text-center py-8">
                      <Building2 className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
                      <h3 className="text-lg font-medium">No Merchant Applications</h3>
                    </div>
                  ) : (
                    <div className="space-y-4">
                      {filteredMerchants.map((location) => (
                        <Card
                          key={location.id}
                          className="cursor-pointer hover:shadow-md transition-shadow"
                          onClick={() => openMerchantModal(location)}
                        >
                          <CardContent className="p-4">
                            <div className="flex flex-col items-start gap-4 sm:flex-row sm:justify-between">
                              <div className="flex min-w-0 flex-1 items-start gap-4">
                                <Avatar className="h-12 w-12">
                                  {/* The merchant's own uploads, in the order that
                                      identifies a listing at avatar size: the icon
                                      is a mark chosen to be legible this small, the
                                      photo is the fallback. image_url is not used —
                                      it holds a Google Maps *page* link captured at
                                      creation, so it never resolves to an image and
                                      this avatar has always fallen through to the
                                      placeholder. */}
                                  <AvatarImage src={location.icon_url || location.photo_url || "/placeholder.svg"} alt={location.name} />
                                  <AvatarFallback>
                                    {location.name
                                      .split(" ")
                                      .filter(Boolean)
                                      .slice(0, 2)
                                      .map((n) => n[0])
                                      .join("")}
                                  </AvatarFallback>
                                </Avatar>
                                <div className="flex-1 space-y-2">
                                  <div>
                                    <h4 className="font-semibold">{location.name}</h4>
                                    <p className="text-sm text-muted-foreground">{location.type}</p>
                                  </div>
                                  <div className="grid gap-1 text-sm">
                                    <div className="flex items-center gap-2">
                                      <Mail className="h-3 w-3" />
                                      <span className="break-all">{location.email}</span>
                                    </div>
                                    <div className="flex items-center gap-2">
                                      <Phone className="h-3 w-3" />
                                      <span>{location.phone}</span>
                                    </div>
                                    <div className="flex items-center gap-2">
                                      <MapPin className="h-3 w-3" />
                                      <span className="break-words">
                                        {location.street}, {location.city}, {location.state}{" "}
                                        {location.zip}
                                      </span>
                                    </div>
                                  </div>
                                </div>
                              </div>
                              <Badge
                                variant={
                                  approvalToStatus(location) === "approved"
                                    ? "default"
                                    : approvalToStatus(location) === "setup"
                                      ? "secondary"
                                      : approvalToStatus(location) === "rejected"
                                        ? "destructive"
                                        : "outline"
                                }
                              >
                                {formatStatusLabel(approvalToStatus(location))}
                              </Badge>
                            </div>
                          </CardContent>
                        </Card>
                      ))}
                    </div>
                  )}
                </CardContent>
              </Card>
            </TabsContent>
            <TabsContent value="payouts" className="mt-0 space-y-6">
              <MerchantPayoutsPanel />
            </TabsContent>
          </Tabs>
        </TabsContent>

        <TabsContent value="organizations" className="space-y-6">
          <OrganizationManagement />
        </TabsContent>

        <TabsContent value="affiliates" className="space-y-6">
          {affiliatesError && (
            <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
              <AlertTriangle className="h-4 w-4 flex-shrink-0" />
              <span>{affiliatesError}</span>
            </div>
          )}

          <Dialog open={affiliateModalOpen} onOpenChange={setAffiliateModalOpen}>
            <DialogContent className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-lg">
              <DialogHeader>
                <DialogTitle>Manage Affiliate</DialogTitle>
                <DialogDescription>
                  {selectedAffiliate?.nickname || selectedAffiliate?.organization || "Affiliate"} ·{" "}
                  {formatStatusLabel(selectedAffiliate?.status || "pending")}
                </DialogDescription>
              </DialogHeader>
              {selectedAffiliate && (
                <div className="space-y-4">
                  <div className="space-y-2">
                    <Label>Nickname</Label>
                    <Input
                      value={affiliateNickname}
                      onChange={(e) => setAffiliateNickname(e.target.value)}
                      placeholder="Display name"
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>Weekly Allocation (SFLuv)</Label>
                    <Input
                      type="number"
                      min="0"
                      value={affiliateWeeklyBalance}
                      onChange={(e) => setAffiliateWeeklyBalance(e.target.value)}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>One-Time Balance (SFLuv)</Label>
                    <Input
                      type="number"
                      min="0"
                      value={affiliateBonus}
                      onChange={(e) => setAffiliateBonus(e.target.value)}
                      placeholder="Set one-time balance"
                    />
                    <p className="text-xs text-muted-foreground">
                      Current one-time balance: {selectedAffiliate.one_time_balance}
                    </p>
                  </div>
                  <div className="space-y-2">
                    <Label>Change Approval Status</Label>
                    <Select
                      value={affiliateStatusDraft}
                      onValueChange={(value) => setAffiliateStatusDraft(value as Affiliate["status"])}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="pending">Pending</SelectItem>
                        <SelectItem value="approved">Approved</SelectItem>
                        <SelectItem value="rejected">Rejected</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>

                  {affiliateModalError && (
                    <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                      <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                      <span>{affiliateModalError}</span>
                    </div>
                  )}

                  <div className="flex justify-end pt-2">
                    <Button
                      className="w-full sm:w-auto"
                      variant="secondary"
                      disabled={affiliateUpdating}
                      onClick={handleAffiliateSave}
                    >
                      {affiliateUpdating ? "Saving..." : "Save Changes"}
                    </Button>
                  </div>
                </div>
              )}
            </DialogContent>
          </Dialog>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-2xl">
                <Users className="h-5 w-5" />
                Manage Affiliates
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex flex-col gap-3">
                <div className="relative">
                  <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                  <Input
                    placeholder="Search affiliates..."
                    value={affiliateSearch}
                    onChange={(e) => { setAffiliateSearch(e.target.value); setAffiliatePage(0) }}
                    className="pl-9"
                  />
                </div>
                <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                  <div className="text-sm text-muted-foreground">
                    Showing {filteredAffiliates.length} affiliates
                  </div>
                  <div className="w-full sm:w-[220px] space-y-2">
                    <Label className="text-xs text-muted-foreground">Filter by status</Label>
                    <Select value={affiliateStatusFilter} onValueChange={setAffiliateStatusFilter}>
                      <SelectTrigger>
                        <SelectValue placeholder="All statuses" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="all">All</SelectItem>
                        <SelectItem value="approved">Approved</SelectItem>
                        <SelectItem value="pending">Pending</SelectItem>
                        <SelectItem value="rejected">Rejected</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                </div>
              </div>
              {filteredAffiliates.length === 0 ? (
                <div className="text-center py-8">
                  <Users className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
                  <h3 className="text-lg font-medium">No Affiliates Found</h3>
                </div>
              ) : (
                <div className="space-y-4">
                  {filteredAffiliates.map((affiliate) => (
                    <Card
                      key={affiliate.user_id}
                      className="cursor-pointer hover:shadow-md transition-shadow"
                      onClick={() => openAffiliateModal(affiliate)}
                    >
                      <CardContent className="flex flex-col items-start gap-2 p-4 sm:flex-row sm:items-center sm:justify-between">
                        <div>
                          <p className="font-medium text-black dark:text-white">
                            {affiliate.nickname || affiliate.organization}
                          </p>
                          {affiliate.nickname && (
                            <p className="text-xs text-muted-foreground">{affiliate.organization}</p>
                          )}
                        </div>
                        <Badge variant={affiliate.status === "approved" ? "default" : affiliate.status === "rejected" ? "destructive" : "outline"}>
                          {formatStatusLabel(affiliate.status)}
                        </Badge>
                      </CardContent>
                    </Card>
                  ))}
                </div>
              )}
              <div className="flex items-center justify-between pt-2">
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setAffiliatePage((p) => Math.max(0, p - 1))}
                  disabled={!canLoadPreviousAffiliatePage}
                >
                  <ChevronLeft className="h-4 w-4" />Previous
                </Button>
                <span className="text-sm text-muted-foreground">Page {affiliatePage + 1}</span>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setAffiliatePage((p) => p + 1)}
                  disabled={!canLoadNextAffiliatePage}
                >
                  Next<ChevronRight className="h-4 w-4" />
                </Button>
              </div>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="proposers" className="space-y-6">
          {proposersError && (
            <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
              <AlertTriangle className="h-4 w-4 flex-shrink-0" />
              <span>{proposersError}</span>
            </div>
          )}

          <Dialog open={proposerModalOpen} onOpenChange={setProposerModalOpen}>
            <DialogContent className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-lg">
              <DialogHeader>
                <DialogTitle>Manage Proposer</DialogTitle>
                <DialogDescription>
                  {selectedProposer?.nickname || selectedProposer?.organization || "Proposer"} ·{" "}
                  {formatStatusLabel(selectedProposer?.status || "pending")}
                </DialogDescription>
              </DialogHeader>
              {selectedProposer && (
                <div className="space-y-4">
                  <div className="space-y-2">
                    <Label>Nickname</Label>
                    <Input
                      value={proposerNickname}
                      onChange={(e) => setProposerNickname(e.target.value)}
                      placeholder="Display name"
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>Notification Email</Label>
                    <Input value={selectedProposer.email} disabled />
                  </div>
                  <div className="space-y-2">
                    <Label>Change Approval Status</Label>
                    <Select
                      value={proposerStatusDraft}
                      onValueChange={(value) => setProposerStatusDraft(value as Proposer["status"])}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="pending">Pending</SelectItem>
                        <SelectItem value="approved">Approved</SelectItem>
                        <SelectItem value="rejected">Rejected</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>

                  {proposerModalError && (
                    <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                      <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                      <span>{proposerModalError}</span>
                    </div>
                  )}

                  <div className="flex justify-end pt-2">
                    <Button
                      className="w-full sm:w-auto"
                      variant="secondary"
                      disabled={proposerUpdating}
                      onClick={handleProposerSave}
                    >
                      {proposerUpdating ? "Saving..." : "Save Changes"}
                    </Button>
                  </div>
                </div>
              )}
            </DialogContent>
          </Dialog>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-2xl">
                <Users className="h-5 w-5" />
                Manage Proposers
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex flex-col gap-3">
                <div className="relative">
                  <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                  <Input
                    placeholder="Search proposers..."
                    value={proposerSearch}
                    onChange={(e) => { setProposerSearch(e.target.value); setProposerPage(0) }}
                    className="pl-9"
                  />
                </div>
                <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                  <div className="text-sm text-muted-foreground">
                    Showing {filteredProposers.length} proposers
                  </div>
                  <div className="w-full sm:w-[220px] space-y-2">
                    <Label className="text-xs text-muted-foreground">Filter by status</Label>
                    <Select value={proposerStatusFilter} onValueChange={setProposerStatusFilter}>
                      <SelectTrigger>
                        <SelectValue placeholder="All statuses" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="all">All</SelectItem>
                        <SelectItem value="approved">Approved</SelectItem>
                        <SelectItem value="pending">Pending</SelectItem>
                        <SelectItem value="rejected">Rejected</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                </div>
              </div>
              {filteredProposers.length === 0 ? (
                <div className="text-center py-8">
                  <Users className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
                  <h3 className="text-lg font-medium">No Proposers Found</h3>
                </div>
              ) : (
                <div className="space-y-4">
                  {filteredProposers.map((proposer) => (
                    <Card
                      key={proposer.user_id}
                      className="cursor-pointer hover:shadow-md transition-shadow"
                      onClick={() => openProposerModal(proposer)}
                    >
                      <CardContent className="flex flex-col items-start gap-2 p-4 sm:flex-row sm:items-center sm:justify-between">
                        <div>
                          <p className="font-medium text-black dark:text-white">
                            {proposer.nickname || proposer.organization}
                          </p>
                          <p className="text-xs text-muted-foreground">{proposer.organization}</p>
                          <p className="text-xs text-muted-foreground">{proposer.email}</p>
                        </div>
                        <Badge variant={proposer.status === "approved" ? "default" : proposer.status === "rejected" ? "destructive" : "outline"}>
                          {formatStatusLabel(proposer.status)}
                        </Badge>
                      </CardContent>
                    </Card>
                  ))}
                </div>
              )}
              <div className="flex items-center justify-between pt-2">
                <Button variant="outline" size="sm" onClick={() => setProposerPage((p) => Math.max(0, p - 1))} disabled={proposerPage === 0}>
                  <ChevronLeft className="h-4 w-4" />Previous
                </Button>
                <span className="text-sm text-muted-foreground">Page {proposerPage + 1}</span>
                <Button variant="outline" size="sm" onClick={() => setProposerPage((p) => p + 1)} disabled={proposers.length < 20}>
                  Next<ChevronRight className="h-4 w-4" />
                </Button>
              </div>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="supervisors" className="space-y-6">
          {supervisorsError && (
            <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
              <AlertTriangle className="h-4 w-4 flex-shrink-0" />
              <span>{supervisorsError}</span>
            </div>
          )}

          <Dialog open={supervisorModalOpen} onOpenChange={setSupervisorModalOpen}>
            <DialogContent className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-lg" aria-describedby={undefined}>
              <DialogHeader>
                <DialogTitle>Manage Supervisor</DialogTitle>
              </DialogHeader>
              {selectedSupervisor && (
                <div className="space-y-4">
                  <div className="space-y-2">
                    <Label>Organization</Label>
                    <Input value={selectedSupervisor.organization} disabled />
                  </div>
                  <div className="space-y-2">
                    <Label>Email</Label>
                    <Input value={selectedSupervisor.email} disabled />
                  </div>
                  <div className="space-y-2">
                    <Label>User ID</Label>
                    <Input value={selectedSupervisor.user_id} disabled className="font-mono text-xs" />
                  </div>
                  <div className="space-y-2">
                    <Label>Nickname</Label>
                    <Input
                      value={supervisorNickname}
                      onChange={(e) => setSupervisorNickname(e.target.value)}
                      placeholder="Nickname (optional)"
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>Change Approval Status</Label>
                    <Select
                      value={supervisorStatusDraft}
                      onValueChange={(value) => setSupervisorStatusDraft(value as Supervisor["status"])}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="pending">Pending</SelectItem>
                        <SelectItem value="approved">Approved</SelectItem>
                        <SelectItem value="rejected">Rejected</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>

                  {supervisorModalError && (
                    <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                      <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                      <span>{supervisorModalError}</span>
                    </div>
                  )}

                  <div className="flex justify-end pt-2">
                    <Button
                      className="w-full sm:w-auto"
                      onClick={saveSupervisorModal}
                      disabled={supervisorModalUpdating}
                    >
                      {supervisorModalUpdating ? "Saving..." : "Save Changes"}
                    </Button>
                  </div>
                </div>
              )}
            </DialogContent>
          </Dialog>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-2xl">
                <Users className="h-5 w-5" />
                Manage Supervisors
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                <div className="relative flex-1">
                  <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                  <Input
                    placeholder="Search supervisors..."
                    value={supervisorSearch}
                    onChange={(e) => { setSupervisorSearch(e.target.value); setSupervisorPage(0) }}
                    className="pl-9"
                  />
                </div>
                <div className="w-full sm:w-[220px] space-y-2">
                  <Label className="text-xs text-muted-foreground">Filter by status</Label>
                  <Select value={supervisorStatusFilter} onValueChange={setSupervisorStatusFilter}>
                    <SelectTrigger>
                      <SelectValue placeholder="All statuses" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="all">All</SelectItem>
                      <SelectItem value="approved">Approved</SelectItem>
                      <SelectItem value="pending">Pending</SelectItem>
                      <SelectItem value="rejected">Rejected</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>
              {filteredSupervisors.length === 0 ? (
                <div className="text-center py-8">
                  <Users className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
                  <h3 className="text-lg font-medium">No Supervisors Found</h3>
                </div>
              ) : (
                <div className="space-y-4">
                  {filteredSupervisors.map((supervisor) => (
                    <Card
                      key={supervisor.user_id}
                      className="cursor-pointer hover:shadow-md transition-shadow"
                      onClick={() => openSupervisorModal(supervisor)}
                    >
                      <CardContent className="p-4">
                        <div className="flex flex-col items-start gap-3 md:flex-row md:items-center md:justify-between">
                          <div>
                            <p className="font-medium text-black dark:text-white">
                              {supervisor.nickname || supervisor.organization}
                            </p>
                            <p className="text-sm text-muted-foreground">{supervisor.organization}</p>
                            <p className="text-sm text-muted-foreground">{supervisor.email}</p>
                            <p className="text-xs text-muted-foreground break-all">User: {supervisor.user_id}</p>
                          </div>
                          <Badge variant={supervisor.status === "approved" ? "default" : supervisor.status === "rejected" ? "destructive" : "outline"}>
                            {formatStatusLabel(supervisor.status)}
                          </Badge>
                        </div>
                      </CardContent>
                    </Card>
                  ))}
                </div>
              )}
              <div className="flex items-center justify-between pt-2">
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setSupervisorPage((p) => Math.max(0, p - 1))}
                  disabled={supervisorPage === 0}
                >
                  <ChevronLeft className="h-4 w-4" />
                  Previous
                </Button>
                <span className="text-sm text-muted-foreground">Page {supervisorPage + 1}</span>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setSupervisorPage((p) => p + 1)}
                  disabled={supervisors.length < 20}
                >
                  Next
                  <ChevronRight className="h-4 w-4" />
                </Button>
              </div>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="workflows" className="space-y-6">
          <Tabs value={sectionOf("workflows")} onValueChange={(value) => setSectionOf("workflows", value)} className="space-y-6">
            <AdminSectionTabs
              label="Workflow sections"
              sections={[
                { value: "workflows", label: "Workflows" },
                { value: "credential-types", label: "Credential types" },
              ]}
            />
            <TabsContent value="workflows" className="mt-0 space-y-6">
              {adminWorkflowsError && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{adminWorkflowsError}</span>
                </div>
              )}

              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2 text-2xl">
                    <FileCheck className="h-5 w-5" />
                    Manage Workflows
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="space-y-3">
                    <div className="relative">
                      <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                      <Input
                        placeholder="Search workflows by title or improver email..."
                        value={adminWorkflowsSearch}
                        onChange={(event) => {
                          setAdminWorkflowsSearch(event.target.value)
                          setAdminWorkflowsPage(0)
                        }}
                        className="pl-9"
                      />
                    </div>
                    <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                      <div className="text-sm text-muted-foreground">
                        {groupedAdminWorkflows.length} of {adminWorkflowsTotal} series
                      </div>
                      <div className="flex items-center gap-2">
                        <Label htmlFor="workflow-include-archived" className="text-sm font-normal text-muted-foreground">
                          Include archived
                        </Label>
                        <Switch
                          id="workflow-include-archived"
                          checked={adminWorkflowsIncludeArchived}
                          onCheckedChange={(checked) => {
                            setAdminWorkflowsIncludeArchived(Boolean(checked))
                            setAdminWorkflowsPage(0)
                          }}
                        />
                      </div>
                    </div>
                  </div>

                  {groupedAdminWorkflows.length === 0 ? (
                    <div className="text-center py-8">
                      <FileCheck className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
                      <h3 className="text-lg font-medium">No Workflows Found</h3>
                    </div>
                  ) : (
                    <div className="space-y-4">
                      {groupedAdminWorkflows.map((group) => {
                        if (group.workflows.length === 0) return null
                        const cardIndex = getAdminSeriesCardIndex(group)
                        const workflow = group.workflows[cardIndex]
                        const canShiftBackward = cardIndex > 0
                        const canShiftForward = cardIndex < group.workflows.length - 1

                        return (
                          <Card
                            key={`admin-series-${group.seriesId}`}
                            className="cursor-pointer transition-shadow hover:shadow-md"
                            onClick={() => void openAdminSeriesWorkflowDetails(group, cardIndex)}
                          >
                            <CardContent className="p-4 space-y-3">
                              <div className="flex flex-col items-start gap-3 md:flex-row md:items-center md:justify-between">
                                <div>
                                  <p className="font-medium text-black dark:text-white">{workflow.title}</p>
                                  <p className="text-xs text-muted-foreground">
                                    Start: {new Date(workflow.start_at * 1000).toLocaleString()}
                                  </p>
                                </div>
                                <Badge
                                  variant={
                                    workflow.status === "approved" || workflow.status === "in_progress"
                                      ? "default"
                                      : workflow.status === "blocked"
                                        ? "secondary"
                                        : "outline"
                                  }
                                >
                                  {formatWorkflowDisplayStatus(workflow)}
                                </Badge>
                              </div>
                              {/* Finalized, but not by being finished. Shown next to
                                  the status because "Finalized" alone would read as
                                  the work having been delivered. */}
                              {workflow.partially_completed && (
                                <Badge variant="outline" className="w-fit border-amber-400/70 text-amber-700 dark:text-amber-400">
                                  Partially completed — window closed with steps undone
                                </Badge>
                              )}

                              <p className="text-sm text-muted-foreground line-clamp-2">{workflow.description || "No description provided."}</p>
                              <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
                                <span>Series workflow {cardIndex + 1} of {group.workflows.length}</span>
                                <span>Recurrence: {workflow.recurrence.replace("_", " ")}</span>
                              </div>
                              <div className="flex flex-wrap gap-1">
                                {workflow.assigned_improver_emails.length === 0 ? (
                                  <Badge variant="outline">No assigned improvers</Badge>
                                ) : (
                                  workflow.assigned_improver_emails.map((email) => (
                                    <Badge key={`${workflow.id}-${email}`} variant="secondary" className="max-w-full truncate">
                                      {email}
                                    </Badge>
                                  ))
                                )}
                              </div>

                              <div className="space-y-2 border-t border-border/60 pt-3">
                                <div className="grid grid-cols-2 gap-2 sm:w-fit">
                                  <Button
                                    className="w-full"
                                    size="sm"
                                    variant="outline"
                                    onClick={(event) => {
                                      event.stopPropagation()
                                      shiftAdminSeriesCardIndex(group, -1)
                                    }}
                                    disabled={!canShiftBackward}
                                    aria-label="Show previous workflow in this series"
                                  >
                                    <ChevronLeft className="h-4 w-4" />
                                  </Button>
                                  <Button
                                    className="w-full"
                                    size="sm"
                                    variant="outline"
                                    onClick={(event) => {
                                      event.stopPropagation()
                                      shiftAdminSeriesCardIndex(group, 1)
                                    }}
                                    disabled={!canShiftForward}
                                    aria-label="Show next workflow in this series"
                                  >
                                    <ChevronRight className="h-4 w-4" />
                                  </Button>
                                </div>
                                <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
                                  <Button
                                    className="w-full sm:w-auto"
                                    size="sm"
                                    variant="outline"
                                    onClick={(event) => {
                                      event.stopPropagation()
                                      void openAdminSeriesWorkflowDetails(group, cardIndex)
                                    }}
                                  >
                                    View Details
                                  </Button>
                                  <Button
                                    className="w-full sm:w-auto"
                                    size="sm"
                                    variant="destructive"
                                    onClick={(event) => {
                                      event.stopPropagation()
                                      void openAdminRevokeModal(group.seriesId)
                                    }}
                                  >
                                    Revoke Improver Claim
                                  </Button>
                                </div>
                              </div>
                            </CardContent>
                          </Card>
                        )
                      })}
                    </div>
                  )}

                  <div className="flex items-center justify-between pt-2">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setAdminWorkflowsPage((page) => Math.max(0, page - 1))}
                      disabled={adminWorkflowsPage === 0}
                    >
                      <ChevronLeft className="h-4 w-4" />
                      Previous
                    </Button>
                    <span className="text-sm text-muted-foreground">Page {adminWorkflowsPage + 1}</span>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setAdminWorkflowsPage((page) => page + 1)}
                      disabled={(adminWorkflowsPage + 1) * adminWorkflowsCount >= adminWorkflowsTotal}
                    >
                      Next
                      <ChevronRight className="h-4 w-4" />
                    </Button>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>
            <TabsContent value="credential-types" className="mt-0 space-y-6">
              {credentialTypesError && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{credentialTypesError}</span>
                </div>
              )}

              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2 text-2xl">
                    <FileCheck className="h-5 w-5" />
                    Credential Types
                    <InfoTip>Define the credential types that issuers can grant to users.</InfoTip>
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-6">
                  <form onSubmit={createCredentialType} className="space-y-3">
                    <p className="text-sm font-medium">Add New Credential Type</p>
                    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
                      <div className="space-y-2">
                        <Label htmlFor="cred-value" className="text-xs">Value (slug)</Label>
                        <Input
                          id="cred-value"
                          value={newCredentialValue}
                          onChange={(e) => setNewCredentialValue(e.target.value.toLowerCase().replace(/[^a-z0-9_]/g, ""))}
                          placeholder="e.g. dpw_certified"
                          className="font-mono text-sm"
                        />
                      </div>
                      <div className="space-y-2">
                        <Label htmlFor="cred-label" className="text-xs">Display Label</Label>
                        <Input
                          id="cred-label"
                          value={newCredentialLabel}
                          onChange={(e) => setNewCredentialLabel(e.target.value)}
                          placeholder="e.g. DPW Certified"
                        />
                      </div>
                      <div className="space-y-2">
                        <Label htmlFor="cred-visibility" className="text-xs">Visibility</Label>
                        <Select
                          value={newCredentialVisibility}
                          onValueChange={(value) => setNewCredentialVisibility(normalizeCredentialVisibility(value))}
                        >
                          <SelectTrigger id="cred-visibility">
                            <SelectValue placeholder="Select visibility" />
                          </SelectTrigger>
                          <SelectContent>
                            {credentialVisibilityOptions.map((option) => (
                              <SelectItem key={option.value} value={option.value}>
                                {option.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                      <div className="space-y-2">
                        <Label htmlFor="cred-parent" className="text-xs">List under (optional)</Label>
                        <Select
                          value={newCredentialParent || "__top"}
                          onValueChange={(value) => setNewCredentialParent(value === "__top" ? "" : value)}
                        >
                          <SelectTrigger id="cred-parent">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="__top">Nothing (top level)</SelectItem>
                            {credentialTypes.map((ct) => (
                              <SelectItem key={ct.value} value={ct.value}>
                                {ct.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    </div>
                    <p className="text-xs text-muted-foreground">
                      {credentialVisibilityOptions.find((option) => option.value === newCredentialVisibility)?.description}
                    </p>
                    <p className="text-xs text-muted-foreground">Note: Deleting a credential type does not revoke existing grants.</p>
                    <div className="flex justify-end pt-3">
                      <Button className="w-full sm:w-auto" type="submit" disabled={credentialTypeSaving || !newCredentialValue || !newCredentialLabel}>
                        {credentialTypeSaving ? <><Loader2 className="mr-2 h-4 w-4 animate-spin" />Adding...</> : <><Plus className="mr-2 h-4 w-4" />Add Type</>}
                      </Button>
                    </div>
                  </form>

                  <div className="space-y-4 border-t pt-4">
                    <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                      <div className="relative flex-1">
                        <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                        <Input
                          placeholder="Search by credential title or slug..."
                          value={credentialTypeSearch}
                          onChange={(event) => {
                            setCredentialTypeSearch(event.target.value)
                            setCredentialTypePage(0)
                          }}
                          className="pl-9"
                        />
                      </div>
                      <p className="text-xs text-muted-foreground sm:text-right">
                        {filteredCredentialTypes.length} credential{filteredCredentialTypes.length === 1 ? "" : "s"} found
                      </p>
                    </div>

                    {filteredCredentialTypes.length === 0 ? (
                      <p className="text-sm text-muted-foreground py-4 text-center">No credential types match your search.</p>
                    ) : (
                      <div className="space-y-2">
                        {paginatedCredentialTypes.map((credentialType) => {
                          const badgePreview = buildCredentialBadgeDataUrl(credentialType)
                          return (
                            <Card
                              key={credentialType.value}
                              className={cn(
                                "cursor-pointer transition-shadow hover:shadow-md",
                                selectedCredentialType?.value === credentialType.value && "ring-2 ring-primary",
                              )}
                              onClick={() => openCredentialTypeModal(credentialType)}
                            >
                              <CardContent className="flex flex-col gap-3 p-3 sm:flex-row sm:items-center sm:justify-between">
                                <div className="flex items-center gap-3 min-w-0">
                                  <div className="h-12 w-12 shrink-0 overflow-hidden rounded-md border bg-secondary/40">
                                    {badgePreview ? (
                                      <img
                                        src={badgePreview}
                                        alt={`${credentialType.label} badge`}
                                        className="h-full w-full object-cover"
                                      />
                                    ) : (
                                      <div className="flex h-full w-full items-center justify-center text-muted-foreground">
                                        <FileCheck className="h-4 w-4" />
                                      </div>
                                    )}
                                  </div>
                                  <div className="min-w-0">
                                    <p className="font-medium text-sm truncate">{credentialType.label}</p>
                                    <p className="font-mono text-xs text-muted-foreground truncate">{credentialType.value}</p>
                                    {credentialType.parent_value && (
                                      <p className="text-xs text-muted-foreground truncate">
                                        Listed under {formatCredentialLabel(credentialType.parent_value, credentialLabelMap)}
                                      </p>
                                    )}
                                    <Badge
                                      variant="outline"
                                      className={cn(
                                        "mt-2 capitalize text-[10px] leading-none",
                                        getCredentialVisibilityBadgeClassName(credentialType.visibility),
                                      )}
                                    >
                                      {getCredentialVisibilityLabel(credentialType.visibility)}
                                    </Badge>
                                  </div>
                                </div>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  className="w-full text-red-600 border-red-300 hover:bg-red-50 sm:w-auto"
                                  onClick={(event) => {
                                    event.stopPropagation()
                                    void deleteCredentialType(credentialType)
                                  }}
                                >
                                  <X className="h-4 w-4" />
                                  Delete
                                </Button>
                              </CardContent>
                            </Card>
                          )
                        })}
                      </div>
                    )}

                    <div className="flex items-center justify-between pt-2">
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => setCredentialTypePage((page) => Math.max(0, page - 1))}
                        disabled={credentialTypePage === 0}
                      >
                        <ChevronLeft className="h-4 w-4" />
                        Previous
                      </Button>
                      <span className="text-sm text-muted-foreground">
                        Page {Math.min(credentialTypePage + 1, credentialTypesTotalPages)} of {credentialTypesTotalPages}
                      </span>
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => setCredentialTypePage((page) => page + 1)}
                        disabled={credentialTypePage >= credentialTypesTotalPages - 1 || filteredCredentialTypes.length === 0}
                      >
                        Next
                        <ChevronRight className="h-4 w-4" />
                      </Button>
                    </div>
                  </div>
                </CardContent>
              </Card>

              <Dialog
                open={credentialTypeModalOpen}
                onOpenChange={(open) => {
                  if (open) {
                    setCredentialTypeModalOpen(true)
                    return
                  }
                  closeCredentialTypeModal()
                }}
              >
                <DialogContent className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-lg" aria-describedby={undefined}>
                  <DialogHeader>
                    <DialogTitle>Credential Type Details</DialogTitle>
                  </DialogHeader>

                  {selectedCredentialType && (
                    <div className="space-y-4">
                      <div className="space-y-2">
                        <Label htmlFor="credential-type-title">Credential Title</Label>
                        <Input
                          id="credential-type-title"
                          value={credentialTypeDraftLabel}
                          onChange={(event) => setCredentialTypeDraftLabel(event.target.value)}
                          placeholder="Credential title"
                        />
                      </div>

                      <div className="space-y-2">
                        <Label htmlFor="credential-type-slug">Credential Slug</Label>
                        <div className="flex gap-2">
                          <Input
                            id="credential-type-slug"
                            value={selectedCredentialType.value}
                            readOnly
                            className="font-mono text-sm"
                          />
                          <Button
                            type="button"
                            variant="outline"
                            onClick={copyCredentialSlug}
                            className="shrink-0"
                          >
                            <Copy className="mr-2 h-4 w-4" />
                            Copy
                          </Button>
                        </div>
                      </div>

                      <div className="space-y-2">
                        <Label htmlFor="credential-type-visibility">Visibility</Label>
                        <Select
                          value={credentialTypeDraftVisibility}
                          onValueChange={(value) => setCredentialTypeDraftVisibility(normalizeCredentialVisibility(value))}
                        >
                          <SelectTrigger id="credential-type-visibility">
                            <SelectValue placeholder="Select visibility" />
                          </SelectTrigger>
                          <SelectContent>
                            {credentialVisibilityOptions.map((option) => (
                              <SelectItem key={option.value} value={option.value}>
                                {option.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                        <p className="text-xs text-muted-foreground">
                          {credentialVisibilityOptions.find((option) => option.value === credentialTypeDraftVisibility)?.description}
                        </p>
                      </div>

                      <div className="space-y-2">
                        <div className="flex items-center gap-2">
                          <Label htmlFor="credential-type-parent">List under (optional)</Label>
                          <InfoTip>
                            When granting, this credential appears in a submenu under the one chosen here. It only groups them in the menu:
                            holding one does not give the other.
                          </InfoTip>
                        </div>
                        <Select
                          value={credentialTypeDraftParent || "__top"}
                          onValueChange={(value) => setCredentialTypeDraftParent(value === "__top" ? "" : value)}
                        >
                          <SelectTrigger id="credential-type-parent">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="__top">Nothing (top level)</SelectItem>
                            {(() => {
                              // Not itself, and not anything already listed under it (that would make a loop).
                              const below = selectedCredentialType ? credentialDescendants(credentialTypes, selectedCredentialType.value) : new Set<string>()
                              return credentialTypes
                                .filter((ct) => ct.value !== selectedCredentialType?.value && !below.has(ct.value))
                                .map((ct) => (
                                  <SelectItem key={ct.value} value={ct.value}>
                                    {ct.label}
                                  </SelectItem>
                                ))
                            })()}
                          </SelectContent>
                        </Select>
                      </div>

                      <div className="space-y-2">
                        <Label>Badge Image</Label>
                        <div className="flex items-center gap-3">
                          <div className="h-20 w-20 overflow-hidden rounded-md border bg-secondary/40">
                            {credentialTypeDraftBadgePreview ? (
                              <img
                                src={credentialTypeDraftBadgePreview}
                                alt={`${selectedCredentialType.label} badge`}
                                className="h-full w-full object-cover"
                              />
                            ) : (
                              <div className="flex h-full w-full items-center justify-center text-xs text-muted-foreground text-center px-2">
                                No badge
                              </div>
                            )}
                          </div>
                          <div className="space-y-2">
                            <Input type="file" accept="image/*" onChange={uploadCredentialBadge} />
                            <p className="text-xs text-muted-foreground">PNG, JPG, GIF, and WebP up to {maxCredentialBadgeUploadLabel}.</p>
                            {credentialTypeDraftBadgePreview && (
                              <Button type="button" variant="outline" size="sm" onClick={clearCredentialBadge}>
                                Remove Badge
                              </Button>
                            )}
                          </div>
                        </div>
                      </div>

                      {credentialTypeModalError && (
                        <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                          <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                          <span>{credentialTypeModalError}</span>
                        </div>
                      )}

                      <DialogFooter className="flex-col-reverse sm:flex-row sm:justify-between">
                        <Button
                          type="button"
                          variant="outline"
                          className="w-full text-red-600 border-red-300 hover:bg-red-50 sm:w-auto"
                          disabled={credentialTypeModalSaving}
                          onClick={() => void deleteCredentialType(selectedCredentialType)}
                        >
                          <X className="mr-2 h-4 w-4" />
                          Delete Type
                        </Button>
                        <Button
                          type="button"
                          className="w-full sm:w-auto"
                          onClick={saveCredentialTypeModal}
                          disabled={credentialTypeModalSaving || !credentialTypeDraftLabel.trim()}
                        >
                          {credentialTypeModalSaving ? <><Loader2 className="mr-2 h-4 w-4 animate-spin" />Saving...</> : "Save Changes"}
                        </Button>
                      </DialogFooter>
                    </div>
                  )}
                </DialogContent>
              </Dialog>
            </TabsContent>
          </Tabs>
        </TabsContent>

        <TabsContent value="issuers" className="space-y-6">
          {(issuerRequestsError || issuersError) && (
            <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
              <AlertTriangle className="h-4 w-4 flex-shrink-0" />
              <span>{issuerRequestsError || issuersError}</span>
            </div>
          )}

          <Dialog open={issuerRequestModalOpen} onOpenChange={setIssuerRequestModalOpen}>
            <DialogContent className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-lg" aria-describedby={undefined}>
              <DialogHeader>
                <DialogTitle>Manage Issuer</DialogTitle>
              </DialogHeader>
              {selectedIssuerRequest && (
                <div className="space-y-4">
                  <div className="space-y-2">
                    <Label>Organization</Label>
                    <Input value={selectedIssuerRequest.organization} disabled />
                  </div>
                  <div className="space-y-2">
                    <Label>Email</Label>
                    <Input value={selectedIssuerRequest.email} disabled />
                  </div>
                  <div className="space-y-2">
                    <Label>User ID</Label>
                    <Input value={selectedIssuerRequest.user_id} disabled className="font-mono text-xs" />
                  </div>
                  <div className="space-y-2">
                    <Label>Nickname</Label>
                    <Input
                      value={issuerRequestNickname}
                      onChange={(e) => setIssuerRequestNickname(e.target.value)}
                      placeholder="Nickname (optional)"
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>Change Approval Status</Label>
                    <Select value={issuerRequestStatusDraft} onValueChange={setIssuerRequestStatusDraft}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="pending">Pending</SelectItem>
                        <SelectItem value="approved">Approved</SelectItem>
                        <SelectItem value="rejected">Rejected</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>

                  <div className="space-y-2">
                    <Label>Allowed Credentials</Label>
                    {credentialTypes.length === 0 ? (
                      <p className="flex items-center gap-1.5 text-sm text-muted-foreground">
                        No credential types defined.
                        <InfoTip>Add types under Workflows → Credential types.</InfoTip>
                      </p>
                    ) : (
                      <>
                        <Select value={issuerScopePicker} onValueChange={(value) => addIssuerScope(value)}>
                          <SelectTrigger>
                            <SelectValue placeholder="Select a credential to add" />
                          </SelectTrigger>
                          <SelectContent>
                            {credentialTypes
                              .filter((ct) => !issuerScopes.includes(ct.value))
                              .map((ct) => (
                                <SelectItem key={ct.value} value={ct.value}>
                                  {ct.label}
                                </SelectItem>
                              ))}
                          </SelectContent>
                        </Select>

                        <div className="flex flex-wrap gap-2 pt-2">
                          {issuerScopes.length === 0 ? (
                            <span className="text-xs text-muted-foreground">No credential scopes selected</span>
                          ) : (
                            issuerScopes.map((credential) => {
                              const credentialLabel = formatCredentialLabel(credential, credentialLabelMap)
                              return (
                                <Badge key={credential} variant="secondary" className="gap-1">
                                  {credentialLabel}
                                  <button
                                    type="button"
                                    className="ml-1"
                                    onClick={() => removeIssuerScope(credential)}
                                    aria-label={`Remove ${credentialLabel}`}
                                  >
                                    <X className="h-3 w-3" />
                                  </button>
                                </Badge>
                              )
                            })
                          )}
                        </div>
                      </>
                    )}
                  </div>

                  {issuerRequestModalError && (
                    <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                      <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                      <span>{issuerRequestModalError}</span>
                    </div>
                  )}

                  <div className="flex justify-end pt-2">
                    <Button
                      className="w-full sm:w-auto"
                      onClick={saveIssuerRequestModal}
                      disabled={!!issuerRequestSaving[selectedIssuerRequest.user_id] || issuerSaving}
                    >
                      {!!issuerRequestSaving[selectedIssuerRequest.user_id] || issuerSaving ? "Saving..." : "Save Changes"}
                    </Button>
                  </div>
                </div>
              )}
            </DialogContent>
          </Dialog>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-2xl">
                <Users className="h-5 w-5" />
                Manage Issuers
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                <div className="relative flex-1">
                  <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                  <Input
                    placeholder="Search issuers..."
                    value={issuerRequestSearch}
                    onChange={(e) => { setIssuerRequestSearch(e.target.value); setIssuerRequestPage(0) }}
                    className="pl-9"
                  />
                </div>
                <div className="w-full sm:w-[220px] space-y-2">
                  <Label className="text-xs text-muted-foreground">Filter by status</Label>
                  <Select value={issuerStatusFilter} onValueChange={setIssuerStatusFilter}>
                    <SelectTrigger>
                      <SelectValue placeholder="All statuses" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="all">All</SelectItem>
                      <SelectItem value="approved">Approved</SelectItem>
                      <SelectItem value="pending">Pending</SelectItem>
                      <SelectItem value="rejected">Rejected</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>

              {filteredIssuerRequests.length === 0 ? (
                <div className="py-8 text-center">
                  <Users className="mx-auto mb-4 h-12 w-12 text-muted-foreground" />
                  <h3 className="text-lg font-medium">No Issuer Requests</h3>
                </div>
              ) : (
                <div className="space-y-4">
                  {filteredIssuerRequests.map((req) => (
                    <Card
                      key={req.user_id}
                      className={`cursor-pointer hover:shadow-md transition-shadow ${selectedIssuerRequest?.user_id === req.user_id ? "ring-2 ring-primary" : ""}`}
                      onClick={() => openIssuerRequestModal(req)}
                    >
                      <CardContent className="flex flex-col items-start gap-2 p-4 sm:flex-row sm:items-center sm:justify-between">
                        <div>
                          <p className="font-medium text-black dark:text-white break-words">{req.nickname || req.organization}</p>
                          {req.nickname && <p className="text-xs text-muted-foreground">{req.organization}</p>}
                        </div>
                        <Badge variant={req.status === "approved" ? "default" : req.status === "rejected" ? "destructive" : "outline"}>
                          {formatStatusLabel(req.status)}
                        </Badge>
                      </CardContent>
                    </Card>
                  ))}
                </div>
              )}
              <div className="flex items-center justify-between pt-2">
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setIssuerRequestPage((p) => Math.max(0, p - 1))}
                  disabled={issuerRequestPage === 0}
                >
                  <ChevronLeft className="h-4 w-4" />
                  Previous
                </Button>
                <span className="text-sm text-muted-foreground">Page {issuerRequestPage + 1}</span>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setIssuerRequestPage((p) => p + 1)}
                  disabled={issuerRequests.length < 20}
                >
                  Next
                  <ChevronRight className="h-4 w-4" />
                </Button>
              </div>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="events" className="space-y-6">
          <Tabs value={sectionOf("events")} onValueChange={(value) => setSectionOf("events", value)} className="space-y-6">
            <AdminSectionTabs
              label="Event sections"
              sections={[
                { value: "events", label: "Events", badge: pendingEventCount },
                { value: "surveys", label: "Surveys" },
              ]}
            />
            <TabsContent value="surveys" className="mt-0 space-y-6">
              <SurveysManager surveysBase="/admin/surveys" isAdmin />
            </TabsContent>
            <TabsContent value="events" className="mt-0 space-y-6">
          <VolunteerEventsManager
            basePath="/admin/volunteer-events"
            canReview
            pendingCount={pendingEventCount}
            reloadToken={volunteerEventsReload}
            onEditEvent={(event) => setEditingVolunteerEvent(event)}
            /*
             * The faucet figure takes the subtitle's place. Rewards are
             * reserved from it at approval, so it is the number an admin needs
             * while they are looking at this queue — it used to sit in a card
             * of its own below the list, which is the last place anyone
             * deciding whether to approve an event would look.
             */
            description={
              <span className="flex flex-wrap items-center gap-2">
                {/* A real button with the badge's look, so the keyboard can
                    reach the Drain Faucet dialog too. */}
                <button
                  type="button"
                  className={cn(
                    badgeVariants(),
                    "cursor-pointer px-3 py-1 text-xs sm:text-sm focus:ring-0 focus:ring-offset-0 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
                  )}
                  onClick={toggleDrainFaucetModal}
                  aria-label={`Drain the faucet (balance ${faucetBalance} SFLuv${unallocatedBalance !== undefined ? `, ${unallocatedBalance} unallocated` : ""})`}
                >
                  {unallocatedBalance !== undefined
                    ? `${unallocatedBalance} / ${faucetBalance} SFLuv Available`
                    : `${faucetBalance} SFLuv`}
                </button>
                <span className="text-xs sm:text-sm text-muted-foreground">unallocated in faucet</span>
              </span>
            }
            action={<Button onClick={toggleNewEventModal}>+ New Event</Button>}
          />
          {eventsError != "" && (
            <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
              <AlertTriangle className="h-4 w-4 flex-shrink-0" />
              <span>{eventsError}</span>
            </div>
          )}
          {/* Editing reuses the create form, so the two can never diverge. */}
          <AddVolunteerEventModal
            key={editingVolunteerEvent?.id ?? "new"}
            open={editingVolunteerEvent !== null}
            onOpenChange={(next) => !next && setEditingVolunteerEvent(null)}
            editEvent={editingVolunteerEvent}
            createEvent={(draft) => saveVolunteerEventEdit(editingVolunteerEvent?.id ?? "", draft)}
            stagePhoto={holdPhotoForEdit}
            discardPhoto={dropHeldPhoto}
            removeExistingPhoto={deleteEventPhoto}
            unallocatedBalance={unallocatedBalance !== undefined ? Number(unallocatedBalance) : 0}
            submitLabel="Save changes"
            waiverOptions={waiverOptions}
            surveysScope="/admin"
          />

          <AddVolunteerEventModal
            open={eventsModalOpen}
            onOpenChange={toggleNewEventModal}
            createEvent={handleCreateVolunteerEvent}
            stagePhoto={stageVolunteerEventPhoto}
            discardPhoto={discardVolunteerEventPhoto}
            unallocatedBalance={unallocatedBalance !== undefined ? Number(unallocatedBalance) : 0}
            waiverOptions={waiverOptions}
            surveysScope="/admin"
          />
          <DrainFaucetModal
            open={drainFaucetModalOpen}
            onOpenChange={toggleDrainFaucetModal}
            handleDrainFaucet={handleDrainFaucet}
            drainFaucetError={drainFaucetError}
            faucetBalance={faucetBalance === "-" ? undefined : String(faucetBalance)}
          />
            </TabsContent>
          </Tabs>
        </TabsContent>

        <TabsContent value="qrcodes" className="space-y-6">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <QrCode className="h-5 w-5" />
                Generate Event QR Codes
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-8">
              {/* Event Information */}
              <div className="space-y-4">
                <h3 className="text-lg font-semibold">Event Information</h3>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div className="space-y-2">
                    <Label>Event Start Date</Label>
                    <Popover>
                      <PopoverTrigger asChild>
                        <Button
                          variant="outline"
                          className={cn(
                            "w-full justify-start text-left font-normal",
                            !eventStartDate && "text-muted-foreground",
                          )}
                          disabled={isGeneratingCodes}
                        >
                          <CalendarIcon className="mr-2 h-4 w-4" />
                          {eventStartDate ? eventStartDate.toLocaleDateString() : "Select start date"}
                        </Button>
                      </PopoverTrigger>
                      <PopoverContent className="w-auto p-0">
                        <Calendar
                          mode="single"
                          selected={eventStartDate}
                          onSelect={setEventStartDate}
                          initialFocus
                          className="border-none shadow-md"
                        />
                      </PopoverContent>
                    </Popover>
                  </div>

                  <div className="space-y-2">
                    <Label>Event End Date</Label>
                    <Popover>
                      <PopoverTrigger asChild>
                        <Button
                          variant="outline"
                          className={cn(
                            "w-full justify-start text-left font-normal",
                            !eventEndDate && "text-muted-foreground",
                          )}
                          disabled={isGeneratingCodes}
                        >
                          <CalendarIcon className="mr-2 h-4 w-4" />
                          {eventEndDate ? eventEndDate.toLocaleDateString() : "Select end date"}
                        </Button>
                      </PopoverTrigger>
                      <PopoverContent className="w-auto p-0">
                        <Calendar
                          mode="single"
                          selected={eventEndDate}
                          onSelect={setEventEndDate}
                          initialFocus
                          className="border-none shadow-md"
                        />
                      </PopoverContent>
                    </Popover>
                  </div>
                </div>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div className="space-y-2">
                    <Label htmlFor="start-time">Start Time</Label>
                    <Input
                      id="start-time"
                      type="time"
                      value={eventStartTime}
                      onChange={(e) => setEventStartTime(e.target.value)}
                      disabled={isGeneratingCodes}
                    />
                  </div>

                  <div className="space-y-2">
                    <Label htmlFor="end-time">End Time</Label>
                    <Input
                      id="end-time"
                      type="time"
                      value={eventEndTime}
                      onChange={(e) => setEventEndTime(e.target.value)}
                      disabled={isGeneratingCodes}
                    />
                  </div>
                </div>
              </div>

              {/* QR Code Configuration */}
              <div className="space-y-4">
                <h3 className="text-lg font-semibold">QR Code Configuration</h3>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div className="space-y-2">
                    <Label htmlFor="sfluv-per-code">SFLuv per QR Code</Label>
                    <Input
                      id="sfluv-per-code"
                      type="text"
                      placeholder="50"
                      value={sfluvPerCode}
                      onChange={(e) => {
                        const formatted = formatAmount(e.target.value)
                        setSfluvPerCode(formatted)
                      }}
                      disabled={isGeneratingCodes}
                    />
                    <p className="text-xs text-muted-foreground">Amount of SFLuv each volunteer will receive</p>
                  </div>

                  <div className="space-y-2">
                    <Label htmlFor="number-of-codes">Number of QR Codes</Label>
                    <Input
                      id="number-of-codes"
                      type="number"
                      placeholder="100"
                      min="1"
                      max="1000"
                      value={numberOfCodes}
                      onChange={(e) => setNumberOfCodes(e.target.value)}
                      disabled={isGeneratingCodes}
                    />
                    <p className="text-xs text-muted-foreground">Maximum 1000 codes per event</p>
                  </div>
                </div>

                <div className="p-4 bg-blue-50 dark:bg-blue-950 rounded-lg">
                  <div className="flex items-start gap-2">
                    <QrCode className="h-4 w-4 text-blue-600 mt-0.5 flex-shrink-0" />
                    <div className="text-xs text-blue-700 dark:text-blue-300">
                      <p className="font-medium mb-1">QR Code Usage</p>
                      <p>
                        Each QR code can only be redeemed once during the event period. Volunteers scan the code to
                        receive their SFLuv directly to their wallet.
                      </p>
                    </div>
                  </div>
                </div>
              </div>

              {/* Generation Actions */}
              <div className="flex flex-col gap-3 sm:flex-row">
                <Button
                  onClick={handleGenerateQRCodes}
                  disabled={isGeneratingCodes || !eventStartDate || !eventEndDate}
                  className="w-full sm:flex-1"
                >
                  {isGeneratingCodes ? (
                    <>
                      <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                      Generating QR Codes...
                    </>
                  ) : (
                    <>
                      <QrCode className="mr-2 h-4 w-4" />
                      Generate QR Codes
                    </>
                  )}
                </Button>

                {generatedCodes.length > 0 && (
                  <Button className="w-full sm:w-auto" onClick={handleDownloadQRCodes} variant="outline" disabled={isGeneratingCodes}>
                    <Download className="mr-2 h-4 w-4" />
                    Download CSV
                  </Button>
                )}
              </div>

              {/* Generated Codes Preview */}
              {generatedCodes.length > 0 && (
                <div className="space-y-4">
                  <h3 className="text-lg font-semibold">Generated QR Codes</h3>

                  <div className="p-4 bg-green-50 dark:bg-green-950 rounded-lg">
                    <div className="flex items-center gap-2 mb-2">
                      <Check className="h-4 w-4 text-green-600" />
                      <span className="font-medium text-green-700 dark:text-green-300">Successfully Generated</span>
                    </div>
                    <div className="text-sm text-green-700 dark:text-green-300 space-y-1">
                      <p>
                        <strong>QR Codes:</strong> {generatedCodes.length}
                      </p>
                      <p>
                        <strong>SFLuv per Code:</strong> {sfluvPerCode}
                      </p>
                      <p>
                        <strong>Total SFLuv:</strong>{" "}
                        {(Number.parseFloat(sfluvPerCode) * generatedCodes.length).toLocaleString()}
                      </p>
                      <p>
                        <strong>Event Period:</strong> {eventStartDate?.toLocaleDateString()} {eventStartTime} -{" "}
                        {eventEndDate?.toLocaleDateString()} {eventEndTime}
                      </p>
                    </div>
                  </div>

                  <div className="border rounded-lg p-4 max-h-60 overflow-y-auto">
                    <div className="grid grid-cols-1 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4 gap-2 text-xs">
                      {generatedCodes.slice(0, 20).map((code) => (
                        <div key={code.id} className="p-2 bg-muted rounded text-center">
                          <div className="font-mono">Code #{code.codeNumber}</div>
                          <div className="text-muted-foreground">{code.sfluvAmount} SFLuv</div>
                        </div>
                      ))}
                      {generatedCodes.length > 20 && (
                        <div className="p-2 bg-muted rounded text-center text-muted-foreground">
                          +{generatedCodes.length - 20} more codes
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>
          </div>
        </div>
      </Tabs>

      <EditMerchantLocationModal
        open={editMerchantModalOpen}
        onOpenChange={setEditMerchantModalOpen}
        location={selectedLocationForReview as AuthedLocation | null}
        knownTypes={authedMapLocations.map((entry: AuthedLocation) => entry.type)}
        onSaved={getAuthedMapLocations}
      />

      {/* Location Review Modal */}
      <Dialog open={isLocationReviewModalOpen} onOpenChange={setisLocationReviewModalOpen}>
        <DialogContent
          className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-[900px]"
          aria-describedby={undefined}
        >
          <DialogHeader>
            <DialogTitle className="text-lg font-bold sm:text-xl">
              Manage Merchant - {selectedLocationForReview?.name}
            </DialogTitle>
          </DialogHeader>

          {selectedLocationForReview && (
            <div className="space-y-8">
              <div className="flex flex-col gap-2 rounded-lg border p-3 sm:flex-row sm:items-center sm:justify-between">
                <div className="text-sm">
                  <p className="flex items-center gap-1.5 font-medium">
                    Listing details
                    <InfoTip>Name, type, address, hours and contact details.</InfoTip>
                  </p>
                </div>
                <Button
                  variant="outline"
                  className="w-full sm:w-auto"
                  onClick={() => setEditMerchantModalOpen(true)}
                >
                  Edit details
                </Button>
              </div>

              {selectedLocationForReview.owner_id && selectedLocationForReview.approval === true && (
                <MerchantPinReset userId={selectedLocationForReview.owner_id} />
              )}

              <div className="space-y-2">
                <Label>Change Approval Status</Label>
                <Select
                  value={merchantStatusDraft}
                  onValueChange={(value) => setMerchantStatusDraft(value as ApprovalStatus)}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="pending">Pending</SelectItem>
                    <SelectItem value="setup">Setup</SelectItem>
                    <SelectItem value="approved">Approved</SelectItem>
                    <SelectItem value="rejected">Rejected</SelectItem>
                  </SelectContent>
                </Select>
                {merchantStatusDraft === "setup" && (
                  <p className="text-xs text-muted-foreground">
                    Approved, with wallets and merchant tools, but kept off the map and public lists. In the app&apos;s
                    payment screen it is offered only to someone for whom it is the nearest merchant.
                  </p>
                )}
              </div>

              {merchantModalError && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{merchantModalError}</span>
                </div>
              )}

              {/* Business Information Section */}
              <div className="space-y-3">
                <h3 className="text-lg font-semibold text-foreground border-b pb-2">Business Information</h3>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Business Name</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.name}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Business Type</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.type}
                    </p>
                  </div>

                  <div className="md:col-span-2">
                    <Label className="text-sm font-medium text-muted-foreground">Business Description</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.description}
                    </p>
                  </div>

                </div>
              </div>

              {/* Contact Information Section */}
              <div className="space-y-3">
                <h3 className="text-lg font-semibold text-foreground border-b pb-2">Contact Information</h3>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Contact Name</Label>
                    {/* contact_name is the form's single field; the first/last
                        pair is what a listing filled in before it carries. */}
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.contact_name ||
                        [selectedLocationForReview.contact_firstname, selectedLocationForReview.contact_lastname]
                          .filter(Boolean)
                          .join(" ") ||
                        "—"}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Contact Email</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.admin_email || "—"}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Contact Phone</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.admin_phone ||
                        selectedLocationForReview.contact_phone ||
                        "—"}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Heard About SFLuv Via</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.referral_source ||
                        selectedLocationForReview.reference ||
                        "—"}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Website</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                     {selectedLocationForReview.website}
                    </p>
                  </div>
                </div>
              </div>

              {/* Payment System Section — the third step of the Location
                  Approval Form, and the reason it is collected: this is what an
                  admin reads before walking the merchant through setup.

                  "Accepts tips" is not only a note. It decides whether approving
                  this location mints it a tipping wallet, so it is spelled out
                  rather than shown as a bare yes/no. */}
              <div className="space-y-3">
                <h3 className="text-lg font-semibold text-foreground border-b pb-2">Payment System</h3>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">POS Type</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.pos_system || "Not answered"}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Accepts Tips</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.accepts_tips === true
                        ? "Yes — a tipping wallet is created on approval"
                        : selectedLocationForReview.accepts_tips === false
                          ? "No — no tipping wallet"
                          : "Not answered (submitted before the form asked)"}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">
                      Tablet or Phone Available to Staff
                    </Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.has_staff_tablet === true
                        ? "Yes"
                        : selectedLocationForReview.has_staff_tablet === false
                          ? "No"
                          : "Not answered (submitted before the form asked)"}
                    </p>
                  </div>
                </div>
              </div>

              {/* Business Address Section */}
              <div className="space-y-3">
                <h3 className="text-lg font-semibold text-foreground border-b pb-2">Business Address</h3>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div className="md:col-span-2">
                    <Label className="text-sm font-medium text-muted-foreground">Street Address</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.street}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">City</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.city}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">State</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {selectedLocationForReview.state}
                    </p>
                  </div>
                </div>
              </div>

              {/* Merchant Payment QR Section */}
              {merchantOwnerLocations.some((location) => (location.pay_to_address || "").trim()) && (
                <div className="space-y-3">
                  <h3 className="text-lg font-semibold text-foreground border-b pb-2">Payment QR Codes</h3>
                  <div className="space-y-3">
                    {merchantOwnerLocations
                      .filter((location) => (location.pay_to_address || "").trim())
                      .map((location) => {
                        const isOpen = openMerchantQrCardIds.has(location.id)
                        const qrValue = buildMerchantQrForLocation(location)
                        const hasTip = !!(location.tip_to_address || "").trim()
                        return (
                          <Collapsible
                            key={location.id}
                            open={isOpen}
                            onOpenChange={(open) => toggleMerchantQrCard(location.id, open)}
                          >
                            <Card className="overflow-hidden border-primary/20">
                              <CollapsibleTrigger asChild>
                                <button
                                  type="button"
                                  className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-muted/50 sm:px-6"
                                >
                                  <span className="font-semibold text-foreground">
                                    {location.name} QR
                                  </span>
                                  <ChevronDown
                                    className={cn(
                                      "h-4 w-4 text-muted-foreground transition-transform",
                                      isOpen && "rotate-180",
                                    )}
                                  />
                                </button>
                              </CollapsibleTrigger>
                              <CollapsibleContent>
                                <CardContent className="border-t bg-gradient-to-b from-primary/5 via-background to-background p-card">
                                  <div className="text-center space-y-3 sm:space-y-4">
                                    <SfluvQRCode
                                      ref={(node) => {
                                        if (node) {
                                          merchantQrRefs.current.set(location.id, node)
                                        } else {
                                          merchantQrRefs.current.delete(location.id)
                                        }
                                      }}
                                      value={qrValue}
                                      className="mx-auto my-2 w-full max-w-[280px] sm:my-3"
                                    />
                                    <p className="text-sm text-muted-foreground">
                                      Scan this QR code to send {tokenSymbol} to {location.name}
                                      {hasTip ? " (with tipping enabled)" : ""}.
                                    </p>
                                    <div className="pt-2 text-center">
                                      <Button onClick={() => handleDownloadMerchantQrForLocation(location)}>
                                        Download QR Code
                                      </Button>
                                    </div>
                                  </div>
                                </CardContent>
                              </CollapsibleContent>
                            </Card>
                          </Collapsible>
                        )
                      })}
                  </div>
                </div>
              )}

              {/* SFLuv Integration Section */}
              {/*
              <div className="space-y-4">
                <h3 className="text-lg font-semibold text-foreground border-b pb-2">SFLuv Integration Questions</h3>

                <div className="space-y-4">
                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">
                      Why do you want to join the SFLuv network?
                    </Label>
                    <p className="text-sm text-foreground mt-1 p-3 bg-muted rounded">
                      We believe in supporting our local community and want to be part of a network that promotes local
                      businesses. SFLuv aligns with our values of community engagement and supporting the local economy.
                      We see this as an opportunity to connect with more local customers and contribute to the growth of
                      San Francisco's small business ecosystem.
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">
                      How do you plan to integrate SFLuv tokens into your business operations?
                    </Label>
                    <p className="text-sm text-foreground mt-1 p-3 bg-muted rounded">
                      We plan to accept SFLuv tokens as payment for all our products and services. We will also offer
                      special discounts and promotions for customers who pay with SFLuv tokens to encourage adoption.
                      Additionally, we're interested in participating in community events and offering rewards to loyal
                      customers through the SFLuv platform.
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">
                      What percentage of transactions do you expect to process with SFLuv tokens?
                    </Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">15-25% within the first year</p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">
                      Do you have experience with cryptocurrency or digital payment systems?
                    </Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      Yes, we currently accept various digital payment methods including mobile payments and have basic
                      knowledge of cryptocurrency systems.
                    </p>
                  </div>
                </div>
              </div>
              */}

              {/* Business Verification Section */}
              {/*<div className="space-y-4">
                <h3 className="text-lg font-semibold text-foreground border-b pb-2">Business Verification</h3>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Business License Number</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      BL-SF-{Math.floor(Math.random() * 100000)}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Tax ID (EIN)</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      **-***{Math.floor(Math.random() * 10000)}
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Business Insurance</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      ✅ General Liability Insurance Active
                    </p>
                  </div>

                  <div>
                    <Label className="text-sm font-medium text-muted-foreground">Application Date</Label>
                    <p className="text-sm text-foreground mt-1 p-2 bg-muted rounded">
                      {new Date().toLocaleDateString()}
                    </p>
                  </div>
                </div>
              </div>
            */}
            </div>
          )}

          <DialogFooter>
            <Button className="w-full sm:w-auto" variant="outline" onClick={() => setisLocationReviewModalOpen(false)}>
              Close
            </Button>
            <Button
              className="w-full sm:w-auto"
              onClick={saveMerchantModal}
              disabled={merchantModalSaving}
            >
              {merchantModalSaving ? "Saving..." : "Save Changes"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={adminRevokeModalOpen} onOpenChange={setAdminRevokeModalOpen}>
        <DialogContent className="w-[calc(100vw-1rem)] max-w-[calc(100vw-1rem)] max-h-[90vh] overflow-y-auto sm:max-w-lg" aria-describedby={undefined}>
          <DialogHeader>
            <DialogTitle>Revoke Improver Claim</DialogTitle>
          </DialogHeader>
          <div className="space-y-4">
            {adminRevokeLoading ? (
              <div className="flex items-center gap-2 text-sm text-muted-foreground">
                <Loader2 className="h-4 w-4 animate-spin" />
                Loading claimants...
              </div>
            ) : adminRevokeClaimants.length === 0 ? (
              <p className="text-sm text-muted-foreground">No claimants found for this series.</p>
            ) : (
              <div className="space-y-2">
                <Label>Improver Email</Label>
                <Select value={adminRevokeImproverId} onValueChange={setAdminRevokeImproverId}>
                  <SelectTrigger>
                    <SelectValue placeholder="Select an improver" />
                  </SelectTrigger>
                  <SelectContent>
                    {adminRevokeClaimants.map((claimant) => (
                      <SelectItem key={claimant.user_id} value={claimant.user_id}>
                        {claimant.email || claimant.name || claimant.user_id}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}

            {adminRevokeError && (
              <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                <span>{adminRevokeError}</span>
              </div>
            )}

            <div className="flex justify-end pt-2">
              <Button
                className="w-full sm:w-auto"
                variant="destructive"
                disabled={
                  adminRevokeSubmitting ||
                  adminRevokeLoading ||
                  adminRevokeClaimants.length === 0 ||
                  !adminRevokeImproverId
                }
                onClick={revokeAdminSeriesClaim}
              >
                {adminRevokeSubmitting ? "Revoking..." : "Revoke Claim"}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>

      <WorkflowDetailsModal
        workflow={adminWorkflowDetail}
        open={adminWorkflowDetailOpen}
        onOpenChange={(open) => {
          setAdminWorkflowDetailOpen(open)
          if (!open) {
            setAdminDetailSeriesContext(null)
          }
        }}
        loading={adminWorkflowDetailLoading}
        renderWorkflowActions={
          adminDetailSeriesContext
            ? (workflow) => {
                const hasSeriesNavigation = workflow.recurrence !== "one_time" && adminDetailSeriesContext.workflowIds.length > 1
                const canShiftBackward = hasSeriesNavigation && adminDetailSeriesContext.index > 0
                const canShiftForward =
                  hasSeriesNavigation && adminDetailSeriesContext.index < adminDetailSeriesContext.workflowIds.length - 1
                return (
                  <div className="space-y-2 rounded-md border bg-secondary/30 p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <p className="text-xs text-muted-foreground">
                        Series workflow {adminDetailSeriesContext.index + 1} of {adminDetailSeriesContext.workflowIds.length}
                      </p>
                      {hasSeriesNavigation && (
                        <div className="flex items-center gap-2">
                          <Button
                            className="h-8 w-8 p-0"
                            size="sm"
                            variant="outline"
                            onClick={() => void shiftAdminDetailSeriesWorkflow(-1)}
                            disabled={!canShiftBackward}
                            aria-label="Show previous workflow in this series"
                          >
                            <ChevronLeft className="h-4 w-4" />
                          </Button>
                          <Button
                            className="h-8 w-8 p-0"
                            size="sm"
                            variant="outline"
                            onClick={() => void shiftAdminDetailSeriesWorkflow(1)}
                            disabled={!canShiftForward}
                            aria-label="Show next workflow in this series"
                          >
                            <ChevronRight className="h-4 w-4" />
                          </Button>
                        </div>
                      )}
                    </div>
                    <Button
                      className="w-full sm:w-auto"
                      size="sm"
                      variant="destructive"
                      onClick={() => void openAdminRevokeModal(adminDetailSeriesContext.seriesId)}
                    >
                      Revoke Improver Claim
                    </Button>
                  </div>
                )
              }
            : undefined
        }
      />
    </div>
  )
}
