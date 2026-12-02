"use client"

import { Suspense, useEffect, useRef, useState } from "react"
import { useRouter, useSearchParams } from "next/navigation"
import { Loader2 } from "lucide-react"

import { crmErrorMessage } from "@/components/crm/parts"
import { CrmError, useCrmApi } from "@/lib/crm/client"

/**
 * Where Google sends someone back after they grant Gmail access. The page
 * finishes the sign-in with their own CRM session, so a sign-in only ever
 * connects a mailbox to the person who started it, then returns them to
 * where they began with the result in the URL.
 */
function Finish() {
  const params = useSearchParams()
  const router = useRouter()
  const crm = useCrmApi()
  const started = useRef(false)
  const [problem, setProblem] = useState("")

  useEffect(() => {
    if (started.current) return
    started.current = true
    const go = (returnTo: string | undefined, key: string, value: string) => {
      const base = returnTo && returnTo.startsWith("/crm") ? returnTo : "/crm/settings?section=mail"
      router.replace(`${base}${base.includes("?") ? "&" : "?"}${key}=${encodeURIComponent(value)}`)
    }
    crm
      .post<{ email: string; return_to: string }>("/crm/mail/oauth/finish", {
        code: params.get("code") ?? "",
        state: params.get("state") ?? "",
        error: params.get("error") ?? "",
      })
      .then((res) => go(res.return_to, "mail_connected", res.email))
      .catch((err) => {
        let returnTo: string | undefined
        let message = crmErrorMessage(err)
        if (err instanceof CrmError) {
          try {
            const parsed = JSON.parse(err.message) as { error?: string; return_to?: string }
            returnTo = parsed.return_to
            message = parsed.error || message
          } catch {
            // plain text
          }
        }
        if (err instanceof CrmError && err.status === 403 && !returnTo) {
          setProblem(message)
          return
        }
        go(returnTo, "mail_error", message)
      })
  }, [crm, params, router])

  if (problem) {
    return <p className="mx-auto max-w-md py-16 text-center text-sm text-muted-foreground">{problem}</p>
  }
  return (
    <div className="flex flex-col items-center gap-3 py-16 text-sm text-muted-foreground">
      <Loader2 className="h-6 w-6 animate-spin" />
      Connecting your Gmail…
    </div>
  )
}

export default function CrmMailCallbackPage() {
  return (
    <Suspense>
      <Finish />
    </Suspense>
  )
}
