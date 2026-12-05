"use client"

import type { ReactNode } from "react"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { Bot, Eye, FileText, Link2, Mail, ScrollText, SlidersHorizontal, Tag, Workflow, type LucideIcon } from "lucide-react"

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useCrmCan } from "@/components/crm/crm-shell"
import { AgentsSettings } from "@/components/crm/settings/agents-settings"
import { FieldsSettings } from "@/components/crm/settings/fields-settings"
import { MailAccountsSettings } from "@/components/crm/settings/mail-accounts-settings"
import { MailLinkingSettings } from "@/components/crm/settings/mail-linking-settings"
import { MailTemplatesSettings } from "@/components/crm/settings/mail-templates-settings"
import { PipelinesSettings } from "@/components/crm/settings/pipelines-settings"
import { TagsSettings } from "@/components/crm/settings/tags-settings"
import { WarpHistorySettings, WarpLogSettings } from "@/components/crm/settings/warp-settings"
import type { CrmPermissions } from "@/types/crm"

/**
 * CRM settings: a tab for each section above the selected one, chosen by
 * ?section= so a section can be linked to.
 */

export interface CrmSettingsSection {
  /** The ?section= value. */
  id: string
  label: string
  icon: LucideIcon
  description: string
  /** Hide the section unless the person holds this permission. */
  needs?: keyof CrmPermissions
  render: () => ReactNode
}

// New sections are appended here; the tabs and routing pick them up as they are.
export const CRM_SETTINGS_SECTIONS: CrmSettingsSection[] = [
  {
    id: "pipelines",
    label: "Pipelines",
    icon: Workflow,
    description: "The pipelines deals move through, and each one's stages.",
    render: () => <PipelinesSettings />,
  },
  {
    id: "fields",
    label: "Custom fields",
    icon: SlidersHorizontal,
    description: "Extra fields on contacts, organizations and deals, beyond the built-in ones.",
    render: () => <FieldsSettings />,
  },
  {
    id: "tags",
    label: "Tags",
    icon: Tag,
    description: "The tags records can carry, and their colors.",
    render: () => <TagsSettings />,
  },
  {
    id: "mail",
    label: "Gmail accounts",
    icon: Mail,
    description: "The sfluv.org Gmail accounts you read and send mail from in the CRM. These are yours alone.",
    needs: "mail",
    render: () => <MailAccountsSettings />,
  },
  {
    id: "mail-linking",
    label: "Mail with contacts",
    icon: Link2,
    description: "Whether your threads with contacts are suggested for linking, or linked for you. This is your own setting.",
    needs: "mail",
    render: () => <MailLinkingSettings />,
  },
  {
    id: "templates",
    label: "Email templates",
    icon: FileText,
    description: "Emails you write often, with merge fields. Your own, and ones shared with everyone.",
    needs: "mail",
    render: () => <MailTemplatesSettings />,
  },
  {
    id: "agents",
    label: "AI agents",
    icon: Bot,
    description: "Connect an AI agent that can read your CRM, as you, without changing anything.",
    needs: "agents",
    render: () => <AgentsSettings />,
  },
  {
    id: "viewed-by-admins",
    label: "Viewed by admins",
    icon: Eye,
    description: "Every time a CRM admin viewed your CRM as you, and what they changed.",
    render: () => <WarpHistorySettings />,
  },
  {
    id: "view-as-log",
    label: "View-as log",
    icon: ScrollText,
    description: "Every time a CRM admin viewed someone's CRM as them.",
    needs: "admin",
    render: () => <WarpLogSettings />,
  },
]

export function CrmSettingsPage() {
  const can = useCrmCan()
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()

  const sections = CRM_SETTINGS_SECTIONS.filter((s) => !s.needs || can[s.needs])
  const requested = searchParams.get("section")
  const active = sections.find((s) => s.id === requested) ?? sections[0]

  const select = (id: string) => {
    const params = new URLSearchParams(searchParams.toString())
    params.set("section", id)
    router.replace(`${pathname}?${params.toString()}`, { scroll: false })
  }

  if (!active) {
    return <p className="text-sm text-muted-foreground">There are no settings you can open.</p>
  }

  return (
    <div className="space-y-6">
      <div>
        <h2 className="text-xl font-semibold">Settings</h2>
        <p className="text-sm text-muted-foreground">
          The CRM&apos;s shared setup (pipelines, fields, tags) and your own: mail, agents and who has viewed your CRM.
        </p>
      </div>

      <Tabs value={active.id} onValueChange={select} className="space-y-4">
        <TabsList aria-label="CRM settings sections" className="flex h-auto w-full flex-wrap gap-1 bg-secondary p-1">
          {sections.map((s) => {
            const Icon = s.icon
            return (
              <TabsTrigger key={s.id} value={s.id} className="flex-1 gap-2">
                <Icon className="h-4 w-4 shrink-0" />
                {s.label}
              </TabsTrigger>
            )
          })}
        </TabsList>

        {sections.map((s) => {
          const Icon = s.icon
          return (
            <TabsContent key={s.id} value={s.id}>
              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2">
                    <Icon className="h-5 w-5" />
                    {s.label}
                  </CardTitle>
                  <CardDescription>{s.description}</CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">{s.render()}</CardContent>
              </Card>
            </TabsContent>
          )
        })}
      </Tabs>
    </div>
  )
}
