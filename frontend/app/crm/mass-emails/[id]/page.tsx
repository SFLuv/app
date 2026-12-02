"use client"

import { useParams } from "next/navigation"

import { MassEmailEditor } from "@/components/crm/mass-email-editor"

export default function CrmMassEmailPage() {
  const params = useParams<{ id: string }>()
  return <MassEmailEditor id={Number(params.id)} />
}
