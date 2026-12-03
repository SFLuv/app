package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// group_chat_messages lets an admin read the in-app GROUP chats they are
// themselves a current member of (the main use: scanning the SFLuv Dev chat for
// new dev requirements). It is deliberately narrower than "admin can read any
// chat":
//   - groups only; one-to-one conversations are never readable here
//   - only groups the calling admin belongs to right now (left_at IS NULL), so
//     the tool shows nothing the admin could not already read in the app
//   - deleted messages come back as tombstones with no body
//   - attachments are described by kind and file name only, never their bytes

type callerDIDKey struct{}

func withCallerDID(ctx context.Context, did string) context.Context {
	return context.WithValue(ctx, callerDIDKey{}, did)
}

func callerDID(ctx context.Context) string {
	did, _ := ctx.Value(callerDIDKey{}).(string)
	return did
}

type groupChatSummary struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	MemberCount   int     `json:"member_count"`
	MessageCount  int     `json:"message_count"`
	LastMessageAt *string `json:"last_message_at,omitempty"`
}

type groupChatAttachment struct {
	Kind     string `json:"kind"`
	FileName string `json:"file_name,omitempty"`
}

type groupChatMessage struct {
	ID          int64                 `json:"id"`
	CreatedAt   string                `json:"created_at"`
	SenderID    string                `json:"sender_id"`
	SenderName  string                `json:"sender_name,omitempty"`
	Kind        string                `json:"kind"`
	Body        string                `json:"body,omitempty"`
	Deleted     bool                  `json:"deleted,omitempty"`
	EditedAt    *string               `json:"edited_at,omitempty"`
	ReplyToID   *int64                `json:"reply_to_id,omitempty"`
	Attachments []groupChatAttachment `json:"attachments,omitempty"`
}

func (a *reportCore) registerGroupChatTools(s *server.MCPServer) {
	a.addTool(s, mcp.NewTool("group_chat_messages",
		mcp.WithDescription("Read the in-app group chats YOU (the signed-in admin) are currently a member of, e.g. the SFLuv Dev chat where dev requests are posted. Call with no group to list your groups. Call with group (an id, or part of the title) to get its messages oldest-first. Use since (RFC3339 time) to get only new messages, or after_id to continue from the last message id you saw. One-to-one chats are never readable here; deleted messages have no body; attachments show kind and file name only."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithString("group", mcp.Description("Group id, or a case-insensitive part of its title. Omit to list your groups.")),
		mcp.WithString("since", mcp.Description("Only messages created at or after this RFC3339 time.")),
		mcp.WithNumber("after_id", mcp.Description("Only messages with an id greater than this.")),
		mcp.WithNumber("count", mcp.Description("Messages to return, newest window if more match, capped at 500. Defaults to 100.")),
	), a.groupChatMessages)
}

func (a *reportCore) groupChatMessages(ctx context.Context, request mcp.CallToolRequest) (any, error) {
	caller := callerDID(ctx)
	if caller == "" {
		return nil, errors.New("could not tell which admin is calling")
	}
	group := strings.TrimSpace(request.GetString("group", ""))
	var since *time.Time
	if raw := strings.TrimSpace(request.GetString("since", "")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, errors.New("since must be an RFC3339 time, e.g. 2026-12-01T00:00:00Z")
		}
		since = &t
	}
	afterID := int64(max(0, request.GetInt("after_id", 0)))
	limit := request.GetInt("count", 100)
	limit = safeLimit(limit)

	groups := []groupChatSummary{}
	messages := []groupChatMessage{}
	var chosen *groupChatSummary
	err := withReadOnlyTx(ctx, a.appDB, func(tx pgx.Tx) error {
		// Membership is the gate for everything below: only groups the caller
		// is in right now, matched by exact id or by title.
		rows, err := tx.Query(ctx, `
			SELECT
				c.id,
				c.title,
				(SELECT COUNT(*)::int FROM conversation_members o
					WHERE o.conversation_id = c.id AND o.left_at IS NULL),
				(SELECT COUNT(*)::int FROM messages x WHERE x.conversation_id = c.id),
				c.last_message_at
			FROM conversations c
			JOIN conversation_members m
				ON m.conversation_id = c.id AND m.user_id = $1 AND m.left_at IS NULL
			WHERE c.kind = 'group' AND c.deleted_at IS NULL
				AND ($2 = '' OR c.id::text = $2 OR c.title ILIKE '%' || $2 || '%')
			ORDER BY c.last_message_at DESC;
		`, caller, group)
		if err != nil {
			return err
		}
		for rows.Next() {
			var g groupChatSummary
			var last time.Time
			if err := rows.Scan(&g.ID, &g.Title, &g.MemberCount, &g.MessageCount, &last); err != nil {
				rows.Close()
				return err
			}
			g.LastMessageAt = optionalTime(&last)
			groups = append(groups, g)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if group == "" || len(groups) != 1 {
			return nil
		}
		chosen = &groups[0]

		// Newest `limit` matching messages, returned oldest-first.
		rows, err = tx.Query(ctx, `
			SELECT * FROM (
				SELECT
					x.id, x.created_at, x.sender_id,
					COALESCE(NULLIF(u.contact_name, ''), ''),
					x.kind,
					CASE WHEN x.deleted_at IS NULL THEN x.body ELSE '' END,
					x.deleted_at IS NOT NULL,
					x.edited_at, x.reply_to_id
				FROM messages x
				LEFT JOIN users u ON u.id = x.sender_id
				WHERE x.conversation_id = $1
					AND ($2::timestamptz IS NULL OR x.created_at >= $2)
					AND x.id > $3
				ORDER BY x.id DESC
				LIMIT $4
			) newest ORDER BY id ASC;
		`, chosen.ID, since, afterID, limit)
		if err != nil {
			return err
		}
		index := map[int64]int{}
		for rows.Next() {
			var m groupChatMessage
			var created time.Time
			var edited *time.Time
			if err := rows.Scan(&m.ID, &created, &m.SenderID, &m.SenderName, &m.Kind,
				&m.Body, &m.Deleted, &edited, &m.ReplyToID); err != nil {
				rows.Close()
				return err
			}
			m.CreatedAt = created.UTC().Format(time.RFC3339)
			m.EditedAt = optionalTime(edited)
			index[m.ID] = len(messages)
			messages = append(messages, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(messages) == 0 {
			return nil
		}

		ids := make([]int64, 0, len(messages))
		for _, m := range messages {
			if !m.Deleted {
				ids = append(ids, m.ID)
			}
		}
		rows, err = tx.Query(ctx, `
			SELECT message_id, kind, file_name
			FROM message_attachments
			WHERE message_id = ANY($1)
			ORDER BY message_id, position;
		`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var att groupChatAttachment
			if err := rows.Scan(&id, &att.Kind, &att.FileName); err != nil {
				return err
			}
			if i, ok := index[id]; ok {
				messages[i].Attachments = append(messages[i].Attachments, att)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}

	out := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
	}
	switch {
	case group == "":
		out["groups"] = groups
		out["note"] = "Group chats you are currently a member of. Pass one's id or title as group to read it."
	case chosen == nil && len(groups) == 0:
		return nil, errors.New("no group you are a member of matches " + group)
	case chosen == nil:
		out["groups"] = groups
		out["note"] = "More than one of your groups matches; pass the exact id."
	default:
		out["group"] = chosen
		out["messages"] = messages
		out["note"] = "Oldest first. To fetch only newer messages next time, pass after_id = the last id here. If exactly count messages came back, older matching messages may exist: narrow with since."
	}
	return out, nil
}
