"use client"

import { useCallback, useEffect, useState } from "react"
import { useSearchParams } from "next/navigation"
import { usePrivy } from "@privy-io/react-auth"
import { BACKEND } from "@/lib/constants"
import { Button } from "@/components/ui/button"

type Phase = "loading" | "need_login" | "consent" | "authorizing" | "redirecting" | "cancelled" | "error"

type PendingLogin = {
  audience: "admin" | "crm"
  clientName: string
  redirectHost: string
}

const LOOPBACK_HOSTS = ["localhost", "127.0.0.1", "::1", "[::1]"]

const errorText = (code: string): string => {
  switch (code) {
    case "not_admin":
      return "This SFLUV account is not an admin, so it can't connect an AI agent to admin data."
    case "not_allowed_crm":
      return "This SFLUV account doesn't have permission to connect an AI agent to the CRM. An SFLuv organization admin can grant it."
    case "expired_login":
      return "This authorization request expired. Start the connection again from your AI agent."
    case "login_required":
      return "Your login could not be verified. Please try again."
    case "approval_required":
      return "This page is out of date. Reload it and try again."
    case "invalid_redirect":
    case "invalid_request":
      return "This authorization request was malformed. Start again from your AI agent."
    default:
      return "Something went wrong completing authorization. Please try again."
  }
}

// This page is the identity step of the MCP OAuth flow. Someone's AI agent
// sends them here (with a one-time login_state); they sign in via Privy, see
// what is asking and where the access would go, and answer. Only Allow hands
// their Privy access token + the login_state to the backend, which returns the
// URL to redirect back to the agent with an authorization code. Opening the page
// while signed in connects nothing: any site can send someone here.
export default function McpAuthorizePage() {
  const searchParams = useSearchParams()
  const loginState = searchParams.get("login_state") || ""
  const { ready, authenticated, login, getAccessToken, user } = usePrivy()

  const [pending, setPending] = useState<PendingLogin | null>(null)
  // Where the person has got to. Before they answer, the phase follows from
  // whether the request has loaded and whether they are signed in.
  const [answer, setAnswer] = useState<"authorizing" | "redirecting" | "cancelled" | null>(null)
  const [message, setMessage] = useState<string>("")

  useEffect(() => {
    if (!loginState) {
      setMessage("Missing authorization request. Start the connection from your AI agent.")
      return
    }
    let current = true
    fetch(`${BACKEND}/oauth/mcp/login-info?login_state=${encodeURIComponent(loginState)}`)
      .then(async (res) => {
        const data = await res.json().catch(() => ({}))
        if (!current) return
        if (!res.ok || !data?.redirect_host) {
          setMessage(errorText(data?.error || ""))
          return
        }
        setPending({
          audience: data.audience === "crm" ? "crm" : "admin",
          clientName: String(data.client_name || "").trim(),
          redirectHost: String(data.redirect_host),
        })
      })
      .catch(() => {
        if (current) setMessage(errorText(""))
      })
    return () => {
      current = false
    }
  }, [loginState])

  const allow = useCallback(async () => {
    setAnswer("authorizing")
    try {
      const token = await getAccessToken()
      if (!token) {
        setMessage(errorText("login_required"))
        return
      }
      const res = await fetch(`${BACKEND}/oauth/mcp/complete`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({ login_state: loginState, approved: true }),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok || !data?.redirect_url) {
        setMessage(errorText(data?.error || ""))
        return
      }
      setAnswer("redirecting")
      // Hand control back to the AI agent's redirect URI with the auth code.
      window.location.href = data.redirect_url as string
    } catch {
      setMessage(errorText(""))
    }
  }, [getAccessToken, loginState])

  const phase: Phase = message
    ? "error"
    : answer
      ? answer
      : !ready || !pending
        ? "loading"
        : authenticated
          ? "consent"
          : "need_login"

  const crm = pending?.audience === "crm"
  const onThisComputer = pending ? LOOPBACK_HOSTS.includes(pending.redirectHost) : false
  const account = user?.email?.address || user?.google?.email || user?.phone?.number || ""

  return (
    <main className="flex min-h-screen items-center justify-center px-gutter py-10">
      <div className="mx-auto w-full max-w-md text-center">
        <div className="rounded-lg border bg-card/95 p-6 shadow-sm">
          <img src="/icon.png" alt="SFLUV" className="mx-auto h-16 w-16 object-contain" />
          <h1 className="mt-4 text-2xl font-bold text-black dark:text-white">Connect your AI agent</h1>

          {(phase === "loading" || phase === "authorizing" || phase === "redirecting") && (
            <p className="mt-3 text-sm text-muted-foreground">
              {phase === "loading" ? "Loading…" : phase === "redirecting" ? "Returning you to your AI agent…" : "Connecting…"}
            </p>
          )}

          {phase === "need_login" && (
            <>
              <p className="mt-3 text-sm text-muted-foreground">
                {crm
                  ? "Sign in to choose whether an AI agent can read your CRM: your own records and the ones shared with you."
                  : "Sign in with your SFLUV admin account to choose whether an AI agent can read admin data."}
              </p>
              <Button className="mt-5 bg-[#eb6c6c] hover:bg-[#d55c5c]" onClick={() => login()}>
                Sign in to continue
              </Button>
            </>
          )}

          {phase === "consent" && pending && (
            <>
              <dl className="mt-5 space-y-3 rounded-lg border bg-background/60 p-4 text-left text-sm">
                <div>
                  <dt className="text-xs text-muted-foreground">Access goes to</dt>
                  <dd className="break-all font-semibold text-foreground">
                    {onThisComputer ? "An app on this device" : pending.redirectHost}
                  </dd>
                </div>
                {pending.clientName && (
                  <div>
                    <dt className="text-xs text-muted-foreground">It calls itself</dt>
                    <dd className="line-clamp-2 break-words text-foreground">{pending.clientName}</dd>
                  </div>
                )}
                <div>
                  <dt className="text-xs text-muted-foreground">It will be able to read</dt>
                  <dd className="text-foreground">
                    {crm
                      ? "Your CRM: your own records and the ones shared with you"
                      : "SFLUV admin data: people, payments, workflows, events and reports"}
                  </dd>
                </div>
                {account && (
                  <div>
                    <dt className="text-xs text-muted-foreground">Signed in as</dt>
                    <dd className="break-all text-foreground">{account}</dd>
                  </div>
                )}
              </dl>
              <p className="mt-4 text-sm text-foreground">
                Only allow this if you just started it yourself, from your own AI agent. If a link or a message brought you
                here, press Cancel.
              </p>
              <div className="mt-5 flex justify-center gap-3">
                <Button variant="outline" onClick={() => setAnswer("cancelled")}>
                  Cancel
                </Button>
                <Button className="bg-[#eb6c6c] hover:bg-[#d55c5c]" onClick={() => void allow()}>
                  Allow
                </Button>
              </div>
            </>
          )}

          {phase === "cancelled" && (
            <p className="mt-3 text-sm text-muted-foreground">Nothing was connected. You can close this page.</p>
          )}

          {phase === "error" && (
            <p className="mt-3 text-sm text-[#b42318] dark:text-[#ffb4a8]">{message}</p>
          )}

          {(phase === "need_login" || phase === "consent") && (
            <p className="mt-5 text-xs text-muted-foreground">
              {crm
                ? "An agent can read but never change, share, send or delete anything, and only while you keep CRM agent access."
                : "An agent only ever gets read-only access, and only while your account remains an admin."}
            </p>
          )}
        </div>
      </div>
    </main>
  )
}
