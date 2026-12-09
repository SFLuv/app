package mcp

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// group_chat_messages lets an admin read in-app chats. Two things make a chat
// readable, and either is enough:
//   - it is listed in the MCP_READABLE_GROUP_CHAT_IDS environment variable (a
//     comma-separated list of conversation ids, e.g. "42" for the SFLuv Dev
//     chat) and is a group chat. Listed one-to-one chats stay unreadable through
//     the list. This is server config, not who is calling.
//   - the admin signed in to the MCP is a current member of it, group or
//     one-to-one: what they can read in the app, they can read here. Someone
//     who left a group no longer can, as in the app.
//
// The tool's inputs and outputs are what they were when only the list
// existed. A title is matched against the listed chats first, exactly as
// before, and only then against the admin's own chats, so a call that found a
// listed chat still finds the same one.
//
// Deleted messages come back as tombstones with no body; attachments are
// described by id, position, kind and file name only, never their bytes.
// chat_attachment (chat_attachment.go) returns an image's pixels, under the
// same rule: readableChatSQL below is the one copy of it both tools use.

const readableGroupChatsEnv = "MCP_READABLE_GROUP_CHAT_IDS"

// readableGroupChatIDs parses the allowlist. Anything that is not a positive
// integer is skipped rather than failing startup, and reported back in the
// tool's output so a typo is visible.
func readableGroupChatIDs() (ids []int64, invalid []string) {
	for _, part := range strings.Split(os.Getenv(readableGroupChatsEnv), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			invalid = append(invalid, part)
			continue
		}
		ids = append(ids, id)
	}
	return ids, invalid
}

// chatAccess is what decides which chats a call may read: the allowlist and
// the signed-in admin. It fails when neither can make any chat readable.
func chatAccess(ctx context.Context) (allowed []int64, invalid []string, caller string, err error) {
	allowed, invalid = readableGroupChatIDs()
	if allowed == nil {
		allowed = []int64{}
	}
	caller = adminUserFrom(ctx)
	if len(allowed) == 0 && caller == "" {
		return nil, invalid, "", errors.New("no group chats are readable: set " + readableGroupChatsEnv + " to a comma-separated list of conversation ids")
	}
	return allowed, invalid, caller, nil
}

// readableChatSQL is the access rule as a WHERE condition on conversations
// aliased c: a live chat that is a listed group, or that the caller is a
// current member of. allowedParam binds a bigint[] of listed ids and
// callerParam the caller's user id (empty when unknown, which matches no
// membership). Every MCP query that reads a chat's contents goes through it.
func readableChatSQL(allowedParam, callerParam string) string {
	return `c.deleted_at IS NULL
					AND (
						(c.id = ANY(` + allowedParam + `) AND c.kind = 'group')
						OR (` + callerParam + ` <> '' AND EXISTS (
							SELECT 1 FROM conversation_members m
							WHERE m.conversation_id = c.id AND m.user_id = ` + callerParam + ` AND m.left_at IS NULL
						))
					)`
}

type groupChatSummary struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	MemberCount   int     `json:"member_count"`
	MessageCount  int     `json:"message_count"`
	LastMessageAt *string `json:"last_message_at,omitempty"`
}

type groupChatAttachment struct {
	ID          int64  `json:"id"`
	Position    int    `json:"position"`
	Kind        string `json:"kind"`
	FileName    string `json:"file_name,omitempty"`
	ContentType string `json:"content_type,omitempty"`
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
		mcp.WithDescription("Read in-app chats: the group chats this server is configured to expose (MCP_READABLE_GROUP_CHAT_IDS), e.g. the SFLuv Dev chat where dev requests are posted, and every chat, group or one-to-one, that you (the admin signed in here) are a member of in the app. Call with no group to list the readable chats. Call with group (an id, or part of the title; a one-to-one chat's title is \"Chat with\" and the other person's name) to get its messages oldest-first. Use since (RFC3339 time) to get only new messages, or after_id to continue from the last message id you saw. Deleted messages have no body; attachments show id, position, kind, file name and content type. To see an image attachment, call chat_attachment with the message id (and the attachment id to pick one)."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithString("group", mcp.Description("Group id, or a case-insensitive part of its title. Omit to list the readable groups.")),
		mcp.WithString("since", mcp.Description("Only messages created at or after this RFC3339 time.")),
		mcp.WithNumber("after_id", mcp.Description("Only messages with an id greater than this.")),
		mcp.WithNumber("count", mcp.Description("Messages to return, newest window if more match, capped at 500. Defaults to 100.")),
	), a.groupChatMessages)
}

func (a *reportCore) groupChatMessages(ctx context.Context, request mcp.CallToolRequest) (any, error) {
	allowed, invalid, caller, err := chatAccess(ctx)
	if err != nil {
		return nil, err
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
	err = withReadOnlyTx(ctx, a.appDB, func(tx pgx.Tx) error {
		// The gate for everything below: a listed id that is a live group chat,
		// or a live chat the caller is a current member of. A one-to-one chat
		// has no title of its own; it is named for the other person in it.
		// Groups keep their own title.
		rows, err := tx.Query(ctx, `
			WITH readable AS (
				SELECT
					c.id,
					c.last_message_at,
					c.id = ANY($1) AND c.kind = 'group' AS listed,
					CASE WHEN c.kind = 'direct' THEN COALESCE((
						SELECT 'Chat with ' || string_agg(COALESCE(NULLIF(u.contact_name, ''), o.user_id), ', ' ORDER BY o.user_id)
						FROM conversation_members o
						LEFT JOIN users u ON u.id = o.user_id
						WHERE o.conversation_id = c.id AND o.user_id <> $3 AND o.left_at IS NULL
					), 'Chat') ELSE c.title END AS title
				FROM conversations c
				WHERE `+readableChatSQL("$1", "$3")+`
			)
			SELECT
				r.id,
				r.title,
				(SELECT COUNT(*)::int FROM conversation_members o
					WHERE o.conversation_id = r.id AND o.left_at IS NULL),
				(SELECT COUNT(*)::int FROM messages x WHERE x.conversation_id = r.id),
				r.last_message_at,
				r.listed
			FROM readable r
			WHERE ($2 = '' OR r.id::text = $2 OR r.title ILIKE '%' || $2 || '%')
			ORDER BY r.last_message_at DESC;
		`, allowed, group, caller)
		if err != nil {
			return err
		}
		all := []groupChatSummary{}
		listedMatches := []groupChatSummary{}
		ownMatches := []groupChatSummary{}
		for rows.Next() {
			var g groupChatSummary
			var last time.Time
			var listed bool
			if err := rows.Scan(&g.ID, &g.Title, &g.MemberCount, &g.MessageCount, &last, &listed); err != nil {
				rows.Close()
				return err
			}
			g.LastMessageAt = optionalTime(&last)
			all = append(all, g)
			if listed {
				listedMatches = append(listedMatches, g)
			} else {
				ownMatches = append(ownMatches, g)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		switch {
		case group == "":
			// Listing: every readable chat, newest first.
			groups = all
		case len(listedMatches) > 0:
			// The listed chats decide first, as they always have.
			groups = listedMatches
		default:
			groups = ownMatches
			// An exact id among several title matches is the one meant.
			for _, g := range ownMatches {
				if strconv.FormatInt(g.ID, 10) == group {
					groups = []groupChatSummary{g}
					break
				}
			}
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
			SELECT message_id, id, position, kind, file_name, content_type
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
			if err := rows.Scan(&id, &att.ID, &att.Position, &att.Kind, &att.FileName, &att.ContentType); err != nil {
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
	if len(invalid) > 0 {
		out["ignored_config_entries"] = invalid
	}
	switch {
	case group == "":
		out["groups"] = groups
		out["note"] = "The group chats this server is configured to expose, and the chats you're a member of. Pass one's id or title as group to read it."
	case chosen == nil && len(groups) == 0:
		return nil, errors.New("no readable group chat matches " + group)
	case chosen == nil:
		out["groups"] = groups
		out["note"] = "More than one readable group matches; pass the exact id."
	default:
		out["group"] = chosen
		out["messages"] = messages
		out["note"] = "Oldest first. To fetch only newer messages next time, pass after_id = the last id here. If exactly count messages came back, older matching messages may exist: narrow with since."
	}
	return out, nil
}
