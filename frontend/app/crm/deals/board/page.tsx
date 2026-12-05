"use client"

import { Suspense } from "react"

import { CrmDealsBoard } from "@/components/crm/deals-board"

// The board reads its pipeline from the URL, which needs a Suspense boundary.
export default function CrmDealsBoardRoute() {
  return (
    <Suspense fallback={null}>
      <CrmDealsBoard />
    </Suspense>
  )
}
