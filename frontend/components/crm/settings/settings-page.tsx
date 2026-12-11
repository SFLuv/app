"use client"

import { useEffect, useState, type ReactNode } from "react"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { Bot, Contact, Eye, FileText, Link2, Mail, ScrollText, SlidersHorizontal, Tag, Workflow, type LucideIcon } from "lucide-react"

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { pageTabsListClass } from "@/components/page-header"
import { cn } from "@/lib/utils"
import { useCrmCan } from "@/components/crm/crm-shell"
import { AgentsSettings } from "@/components/crm/settings/agents-settings"
import { FieldsSettings } from "@/components/crm/settings/fields-settings"
import { ContactSyncSettings, MailAccountsSettings } from "@/components/crm/settings/mail-accounts-settings"
import { MailLinkingSettings } from "@/components/crm/settings/mail-linking-settings"
import { MailTemplatesSettings } from "@/components/crm/settings/mail-templates-settings"
import { PipelinesSettings } from "@/components/crm/settings/pipelines-settings"
import { TagsSettings } from "@/components/crm/settings/tags-settings"
import { WarpHistorySettings, WarpLogSettings } from "@/components/crm/settings/warp-settings"
import type { CrmPermissions } from "@/types/crm"

/**
 * CRM settings: a tab for each section, chosen by ?section= so a section can
 * be linked to. On a wide screen the tabs are a list down the left beside the
 * open section; narrower, they are one row above it that scrolls sideways.
 * The CRM's own header is the page title, so there is no second heading here.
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
    description:
      "The pipelines deals move through, and each one's stages. Every deal sits in one pipeline's stage. Shared by everyone in the CRM.",
    render: () => <PipelinesSettings />,
  },
  {
    id: "fields",
    label: "Custom fields",
    icon: SlidersHorizontal,
    description: "Extra fields on contacts, organizations and deals, beyond the built-in ones. Shared by everyone in the CRM.",
    render: () => <FieldsSettings />,
  },
  {
    id: "tags",
    label: "Tags",
    icon: Tag,
    description: "The tags records can carry, and their colors. Shared by everyone in the CRM.",
    render: () => <TagsSettings />,
  },
  {
    id: "mail",
    label: "Google accounts",
    icon: Mail,
    description:
      "The Google accounts you use in the CRM: Gmail to read and send mail, Google Calendar for meetings and their invitations, and Google Contacts and your directory to find people as you type. One sign-in covers all of them. Only sfluv.org accounts can be connected, and you can connect several. Each is yours alone: nobody else can open it, including a CRM admin viewing the CRM as you. The inbox reads your mail live from Gmail; it isn't copied into the CRM. A thread is saved only when you link it to a record, and then anyone who can see that record can read it.",
    needs: "mail",
    render: () => <MailAccountsSettings />,
  },
  {
    id: "google-contacts",
    label: "Google Contacts",
    icon: Contact,
    description:
      "Bring the contacts saved in your Google account into your CRM, and keep them up to date as they change in Google. What comes in is yours and private until you share it, like anything else you add. A contact you can already edit with the same address is linked rather than duplicated. Deleting a contact in Google leaves it in the CRM.",
    needs: "mail",
    render: () => <ContactSyncSettings />,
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
    description:
      "Emails you write often, with merge fields. Your own, and ones shared with everyone. Pick one while writing an email and its merge fields are filled in from the record you're writing from.",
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
    description:
      "Every time a CRM admin viewed your CRM as you, and what they changed. Anything they changed is marked as their admin action on the record's timeline.",
    render: () => <WarpHistorySettings />,
  },
  {
    id: "view-as-log",
    label: "View-as log",
    icon: ScrollText,
    description: "The last 100 times a CRM admin viewed someone's CRM as them. Every change made during one is also in the audit log.",
    needs: "admin",
    render: () => <WarpLogSettings />,
  },
]

/**
 * Whether the tabs are drawn as the side list (Tailwind's lg and up). The
 * layout itself is plain CSS; this only tells the tabs which arrow keys move
 * between them, so they match the direction they are laid out in.
 */
function useSideNav() {
  const [side, setSide] = useState(false)
  useEffect(() => {
    const mql = window.matchMedia("(min-width: 1024px)")
    const sync = () => setSide(mql.matches)
    sync()
    mql.addEventListener("change", sync)
    return () => mql.removeEventListener("change", sync)
  }, [])
  return side
}

export function CrmSettingsPage() {
  const can = useCrmCan()
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()
  const sideNav = useSideNav()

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
    <Tabs
      value={active.id}
      onValueChange={select}
      orientation={sideNav ? "vertical" : "horizontal"}
      className="flex flex-col gap-4 lg:flex-row lg:items-start lg:gap-6"
    >
      <div className="-mx-1 overflow-x-auto px-1 py-0.5 lg:sticky lg:top-4 lg:mx-0 lg:w-56 lg:shrink-0 lg:overflow-visible lg:p-0">
        <TabsList
          aria-label="CRM settings sections"
          className={cn(pageTabsListClass, "lg:h-auto lg:w-full lg:flex-col lg:items-stretch lg:gap-0.5")}
        >
          {sections.map((s) => {
            const Icon = s.icon
            return (
              <TabsTrigger key={s.id} value={s.id} className="gap-2 lg:justify-start">
                <Icon className="h-4 w-4 shrink-0" />
                {s.label}
              </TabsTrigger>
            )
          })}
        </TabsList>
      </div>

      <div className="min-w-0 flex-1">
        {sections.map((s) => {
          const Icon = s.icon
          return (
            <TabsContent key={s.id} value={s.id} className="mt-0">
              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2">
                    <Icon className="h-5 w-5" />
                    {s.label}
                    <InfoTip>{s.description}</InfoTip>
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-4">{s.render()}</CardContent>
              </Card>
            </TabsContent>
          )
        })}
      </div>
    </Tabs>
  )
}
