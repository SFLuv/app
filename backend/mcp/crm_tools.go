package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/handlers"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// The CRM's MCP endpoint: read-only tools over one person's CRM, as them.
//
// The signed-in person comes from their token (requireBearerFor puts it on
// the request, and the streamable server carries it into each call). Every
// tool reads through handlers.CRMAgent, which sees exactly what the person
// sees, caps every record at view, never reads a live mailbox, rate-limits
// and audits.

const crmInstructions = `Read-only access to one person's SFLUV CRM: their own contacts, organizations and deals, and the ones others have shared with them. Nothing here can change, share, send or delete anything.

Records are "contact", "organization" or "deal". Find them with crm_search, then read one with crm_get_contact, crm_get_organization or crm_get_deal, which include linked records, attached SFLUV items and recent activity. crm_list_activities reads a record's full timeline (notes, meetings and calls, tasks, linked email threads and changes); a meeting has its time, place, agenda and guests with their replies. Deals are prospective and received gifts in the donor pipeline; their amounts are US dollars.`

func newCRMServer(app *handlers.AppService) *server.MCPServer {
	s := server.NewMCPServer("sfluv-crm-readonly", "0.1.0",
		server.WithInstructions(crmInstructions),
		server.WithToolCapabilities(false),
	)
	add := func(tool mcp.Tool, handler func(ctx context.Context, agent *handlers.CRMAgent, req mcp.CallToolRequest) (any, error)) {
		s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			userId := crmUserFrom(ctx)
			if userId == "" {
				return mcp.NewToolResultError("not signed in"), nil
			}
			agent, err := app.CRMAgentFor(ctx, userId, tool.Name)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			data, err := handler(ctx, agent, req)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return mcp.NewToolResultJSON(data)
		})
	}
	readOnly := mcp.WithReadOnlyHintAnnotation(true)

	add(mcp.NewTool("crm_search",
		mcp.WithDescription("Search the person's CRM by name, email, phone or domain. Returns matching contacts, organizations and deals with their fields."),
		readOnly,
		mcp.WithString("query", mcp.Required(), mcp.Description("Text to search for.")),
		mcp.WithString("kinds", mcp.Description("Optional comma-separated kinds: contact, organization, deal. Defaults to all three.")),
		mcp.WithNumber("limit", mcp.Description("Results per kind, at most 25. Defaults to 10.")),
	), func(ctx context.Context, agent *handlers.CRMAgent, req mcp.CallToolRequest) (any, error) {
		kinds := []string{}
		for _, k := range strings.Split(req.GetString("kinds", ""), ",") {
			if k = strings.TrimSpace(k); k != "" {
				kinds = append(kinds, k)
			}
		}
		return agent.Search(ctx, req.GetString("query", ""), kinds, req.GetInt("limit", 10))
	})

	for _, kind := range []string{"contact", "organization", "deal"} {
		kind := kind
		add(mcp.NewTool("crm_get_"+kind,
			mcp.WithDescription("Read one "+kind+": its fields, linked records, attached SFLUV items, and recent activity."),
			readOnly,
			mcp.WithNumber("id", mcp.Required(), mcp.Description("The "+kind+"'s id, from crm_search.")),
		), func(ctx context.Context, agent *handlers.CRMAgent, req mcp.CallToolRequest) (any, error) {
			id := int64(req.GetInt("id", 0))
			if id <= 0 {
				return nil, errors.New("give an id from crm_search")
			}
			return agent.Get(ctx, kind, id)
		})
	}

	add(mcp.NewTool("crm_list_deals",
		mcp.WithDescription("List deals, optionally by stage name, owner, expected gift date or text."),
		readOnly,
		mcp.WithString("query", mcp.Description("Optional text in the deal name.")),
		mcp.WithString("stage", mcp.Description("Optional stage name, as crm_pipeline_summary lists them.")),
		mcp.WithString("owner", mcp.Description("Optional: me (the person's own deals) or others (deals shared with them).")),
		mcp.WithString("closing_before", mcp.Description("Optional date, YYYY-MM-DD.")),
		mcp.WithBoolean("open_only", mcp.Description("Only deals not yet won or lost.")),
		mcp.WithNumber("limit", mcp.Description("At most 100. Defaults to 25.")),
	), func(ctx context.Context, agent *handlers.CRMAgent, req mcp.CallToolRequest) (any, error) {
		return agent.ListDeals(ctx, handlers.DealQuery{
			Query: req.GetString("query", ""), Stage: req.GetString("stage", ""), Owner: req.GetString("owner", ""),
			ClosingBefore: req.GetString("closing_before", ""), Open: req.GetBool("open_only", false), Limit: req.GetInt("limit", 25),
		})
	})

	add(mcp.NewTool("crm_list_activities",
		mcp.WithDescription("Read a record's timeline, newest first: notes, meetings (calls are meetings too, with guests and their replies), tasks, linked email threads (with message text) and changes."),
		readOnly,
		mcp.WithString("kind", mcp.Required(), mcp.Description("contact, organization or deal.")),
		mcp.WithNumber("id", mcp.Required(), mcp.Description("The record's id.")),
		mcp.WithNumber("limit", mcp.Description("At most 50. Defaults to 20.")),
	), func(ctx context.Context, agent *handlers.CRMAgent, req mcp.CallToolRequest) (any, error) {
		return agent.Timeline(ctx, req.GetString("kind", ""), int64(req.GetInt("id", 0)), req.GetInt("limit", 20))
	})

	add(mcp.NewTool("crm_list_my_tasks",
		mcp.WithDescription("List the person's tasks with their due dates and the records they're on."),
		readOnly,
		mcp.WithString("status", mcp.Description("open (default), done or all.")),
		mcp.WithString("due", mcp.Description("Optional: overdue, today, week, later or none.")),
	), func(ctx context.Context, agent *handlers.CRMAgent, req mcp.CallToolRequest) (any, error) {
		return agent.Tasks(ctx, req.GetString("status", "open"), req.GetString("due", ""))
	})

	add(mcp.NewTool("crm_pipeline_summary",
		mcp.WithDescription("Deal counts and value by stage for one pipeline, from the deals the person can see. Also lists the pipeline names."),
		readOnly,
		mcp.WithString("pipeline", mcp.Description("Optional pipeline name. Defaults to the first.")),
	), func(ctx context.Context, agent *handlers.CRMAgent, req mcp.CallToolRequest) (any, error) {
		return agent.Pipeline(ctx, req.GetString("pipeline", ""))
	})

	return s
}

// crmHTTPContext carries the signed-in person from the HTTP request into the
// MCP call's context.
func crmHTTPContext(ctx context.Context, r interface{ Context() context.Context }) context.Context {
	if id := crmUserFrom(r.Context()); id != "" {
		return context.WithValue(ctx, crmUserKey{}, id)
	}
	return ctx
}
