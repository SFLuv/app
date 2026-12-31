package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/logger"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
	"github.com/go-chi/chi/v5"
)

// My Team, and the custom notifications teams set for themselves.
//
// Anybody on a notification team sees their teams here: who is on each, the
// topics it is given and who on it gets each one, and its custom
// notifications. A team's lead and admins (and the house organization's
// admins) change where things go inside the team and add, change and remove
// its custom notifications. Which topics a team is given stays with the
// organization's admins, on the Notification Hub.

const (
	customNotificationMaxLabel       = 80
	customNotificationMaxDescription = 500
	// customNotificationsPerTeam keeps a team from scheduling without limit.
	customNotificationsPerTeam = 50
	customSchedulerInterval    = time.Minute
	customSchedulerBatch       = 50
)

// requireHouseMember admits any member of the house organization.
func (a *AppService) requireHouseMember(w http.ResponseWriter, r *http.Request) (*structs.Organization, string, string, bool) {
	org, role, actor, ok := a.requireOrgRole(w, r, structs.OrgRoleMember)
	if !ok {
		return nil, "", "", false
	}
	if !org.IsHouse {
		http.Error(w, "teams belong to the SFLuv organization", http.StatusForbidden)
		return nil, "", "", false
	}
	return org, role, actor, true
}

// GetMyTeamsAccess says how many teams the viewer is on, for the menu, without
// loading them.
func (a *AppService) GetMyTeamsAccess(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	org, _, err := a.db.GetOrganizationByUser(r.Context(), *userDid)
	if err != nil {
		a.logger.Logf("my teams: %s", err)
		http.Error(w, "could not check your teams", http.StatusInternalServerError)
		return
	}
	if org == nil || !org.IsHouse {
		writeJSON(w, http.StatusOK, map[string]int{"teams": 0})
		return
	}
	ids, err := a.db.NotificationTeamIdsOf(r.Context(), org.Id, *userDid)
	if err != nil {
		a.logger.Logf("my teams: %s", err)
		http.Error(w, "could not check your teams", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"teams": len(ids)})
}

// GetMyTeams returns the teams the viewer is on.
func (a *AppService) GetMyTeams(w http.ResponseWriter, r *http.Request) {
	org, role, actor, ok := a.requireHouseMember(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	orgAdmin := role == structs.OrgRoleAdmin || role == structs.OrgRoleSuperadmin

	mine, err := a.db.NotificationTeamIdsOf(ctx, org.Id, actor)
	if err != nil {
		a.logger.Logf("my teams: %s", err)
		http.Error(w, "could not load your teams", http.StatusInternalServerError)
		return
	}
	onTeam := map[int64]bool{}
	for _, id := range mine {
		onTeam[id] = true
	}
	all, err := a.db.ListNotificationTeams(ctx, org.Id)
	if err != nil {
		a.logger.Logf("my teams: %s", err)
		http.Error(w, "could not load your teams", http.StatusInternalServerError)
		return
	}
	custom, err := a.db.ListCustomNotifications(ctx, org.Id, mine)
	if err != nil {
		a.logger.Logf("my teams: %s", err)
		http.Error(w, "could not load your teams' notifications", http.StatusInternalServerError)
		return
	}
	byTeam := map[int64][]structs.CustomNotification{}
	for _, c := range custom {
		if org.FiscalYearEnd != nil && c.Schedule.IsFiscal() {
			c.PeriodEnds = org.FiscalYearEnd.PeriodEndsLabel(c.Schedule.Frequency)
		}
		byTeam[c.TeamId] = append(byTeam[c.TeamId], c)
	}

	view := structs.MyTeamsView{
		Teams:         []structs.MyTeam{},
		Members:       []structs.NotificationHubMember{},
		Topics:        []structs.NotificationTopicDefinition{},
		FiscalYearEnd: org.FiscalYearEnd,
		CanEditHub:    orgAdmin,
		MyUserId:      actor,
		TimeZone:      structs.ScheduleTimeZone,
	}
	people := map[string]bool{}
	topics := map[string]bool{}
	for _, team := range all {
		if !onTeam[team.Id] {
			continue
		}
		myRole := "member"
		if team.LeadUserId == actor {
			myRole = "lead"
		} else {
			for _, id := range team.AdminIds {
				if id == actor {
					myRole = "admin"
				}
			}
		}
		entry := structs.MyTeam{
			NotificationTeam: team,
			MyRole:           myRole,
			CanManage:        myRole != "member" || orgAdmin,
			Custom:           byTeam[team.Id],
		}
		if entry.Custom == nil {
			entry.Custom = []structs.CustomNotification{}
		}
		view.Teams = append(view.Teams, entry)
		for _, id := range team.MemberIds {
			people[id] = true
		}
		for _, topic := range team.Topics {
			topics[topic] = true
		}
	}

	for _, def := range structs.NotificationTopicCatalog() {
		if topics[def.Id] {
			view.Topics = append(view.Topics, def)
		}
	}
	for _, c := range custom {
		view.Topics = append(view.Topics, c.TopicDefinition())
	}

	members, err := a.db.GetOrganizationMembersWithPermissions(ctx, org.Id)
	if err != nil {
		a.logger.Logf("my teams: error loading members for org %d: %s", org.Id, err)
		http.Error(w, "could not load your teams' members", http.StatusInternalServerError)
		return
	}
	ids := []string{}
	for _, member := range members {
		if people[member.UserId] {
			ids = append(ids, member.UserId)
		}
	}
	devices, err := a.db.PushDeviceCounts(ctx, ids)
	if err != nil {
		a.logger.Logf("my teams: %s", err)
		devices = map[string]int{}
	}
	for _, member := range members {
		if !people[member.UserId] {
			continue
		}
		view.Members = append(view.Members, structs.NotificationHubMember{
			UserId:  member.UserId,
			Name:    member.ContactName,
			Email:   member.ContactEmail,
			Role:    member.Role,
			Devices: devices[member.UserId],
		})
	}
	writeJSON(w, http.StatusOK, view)
}

// LeaveNotificationTeam takes the viewer off one of their teams. Whatever only
// they were given there goes to the team's lead; a lead who leaves hands the
// team to whoever was added first after them.
func (a *AppService) LeaveNotificationTeam(w http.ResponseWriter, r *http.Request) {
	org, _, actor, ok := a.requireHouseMember(w, r)
	if !ok {
		return
	}
	teamId, ok := teamIdParam(w, r)
	if !ok {
		return
	}
	left, err := a.db.LeaveNotificationTeam(r.Context(), org.Id, teamId, actor)
	if err != nil {
		a.logger.Logf("my teams: %s", err)
		http.Error(w, "could not take you off that team", http.StatusInternalServerError)
		return
	}
	if !left {
		http.Error(w, "you're not on that team", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// readCustomNotificationInput decodes and checks a custom notification,
// writing the refusal when it is not usable.
func readCustomNotificationInput(w http.ResponseWriter, r *http.Request) (structs.CustomNotificationInput, bool) {
	var input structs.CustomNotificationInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil {
		http.Error(w, "a label and a schedule are required", http.StatusBadRequest)
		return input, false
	}
	input.Label = strings.TrimSpace(input.Label)
	input.Description = strings.TrimSpace(input.Description)
	if input.Label == "" {
		http.Error(w, "give it a label", http.StatusBadRequest)
		return input, false
	}
	if len([]rune(input.Label)) > customNotificationMaxLabel {
		http.Error(w, "that label is too long", http.StatusBadRequest)
		return input, false
	}
	if len([]rune(input.Description)) > customNotificationMaxDescription {
		http.Error(w, "that description is too long", http.StatusBadRequest)
		return input, false
	}
	if err := input.Schedule.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return input, false
	}
	return input, true
}

// nextCustomRun is when a schedule next goes out after now, or nil while it is
// paused.
func nextCustomRun(schedule structs.CustomNotificationSchedule, paused bool, fiscal *structs.FiscalYearEnd, now time.Time) (*time.Time, error) {
	if paused {
		return nil, nil
	}
	next, err := schedule.Next(now, fiscal)
	if err != nil {
		return nil, err
	}
	return &next.At, nil
}

func customIdParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "cid"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "a notification id is required", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

// CreateCustomNotification adds a custom notification to a team. Its lead and
// admins, or an organization admin.
func (a *AppService) CreateCustomNotification(w http.ResponseWriter, r *http.Request) {
	access, ok := a.requireHubAccess(w, r)
	if !ok {
		return
	}
	team, ok := a.teamForAccess(w, r, access)
	if !ok {
		return
	}
	input, ok := readCustomNotificationInput(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	existing, err := a.db.ListCustomNotifications(ctx, access.org.Id, []int64{team.Id})
	if err != nil {
		a.logger.Logf("custom notifications: %s", err)
		http.Error(w, "could not check the team's notifications", http.StatusInternalServerError)
		return
	}
	if len(existing) >= customNotificationsPerTeam {
		http.Error(w, fmt.Sprintf("a team can have at most %d custom notifications", customNotificationsPerTeam), http.StatusBadRequest)
		return
	}

	var rule *structs.NotificationTeamDestinations
	if input.Destinations != nil {
		clean, refusal := cleanTeamDestinations(team, *input.Destinations)
		if refusal != "" {
			http.Error(w, refusal, http.StatusBadRequest)
			return
		}
		rule = &clean
	}

	next, err := nextCustomRun(input.Schedule, input.Paused, access.org.FiscalYearEnd, time.Now())
	if errors.Is(err, structs.ErrNoFiscalYearEnd) {
		http.Error(w, "set the organization's fiscal year end first, on My Organization", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	id, err := a.db.CreateCustomNotification(ctx, access.org.Id, team.Id, input, next, access.actor)
	if err != nil {
		a.logger.Logf("custom notifications: %s", err)
		http.Error(w, "could not save that notification", http.StatusInternalServerError)
		return
	}
	if id == 0 {
		http.Error(w, "no such team", http.StatusNotFound)
		return
	}
	if rule != nil {
		if err := a.db.SetNotificationTeamRule(ctx, team.Id, structs.CustomNotificationTopicId(id), rule, access.actor); err != nil {
			a.logger.Logf("custom notifications: %s", err)
			http.Error(w, "saved, but could not save who gets it", http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// customForTeam loads one of a team's custom notifications, refusing one that
// belongs to another team.
func (a *AppService) customForTeam(w http.ResponseWriter, r *http.Request, access *hubAccess, team *structs.NotificationTeam) (*structs.CustomNotification, bool) {
	id, ok := customIdParam(w, r)
	if !ok {
		return nil, false
	}
	c, err := a.db.GetCustomNotification(r.Context(), access.org.Id, id)
	if err != nil {
		a.logger.Logf("custom notifications: %s", err)
		http.Error(w, "could not load that notification", http.StatusInternalServerError)
		return nil, false
	}
	if c == nil || c.TeamId != team.Id {
		http.Error(w, "no such notification on this team", http.StatusNotFound)
		return nil, false
	}
	return c, true
}

// UpdateCustomNotification changes one of a team's custom notifications. A new
// schedule starts from now; the time it would have gone out under the old one
// is forgotten.
func (a *AppService) UpdateCustomNotification(w http.ResponseWriter, r *http.Request) {
	access, ok := a.requireHubAccess(w, r)
	if !ok {
		return
	}
	team, ok := a.teamForAccess(w, r, access)
	if !ok {
		return
	}
	c, ok := a.customForTeam(w, r, access, team)
	if !ok {
		return
	}
	input, ok := readCustomNotificationInput(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	var rule *structs.NotificationTeamDestinations
	if input.Destinations != nil {
		clean, refusal := cleanTeamDestinations(team, *input.Destinations)
		if refusal != "" {
			http.Error(w, refusal, http.StatusBadRequest)
			return
		}
		rule = &clean
	}

	next, err := nextCustomRun(input.Schedule, input.Paused, access.org.FiscalYearEnd, time.Now())
	if errors.Is(err, structs.ErrNoFiscalYearEnd) {
		http.Error(w, "set the organization's fiscal year end first, on My Organization", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	found, err := a.db.UpdateCustomNotification(ctx, access.org.Id, c.Id, input, next)
	if err != nil {
		a.logger.Logf("custom notifications: %s", err)
		http.Error(w, "could not save that notification", http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "no such notification", http.StatusNotFound)
		return
	}
	if rule != nil {
		if err := a.db.SetNotificationTeamRule(ctx, team.Id, c.Topic, rule, access.actor); err != nil {
			a.logger.Logf("custom notifications: %s", err)
			http.Error(w, "saved, but could not save who gets it", http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

// DeleteCustomNotification removes one of a team's custom notifications.
func (a *AppService) DeleteCustomNotification(w http.ResponseWriter, r *http.Request) {
	access, ok := a.requireHubAccess(w, r)
	if !ok {
		return
	}
	team, ok := a.teamForAccess(w, r, access)
	if !ok {
		return
	}
	c, ok := a.customForTeam(w, r, access, team)
	if !ok {
		return
	}
	if _, err := a.db.DeleteCustomNotification(r.Context(), access.org.Id, c.Id); err != nil {
		a.logger.Logf("custom notifications: %s", err)
		http.Error(w, "could not delete that notification", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// rescheduleFiscalCustomNotifications works out again when every fiscal
// custom notification in an organization next goes out, after its fiscal year
// end changed. With no fiscal year end, they stop until one is set.
func (a *AppService) rescheduleFiscalCustomNotifications(ctx context.Context, orgId int64, fiscal *structs.FiscalYearEnd) error {
	all, err := a.db.ListOrganizationCustomNotifications(ctx, orgId)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, c := range all {
		if !c.Schedule.IsFiscal() {
			continue
		}
		next, err := nextCustomRun(c.Schedule, c.Paused, fiscal, now)
		if err != nil {
			next = nil
		}
		if err := a.db.SetCustomNotificationNextRun(ctx, c.Id, next); err != nil {
			return err
		}
	}
	return nil
}

// ── The scheduler ────────────────────────────────────────────────────────────

// StartCustomNotificationScheduler sends custom notifications when they are
// due. Leader-only. A run's alert key is the reminder and the time it was due,
// and moving it on is conditional on that time, so a second runner would post
// the same alert (which the hub treats as one) and fail to move it on.
func StartCustomNotificationScheduler(ctx context.Context, a *AppService, log *logger.LogCloser) {
	if a == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(customSchedulerInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			a.runDueCustomNotifications(ctx, log)
		}
	}()
}

func (a *AppService) runDueCustomNotifications(ctx context.Context, log *logger.LogCloser) {
	logf := func(format string, args ...any) {
		if log != nil {
			log.Logf(format, args...)
		}
	}
	now := time.Now()
	due, err := a.db.DueCustomNotifications(ctx, now, customSchedulerBatch)
	if err != nil {
		logf("custom notifications: %s", err)
		return
	}
	fiscalByOrg := map[int64]*structs.FiscalYearEnd{}
	for _, item := range due {
		fiscal, seen := fiscalByOrg[item.OrganizationId]
		if !seen {
			if org, err := a.db.GetOrganizationById(ctx, item.OrganizationId); err == nil && org != nil {
				fiscal = org.FiscalYearEnd
			}
			fiscalByOrg[item.OrganizationId] = fiscal
		}
		ran := *item.NextRunAt

		if err := a.postCustomNotification(ctx, item, fiscal); err != nil {
			// Not moved on, so the next tick tries again. The alert key is
			// the run's, so a post that half worked is not sent twice.
			logf("custom notifications: could not send %d (%q): %s", item.Id, item.Label, err)
			continue
		}

		// Next from now rather than from the run, so a backend that was down
		// across several runs sends one, not a burst.
		after := ran
		if now.After(after) {
			after = now
		}
		next, err := nextCustomRun(item.Schedule, false, fiscal, after)
		if err != nil {
			logf("custom notifications: %d (%q) has no next run and stops: %s", item.Id, item.Label, err)
			next = nil
		}
		if _, err := a.db.MarkCustomNotificationRun(ctx, item.Id, ran, next); err != nil {
			logf("custom notifications: %s", err)
		}
	}
}

// postCustomNotification sends one run of a custom notification to its team.
func (a *AppService) postCustomNotification(ctx context.Context, item db.DueCustomNotification, fiscal *structs.FiscalYearEnd) error {
	if a.notifications == nil {
		return errors.New("the notification hub is not running")
	}
	ran := *item.NextRunAt
	loc := structs.ScheduleLocation()

	subtitle := item.TeamName
	fields := []structs.NotificationField{
		{Label: "Team", Value: item.TeamName},
		{Label: "Schedule", Value: item.Schedule.Summary()},
	}
	// For a fiscal schedule, the period this run is for.
	if item.Schedule.IsFiscal() && fiscal != nil {
		if occurrence, err := item.Schedule.Next(ran.Add(-time.Second), fiscal); err == nil && !occurrence.PeriodEnd.IsZero() {
			period := fiscal.FiscalPeriodName(item.Schedule.Frequency, occurrence.PeriodEnd)
			fields = append(fields, structs.NotificationField{
				Label: "For", Value: period + ", ending " + occurrence.PeriodEnd.Format("Jan 2, 2006"),
			})
			subtitle += " · " + period
		}
	} else {
		subtitle += " · " + ran.In(loc).Format("Mon Jan 2")
	}

	body := item.Description
	if body == "" {
		body = "A reminder " + item.TeamName + " set for itself on My Team."
	}
	payload := map[string]string{"custom_notification_id": strconv.FormatInt(item.Id, 10)}
	if base := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/"); base != "" {
		payload["url"] = base + "/my-team"
	}
	return a.notifications.Post(ctx, Alert{
		Topic:    item.Topic,
		Key:      "custom:" + strconv.FormatInt(item.Id, 10) + ":" + ran.UTC().Format(time.RFC3339),
		Kind:     structs.InternalKindNotice,
		Title:    item.Label,
		Subtitle: subtitle,
		Body:     body,
		Fields:   fields,
		Payload:  payload,
		ChatLine: item.Label + "\n" + subtitle,
	})
}

// ── Fiscal year end ──────────────────────────────────────────────────────────

// SetMyOrganizationFiscalYearEnd sets, or clears, the organization's fiscal
// year end. Its admins. The house organization's can be changed but not
// cleared, because its teams' fiscal schedules count from it.
func (a *AppService) SetMyOrganizationFiscalYearEnd(w http.ResponseWriter, r *http.Request) {
	org, _, actor, ok := a.requireOrgRole(w, r, structs.OrgRoleAdmin)
	if !ok {
		return
	}
	var req structs.FiscalYearEndRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "a month and a day are required", http.StatusBadRequest)
		return
	}
	var end *structs.FiscalYearEnd
	if req.Month != nil || req.Day != nil {
		if req.Month == nil || req.Day == nil {
			http.Error(w, "a month and a day are required", http.StatusBadRequest)
			return
		}
		end = &structs.FiscalYearEnd{Month: *req.Month, Day: *req.Day}
		if err := end.Validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	} else if org.IsHouse {
		http.Error(w, "SFLuv's fiscal year end can be changed but not removed: its teams' reminders count from it", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if err := a.db.SetOrganizationFiscalYearEnd(ctx, org.Id, end); err != nil {
		a.logger.Logf("fiscal year end for user %s: %s", actor, err)
		http.Error(w, "could not save that", http.StatusInternalServerError)
		return
	}
	if err := a.rescheduleFiscalCustomNotifications(ctx, org.Id, end); err != nil {
		a.logger.Logf("fiscal year end: rescheduling org %d's notifications: %s", org.Id, err)
		http.Error(w, "saved, but could not move the teams' reminders to match", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
