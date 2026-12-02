"use client"

import type { ReactNode } from "react"
import type { LucideIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { SidebarMenuItem, useSidebar } from "@/components/ui/sidebar"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { cn } from "@/lib/utils"

/**
 * One row of the app's sidebar. Every row has the same anatomy: the icon in a
 * fixed column at the left, its name after it. Collapsing the sidebar only
 * narrows it to that column, so the icons stay exactly where they were and the
 * names hide; collapsed, a row's name shows on hover. A row inside a folder
 * keeps its icon in that column too, and is marked by a rule down its left
 * edge rather than an indent, which would move the icon.
 */

const TONES = {
  default: "text-black hover:bg-primary/10 dark:text-white",
  danger: "text-red-500 hover:bg-red-500 hover:text-white",
  accent: "text-[#eb6c6c] hover:bg-[#eb6c6c] hover:text-white",
  primary: "bg-[#eb6c6c] text-white hover:bg-[#d55c5c] hover:text-white",
}

const ACTIVE = "bg-primary text-primary-foreground hover:bg-primary/90 hover:text-primary-foreground"

export function useSidebarCollapsed() {
  const { state, isMobile } = useSidebar()
  // The phone's sheet is never collapsed, only closed.
  return state === "collapsed" && !isMobile
}

export function SidebarRow({
  icon: Icon,
  label,
  tooltip,
  onClick,
  active = false,
  tone = "default",
  nested = false,
  action,
}: {
  icon: LucideIcon
  label: string
  /** The name on hover when collapsed, when it says more than the label. */
  tooltip?: string
  onClick: () => void
  active?: boolean
  tone?: keyof typeof TONES
  /** Inside a folder. */
  nested?: boolean
  /** A small button at the row's end, such as a folder's toggle. Hidden when collapsed. */
  action?: ReactNode
}) {
  const collapsed = useSidebarCollapsed()
  const button = (
    <Button
      variant="ghost"
      onClick={onClick}
      aria-current={active ? "page" : undefined}
      className={cn(
        "h-10 w-full justify-start rounded-none px-4 transition-colors",
        // The 2px rule plus 14px of padding keeps the icon 16px in, like every other row.
        nested && "h-9 border-l-2 border-primary/30 pl-[14px]",
        action && !collapsed && "pr-10",
        active ? ACTIVE : TONES[tone],
        active && nested && "border-primary",
      )}
    >
      <Icon className="mr-2 h-4 w-4 shrink-0" aria-hidden />
      <span className={cn("truncate", collapsed && "sr-only")}>{label}</span>
    </Button>
  )
  return (
    <SidebarMenuItem>
      {collapsed ? (
        <Tooltip>
          <TooltipTrigger asChild>{button}</TooltipTrigger>
          <TooltipContent side="right" align="center">
            {tooltip ?? label}
          </TooltipContent>
        </Tooltip>
      ) : (
        button
      )}
      {action && !collapsed && <div className="absolute right-1.5 top-1/2 -translate-y-1/2">{action}</div>}
    </SidebarMenuItem>
  )
}
