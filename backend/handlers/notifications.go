package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
	"github.com/go-chi/chi/v5"
)

// The notification screen's endpoints.
//
// One feed for everything a person was sent, so the app has one list to render
// and one place to look. Ordinary notifications and internal alerts differ only
// in how they retire, and that difference is expressed in the data rather than
// in separate endpoints: an ordinary notification is done once it has been
// looked at, an alert is done when it is dealt with.

// GetNotifications returns the notification screen.
//
// Active and history come back together on the first call, so opening the
// screen is one request. Later pages of history come from this same endpoint
// with a cursor, which re-sends the active list — a few rows, and it keeps the
// two halves consistent with each other as the user scrolls.
func (a *AppService) GetNotifications(w http.ResponseWriter, r *http.Request) {
	did := utils.GetDid(r)
	if did == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	userId := *did

	cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}

	feed, err := a.notificationFeed(r.Context(), userId, cursor, limit)
	if err != nil {
		a.logger.Logf("error building the notification feed for %s: %s", userId, err)
		http.Error(w, "could not load notifications", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, feed)
}

// notificationFeed loads the feed and decorates alerts with the buttons this
// particular viewer may use.
//
// The admin check is made once for the whole feed rather than per alert, and
// the buttons are filtered rather than the alerts: somebody designated for
// admin alerts who is not an admin still sees what is waiting, which is the
// point of designating them, and simply cannot decide it from here.
func (a *AppService) notificationFeed(
	ctx context.Context, userId string, cursor string, limit int,
) (*structs.NotificationFeed, error) {
	feed, err := a.db.GetNotificationFeed(ctx, userId, cursor, limit)
	if err != nil {
		return nil, err
	}

	isAdmin := a.IsAdmin(ctx, userId)

	// A team's own reminders take their labels from the database, read once
	// for the feed and only if it holds one.
	var customTopics map[string]structs.NotificationTopicDefinition
	customLabel := func(topic string) (string, bool) {
		if _, custom := structs.CustomNotificationIdOfTopic(topic); !custom {
			return "", false
		}
		if customTopics == nil {
			customTopics = map[string]structs.NotificationTopicDefinition{}
			if orgId, err := a.db.HouseOrganizationId(ctx); err == nil {
				if found, err := a.db.CustomNotificationTopics(ctx, orgId); err == nil {
					customTopics = found
				}
			}
		}
		def, ok := customTopics[topic]
		if !ok {
			// Deleted since it was sent.
			return "Team reminder", true
		}
		return def.Label, true
	}

	decorate := func(items []structs.UserNotification) {
		for i := range items {
			detail := items[i].Internal
			if detail == nil {
				continue
			}
			detail.SetLabel = structs.NotificationSetLabel(detail.Set)
			if topic, ok := structs.NotificationTopic(detail.Topic); ok {
				detail.TopicLabel = topic.Label
			} else if label, ok := customLabel(detail.Topic); ok {
				detail.TopicLabel = label
			}
			if detail.Resolved {
				continue
			}
			alert, live, err := a.db.GetInternalAlertById(ctx, detail.Id)
			if err != nil || alert == nil {
				continue
			}
			detail.Actions = actionsForAlert(alert, !live, isAdmin)
		}
	}
	decorate(feed.Active)
	decorate(feed.History)

	return feed, nil
}

// MarkNotificationsSeen is what opening the screen does.
//
// It covers ordinary notifications only — the database enforces that, not this
// handler — so viewing the screen cannot retire an alert that still needs
// somebody to act. That is the asymmetry the whole design rests on: a
// transaction notice has done its job once it has been read, and an affiliate
// waiting on a decision has not.
func (a *AppService) MarkNotificationsSeen(w http.ResponseWriter, r *http.Request) {
	did := utils.GetDid(r)
	if did == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	userId := *did

	var req structs.NotificationSeenRequest
	if r.Body != nil {
		// An empty body means "all", which is the common case from the app.
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
	}
	if len(req.Ids) == 0 {
		req.All = true
	}

	if _, err := a.db.MarkNotificationsSeen(r.Context(), userId, req.Ids, req.All); err != nil {
		a.logger.Logf("error marking notifications seen for %s: %s", userId, err)
		http.Error(w, "could not update notifications", http.StatusInternalServerError)
		return
	}

	feed, err := a.notificationFeed(r.Context(), userId, "", 0)
	if err != nil {
		a.logger.Logf("error reloading the notification feed for %s: %s", userId, err)
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSON(w, http.StatusOK, feed)
}

// PressNotificationAction runs one of an alert's buttons.
//
// The order of checks is the whole security story, and each one answers a
// different question:
//
//  1. Does this alert exist, and is it still live? A resolved alert's buttons
//     do nothing, so a stale screen cannot approve something twice.
//  2. Was this person delivered the alert, through one of their teams, and are
//     they still in the organization? That is what makes it their alert.
//  3. Does the action exist for this alert's KIND? Looked up server-side, so
//     the client cannot name an action belonging to a different kind.
//  4. Does the action need admin, and do they have it? Subscription is not
//     authority.
//  5. Claim the alert with a conditional update, then run.
//
// Step five is what makes two people pressing Approve at the same moment safe:
// exactly one claim wins, and the loser is told somebody got there first
// instead of the approval running twice.
func (a *AppService) PressNotificationAction(w http.ResponseWriter, r *http.Request) {
	did := utils.GetDid(r)
	if did == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	userId := *did

	notificationId, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "a notification id is required", http.StatusBadRequest)
		return
	}

	var req structs.NotificationActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "an action is required", http.StatusBadRequest)
		return
	}
	req.Action = strings.TrimSpace(req.Action)

	alert, live, err := a.db.GetInternalAlertById(r.Context(), notificationId)
	if err != nil {
		a.logger.Logf("error loading alert %d: %s", notificationId, err)
		http.Error(w, "could not load that notification", http.StatusInternalServerError)
		return
	}
	if alert == nil {
		http.Error(w, "no such notification", http.StatusNotFound)
		return
	}
	if !live {
		a.respondNotificationAction(w, r, userId, structs.NotificationActionResponse{
			Refused: true,
			Message: "That has already been dealt with.",
		})
		return
	}

	// Delivery is what makes it theirs. Global admins pass, as they do on
	// every other guard in the app.
	receives, err := a.db.UserReceivedInternalAlert(r.Context(), alert.Id, userId)
	if err != nil {
		a.logger.Logf("error checking who received alert %d for %s: %s", alert.Id, userId, err)
		http.Error(w, "could not check your access", http.StatusInternalServerError)
		return
	}
	isAdmin := a.IsAdmin(r.Context(), userId)
	if !receives && !isAdmin {
		http.Error(w, "this notification is not addressed to you", http.StatusForbidden)
		return
	}

	spec, found := findNotificationAction(alert.Kind, req.Action)
	if !found {
		http.Error(w, "unknown action for this notification", http.StatusBadRequest)
		return
	}
	if spec.RequiresAdmin && !isAdmin {
		http.Error(w, "that action needs an administrator", http.StatusForbidden)
		return
	}

	press := notificationPress{
		Alert:  alert,
		UserId: userId,
		Actor:  a.notificationActor(r.Context(), userId),
	}

	// Claimed before the work runs, and released if the work fails. Claiming
	// afterwards would let two presses both run the approval and only disagree
	// about who got the credit.
	claimed, err := a.db.ResolveInternalAlertById(
		r.Context(), alert.Id, structs.ResolutionActed, userId, "",
	)
	if err != nil {
		a.logger.Logf("error claiming alert %d: %s", alert.Id, err)
		http.Error(w, "could not update that notification", http.StatusInternalServerError)
		return
	}
	if !claimed {
		a.respondNotificationAction(w, r, userId, structs.NotificationActionResponse{
			Refused: true,
			Message: "Somebody got there first.",
		})
		return
	}

	outcome, runErr := spec.Run(r.Context(), a, press)
	if runErr != nil {
		// Put it back. The condition is still true, so the alert belongs on the
		// board and its button has to keep working.
		if _, reopenErr := a.db.ReopenInternalAlert(r.Context(), alert.Id); reopenErr != nil {
			a.logger.Logf("error reopening alert %d after a failed action: %s", alert.Id, reopenErr)
		}
		if isRetryable(runErr) {
			a.respondNotificationAction(w, r, userId, structs.NotificationActionResponse{
				Refused: true,
				Message: runErr.Error(),
			})
			return
		}
		a.logger.Logf("error running %s on alert %d: %s", req.Action, alert.Id, runErr)
		http.Error(w, "that did not work — nothing has changed", http.StatusInternalServerError)
		return
	}

	// The outcome sentence is written now rather than at claim time, because
	// until the action has run there is nothing true to say about it.
	if err := a.db.SetInternalAlertOutcome(r.Context(), alert.Id, outcome); err != nil {
		a.logger.Logf("error recording the outcome of alert %d: %s", alert.Id, err)
	}
	// Gone for everybody else it went to, at once: their lists, banners and
	// notification centres.
	a.announceResolvedById(context.WithoutCancel(r.Context()), alert.Id, alert.AlertKey)

	a.respondNotificationAction(w, r, userId, structs.NotificationActionResponse{
		Ok:      true,
		Message: outcome,
	})
}

// respondNotificationAction sends the result along with the caller's refreshed
// feed, so a press needs no follow-up read and the list cannot be left showing
// an alert that is gone.
func (a *AppService) respondNotificationAction(
	w http.ResponseWriter, r *http.Request, userId string, response structs.NotificationActionResponse,
) {
	if feed, err := a.notificationFeed(r.Context(), userId, "", 0); err == nil {
		response.Feed = feed
	}
	writeJSON(w, http.StatusOK, response)
}

// notificationActor is how a presser is named in the history.
//
// A name, falling back to an email, falling back to the user id. The id is a
// poor answer but it is never wrong, and "Approved by" with nothing after it
// is worse than "Approved by did:privy:…".
func (a *AppService) notificationActor(ctx context.Context, userId string) string {
	identities, err := a.db.GetUserIdentities(ctx, []string{userId})
	if err != nil {
		return userId
	}
	identity, found := identities[userId]
	if !found {
		return userId
	}
	if name := strings.TrimSpace(identity.Name); name != "" {
		return name
	}
	if email := strings.TrimSpace(identity.Email); email != "" {
		return email
	}
	return userId
}
