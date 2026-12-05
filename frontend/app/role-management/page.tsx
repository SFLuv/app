"use client"

import { useEffect, useState } from "react"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { PageHeader, pageTabsListClass } from "@/components/page-header"
import { MerchantManagement } from "@/components/role-management/merchant-management"
import { OrganizerManagement } from "@/components/role-management/organizer-management"
import { BlacklistedUsers } from "@/components/role-management/blacklisted-users"
import { useApp } from "@/context/AppProvider"
import { redirect, usePathname, useRouter, useSearchParams } from "next/navigation"

export default function RoleManagementPage() {
  const searchParams = useSearchParams()
  const router = useRouter()
  const pathname = usePathname()
  const tabFromQuery = searchParams.get("tab")
  const [activeTab, setActiveTab] = useState(
    tabFromQuery === "organizers" || tabFromQuery === "blacklisted" ? tabFromQuery : "merchants"
  )
  const { user } = useApp()

  useEffect(() => {
    const nextTab = searchParams.get("tab")
    if (!nextTab) return
    if (nextTab !== "merchants" && nextTab !== "organizers" && nextTab !== "blacklisted") return
    setActiveTab((prev) => (nextTab === prev ? prev : nextTab))
  }, [searchParams])

  useEffect(() => {
    const params = new URLSearchParams(searchParams.toString())
    if (params.get("tab") === activeTab) return
    params.set("tab", activeTab)
    const nextQuery = params.toString()
    const currentQuery = searchParams.toString()
    if (nextQuery === currentQuery) return
    router.replace(nextQuery ? `${pathname}?${nextQuery}` : pathname, { scroll: false })
  }, [activeTab, pathname, router, searchParams])

  // Redirect if not admin
  if (user?.isAdmin === false) {
    redirect("/dashboard")
  }

  return (
    <Tabs value={activeTab} onValueChange={setActiveTab}>
      <PageHeader
        title="Role Management"
        tabs={
          <TabsList className={pageTabsListClass}>
            <TabsTrigger value="merchants">Merchant Management</TabsTrigger>
            <TabsTrigger value="organizers">Organizer Management</TabsTrigger>
            <TabsTrigger value="blacklisted">Blacklisted Users</TabsTrigger>
          </TabsList>
        }
      />
      <TabsContent value="merchants">
        <MerchantManagement />
      </TabsContent>
      <TabsContent value="organizers">
        <OrganizerManagement />
      </TabsContent>
      <TabsContent value="blacklisted">
        <BlacklistedUsers />
      </TabsContent>
    </Tabs>
  )
}
