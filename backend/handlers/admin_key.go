package handlers

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strings"
)

// AdminKeyAccepted reports whether a request carries ADMIN_KEY in X-Admin-Key,
// which admits it as a platform admin for local scripts (scripts/lib.sh,
// dev-up).
//
// Never in production. The key is one static secret that works from anywhere,
// with nobody's sign-in and so no second factor behind it. Production admin
// work goes through the admin panel, signed in.
func AdminKeyAccepted(r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("IN_PRODUCTION")), "true") {
		return false
	}
	envKey := os.Getenv("ADMIN_KEY")
	if envKey == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Admin-Key")), []byte(envKey)) == 1
}
