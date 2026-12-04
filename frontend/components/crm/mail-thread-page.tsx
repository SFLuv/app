"use client"

import { useCallback, useEffect } from "react"
import { useRouter, useSearchParams } from "next/navigation"

import { MailThreadPane } from "@/components/crm/inbox-thread"
import { isShortcutEvent } from "@/components/crm/inbox-shared"
import { useCrmMailAccounts } from "@/lib/crm/mail"

/** Where a thread opens on its own page. `from=inbox` means the inbox is one step back. */
export function mailThreadPageHref(accountId: number, threadId: string) {
  return `/crm/inbox/${accountId}/${encodeURIComponent(threadId)}?from=inbox`
}

/**
 * One email thread on a page of its own, with every action the inbox's
 * reading pane has. The back arrow (or u, or Escape) returns to the inbox as
 * it was left; opened from a link instead, it goes to the inbox.
 */
export function CrmMailThreadPage({ accountId, threadId }: { accountId: number; threadId: string }) {
  const router = useRouter()
  const search = useSearchParams()
  const accounts = useCrmMailAccounts()
  const fromInbox = search.get("from") === "inbox"

  const back = useCallback(() => {
    if (fromInbox && window.history.length > 1) router.back()
    else router.push("/crm/inbox")
  }, [fromInbox, router])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!isShortcutEvent(e)) return
      if (e.key === "u" || e.key === "Escape") {
        e.preventDefault()
        back()
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [back])

  const list = accounts.data?.accounts ?? []
  return (
    <div className="flex h-full min-h-0 flex-1 flex-col">
      <MailThreadPane
        accountId={accountId}
        threadId={threadId}
        accountEmail={list.find((a) => a.id === accountId)?.email}
        showAccount={list.length > 1}
        mode="page"
        onClose={back}
      />
    </div>
  )
}
