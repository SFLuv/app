"use client"

import { useState } from "react"
import { Bot, Check, Copy } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { BACKEND } from "@/lib/constants"

/**
 * How to connect an AI agent to the CRM. The agent signs in as the person
 * (through SFLUV's own sign-in), reads only what they can see, and can't
 * change anything.
 */
export function AgentsSettings() {
  const url = `${String(BACKEND).replace(/\/$/, "")}/mcp/crm`
  const [copied, setCopied] = useState(false)
  return (
    <div className="space-y-4 text-sm">
      <Card>
        <CardContent className="flex items-start gap-3 p-4">
          <Bot className="mt-0.5 h-5 w-5 shrink-0 text-muted-foreground" />
          <div className="space-y-1">
            <p className="font-medium">Read-only, as you</p>
            <p className="text-muted-foreground">
              A connected agent sees exactly what you see in the CRM: your records and the ones shared with you, their timelines and
              linked email threads. It can&apos;t change, share, send or delete anything, it never reads your Gmail inbox, and it stops
              working the moment your CRM agent access is removed.
            </p>
          </div>
        </CardContent>
      </Card>

      <div className="space-y-2">
        <p className="font-medium">Connector address</p>
        <div className="flex gap-2">
          <code className="min-w-0 flex-1 truncate rounded-md border bg-muted/40 px-3 py-2.5 font-mono text-xs">{url}</code>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void navigator.clipboard?.writeText(url)
              setCopied(true)
              setTimeout(() => setCopied(false), 2000)
            }}
          >
            {copied ? <Check className="mr-1.5 h-4 w-4" /> : <Copy className="mr-1.5 h-4 w-4" />}
            {copied ? "Copied" : "Copy"}
          </Button>
        </div>
      </div>

      <ol className="list-decimal space-y-1 pl-5 text-muted-foreground">
        <li>In your AI app, add a custom connector (an MCP server) with the address above.</li>
        <li>It opens an SFLUV sign-in page. Sign in with the account you use for the CRM.</li>
        <li>Ask it about your CRM, for example &ldquo;which deals close this month?&rdquo; or &ldquo;what did we last discuss with Mission Bakery?&rdquo;</li>
      </ol>
      <p className="text-xs text-muted-foreground">
        Tools: search, read a contact, organization or deal, list deals, read a timeline, list your tasks, and summarize a pipeline. Every
        call is recorded in the CRM&apos;s audit log.
      </p>
    </div>
  )
}
