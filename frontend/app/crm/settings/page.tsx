"use client"

import { Suspense } from "react"

import { CrmSettingsPage } from "@/components/crm/settings/settings-page"

// useSearchParams needs a Suspense boundary to prerender.
export default function CrmSettingsRoute() {
  return (
    <Suspense>
      <CrmSettingsPage />
    </Suspense>
  )
}
