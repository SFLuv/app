/** What one person may do in the CRM, as GET /crm/access resolves it. */
export interface CrmPermissions {
  view: boolean
  edit: boolean
  mail: boolean
  delete: boolean
  import: boolean
  export: boolean
  settings: boolean
  agents: boolean
  /** Create, test and schedule mass email to email groups. */
  mass_email: boolean
  admin: boolean
}

export interface CrmAccess {
  can: CrmPermissions
  /** The same set as capability keys (crm.view, crm.edit…). */
  capabilities: string[]
}

/** CRM capability keys, matching backend/structs. */
export const CRM_CAP = {
  all: "crm.all",
  view: "crm.view",
  edit: "crm.edit",
  mail: "crm.mail",
  delete: "crm.delete",
  import: "crm.import",
  export: "crm.export",
  settings: "crm.settings",
  agents: "crm.agents",
  admin: "crm.admin",
} as const
