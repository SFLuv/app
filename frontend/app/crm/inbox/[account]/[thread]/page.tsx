"use client"

import { Suspense } from "react"
import Link from "next/link"
import { useParams } from "next/navigation"
import { Mail } from "lucide-react"

import { Button } from "@/components/ui/button"
import { CrmEmpty } from "@/components/crm/crm-shell"
import { CrmMailThreadPage } from "@/components/crm/mail-thread-page"

// One thread on its own page. The back arrow reads the URL, which needs a Suspense boundary.
export default function CrmMailThreadRoute() {
  const params = useParams<{ account: string; thread: string }>()
  const accountId = Number(params.account)
  const threadId = decodeURIComponent(params.thread ?? "")

  if (!Number.isInteger(accountId) || accountId <= 0 || !threadId) {
    return (
      <CrmEmpty
        icon={Mail}
        title="That email couldn't be found"
        body="The link is missing its account or thread."
        action={
          <Button asChild variant="outline">
            <Link href="/crm/inbox">Go to the inbox</Link>
          </Button>
        }
      />
    )
  }

  return (
    <Suspense fallback={null}>
      <CrmMailThreadPage accountId={accountId} threadId={threadId} />
    </Suspense>
  )
}
