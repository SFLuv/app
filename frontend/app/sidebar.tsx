"use client"

import type React from "react"
import type { Metadata } from "next"
import { Inter } from "next/font/google"
import "./globals.css"
import { ThemeProvider } from "@/components/theme-provider"
import Providers from "@/context/Providers"
import { useApp } from "@/context/AppProvider"
import { DashboardSidebar } from "@/components/dashboard/sidebar"
import { SidebarProvider, SidebarInset, SidebarTrigger } from "@/components/ui/sidebar"
import { Button } from "@/components/ui/button"
import { useState } from "react"
import { usePathname, useSearchParams } from "next/navigation"
import { isChromeFreeRoute } from "@/lib/app-chrome"
import { cn } from "@/lib/utils"
import { PageHeaderSlotContext } from "@/components/page-header"


export default function Sidebar({
  children,
}: Readonly<{
  children: React.ReactNode
}>) {

  const { status, login } = useApp();
  // Open on every load. Choosing a page collapses it to its icons (see
  // DashboardSidebar), and its top row opens it again.
  const [open, setOpen] = useState(true);
  const [headerSlot, setHeaderSlot] = useState<HTMLDivElement | null>(null);
  const pathname = usePathname()
  const search = useSearchParams()
  const shouldHideSidebar = isChromeFreeRoute(pathname, search)

  if (shouldHideSidebar) return children

  if (status === "loading") {
    return (
      <div className="min-h-screen flex items-center justify-center">
        <div className="animate-spin rounded-full h-12 w-12 border-t-2 border-b-2 border-[#eb6c6c]"></div>
      </div>
    )
  }

  return (
    <SidebarProvider open={open} onOpenChange={setOpen}>
      <div className="flex h-screen w-full overflow-hidden">
        <DashboardSidebar />
        {/* min-w-0: without it the page can't be narrower than its widest
            unbreakable content (the title bar's row of tabs, say), so it
            spills past the screen's edge and gets scrolled out of view. */}
        <SidebarInset className="flex min-w-0 flex-col w-full">
          {/* The sidebar collapses and opens from its own top on a computer, so
              this bar is only for a phone, where the sidebar is a sheet that
              needs a button to open, and for Connect when signed out. */}
          <header
            className={cn(
              "h-14 border-b border-border/70 flex flex-row items-center px-gutter bg-header/95 backdrop-blur-md w-full",
              status === "authenticated" && "md:hidden",
            )}
          >
            <SidebarTrigger className="mr-4 md:hidden" aria-label="Open the menu" />
            {status !== "authenticated" && <Button
              variant="default"
              size="lg"
              className="ml-auto"
              onClick={() => login()}
            >
              Connect
            </Button>}
          </header>
          {/* The page's title and tabs (PageHeader) are drawn here, above the
              part that scrolls, so the page sits below them rather than
              sliding underneath. */}
          <div ref={setHeaderSlot} className="peer relative z-30 w-full shrink-0" />
          {/* Its height is fixed (the screen's, less the bars above it), so a
              page that should fill the screen, like the map or the inbox, can
              take it with h-full. Under a header the page starts a little
              closer, as a section under a heading does. */}
          <PageHeaderSlotContext.Provider value={headerSlot}>
            <main className="min-h-0 w-full flex-1 overflow-auto px-gutter pb-section pt-6 peer-empty:pt-section">{children}</main>
          </PageHeaderSlotContext.Provider>
        </SidebarInset>
      </div>
    </SidebarProvider>
  )
}
