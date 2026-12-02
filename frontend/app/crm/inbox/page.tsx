"use client"

import { Suspense } from "react"

import { CrmInbox } from "@/components/crm/inbox"

// The folder, search and open thread live in the URL, which needs a Suspense boundary.
export default function CrmInboxRoute() {
  return (
    <Suspense fallback={null}>
      <CrmInbox />
    </Suspense>
  )
}
