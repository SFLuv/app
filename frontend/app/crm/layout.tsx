"use client"

import type { ReactNode } from "react"

import { CrmShell } from "@/components/crm/crm-shell"
import { CrmClientProvider } from "@/lib/crm/client"

/**
 * Every CRM page sits inside the CRM's data layer (react-query, and the warp
 * header when a CRM admin is working as somebody else) and its frame.
 */
export default function CrmLayout({ children }: { children: ReactNode }) {
  return (
    <CrmClientProvider>
      <CrmShell>{children}</CrmShell>
    </CrmClientProvider>
  )
}
