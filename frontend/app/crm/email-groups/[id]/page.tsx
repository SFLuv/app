"use client"

import { useParams } from "next/navigation"

import { EmailGroupPage } from "@/components/crm/email-group-page"

export default function CrmEmailGroupPage() {
  const params = useParams<{ id: string }>()
  return <EmailGroupPage id={Number(params.id)} />
}
