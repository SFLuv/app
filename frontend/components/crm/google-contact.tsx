"use client"

import { Check, Contact } from "lucide-react"

import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { useToast } from "@/hooks/use-toast"
import { useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { useCrmWrite } from "@/lib/crm/api"
import { useCrmContactGoogle, useCrmMailAccounts } from "@/lib/crm/mail"

/**
 * "Save to Google Contacts" in a contact's menu: copies the CRM contact into
 * the person's own Google Contacts and ties the two, so a contact sync keeps
 * them together afterwards. One item per Google account that can take it.
 */
export function SaveToGoogleItem({ contactId }: { contactId: number }) {
  const can = useCrmCan()
  const { toast } = useToast()
  const accounts = useCrmMailAccounts(can.mail)
  const held = useCrmContactGoogle(contactId, can.mail)
  const save = useCrmWrite((crm, accountId: number) => crm.post(`/crm/records/contact/${contactId}/google`, { account_id: accountId }))

  if (!can.mail || !accounts.data) return null
  const active = accounts.data.accounts.filter((a) => a.status === "active")
  const capable = active.filter((a) => a.services?.contacts)
  const holding = new Set(held.data?.accounts ?? [])

  if (capable.length === 0) {
    if (active.length === 0) return null
    return (
      <DropdownMenuItem
        onSelect={() =>
          toast({
            title: "Google Contacts isn't connected",
            description: `Connect ${active[0].email} again in CRM settings to save contacts to Google.`,
          })
        }
      >
        <Contact /> Save to Google Contacts
      </DropdownMenuItem>
    )
  }

  return (
    <>
      {capable.map((a) =>
        holding.has(a.id) ? (
          <DropdownMenuItem key={a.id} disabled>
            <Check /> In {capable.length > 1 ? `${a.email}'s` : "your"} Google Contacts
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem
            key={a.id}
            disabled={save.isPending || held.isPending}
            onSelect={() =>
              void save
                .mutateAsync(a.id)
                .then(() => toast({ title: "Saved to Google Contacts", description: `It's in ${a.email}'s contacts now.` }))
                .catch((err) => toast({ title: "Couldn't save it to Google", description: crmErrorMessage(err), variant: "destructive" }))
            }
          >
            <Contact /> Save to {capable.length > 1 ? `${a.email}'s ` : ""}Google Contacts
          </DropdownMenuItem>
        ),
      )}
    </>
  )
}
