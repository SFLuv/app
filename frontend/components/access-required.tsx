"use client"

import Link from "next/link"
import { Lock } from "lucide-react"

import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"

/**
 * What a role's page shows someone who doesn't hold the role: the page's own
 * title, so they know where they landed, and one card saying what they need and
 * how to get it. Shared so every role page says it the same way.
 */
export function AccessRequired({
  page,
  role,
  requestable,
}: {
  /** The page's title, as its header shows it when the page is open. */
  page: string
  /** The role as a person would say it, lower case: "voter". */
  role: string
  /** Whether the role is requested from Settings, rather than only granted by an admin. */
  requestable: boolean
}) {
  const article = /^[aeiou]/i.test(role) ? "an" : "a"
  const capitalised = role.charAt(0).toUpperCase() + role.slice(1)

  return (
    <>
      <PageHeader title={page} />
      <div className="container mx-auto">
        <Card className="max-w-2xl">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Lock className="h-5 w-5 text-muted-foreground" aria-hidden />
              {capitalised} access required
            </CardTitle>
            <CardDescription>
              Your account isn&apos;t approved as {article} {role} yet.{" "}
              {requestable
                ? "Request the role in Settings, and an admin will review it."
                : "An admin can grant the role from the admin panel."}
            </CardDescription>
          </CardHeader>
          {requestable ? (
            <CardContent>
              <Button asChild>
                <Link href="/settings">Go to Settings</Link>
              </Button>
            </CardContent>
          ) : null}
        </Card>
      </div>
    </>
  )
}
