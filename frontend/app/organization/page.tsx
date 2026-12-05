"use client"

import { OrganizationPanel } from "@/components/organization/organization-panel"

/**
 * My Organization.
 *
 * Lifted out of /settings, where it had grown into the largest tab on a page
 * about the account: an admin managing a team was doing it next to their own
 * notification preferences and a delete-account button. Organization
 * membership is a thing you administer, not a preference you set, and it now
 * has a place in the sidebar beside the other role panels.
 *
 * The panel itself is unchanged by the move — it is mounted here instead of
 * there — so somebody following an old link to /settings finds everything else
 * exactly where it was.
 */
// No page title: the organization's own card, with its name and logo, is the
// top of the page.
export default function OrganizationPage() {
  return (
    <div className="mx-auto w-full max-w-5xl">
      <OrganizationPanel />
    </div>
  )
}
