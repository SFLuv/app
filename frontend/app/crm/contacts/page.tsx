"use client"

import { Suspense } from "react"

import { RecordList } from "@/components/crm/record-list"

export default function CrmListPage() {
  return (
    <Suspense>
      <RecordList kind="contact" />
    </Suspense>
  )
}
