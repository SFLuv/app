"use client"

import { useParams } from "next/navigation"

import { RecordPage } from "@/components/crm/record-page"

export default function CrmRecordPage() {
  const params = useParams<{ id: string }>()
  return <RecordPage kind="contact" id={Number(params.id)} />
}
