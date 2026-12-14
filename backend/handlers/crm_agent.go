package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
)

// The CRM as an AI agent reads it, for the MCP endpoint.
//
// An agent acts as the person who connected it, sees exactly what they see
// and nothing more, and can't change anything: its level on every record is
// capped at view, it never reads the live mailbox (only threads linked to
// records), and it can't warp. Every call is rate-limited and recorded in
// crm_audit.

// ErrCRMAgentDenied means the person can't connect an agent to the CRM.
var ErrCRMAgentDenied = errors.New("connecting an AI agent to the CRM needs the CRM agents permission")

// ErrCRMAgentRateLimited means the agent is calling too fast.
var ErrCRMAgentRateLimited = errors.New("too many CRM requests from this agent; wait a minute and try again")

// CRMAgent is one person's CRM, as their agent sees it.
type CRMAgent struct {
	a      *AppService
	access *CRMAccess
	v      db.CRMViewer
}

var crmAgentCalls = struct {
	sync.Mutex
	window map[string]time.Time
	count  map[string]int
}{window: map[string]time.Time{}, count: map[string]int{}}

// crmAgentAllow is a per-person budget of 120 calls a minute.
func crmAgentAllow(userId string) bool {
	crmAgentCalls.Lock()
	defer crmAgentCalls.Unlock()
	now := time.Now()
	if now.Sub(crmAgentCalls.window[userId]) > time.Minute {
		crmAgentCalls.window[userId] = now
		crmAgentCalls.count[userId] = 0
	}
	crmAgentCalls.count[userId]++
	return crmAgentCalls.count[userId] <= 120
}

// CRMAgentAllowed reports whether someone may connect an agent, re-checked on
// every token and every call so losing the permission stops the agent at once.
func (a *AppService) CRMAgentAllowed(ctx context.Context, userId string) bool {
	access, err := a.ResolveCRMAccess(ctx, userId)
	return err == nil && access.Permissions.View && access.Permissions.Agents
}

// CRMAgentFor opens the agent's view for one person and one tool call.
func (a *AppService) CRMAgentFor(ctx context.Context, userId, tool string) (*CRMAgent, error) {
	access, err := a.ResolveCRMAccess(ctx, userId)
	if err != nil {
		return nil, err
	}
	if !access.Permissions.View || !access.Permissions.Agents {
		return nil, ErrCRMAgentDenied
	}
	if !crmAgentAllow(userId) {
		return nil, ErrCRMAgentRateLimited
	}
	access.Via = "agent"
	v := access.Viewer()
	v.Via = "agent"
	v.MaxLevel = structs.CRMLevelView
	_ = a.db.InsertCRMAudit(ctx, db.CRMAuditEntry{
		OrganizationId: access.OrganizationId, ActorId: userId, Via: "agent",
		Action: "agent.read", SubjectKind: "tool", SubjectId: tool,
	})
	return &CRMAgent{a: a, access: access, v: v}, nil
}

func agentKind(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "contact", "contacts":
		return structs.CRMKindContact, nil
	case "organization", "organizations", "company", "companies", "org":
		return structs.CRMKindCompany, nil
	case "deal", "deals":
		return structs.CRMKindDeal, nil
	}
	return "", fmt.Errorf("kind is contact, organization or deal")
}

// AgentKind parses a kind name the way agents write it.
func AgentKind(kind string) (string, error) { return agentKind(kind) }

func agentErr(err error) error {
	switch {
	case errors.Is(err, db.ErrCRMNotFound):
		return fmt.Errorf("not found, or not shared with you")
	case errors.Is(err, db.ErrCRMForbidden):
		return fmt.Errorf("you don't have access to that")
	}
	var invalid *db.CRMValidationError
	if errors.As(err, &invalid) {
		return fmt.Errorf("%s", invalid.Error())
	}
	return err
}

// agentRecord trims a record to what an agent needs: fields by label, not
// internal columns.
func (g *CRMAgent) agentRecord(ctx context.Context, kind string, rec structs.CRMRecord) map[string]any {
	fields, _ := g.a.db.CRMFields(ctx, g.v.OrgId, kind)
	out := map[string]any{
		"kind":       kindName(kind),
		"id":         rec["id"],
		"title":      rec["title"],
		"updated_at": rec["updated_at"],
		"created_at": rec["created_at"],
	}
	if owner, ok := rec["owner"].(structs.CRMPerson); ok {
		out["owner"] = owner.Name
	}
	values := map[string]any{}
	props, _ := rec["props"].(map[string]any)
	for _, f := range fields {
		if f.Type == structs.CRMFieldOwner || f.Type == structs.CRMFieldDateTime {
			continue
		}
		var v any
		if f.Custom {
			v = props[strings.TrimPrefix(f.Key, "props.")]
		} else {
			v = rec[f.Key]
		}
		if isEmptyAgentValue(v) {
			continue
		}
		switch f.Type {
		case structs.CRMFieldMoney:
			if n, ok := v.(float64); ok {
				v = fmt.Sprintf("%.2f %v", n/100, rec["currency"])
			}
		case structs.CRMFieldStage:
			v = rec["stage_name"]
		case structs.CRMFieldPipeline:
			v = rec["pipeline_name"]
		case structs.CRMFieldSelect:
			for _, o := range f.Options {
				if o.Value == v {
					v = o.Label
				}
			}
		}
		values[f.Label] = v
	}
	out["fields"] = values
	if c, ok := rec["company"].(map[string]any); ok {
		out["organization"] = c["title"]
	}
	return out
}

func isEmptyAgentValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	}
	return false
}

func kindName(kind string) string {
	if kind == structs.CRMKindCompany {
		return "organization"
	}
	return kind
}

// Search finds records by text.
func (g *CRMAgent) Search(ctx context.Context, q string, kinds []string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	if len(kinds) == 0 {
		kinds = structs.CRMKinds
	}
	out := []map[string]any{}
	for _, k := range kinds {
		kind, err := agentKind(k)
		if err != nil {
			return nil, err
		}
		items, _, err := g.a.db.CRMListRecords(ctx, g.v, kind, db.CRMListQuery{Search: q, PageSize: limit})
		if err != nil {
			return nil, agentErr(err)
		}
		for _, it := range items {
			out = append(out, g.agentRecord(ctx, kind, it))
		}
	}
	return out, nil
}

// Get reads one record with its links, SFLUV items and recent timeline.
func (g *CRMAgent) Get(ctx context.Context, kind string, id int64) (map[string]any, error) {
	kind, err := agentKind(kind)
	if err != nil {
		return nil, err
	}
	rec, err := g.a.db.CRMGetRecord(ctx, g.v, kind, id)
	if err != nil {
		return nil, agentErr(err)
	}
	out := g.agentRecord(ctx, kind, rec)
	linked := map[string]any{}
	for _, other := range structs.CRMKinds {
		if other == kind {
			continue
		}
		items, hidden, err := g.a.db.CRMLinked(ctx, g.v, kind, id, other)
		if err != nil {
			return nil, agentErr(err)
		}
		refs := []map[string]any{}
		for _, it := range items {
			refs = append(refs, map[string]any{"kind": kindName(other), "id": it["id"], "title": it["title"]})
		}
		entry := map[string]any{"records": refs}
		if hidden > 0 {
			entry["not_shared_with_you"] = hidden
		}
		linked[kindName(other)+"s"] = entry
	}
	out["linked"] = linked
	if links, err := g.a.db.CRMItemLinks(ctx, kind, id); err == nil && len(links) > 0 {
		items := []map[string]string{}
		for _, l := range links {
			items = append(items, map[string]string{"type": l.Type, "label": l.Label})
		}
		out["sfluv_items"] = items
	}
	timeline, err := g.Timeline(ctx, kind, id, 15)
	if err == nil {
		out["recent_activity"] = timeline
	}
	return out, nil
}

// Timeline is a record's notes, meetings (calls included), tasks, linked
// email and changes, newest first.
func (g *CRMAgent) Timeline(ctx context.Context, kind string, id int64, limit int) ([]map[string]any, error) {
	kind, err := agentKind(kind)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	items, err := g.a.db.CRMTimeline(ctx, g.v, kind, id, nil, limit, g.a.crmTimelineMail(g.v, kind, id))
	if err != nil {
		return nil, agentErr(err)
	}
	out := []map[string]any{}
	for _, it := range items {
		entry := map[string]any{"type": it.Type, "at": it.At}
		switch {
		case it.Activity != nil:
			act := it.Activity
			entry["kind"] = act.Kind
			if act.Title != "" {
				entry["title"] = act.Title
			}
			if act.Body != "" {
				entry["body"] = crmPlainMentions(act.Body)
			}
			if act.Author != nil {
				entry["by"] = act.Author.Name
			}
			if act.Kind == "task" {
				entry["done"] = act.DoneAt != nil
				if act.DueAt != nil {
					entry["due"] = act.DueAt
				}
				if act.Assignee != nil {
					entry["assignee"] = act.Assignee.Name
				}
			}
			if act.Kind == "meeting" {
				entry["starts"] = act.OccurredAt
				if act.EndsAt != nil {
					entry["ends"] = act.EndsAt
				}
				if act.Location != "" {
					entry["location"] = act.Location
				}
				if act.Agenda != "" {
					entry["agenda"] = act.Agenda
				}
				if len(act.Attendees) > 0 {
					guests := []map[string]any{}
					for _, at := range act.Attendees {
						guest := map[string]any{"email": at.Email}
						if at.Name != "" {
							guest["name"] = at.Name
						}
						if at.Response != "" {
							guest["response"] = at.Response
						}
						guests = append(guests, guest)
					}
					entry["guests"] = guests
				}
				// What a call logged before calls became meetings.
				if act.Direction != "" {
					entry["direction"] = act.Direction
				}
				if act.Outcome != "" {
					entry["outcome"] = act.Outcome
				}
			}
		case it.Event != nil:
			entry["event"] = it.Event.Kind
			entry["detail"] = it.Event.Detail
			if it.Event.Actor != nil {
				entry["by"] = it.Event.Actor.Name
			}
		case it.Mail != nil:
			if t, ok := it.Mail.(*db.CRMMailThread); ok {
				entry["subject"] = t.Subject
				messages := []map[string]any{}
				for _, m := range t.Messages {
					body := m.BodyText
					if len(body) > 4000 {
						body = body[:4000] + "…"
					}
					messages = append(messages, map[string]any{"from": m.From, "to": m.To, "sent_at": m.SentAt, "text": body})
				}
				entry["messages"] = messages
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func crmPlainMentions(body string) string {
	var b strings.Builder
	for {
		start := strings.Index(body, "@[")
		if start < 0 {
			b.WriteString(body)
			return b.String()
		}
		end := strings.Index(body[start:], ")")
		mid := strings.Index(body[start:], "](user:")
		if end < 0 || mid < 0 || mid > end {
			b.WriteString(body)
			return b.String()
		}
		b.WriteString(body[:start])
		b.WriteString("@" + body[start+2:start+mid])
		body = body[start+end+1:]
	}
}

// DealQuery narrows ListDeals.
type DealQuery struct {
	Query         string
	Stage         string
	Owner         string
	ClosingBefore string
	Open          bool
	Limit         int
}

// ListDeals lists deals by pipeline stage, owner and close date.
func (g *CRMAgent) ListDeals(ctx context.Context, q DealQuery) (map[string]any, error) {
	query := db.CRMListQuery{Search: q.Query, PageSize: q.Limit, Sort: "close_date"}
	if query.PageSize <= 0 || query.PageSize > 100 {
		query.PageSize = 25
	}
	switch q.Owner {
	case "me", "others":
		query.Owner = q.Owner
	}
	if q.ClosingBefore != "" {
		query.Filters = append(query.Filters, db.CRMFilter{Field: "close_date", Op: "before", Value: q.ClosingBefore})
	}
	if q.Open {
		query.Filters = append(query.Filters, db.CRMFilter{Field: "closed_at", Op: "empty"})
	}
	if q.Stage != "" {
		pipelines, err := g.a.db.CRMListPipelines(ctx, g.v.OrgId)
		if err != nil {
			return nil, err
		}
		for _, p := range pipelines {
			for _, s := range p.Stages {
				if strings.EqualFold(s.Name, q.Stage) {
					query.StageId = s.Id
				}
			}
		}
		if query.StageId == 0 {
			return nil, fmt.Errorf("no stage called %q", q.Stage)
		}
	}
	items, total, err := g.a.db.CRMListRecords(ctx, g.v, structs.CRMKindDeal, query)
	if err != nil {
		return nil, agentErr(err)
	}
	deals := []map[string]any{}
	for _, it := range items {
		deals = append(deals, g.agentRecord(ctx, structs.CRMKindDeal, it))
	}
	return map[string]any{"deals": deals, "total": total}, nil
}

// Tasks lists the person's tasks.
func (g *CRMAgent) Tasks(ctx context.Context, status, due string) ([]map[string]any, error) {
	tasks, err := g.a.db.CRMListTasks(ctx, g.v, db.CRMTaskQuery{Scope: "mine", Status: status, Due: due, Limit: 100})
	if err != nil {
		return nil, agentErr(err)
	}
	out := []map[string]any{}
	for _, t := range tasks {
		entry := map[string]any{"id": t.Id, "title": t.Title, "done": t.DoneAt != nil, "priority": t.Priority}
		if t.DueAt != nil {
			entry["due"] = t.DueAt
		}
		if t.Body != "" {
			entry["notes"] = crmPlainMentions(t.Body)
		}
		records := []map[string]any{}
		for _, r := range t.Records {
			records = append(records, map[string]any{"kind": kindName(r.Kind), "id": r.Id, "title": r.Title})
		}
		entry["records"] = records
		out = append(out, entry)
	}
	return out, nil
}

// Pipeline is deal counts and value by stage.
func (g *CRMAgent) Pipeline(ctx context.Context, name string) (map[string]any, error) {
	pipelines, err := g.a.db.CRMListPipelines(ctx, g.v.OrgId)
	if err != nil {
		return nil, err
	}
	var id int64
	for _, p := range pipelines {
		if name == "" || strings.EqualFold(p.Name, name) {
			id = p.Id
			break
		}
	}
	if id == 0 {
		return nil, fmt.Errorf("no pipeline called %q", name)
	}
	d, err := g.a.db.CRMBuildDashboard(ctx, g.v, id)
	if err != nil {
		return nil, agentErr(err)
	}
	stages := []map[string]any{}
	for _, s := range d.Stages {
		amounts := map[string]string{}
		for currency, cents := range s.Amounts {
			amounts[currency] = fmt.Sprintf("%.2f", float64(cents)/100)
		}
		stages = append(stages, map[string]any{"stage": s.Name, "outcome": s.Outcome, "probability": s.Probability, "deals": s.Count, "value": amounts})
	}
	names := []string{}
	for _, p := range pipelines {
		names = append(names, p.Name)
	}
	return map[string]any{
		"pipeline": d.PipelineName, "pipelines": names, "stages": stages,
		"note": "Won and lost stages count deals closed in the last 90 days.",
	}, nil
}
