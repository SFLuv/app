"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { Loader2 } from "lucide-react"

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { PageHeader, pageTabsListClass } from "@/components/page-header"
import { useApp } from "@/context/AppProvider"
import { useAuthFetch } from "./use-auth-fetch"
import { formatWhen, siteFetch } from "@/lib/site-admin"
import type { SiteActivity, SiteCapabilities } from "@/types/site"
import { BannerEditor } from "./banner-editor"
import { FinancialsEditor } from "./financials-editor"
import { FormsEditor } from "./forms-editor"
import { PastEventsEditor } from "./past-events-editor"
import { LiveEventsEditor } from "./live-events-editor"
import { ResourcesEditor } from "./resources-editor"
import { NoticeProvider } from "./notice"
import { PartnersPanel } from "@/components/admin/partners-panel"

type Section = "banner" | "financials" | "forms" | "live_events" | "past_events" | "resources" | "partners"

const SECTIONS: { id: Section; label: string }[] = [
  { id: "banner", label: "Banner items" },
  { id: "financials", label: "Financials & reports" },
  { id: "forms", label: "Forms & waivers" },
  { id: "live_events", label: "Live events" },
  { id: "past_events", label: "Past events" },
  { id: "resources", label: "Resources & how-to" },
  { id: "partners", label: "Partners" },
]

/**
 * Tools for editing sfluv.org without a code change.
 *
 * Each editor is shown only if the signed-in person may use it: admins can use
 * all of them, anyone else needs the matching private credential. The server
 * enforces this too — what is hidden here is a courtesy, not the lock.
 */
export function WebsitePanel() {
  return (
    <NoticeProvider>
      <WebsitePanelInner />
    </NoticeProvider>
  )
}

function WebsitePanelInner() {
  const { status } = useApp()
  const authFetch = useAuthFetch()
  const [caps, setCaps] = useState<SiteCapabilities | null>(null)
  const [error, setError] = useState("")
  const [section, setSection] = useState<Section | "">("")
  const [activity, setActivity] = useState<SiteActivity[]>([])

  useEffect(() => {
    if (status !== "authenticated") return
    siteFetch<SiteCapabilities>(authFetch, "/admin/site/me")
      .then(setCaps)
      .catch((err) => setError(err instanceof Error ? err.message : "Unable to load."))
  }, [authFetch, status])

  const allowed = useMemo(() => SECTIONS.filter((s) => caps?.[s.id]), [caps])

  // A link can open a section directly (?section=partners, say); otherwise the
  // first one the person may use.
  useEffect(() => {
    if (section || allowed.length === 0) return
    let wanted: string | null = null
    try {
      wanted = new URLSearchParams(window.location.search).get("section")
    } catch {
      wanted = null
    }
    setSection(allowed.find((s) => s.id === wanted)?.id ?? allowed[0].id)
  }, [allowed, section])

  const loadActivity = useCallback(async () => {
    try {
      const data = await siteFetch<{ activity: SiteActivity[] }>(authFetch, "/admin/site/activity")
      setActivity(data.activity)
    } catch {
      /* the log is a convenience; its failure should not get in the way */
    }
  }, [authFetch])

  // Refresh the log whenever the person moves between tools — which is when they have just finished one.
  useEffect(() => {
    if (caps && allowed.length > 0) void loadActivity()
  }, [caps, allowed.length, section, loadActivity])

  if (error) return <p className="text-sm text-destructive">{error}</p>
  if (!caps) {
    return (
      <div className="flex items-center gap-2 text-sm text-muted-foreground">
        <Loader2 className="h-4 w-4 animate-spin" /> Loading…
      </div>
    )
  }
  if (allowed.length === 0) {
    return <p className="text-sm text-muted-foreground">You don’t have access to any website tools. Ask an admin to grant them.</p>
  }

  return (
    <Tabs value={section || allowed[0].id} onValueChange={(v) => setSection(v as Section)}>
      <PageHeader
        title={
          <span className="flex items-center gap-2">
            Website
            <InfoTip>
              Change what appears on sfluv.org. Changes go live within about 30 seconds — no one needs to deploy anything.
            </InfoTip>
          </span>
        }
        tabs={
          <TabsList className={pageTabsListClass}>
            {allowed.map((s) => (
              <TabsTrigger key={s.id} value={s.id}>
                {s.label}
              </TabsTrigger>
            ))}
          </TabsList>
        }
      />
      <div className="container mx-auto space-y-6">

        {caps.banner && (
          <TabsContent value="banner" className="mt-0">
            <BannerEditor />
          </TabsContent>
        )}
        {caps.financials && (
          <TabsContent value="financials" className="mt-0">
            <FinancialsEditor />
          </TabsContent>
        )}
        {caps.forms && (
          <TabsContent value="forms" className="mt-0">
            <FormsEditor />
          </TabsContent>
        )}
        {caps.live_events && (
          <TabsContent value="live_events" className="mt-0">
            <LiveEventsEditor />
          </TabsContent>
        )}
        {caps.past_events && (
          <TabsContent value="past_events" className="mt-0">
            <PastEventsEditor />
          </TabsContent>
        )}
        {caps.resources && (
          <TabsContent value="resources" className="mt-0">
            <ResourcesEditor />
          </TabsContent>
        )}
        {caps.partners && (
          <TabsContent value="partners" className="mt-0">
            <PartnersPanel />
          </TabsContent>
        )}

        {activity.length > 0 && (
          <Card>
            <CardHeader>
              <CardTitle className="text-xl">Recent changes</CardTitle>
            </CardHeader>
            <CardContent>
              <ul className="divide-y rounded-lg border">
                {activity.slice(0, 12).map((a) => (
                  <li key={a.id} className="flex flex-wrap items-baseline justify-between gap-2 p-3 text-sm">
                    <span>{a.summary}</span>
                    <span className="text-xs text-muted-foreground">
                      {a.actor || "Someone"} · {formatWhen(a.at)}
                    </span>
                  </li>
                ))}
              </ul>
            </CardContent>
          </Card>
        )}
      </div>
    </Tabs>
  )
}
