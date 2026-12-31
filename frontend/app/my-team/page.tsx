"use client"

import { Loader2 } from "lucide-react"

import { MyTeamPanel } from "@/components/organization/my-team"
import { useApp } from "@/context/AppProvider"

/**
 * My Team: the notification teams a member of SFLuv is on, and for their leads
 * and team admins, the team's routing and its own reminders. The server checks
 * every request; the menu only links here for people on a team.
 */
export default function MyTeamPage() {
  const { status } = useApp()

  if (status === "loading") {
    return (
      <div className="flex min-h-[70vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (status !== "authenticated") {
    return <p className="container mx-auto text-sm text-muted-foreground">Sign in to see your team.</p>
  }

  // The panel brings its own header and container.
  return <MyTeamPanel />
}
