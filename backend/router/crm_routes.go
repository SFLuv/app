package router

import (
	"net/http"

	"github.com/SFLuv/app/backend/handlers"
	"github.com/SFLuv/app/backend/structs"
	"github.com/go-chi/chi/v5"
)

// AddCRMRoutes mounts the CRM.
//
// Every route resolves the caller's CRM standing once through RequireCRM,
// which refuses with 403 below the capability named here (and, with a warp
// session header, works as the person a CRM admin is viewing as). What each
// person may do with each record is then decided by the data layer from
// their access to it. /crm/access answers 403 for someone with no CRM at all,
// which is what hides the sidebar tab.
func AddCRMRoutes(r *chi.Mux, a *handlers.AppService) {
	type handlerFunc = http.HandlerFunc
	view := func(h handlerFunc) handlerFunc { return withActiveAuth(a.RequireCRM(structs.CapCRMView, h), a) }
	edit := func(h handlerFunc) handlerFunc { return withActiveAuth(a.RequireCRM(structs.CapCRMEdit, h), a) }
	settings := func(h handlerFunc) handlerFunc {
		return withActiveAuth(a.RequireCRM(structs.CapCRMSettings, h), a)
	}
	guard := func(capability string) func(handlerFunc) handlerFunc {
		return func(h handlerFunc) handlerFunc { return withActiveAuth(a.RequireCRM(capability, h), a) }
	}
	remove, importing, exporting := guard(structs.CapCRMDelete), guard(structs.CapCRMImport), guard(structs.CapCRMExport)
	massEmail := guard(structs.CapCRMMassEmail)

	// Email groups: shared by the whole CRM. Reading needs the CRM, changing
	// needs edit, and the system groups refuse changes (409).
	r.Get("/crm/email-groups", view(a.ListCRMEmailGroups))
	r.Post("/crm/email-groups", edit(a.CreateCRMEmailGroup))
	r.Post("/crm/email-groups/import/preview", importing(a.PreviewCRMEmailGroupImport))
	r.Get("/crm/email-groups/{id}", view(a.GetCRMEmailGroup))
	r.Put("/crm/email-groups/{id}", edit(a.UpdateCRMEmailGroup))
	r.Delete("/crm/email-groups/{id}", remove(a.DeleteCRMEmailGroup))
	r.Get("/crm/email-groups/{id}/members", view(a.ListCRMEmailGroupMembers))
	r.Post("/crm/email-groups/{id}/members", edit(a.AddCRMEmailGroupMembers))
	r.Post("/crm/email-groups/{id}/members/remove", edit(a.RemoveCRMEmailGroupMembers))
	r.Post("/crm/email-groups/{id}/import", importing(a.ImportCRMEmailGroup))
	r.Get("/crm/email-groups/{id}/export", exporting(a.ExportCRMEmailGroup))
	r.Get("/crm/records/contact/{id}/email-groups", view(a.GetCRMContactEmailGroups))

	// Mass email. Anyone in the CRM can see what was sent and to whom; writing,
	// testing and scheduling take crm.mass_email, which a warp never carries.
	r.Get("/crm/mass-emails", view(a.ListCRMMassEmails))
	r.Post("/crm/mass-emails", massEmail(a.CreateCRMMassEmail))
	r.Post("/crm/mass-emails/preview", massEmail(a.PreviewCRMMassEmail))
	r.Post("/crm/mass-emails/audience", view(a.CRMMassEmailAudience))
	r.Post("/crm/mass-emails/images", massEmail(a.UploadCRMEmailImage))
	r.Get("/crm/mass-emails/test-recipients", massEmail(a.ListCRMMassEmailTestRecipients))
	r.Get("/crm/mass-emails/{id}", view(a.GetCRMMassEmail))
	r.Put("/crm/mass-emails/{id}", massEmail(a.UpdateCRMMassEmail))
	r.Delete("/crm/mass-emails/{id}", massEmail(a.DeleteCRMMassEmail))
	r.Post("/crm/mass-emails/{id}/duplicate", massEmail(a.DuplicateCRMMassEmail))
	r.Post("/crm/mass-emails/{id}/schedule", massEmail(a.ScheduleCRMMassEmail))
	r.Post("/crm/mass-emails/{id}/unschedule", massEmail(a.UnscheduleCRMMassEmail))
	r.Post("/crm/mass-emails/{id}/test", massEmail(a.SendCRMMassEmailTest))
	r.Get("/crm/mass-emails/{id}/html", view(a.GetCRMMassEmailHTML))
	r.Get("/crm/mass-emails/{id}/recipients", view(a.ListCRMMassEmailRecipients))

	// Public, by necessity: an email client can't sign in to load an image,
	// and an unsubscribe link has to work for anyone who has it.
	r.Get("/crm/email-images/{id}", a.GetCRMEmailImage)
	r.Get("/mail/unsubscribe", a.CRMUnsubscribe)
	r.Post("/mail/unsubscribe", a.CRMUnsubscribe)

	r.Get("/crm/access", view(a.GetCRMAccess))
	r.Get("/crm/meta", view(a.GetCRMMeta))
	r.Get("/crm/dashboard", view(a.GetCRMDashboard))
	r.Get("/crm/search", view(a.SearchCRM))
	r.Get("/crm/board", view(a.GetCRMBoard))
	r.Get("/crm/tasks", view(a.ListCRMTasks))

	r.Get("/crm/records/{kind}", view(a.ListCRMRecords))
	r.Post("/crm/records/{kind}", edit(a.CreateCRMRecord))
	r.Get("/crm/records/{kind}/duplicates", view(a.FindCRMDuplicates))
	r.Get("/crm/records/{kind}/export", withActiveAuth(a.RequireCRM(structs.CapCRMExport, a.ExportCRMRecords), a))
	r.Post("/crm/records/{kind}/import/preview", withActiveAuth(a.RequireCRM(structs.CapCRMImport, a.PreviewCRMImport), a))
	r.Post("/crm/records/{kind}/import", withActiveAuth(a.RequireCRM(structs.CapCRMImport, a.ImportCRMRecords), a))
	r.Post("/crm/records/{kind}/{id}/merge", withActiveAuth(a.RequireCRM(structs.CapCRMDelete, a.MergeCRMRecords), a))
	r.Post("/crm/records/{kind}/bulk", edit(a.BulkCRMRecords))
	r.Get("/crm/records/{kind}/{id}", view(a.GetCRMRecord))
	r.Patch("/crm/records/{kind}/{id}", edit(a.UpdateCRMRecord))
	r.Delete("/crm/records/{kind}/{id}", withActiveAuth(a.RequireCRM(structs.CapCRMDelete, a.DeleteCRMRecord), a))
	r.Get("/crm/records/{kind}/{id}/timeline", view(a.GetCRMTimeline))
	r.Post("/crm/records/{kind}/{id}/activities", edit(a.LogCRMActivity))
	r.Get("/crm/records/{kind}/{id}/shares", view(a.GetCRMShares))
	r.Put("/crm/records/{kind}/{id}/shares", edit(a.SetCRMShares))
	r.Post("/crm/records/{kind}/{id}/links", edit(a.LinkCRMRecords))
	r.Post("/crm/records/{kind}/{id}/links/remove", edit(a.LinkCRMRecords))
	r.Post("/crm/records/contact/{id}/primary-company", edit(a.SetCRMPrimaryCompany))
	r.Post("/crm/records/deal/{id}/stage", edit(a.MoveCRMDealStage))

	// A record's sections, and who on the team its meetings can invite.
	r.Get("/crm/records/{kind}/{id}/summary", view(a.GetCRMRecordSummary))
	r.Get("/crm/records/{kind}/{id}/activities", view(a.ListCRMRecordActivities))
	r.Get("/crm/records/{kind}/{id}/mail", view(a.ListCRMRecordMail))
	r.Get("/crm/records/{kind}/{id}/team", view(a.GetCRMRecordTeam))

	// Addresses as they're typed: CRM contacts and the team, and Google's
	// suggestions with a connection.
	r.Get("/crm/people/suggest", view(a.SuggestCRMPeople))
	r.Get("/crm/people/lookup", view(a.LookupCRMAddress))

	r.Patch("/crm/activities/{id}", edit(a.UpdateCRMActivity))
	r.Delete("/crm/activities/{id}", edit(a.DeleteCRMActivity))

	admin := func(h handlerFunc) handlerFunc { return withActiveAuth(a.RequireCRM(structs.CapCRMAdmin, h), a) }
	r.Post("/crm/warp", admin(a.StartCRMWarp))
	r.Post("/crm/warp/{id}/end", view(a.EndCRMWarp))
	r.Get("/crm/warp/notices", view(a.GetCRMWarpNotices))
	r.Post("/crm/warp/notices/seen", view(a.MarkCRMWarpNoticesSeen))
	r.Get("/crm/warp/history", view(a.GetCRMWarpHistory))
	r.Get("/crm/warp/log", admin(a.GetCRMWarpLog))

	// Gmail. crm.mail, which a warp never carries. A sign-in is finished by
	// the web app with the person's own session, and only for whoever
	// started it.
	mail := func(h handlerFunc) handlerFunc { return withActiveAuth(a.RequireCRM(structs.CapCRMMail, h), a) }
	r.Post("/crm/mail/oauth/finish", mail(a.FinishCRMMailConnect))
	r.Get("/crm/mail/accounts", mail(a.ListCRMMailAccounts))
	r.Post("/crm/mail/connect", mail(a.ConnectCRMMail))
	r.Delete("/crm/mail/accounts/{account}", mail(a.DisconnectCRMMail))
	r.Get("/crm/mail/accounts/{account}/send-as", mail(a.CRMMailSendAs))
	r.Get("/crm/mail/overview", mail(a.CRMMailOverview))
	r.Get("/crm/mail/threads", mail(a.ListCRMMailThreads))
	r.Post("/crm/mail/threads/modify", mail(a.ModifyCRMMailThreads))
	r.Get("/crm/mail/accounts/{account}/threads/{thread}", mail(a.GetCRMMailThread))
	r.Post("/crm/mail/accounts/{account}/threads/{thread}/modify", mail(a.ModifyCRMMailThread))
	r.Post("/crm/mail/accounts/{account}/threads/{thread}/link", mail(a.LinkCRMMailThread))
	r.Get("/crm/mail/accounts/{account}/messages/{message}/attachments/{attachment}", mail(a.GetCRMMailAttachment))
	r.Post("/crm/mail/send", mail(a.SendCRMMail))
	r.Post("/crm/mail/drafts", mail(a.SaveCRMMailDraft))
	r.Delete("/crm/mail/accounts/{account}/drafts/{message}", mail(a.DiscardCRMMailDraft))
	r.Delete("/crm/mail/threads/{id}/links/{kind}/{record}", edit(a.UnlinkCRMMailThread))
	// A linked thread's attachment, for anyone who can see a record it's on.
	r.Get("/crm/mail/threads/{id}/messages/{message}/attachments/{attachment}", view(a.GetCRMLinkedAttachment))
	// Google Contacts, on the same connection.
	r.Get("/crm/google/contacts", mail(a.ListCRMContactSyncs))
	r.Put("/crm/google/contacts/{account}", mail(a.SetCRMContactSync))
	r.Post("/crm/google/contacts/{account}/sync", mail(a.RunCRMContactSync))
	r.Get("/crm/records/contact/{id}/google", mail(a.GetCRMContactGoogle))
	r.Post("/crm/records/contact/{id}/google", mail(a.SaveCRMContactToGoogle))
	r.Get("/crm/mail/templates", mail(a.ListCRMMailTemplates))
	r.Post("/crm/mail/templates", mail(a.SaveCRMMailTemplate))
	r.Put("/crm/mail/templates/{id}", mail(a.SaveCRMMailTemplate))
	r.Delete("/crm/mail/templates/{id}", mail(a.DeleteCRMMailTemplate))
	r.Get("/crm/mail/settings", mail(a.GetCRMMailSettings))
	r.Put("/crm/mail/settings", mail(a.SetCRMMailSettings))

	// SFLUV items attached to records.
	r.Get("/crm/sfluv/types", view(a.GetCRMItemTypes))
	r.Get("/crm/sfluv/search", edit(a.SearchCRMItems))
	r.Get("/crm/records/{kind}/{id}/sfluv", view(a.GetCRMRecordItems))
	r.Post("/crm/records/{kind}/{id}/sfluv", edit(a.LinkCRMItem))
	r.Delete("/crm/records/{kind}/{id}/sfluv/{link}", edit(a.UnlinkCRMItem))

	r.Get("/crm/views", view(a.ListCRMViews))
	r.Post("/crm/views", view(a.SaveCRMView))
	r.Put("/crm/views/{id}", view(a.SaveCRMView))
	r.Delete("/crm/views/{id}", view(a.DeleteCRMView))

	r.Post("/crm/pipelines", settings(a.SaveCRMPipeline))
	r.Put("/crm/pipelines/{id}", settings(a.SaveCRMPipeline))
	r.Delete("/crm/pipelines/{id}", settings(a.DeleteCRMPipeline))
	r.Get("/crm/properties", view(a.ListCRMProperties))
	r.Post("/crm/properties", settings(a.SaveCRMProperty))
	r.Put("/crm/properties/{id}", settings(a.SaveCRMProperty))
	r.Delete("/crm/properties/{id}", settings(a.DeleteCRMProperty))
	r.Post("/crm/tags", settings(a.SaveCRMTag))
	r.Put("/crm/tags/{id}", settings(a.SaveCRMTag))
	r.Delete("/crm/tags/{id}", settings(a.DeleteCRMTag))
}
