"use client"

import type { LucideIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { TabsList, TabsTrigger } from "@/components/ui/tabs"

export interface AdminSection {
  value: string
  label: string
  icon?: LucideIcon
  /** A count that needs someone, shown as a red badge when above zero. */
  badge?: number
}

/**
 * The sections inside one Admin Panel tab, as a smaller row of tabs at the
 * top of it. Render it inside the Tabs that switches between them.
 */
export function AdminSectionTabs({ sections, label }: { sections: AdminSection[]; label: string }) {
  return (
    <div className="-mx-1 overflow-x-auto px-1 pb-0.5">
      <TabsList aria-label={label} className="h-9 w-max">
        {sections.map(({ value, label: text, icon: Icon, badge }) => (
          <TabsTrigger key={value} value={value} className="gap-2 px-3">
            {Icon ? <Icon className="h-4 w-4" aria-hidden /> : null}
            {text}
            {badge ? (
              <Badge variant="destructive" className="h-5 min-w-5 rounded-full px-1.5 text-xs">
                {badge > 99 ? "99+" : badge}
              </Badge>
            ) : null}
          </TabsTrigger>
        ))}
      </TabsList>
    </div>
  )
}
