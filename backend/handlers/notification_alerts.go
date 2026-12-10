package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Role requests, posted to the hub under each role's own topic.
//
// These replace the *_ADMIN_EMAIL emails that used to go out beside them. A
// team that wants a request in an inbox asks for email in its settings; the
// alert itself is what can be decided from a phone, and what stops asking the
// moment one person decides it.
//
// The alert is a condition — "this request is waiting on a decision" — so the
// key is the subject rather than the moment, and a duplicate request cannot
// produce a second alert for the same pending thing.

// roleRequestAlert is one request waiting on a decision.
type roleRequestAlert struct {
	// Role is "affiliate", "improver", "merchant", "proposer", "supervisor"
	// or "issuer", and selects
	// which code the approve button runs. A role added here without a case in
	// runRoleDecisionAction produces buttons that fail, so the two lists are
	// changed together.
	Role string
	// Subject is the id the decision is applied to: a user id for affiliate,
	// improver and proposer, a location id for a merchant.
	Subject string
	// Label is who this is, in words — the name shown on the alert and in the
	// history line after a decision.
	Label string
	// Fields are the details somebody needs to decide without opening the
	// admin panel.
	Fields []structs.NotificationField
}

// roleRequestTitles are the human names for each role.
var roleRequestTitles = map[string]string{
	"affiliate":  "Affiliate request",
	"improver":   "Improver request",
	"merchant":   "Merchant approval",
	"proposer":   "Proposer request",
	"supervisor": "Supervisor request",
	"issuer":     "Issuer request",
}

// postRoleRequestAlert puts a pending request in front of the admin set.
//
// Failures are logged and swallowed by every caller: a request that was
// recorded but not announced is recoverable from the admin panel, and failing
// the submission because an alert could not be posted would turn our problem
// into the applicant's.
func (a *AppService) postRoleRequestAlert(ctx context.Context, alert roleRequestAlert) {
	if a.notifications == nil {
		return
	}

	title := roleRequestTitles[alert.Role]
	if title == "" {
		title = strings.ToUpper(alert.Role[:1]) + alert.Role[1:] + " request"
	}

	label := strings.TrimSpace(alert.Label)
	if label == "" {
		label = alert.Subject
	}

	fields := append([]structs.NotificationField{{Label: "Who", Value: label}}, alert.Fields...)

	if err := a.notifications.Post(ctx, Alert{
		Topic:    structs.NotificationTopicForRole(alert.Role),
		Key:      fmt.Sprintf("role:%s:%s", alert.Role, alert.Subject),
		Kind:     structs.InternalKindRoleRequest,
		Title:    title,
		Subtitle: label,
		Body:     fmt.Sprintf("%s is waiting on a decision.", label),
		Fields:   fields,
		Payload: map[string]string{
			"role":    alert.Role,
			"subject": alert.Subject,
			"label":   label,
		},
		// Not urgent. Somebody waiting on a decision is not the same as
		// something being broken, and sorting these above an outage would make
		// the top of the list meaningless.
		Urgent: false,
	}); err != nil {
		a.logger.Logf("error posting the %s request alert for %s: %s", alert.Role, alert.Subject, err)
	}
}

// resolveRoleRequestAlert retracts a pending-request alert when the decision
// was made somewhere else.
//
// Called from the admin panel's own endpoints, so approving in the browser
// clears the alert from everybody's phone. Without this the two surfaces
// disagree: the request is decided and the alert still asks about it.
func (a *AppService) resolveRoleRequestAlert(ctx context.Context, role string, subject string, outcome string) {
	if a.notifications == nil {
		return
	}
	key := fmt.Sprintf("role:%s:%s", role, subject)
	if err := a.notifications.Resolve(ctx, key, outcome); err != nil {
		a.logger.Logf("error retracting the %s request alert for %s: %s", role, subject, err)
	}
}

// resolveRoleRequestDecision retracts a pending-request alert after a decision
// made somewhere other than the notification itself — the admin panel.
//
// Takes the status pointer the update requests carry, so a call that changed
// something else about the person (a nickname, a rewards account) does not
// retract an alert that is still waiting on a decision. Only "approved" and
// "rejected" settle it.
func (a *AppService) resolveRoleRequestDecision(ctx context.Context, role string, subject string, status *string) {
	if status == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(*status)) {
	case "approved":
		a.resolveRoleRequestAlert(ctx, role, subject, "Approved in the admin panel")
	case "rejected":
		a.resolveRoleRequestAlert(ctx, role, subject, "Rejected in the admin panel")
	}
}

// announceImproverRequest tells the improver team about a sign-up.
//
// Improvers are approved the moment they ask (UpsertImproverRequest), so for
// nearly everybody there is no decision to wait on. Posting "waiting on a
// decision" for them left an alert that nothing would ever clear, because only
// an admin decision retracts it. An approved sign-up is filed straight to
// history as an FYI instead. The decision alert is kept for a request that
// somehow comes back still pending, so a change back to manual approval keeps
// working without touching this.
func (a *AppService) announceImproverRequest(ctx context.Context, improver *structs.Improver) {
	if improver == nil {
		return
	}
	name := strings.TrimSpace(improver.FirstName + " " + improver.LastName)
	label := name
	if label == "" {
		label = improver.Email
	}
	fields := []structs.NotificationField{
		{Label: "Name", Value: name},
		{Label: "Email", Value: improver.Email},
		{Label: "User", Value: improver.UserId},
	}

	if !strings.EqualFold(strings.TrimSpace(improver.Status), "approved") {
		a.postRoleRequestAlert(ctx, roleRequestAlert{
			Role:    "improver",
			Subject: improver.UserId,
			Label:   label,
			Fields:  fields,
		})
		return
	}

	// A decision alert from before this change, or from a time the request
	// was still pending, is settled now.
	a.resolveRoleRequestAlert(ctx, "improver", improver.UserId, "Approved automatically on request")

	a.notify(ctx, Alert{
		Topic:         structs.NotificationTopicForRole("improver"),
		Key:           fmt.Sprintf("improver_joined:%s", improver.UserId),
		Kind:          structs.InternalKindNotice,
		Title:         "New improver",
		Subtitle:      label,
		Body:          fmt.Sprintf("%s became an improver. Approved automatically, nothing to do.", label),
		Fields:        append([]structs.NotificationField{{Label: "Who", Value: label}}, fields...),
		Informational: true,
	})
}

// reconcileImproverRequestAlerts closes improver "waiting on a decision"
// alerts that can never be decided.
//
// Every improver sign-up between the hub going live and the change above left
// one of these behind: the improver was already approved, so no admin decision
// ever came to retract it. Runs once at boot. Only an improver who is still
// pending keeps their alert; one who is approved, rejected or gone is settled.
func (a *AppService) reconcileImproverRequestAlerts(ctx context.Context) {
	if a.notifications == nil || a.db == nil {
		return
	}
	const prefix = "role:improver:"
	keys, err := a.notifications.LiveKeys(ctx, prefix)
	if err != nil {
		a.logger.Logf("improver alert cleanup: could not list live alerts: %s", err)
		return
	}

	closed, kept := 0, 0
	for _, key := range keys {
		subject := strings.TrimPrefix(key, prefix)
		if subject == "" {
			continue
		}
		outcome := ""
		improver, err := a.db.GetImproverByUser(ctx, subject)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			outcome = "No improver request on record any more"
		case err != nil:
			a.logger.Logf("improver alert cleanup: could not load %s: %s", subject, err)
			continue
		case strings.EqualFold(strings.TrimSpace(improver.Status), "pending"):
			kept++
			continue
		case strings.EqualFold(strings.TrimSpace(improver.Status), "rejected"):
			outcome = "Already rejected"
		default:
			outcome = "Approved automatically on request"
		}
		if err := a.notifications.Resolve(ctx, key, outcome); err != nil {
			a.logger.Logf("improver alert cleanup: could not close %s: %s", key, err)
			continue
		}
		closed++
	}
	a.logger.Logf("improver alert cleanup: %d live improver request alerts, closed %d, kept %d still pending", len(keys), closed, kept)
}

// settleLegacyRoleRequests carries an organization role decision onto the
// per-user request the old endpoints also recorded: its row in
// affiliates/proposers/supervisors/issuers, and its "waiting on a decision"
// alert (role:<role>:<user>).
//
// Deciding on the organization used to retire only the org_role alert, so an
// affiliate approved there kept a per-user alert and a "pending" row forever
// (Curry Senior Center, Dec 2026).
func (a *AppService) settleLegacyRoleRequests(ctx context.Context, orgId int64, roleType string, status string, where string) int {
	if a.db == nil {
		return 0
	}
	userIds, err := a.db.SyncLegacyRoleRequests(ctx, orgId, roleType, status)
	if err != nil {
		a.logger.Logf("could not sync legacy %s requests for organization %d: %s", roleType, orgId, err)
	}
	if a.notifications == nil {
		return 0
	}
	outcome := fmt.Sprintf("%s for the organization %s", strings.ToUpper(status[:1])+status[1:], where)
	closed := 0
	for _, userId := range userIds {
		key := fmt.Sprintf("role:%s:%s", roleType, userId)
		live, err := a.notifications.Live(ctx, key)
		if err != nil || live == nil {
			continue
		}
		if err := a.notifications.Resolve(ctx, key, outcome); err != nil {
			a.logger.Logf("could not retire %s: %s", key, err)
			continue
		}
		closed++
	}
	return closed
}

// reconcileOrgRoleRequestAlerts closes per-user affiliate, proposer,
// supervisor and issuer alerts whose organization already has a decision on
// that role, and syncs the per-user row to match. Runs once at boot; an
// alert for a user with no organization, or whose organization is still
// pending, is left alone.
func (a *AppService) reconcileOrgRoleRequestAlerts(ctx context.Context) {
	if a.notifications == nil || a.db == nil {
		return
	}
	for _, role := range []string{"affiliate", "proposer", "supervisor", "issuer"} {
		prefix := "role:" + role + ":"
		keys, err := a.notifications.LiveKeys(ctx, prefix)
		if err != nil {
			a.logger.Logf("%s alert cleanup: could not list live alerts: %s", role, err)
			continue
		}
		closed, kept := 0, 0
		settled := map[int64]bool{}
		for _, key := range keys {
			userId := strings.TrimPrefix(key, prefix)
			orgId, status, found, err := a.db.OrganizationRoleDecisionForUser(ctx, userId, role)
			if err != nil {
				a.logger.Logf("%s alert cleanup: could not load %s: %s", role, userId, err)
				continue
			}
			if !found || (status != "approved" && status != "rejected") {
				kept++
				continue
			}
			if settled[orgId] {
				continue
			}
			settled[orgId] = true
			closed += a.settleLegacyRoleRequests(ctx, orgId, role, status, "earlier")
		}
		a.logger.Logf("%s alert cleanup: %d live %s request alerts, closed %d, kept %d with no decision yet", role, len(keys), role, closed, kept)
	}
}

// StartRoleAlertCleanup runs the one-off cleanups in the background, so a
// slow database never holds up the server starting.
func StartRoleAlertCleanup(ctx context.Context, a *AppService) {
	if a == nil {
		return
	}
	go func() {
		a.reconcileImproverRequestAlerts(ctx)
		a.reconcileOrgRoleRequestAlerts(ctx)
	}()
}
