"use client"

import { useRouter, usePathname } from "next/navigation"
import { useApp } from "@/context/AppProvider"
import { cn } from "@/lib/utils"
import { useIsMobile } from "@/hooks/use-mobile"
import {
  BellRing,
  BriefcaseBusiness,
  Building2,
  ChevronRight,
  Globe,
  Images,
  LogIn,
  LogOut,
  Map,
  PanelLeft,
  PanelLeftOpen,
  Settings,
  Shield,
  SquareUserIcon,
  Store,
  Users,
  Vote,
  Wallet,
  Wrench,
  type LucideIcon,
} from "lucide-react"
import { Sidebar, SidebarContent, SidebarFooter, SidebarHeader, SidebarMenu, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar"
import { Button } from "@/components/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { SidebarRow, useSidebarCollapsed } from "@/components/dashboard/sidebar-row"
import { BecomeMerchantPrompt } from "@/components/merchant/become-merchant-prompt"
import { Fragment, useEffect, useState } from "react"
import { useAuthFetch } from "@/components/admin/website/use-auth-fetch"
import { organizationPanels } from "@/lib/organization-panels"

interface NavItem {
  title: string
  icon: LucideIcon
  path: string
}

export function DashboardSidebar() {
  const router = useRouter()
  const pathname = usePathname()
  const isMobile = useIsMobile()
  const { open: sidebarOpen, openMobile, setOpen, setOpenMobile, toggleSidebar } = useSidebar()
  const collapsed = useSidebarCollapsed()
  const { user, logout, status, login, wallets } = useApp()

  // The website tools have their own page, linked for admins and for anyone
  // holding a website credential.
  const siteFetch = useAuthFetch()
  const [canEditWebsite, setCanEditWebsite] = useState(false)
  useEffect(() => {
    if (status !== "authenticated" || !user) {
      setCanEditWebsite(false)
      return
    }
    if (user.isAdmin) {
      setCanEditWebsite(true)
      return
    }
    let cancelled = false
    siteFetch("/admin/site/me")
      .then((res) => (res.ok ? res.json() : null))
      .then((caps: { banner?: boolean; financials?: boolean; forms?: boolean; past_events?: boolean; live_events?: boolean } | null) => {
        if (!cancelled) setCanEditWebsite(Boolean(caps && (caps.banner || caps.financials || caps.forms || caps.past_events || caps.live_events)))
      })
      .catch(() => {
        if (!cancelled) setCanEditWebsite(false)
      })
    return () => {
      cancelled = true
    }
  }, [siteFetch, status, user?.id, user?.isAdmin])

  // The Notification Hub is for the house organization's admins and for the
  // leads and admins of its teams. The backend decides; this only asks.
  const [canOpenHub, setCanOpenHub] = useState(false)
  useEffect(() => {
    if (status !== "authenticated" || !user) {
      setCanOpenHub(false)
      return
    }
    let cancelled = false
    siteFetch("/organizations/mine/notification-hub/access")
      .then((res) => {
        if (!cancelled) setCanOpenHub(res.ok)
      })
      .catch(() => {
        if (!cancelled) setCanOpenHub(false)
      })
    return () => {
      cancelled = true
    }
  }, [siteFetch, status, user?.id])

  // My Team is for anybody on one of the house organization's notification
  // teams. The backend counts them; none hides the item.
  const [canOpenMyTeam, setCanOpenMyTeam] = useState(false)
  useEffect(() => {
    if (status !== "authenticated" || !user) {
      setCanOpenMyTeam(false)
      return
    }
    let cancelled = false
    siteFetch("/organizations/mine/my-teams/access")
      .then((res) => (res.ok ? res.json() : null))
      .then((body: { teams?: number } | null) => {
        if (!cancelled) setCanOpenMyTeam(Boolean(body?.teams))
      })
      .catch(() => {
        if (!cancelled) setCanOpenMyTeam(false)
      })
    return () => {
      cancelled = true
    }
  }, [siteFetch, status, user?.id])

  // The CRM is for house members granted it, and platform admins. As with the
  // hub, the backend decides and this only asks: /crm/access answers 403 for
  // anyone with no CRM at all.
  const [canOpenCrm, setCanOpenCrm] = useState(false)
  useEffect(() => {
    if (status !== "authenticated" || !user) {
      setCanOpenCrm(false)
      return
    }
    let cancelled = false
    siteFetch("/crm/access")
      .then((res) => {
        if (!cancelled) setCanOpenCrm(res.ok)
      })
      .catch(() => {
        if (!cancelled) setCanOpenCrm(false)
      })
    return () => {
      cancelled = true
    }
  }, [siteFetch, status, user?.id])

  // The photo gallery is for house members granted it, and platform admins.
  // The backend decides: /photo-gallery/access answers 403 for anyone else.
  const [canOpenGallery, setCanOpenGallery] = useState(false)
  useEffect(() => {
    if (status !== "authenticated" || !user) {
      setCanOpenGallery(false)
      return
    }
    let cancelled = false
    siteFetch("/photo-gallery/access")
      .then((res) => {
        if (!cancelled) setCanOpenGallery(res.ok)
      })
      .catch(() => {
        if (!cancelled) setCanOpenGallery(false)
      })
    return () => {
      cancelled = true
    }
  }, [siteFetch, status, user?.id])

  // The signup answer counts as much as the role here: isMerchant is recomputed
  // from approved listings, so a merchant whose first shop is still in review
  // would otherwise be shown a regular account's menu while their till sits
  // behind the Locations tab they cannot see.
  const isMerchantAccount = user?.accountType === "merchant" || user?.isMerchant === true
  const isNonAdminNonMerchant = user?.isAdmin !== true && !isMerchantAccount
  const shouldShortcutToWallet = status === "authenticated" && isMobile && isNonAdminNonMerchant
  const normalizedPrimaryWalletAddress = (user?.primaryWalletAddress || "").trim().toLowerCase()
  const selectedPrimaryWallet =
    normalizedPrimaryWalletAddress.length > 0
      ? wallets.find((wallet) => wallet.address?.toLowerCase() === normalizedPrimaryWalletAddress)
      : undefined
  const fallbackSmartWallet =
    wallets.find((wallet) => wallet.type === "smartwallet" && wallet.index === 0n) ??
    wallets.find((wallet) => wallet.type === "smartwallet")
  const walletShortcutTarget = selectedPrimaryWallet ?? fallbackSmartWallet
  const hasWalletShortcutTarget = shouldShortcutToWallet && Boolean(walletShortcutTarget?.address)
  const walletNavTitle = hasWalletShortcutTarget ? "Wallet" : "Connected Wallets"
  const walletNavPath =
    hasWalletShortcutTarget && walletShortcutTarget?.address
      ? `/wallets/${walletShortcutTarget.address}?fromWalletMenu=1`
      : "/wallets"

  const isActive = (path: string) => {
    const [pathWithoutQuery] = path.split("?")
    return pathname.startsWith(pathWithoutQuery)
  }

  // Choosing a page gets the sidebar out of the way: the phone's sheet closes,
  // and on a computer it collapses to its icons.
  const tuckAway = () => {
    if (isMobile) setOpenMobile(false)
    else setOpen(false)
  }

  const navigateTo = (path: string) => {
    tuckAway()
    router.push(path)
  }

  // A row's click. Collapsed, the row for the page you're already on opens the
  // sidebar instead: there's nowhere to go, and it's the natural thing to click.
  const choose = (path: string) => {
    if (collapsed && isActive(path)) {
      setOpen(true)
      return
    }
    navigateTo(path)
  }

  const handleLogout = () => {
    tuckAway()
    logout()
    router.push("/map")
  }

  // The sidebar, in the order it has always had. Everyday places first, then
  // the panels that come with a role, then the team's own tools.
  const items: NavItem[] = [{ title: "Merchant Map", icon: Map, path: "/map" }]
  if (status === "authenticated") {
    // A merchant is paid into a location's till, not a wallet of their own, so
    // Locations takes the slot Connected Wallets holds for everyone else. The
    // wallets page itself forwards merchants back to Locations.
    items.push(
      isMerchantAccount ? { title: "Locations", icon: Store, path: "/locations" } : { title: walletNavTitle, icon: Wallet, path: walletNavPath },
      { title: "Contacts", icon: SquareUserIcon, path: "/contacts" },
      // Shown to everybody signed in: the page is also where somebody with no
      // organization creates or joins one.
      { title: "My Organization", icon: Building2, path: "/organization" },
    )
  }
  if (canOpenMyTeam) items.push({ title: "My Team", icon: Users, path: "/my-team" })
  // Improver and voter are a person's own roles. The organization's roles
  // (affiliate, proposer, issuer, supervisor) sit inside My Organization.
  if (user?.isImprover) items.push({ title: "Improver Panel", icon: Wrench, path: "/improver" })
  if (user?.isVoter || user?.isAdmin) items.push({ title: "Voter Panel", icon: Vote, path: "/voter" })
  if (canEditWebsite) items.push({ title: "Website", icon: Globe, path: "/website" })
  if (canOpenHub) items.push({ title: "Notification Hub", icon: BellRing, path: "/notification-hub" })
  if (canOpenCrm) items.push({ title: "CRM", icon: BriefcaseBusiness, path: "/crm" })
  if (canOpenGallery) items.push({ title: "Photo Gallery", icon: Images, path: "/photo-gallery" })
  if (user?.isAdmin) items.push({ title: "Admin Panel", icon: Shield, path: "/admin" })

  // My Organization is a folder holding the organization's panels. Its chevron
  // opens or closes it. It closes whenever the sidebar does (collapsed, or the
  // phone's sheet shut), and opens by itself when the sidebar is open on one of
  // its pages.
  const orgPanels = status === "authenticated" ? organizationPanels(user) : []
  const inOrgFolder = isActive("/organization") || orgPanels.some((panel) => isActive(panel.path))
  const sidebarShown = isMobile ? openMobile : sidebarOpen
  const [orgOpen, setOrgOpen] = useState(inOrgFolder && sidebarShown)
  useEffect(() => {
    if (!sidebarShown) setOrgOpen(false)
    else if (inOrgFolder) setOrgOpen(true)
  }, [sidebarShown, inOrgFolder])

  return (
    // overflow-hidden keeps names from spilling over the page while the
    // sidebar narrows or widens.
    <Sidebar collapsible="icon" className="overflow-hidden bg-header">
      <SidebarHeader className="border-b bg-header p-0">
        {/* The whole top of the sidebar collapses it to its icons and opens it
            again. The icon sits in the same column as every other one. */}
        <button
          type="button"
          onClick={toggleSidebar}
          aria-expanded={!collapsed}
          aria-label={collapsed ? "Expand the sidebar" : "Collapse the sidebar"}
          title={collapsed ? "Expand the sidebar" : "Collapse the sidebar"}
          className="flex h-14 w-full items-center px-4 text-left text-black transition-colors hover:bg-primary/10 dark:text-white"
        >
          {collapsed ? <PanelLeftOpen className="mr-2 h-4 w-4 shrink-0" aria-hidden /> : <PanelLeft className="mr-2 h-4 w-4 shrink-0" aria-hidden />}
          <span className={cn("truncate text-lg font-semibold", collapsed && "sr-only")}>SFLuv Dashboard</span>
        </button>
      </SidebarHeader>
      <SidebarContent data-mobile="true" className="gap-0 bg-header py-2 text-sidebar-foreground [&>button]:hidden">
        <SidebarMenu>
          {items.map((item) =>
            item.path === "/organization" && orgPanels.length > 0 ? (
              <Fragment key={item.path}>
                <SidebarRow
                  icon={item.icon}
                  label={item.title}
                  active={isActive(item.path)}
                  onClick={() => choose(item.path)}
                  action={
                    <button
                      type="button"
                      onClick={() => setOrgOpen(!orgOpen)}
                      aria-expanded={orgOpen}
                      aria-controls="sidebar-organization-panels"
                      aria-label={orgOpen ? "Hide the organization's panels" : "Show the organization's panels"}
                      title={orgOpen ? "Hide the organization's panels" : "Show the organization's panels"}
                      className={cn(
                        "flex h-7 w-7 items-center justify-center rounded-md transition-colors",
                        isActive(item.path) ? "text-primary-foreground hover:bg-white/20" : "text-muted-foreground hover:bg-primary/15",
                      )}
                    >
                      <ChevronRight className={cn("h-4 w-4 transition-transform", orgOpen && "rotate-90")} />
                    </button>
                  }
                />
                {/* Always there, so it can slide: its height eases between
                    nothing and its rows, whether the chevron or the sidebar
                    itself opened or closed it. Closed, it's out of reach of the
                    keyboard and screen readers. */}
                <li
                  id="sidebar-organization-panels"
                  aria-hidden={!orgOpen}
                  inert={!orgOpen}
                  className={cn(
                    "grid list-none transition-[grid-template-rows] duration-200 ease-out motion-reduce:transition-none",
                    orgOpen ? "grid-rows-[1fr]" : "grid-rows-[0fr]",
                  )}
                >
                  <div className="min-h-0 overflow-hidden">
                    <SidebarMenu className="gap-0">
                      {orgPanels.map((panel) => (
                        <SidebarRow
                          key={panel.path}
                          nested
                          icon={panel.icon}
                          label={panel.short}
                          tooltip={panel.title}
                          active={isActive(panel.path)}
                          onClick={() => choose(panel.path)}
                        />
                      ))}
                    </SidebarMenu>
                  </div>
                </li>
              </Fragment>
            ) : (
              <SidebarRow key={item.path} icon={item.icon} label={item.title} active={isActive(item.path)} onClick={() => choose(item.path)} />
            ),
          )}
        </SidebarMenu>
      </SidebarContent>
      <SidebarFooter className="border-t bg-header px-0 py-2">
        <SidebarMenu>
          {status === "authenticated" ? (
            <>
              {/* The only merchant entry point left in the navbar, and it is
                  not a standing button: it is the one-time offer to somebody
                  who signed up on the mobile app and has never been asked.
                  Everyone else finds it in Settings. */}
              <BecomeMerchantPrompt />
              <SidebarRow icon={Settings} label="Settings" active={isActive("/settings")} onClick={() => choose("/settings")} />
              <SidebarRow icon={LogOut} label="Logout" tone="danger" onClick={handleLogout} />
            </>
          ) : (
            // Connect, as an outline button with a soft shadow. Collapsed, the
            // same as an icon button, in the column the other icons sit in.
            <SidebarMenuItem className="px-2">
              {collapsed ? (
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button variant="outline" size="icon" className="h-8 w-8" onClick={() => login()} aria-label="Connect">
                      <LogIn className="h-4 w-4" aria-hidden />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent side="right" align="center">
                    Connect
                  </TooltipContent>
                </Tooltip>
              ) : (
                <Button variant="outline" size="lg" className="w-full" onClick={() => login()}>
                  Connect
                </Button>
              )}
            </SidebarMenuItem>
          )}
        </SidebarMenu>
      </SidebarFooter>
    </Sidebar>
  )
}
