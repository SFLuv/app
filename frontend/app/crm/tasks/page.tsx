"use client"

import { Suspense } from "react"

import { CrmTasksPage } from "@/components/crm/tasks-page"

// The page reads its filters from the URL, which needs a Suspense boundary.
export default function CrmTasksRoute() {
  return (
    <Suspense fallback={null}>
      <CrmTasksPage />
    </Suspense>
  )
}
