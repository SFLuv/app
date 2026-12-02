"use client"

import { createContext, useContext, type ReactNode } from "react"
import { createPortal } from "react-dom"
import Link from "next/link"
import type { LucideIcon } from "lucide-react"

import { tabsListClass, tabsTriggerClass } from "@/components/ui/tabs"
import { cn } from "@/lib/utils"

/**
 * Where the app's frame keeps the page header: a strip above the scrolling
 * page (see app/sidebar.tsx). Undefined means no frame at all (a chrome-free
 * screen), null that the frame hasn't mounted its strip yet.
 */
export const PageHeaderSlotContext = createContext<HTMLElement | null | undefined>(undefined)

/**
 * A page's title, with its tabs beside it and its actions at the end, held at
 * the top of the screen the way the sidebar is held at its side: however far
 * down the page you are, switching tabs is one click away.
 *
 * A page renders it wherever is convenient (first, usually, and inside its
 * Tabs when the tabs switch state), but it is drawn in the frame's strip above
 * the page, outside the part that scrolls. Nothing slides underneath it, and
 * a page that fills the screen, like the inbox, fills what is left below it.
 * On a phone the tabs take a second row of their own, scrolling sideways when
 * they don't fit.
 *
 * For tabs that switch state, pass a TabsList (and render the header inside
 * its Tabs); for tabs that are pages, pass PageTabLinks.
 */
export function PageHeader({
  title,
  tabs,
  actions,
  className,
}: {
  title: ReactNode
  tabs?: ReactNode
  actions?: ReactNode
  className?: string
}) {
  const slot = useContext(PageHeaderSlotContext)
  if (slot === null) return null

  const header = (
    <div
      className={cn(
        // The header colour, as the sidebar, so the page below reads as the
        // lighter body under it.
        "border-b border-border/70 bg-header px-gutter text-header-foreground",
        slot === undefined && "mb-6",
        className,
      )}
    >
      <div className="container mx-auto flex min-h-16 flex-wrap items-center gap-x-6 gap-y-2 py-3">
        <h1 className="min-w-0 shrink-0 truncate text-2xl font-bold tracking-tight sm:text-[2rem] sm:leading-10">{title}</h1>
        {tabs ? <div className="order-last -mx-1 w-full min-w-0 overflow-x-auto px-1 py-0.5 md:order-none md:w-auto md:flex-1">{tabs}</div> : null}
        {actions ? <div className="ml-auto flex shrink-0 items-center gap-2">{actions}</div> : null}
      </div>
    </div>
  )

  return slot === undefined ? header : createPortal(header, slot)
}

/** The class a TabsList gets inside a PageHeader: one row, as wide as its tabs. */
export const pageTabsListClass = "h-10 w-max flex-nowrap justify-start"

export interface PageTabLink {
  href: string
  label: string
  icon?: LucideIcon
  active: boolean
}

/** Tabs that are pages, styled exactly like the site's Tabs. */
export function PageTabLinks({ tabs, label }: { tabs: PageTabLink[]; label: string }) {
  return (
    <nav aria-label={label} className={cn(tabsListClass, pageTabsListClass)}>
      {tabs.map((tab) => {
        const Icon = tab.icon
        return (
          <Link
            key={tab.href}
            href={tab.href}
            aria-current={tab.active ? "page" : undefined}
            data-state={tab.active ? "active" : "inactive"}
            className={cn(tabsTriggerClass, "gap-2 hover:text-foreground data-[state=active]:hover:text-primary-foreground")}
          >
            {Icon ? <Icon className="h-4 w-4" aria-hidden /> : null}
            {tab.label}
          </Link>
        )
      })}
    </nav>
  )
}
