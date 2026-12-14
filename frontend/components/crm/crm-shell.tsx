"use client"

import { createContext, useContext, useState, type ReactNode } from "react"
import { createPortal } from "react-dom"
import Link from "next/link"
import { usePathname } from "next/navigation"
import { useQuery } from "@tanstack/react-query"
import {
  Building2,
  CheckSquare,
  EllipsisVertical,
  Handshake,
  Inbox,
  LayoutDashboard,
  Loader2,
  Lock,
  Megaphone,
  Settings,
  Upload,
  Users,
  UsersRound,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { PageHeader, PageTabLinks } from "@/components/page-header"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { useApp } from "@/context/AppProvider"
import { CrmError, useCrmApi, useCrmKey } from "@/lib/crm/client"
import { cn } from "@/lib/utils"
import type { CrmAccess, CrmPermissions } from "@/types/crm"
import { WarpBanner, WarpMenuItem, WarpNotice } from "@/components/crm/warp"

/**
 * The top bar's spot for a page's own buttons, just before the CRM menu: a
 * record page puts its "+" there. undefined outside the shell, null until the
 * spot is on screen.
 */
const CrmPageActionsContext = createContext<HTMLElement | null | undefined>(undefined)

/** Puts a page's buttons in the CRM's top bar. */
export function CrmPageActions({ children }: { children: ReactNode }) {
  const slot = useContext(CrmPageActionsContext)
  if (slot === undefined) return <div className="flex items-center gap-2">{children}</div>
  if (slot === null) return null
  return createPortal(children, slot)
}

/**
 * The CRM's frame: its title, its tabs and its menu, around every CRM page.
 *
 * What a person may do is read once from /crm/access and handed down through
 * context, so a page shows only the actions it would be allowed. The server
 * checks every request on its own; this only keeps the screen honest.
 */

const CrmAccessContext = createContext<CrmAccess | null>(null)

/** The current person's CRM permissions. Only valid inside the CRM frame. */
export function useCrmCan(): CrmPermissions {
  const access = useContext(CrmAccessContext)
  if (!access) throw new Error("useCrmCan used outside the CRM frame")
  return access.can
}

export function useCrmAccessQuery() {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("access"),
    queryFn: () => crm.get<CrmAccess>("/crm/access"),
  })
}

const TABS: { href: string; label: string; icon: typeof Users; needs?: keyof CrmPermissions; exact?: boolean }[] = [
  { href: "/crm", label: "Dashboard", icon: LayoutDashboard, exact: true },
  { href: "/crm/inbox", label: "Inbox", icon: Inbox, needs: "mail" },
  { href: "/crm/contacts", label: "Contacts", icon: Users },
  { href: "/crm/organizations", label: "Organizations", icon: Building2 },
  { href: "/crm/deals", label: "Deals", icon: Handshake },
  { href: "/crm/tasks", label: "Tasks", icon: CheckSquare },
  { href: "/crm/email-groups", label: "Email groups", icon: UsersRound },
  { href: "/crm/mass-emails", label: "Mass email", icon: Megaphone },
]

export function CrmShell({ children }: { children: ReactNode }) {
  const { status } = useApp()
  const pathname = usePathname()
  const access = useCrmAccessQuery()
  const [actionSlot, setActionSlot] = useState<HTMLElement | null>(null)

  if (status === "loading" || (status === "authenticated" && access.isPending)) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (status !== "authenticated") {
    return <p className="container mx-auto text-sm text-muted-foreground">Sign in to use the CRM.</p>
  }

  if (access.isError || !access.data) {
    const denied = access.error instanceof CrmError && access.error.status === 403
    return (
      <div className="container mx-auto max-w-lg py-16 text-center">
        <Lock className="mx-auto h-8 w-8 text-muted-foreground" />
        <h1 className="mt-4 text-2xl font-bold">
          {denied ? "You don't have CRM access" : "The CRM couldn't load"}
        </h1>
        <p className="mt-2 text-sm text-muted-foreground">
          {denied
            ? "The CRM is for SFLuv staff. An SFLuv organization admin can grant it from the organization's member settings."
            : access.error instanceof Error
              ? access.error.message
              : "Try again in a moment."}
        </p>
        {!denied && (
          <Button className="mt-6" variant="outline" onClick={() => void access.refetch()}>
            Try again
          </Button>
        )}
      </div>
    )
  }

  const can = access.data.can
  const tabs = TABS.filter((tab) => !tab.needs || can[tab.needs])
  const isActive = (href: string, exact?: boolean) => (exact ? pathname === href : pathname.startsWith(href))

  // The inbox fills the screen and scrolls its own list, so its frame takes
  // the page's full height; every other CRM page grows and scrolls as usual.
  const fill = pathname.startsWith("/crm/inbox")
  // Settings and Import live in the menu rather than the tabs, so on either
  // the menu's button is what shows where you are.
  const inMenu = pathname.startsWith("/crm/settings") || pathname.startsWith("/crm/import")

  return (
    <CrmAccessContext.Provider value={access.data}>
      <CrmPageActionsContext.Provider value={actionSlot}>
        <div className={cn("flex flex-col", fill && "h-full min-h-0")}>
          <PageHeader
            title="CRM"
            tabs={
              <PageTabLinks
                label="CRM sections"
                tabs={tabs.map((tab) => ({ href: tab.href, label: tab.label, icon: tab.icon, active: isActive(tab.href, tab.exact) }))}
              />
            }
            actions={
              <>
                <div ref={setActionSlot} className="flex items-center gap-2 empty:hidden" />
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button
                      variant={inMenu ? "default" : "outline"}
                      size="icon"
                      aria-label={inMenu ? "More CRM options (you are in one)" : "More CRM options"}
                    >
                      <EllipsisVertical className="h-4 w-4" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="w-52">
                    {can.import && (
                      <DropdownMenuItem asChild>
                        <Link href="/crm/import">
                          <Upload /> Import from CSV
                        </Link>
                      </DropdownMenuItem>
                    )}
                    <DropdownMenuItem asChild>
                      <Link href="/crm/settings">
                        <Settings /> Settings
                      </Link>
                    </DropdownMenuItem>
                    {can.admin && (
                      <>
                        <DropdownMenuSeparator />
                        <WarpMenuItem />
                      </>
                    )}
                  </DropdownMenuContent>
                </DropdownMenu>
              </>
            }
          />
          <div className={cn("container mx-auto flex flex-col gap-6", fill && "min-h-0 flex-1")}>
            <WarpBanner />
            <WarpNotice />
            {children}
          </div>
        </div>
      </CrmPageActionsContext.Provider>
    </CrmAccessContext.Provider>
  )
}

/** The empty state every CRM list and section uses. */
export function CrmEmpty({
  icon: Icon,
  title,
  body,
  action,
}: {
  icon: typeof Users
  title: string
  body?: ReactNode
  action?: ReactNode
}) {
  return (
    <Card>
      <CardContent className="flex flex-col items-center px-6 py-12 text-center">
        <span className="flex h-12 w-12 items-center justify-center rounded-full bg-header">
          <Icon className="h-6 w-6 text-muted-foreground" aria-hidden />
        </span>
        <p className="mt-4 text-lg font-semibold">{title}</p>
        {body ? <div className="mx-auto mt-1 max-w-md text-sm text-muted-foreground">{body}</div> : null}
        {action ? <div className="mt-6 flex justify-center">{action}</div> : null}
      </CardContent>
    </Card>
  )
}

/** Shown in place of a section the person's permissions don't reach. */
export function CrmNoAccess({ what }: { what: string }) {
  return <CrmEmpty icon={Lock} title={`You don't have access to ${what}`} body="Ask an SFLuv organization admin if you need it." />
}
