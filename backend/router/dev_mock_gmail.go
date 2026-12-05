package router

import (
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/SFLuv/app/backend/crmmail"
	"github.com/SFLuv/app/backend/crmmail/mockgmail"
	"github.com/go-chi/chi/v5"
)

// mountMockGmail serves the mock Gmail at /dev/gmail and points the CRM's
// Gmail client at it, when CRM_MAIL_PROVIDER=mock (dev-up's default). The mock
// answers Google sign-in and the Gmail API with seeded mailboxes, so the CRM
// inbox can be used on a local stack with no Google account. A production
// server refuses it outright: there, the client only ever talks to Google.
func mountMockGmail(r chi.Router) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("CRM_MAIL_PROVIDER")), "mock") {
		return
	}
	if isProduction() {
		log.Printf("crm mail: CRM_MAIL_PROVIDER=mock is ignored in production")
		return
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BACKEND_URL")), "/")
	if base == "" {
		port := strings.TrimSpace(os.Getenv("PORT"))
		if port == "" {
			port = "8080"
		}
		base = "http://localhost:" + port
	}
	base += "/dev/gmail"
	clientId, clientSecret := strings.TrimSpace(os.Getenv("CRM_GOOGLE_CLIENT_ID")), strings.TrimSpace(os.Getenv("CRM_GOOGLE_CLIENT_SECRET"))
	if clientId == "" {
		clientId = crmmail.MockClientID
	}
	if clientSecret == "" {
		clientSecret = crmmail.MockClientSecret
	}
	domain := strings.ToLower(strings.TrimSpace(os.Getenv("CRM_MAIL_DOMAIN")))
	if domain == "" {
		domain = "sfluv.org"
	}
	srv, err := mockgmail.New(mockgmail.Options{
		BaseURL:      base,
		StatePath:    strings.TrimSpace(os.Getenv("CRM_MAIL_MOCK_STATE")),
		ClientID:     clientId,
		ClientSecret: clientSecret,
		Domain:       domain,
		Logf:         log.Printf,
	})
	if err != nil {
		log.Printf("crm mail: the mock Gmail couldn't start: %s", err)
		return
	}
	crmmail.UseMock(base)
	r.Mount("/dev/gmail", http.StripPrefix("/dev/gmail", srv))
	log.Printf("crm mail: using the mock Gmail at %s/", base)
}
