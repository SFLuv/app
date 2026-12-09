package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// chat_attachment shows the model a chat image, so a bug report posted as a
// screenshot can be read. It reads exactly what group_chat_messages reads: a
// message in a chat that readableChatSQL allows (a listed group, or a chat the
// signed-in admin is a current member of), never a deleted message and never a
// DM the admin is not in. A message it may not read and a message that does
// not exist give the same answer, so the tool can't be used to probe for one.
//
// Images are decoded and re-encoded as a downscaled JPEG before they leave:
// phone screenshots are 2-3 MB, and a model sees no more detail than about
// 1568 px on the long side anyway. Re-encoding also means what goes out is
// always a plain, well-formed JPEG, whatever was stored. Files (PDFs,
// documents, HEIC photos, which the app stores as files) are described, never
// sent.

const (
	chatImageDefaultSide = 1568
	chatImageMinSide     = 256
	chatImageJPEGQuality = 82
	// Images per call. A message holds up to 10; each image is a few hundred
	// KB of base64 in the caller's context, so the rest are listed for a
	// follow-up call by attachment_id.
	chatImageMaxPerCall = 4
	// A decoded image costs 4 bytes a pixel. 40 MP is beyond any phone camera
	// and keeps one decode under ~160 MB.
	chatImageMaxPixels = 40_000_000
)

func (a *reportCore) registerChatAttachmentTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("chat_attachment",
		mcp.WithDescription(fmt.Sprintf("See the image attachments of one chat message, e.g. a screenshot in a bug report in the SFLuv Dev chat. Readable exactly where group_chat_messages is (the configured group chats and chats you are a member of; never other people's DMs). Pass message_id from group_chat_messages; pass attachment_id (or position) to pick one attachment, or neither to get all of the message's images, up to %d per call. Images come back downscaled to JPEG. Files (PDFs, documents, HEIC photos) are described but their contents are not returned.", chatImageMaxPerCall)),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithNumber("message_id", mcp.Required(), mcp.Description("The message id, from group_chat_messages.")),
		mcp.WithNumber("attachment_id", mcp.Description("One attachment's id, from the message's attachments in group_chat_messages.")),
		mcp.WithNumber("position", mcp.Description("One attachment's position (0-based) in the message, instead of attachment_id.")),
		mcp.WithNumber("max_side", mcp.Description(fmt.Sprintf("Longest side of returned images in pixels, %d to %d. Defaults to %d; smaller is cheaper.", chatImageMinSide, chatImageDefaultSide, chatImageDefaultSide))),
	), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ctx, cancel := context.WithTimeout(ctx, queryTimeout)
		defer cancel()
		result, err := a.chatAttachment(ctx, request)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return result, nil
	})
}

type chatAttachmentRow struct {
	ID          int64  `json:"id"`
	Position    int    `json:"position"`
	Kind        string `json:"kind"`
	FileName    string `json:"file_name,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   *int   `json:"size_bytes,omitempty"`
	Width       *int   `json:"width,omitempty"`
	Height      *int   `json:"height,omitempty"`
	// What this call did with it.
	Returned       bool   `json:"image_returned"`
	ReturnedWidth  int    `json:"returned_width,omitempty"`
	ReturnedHeight int    `json:"returned_height,omitempty"`
	Note           string `json:"note,omitempty"`

	data []byte
}

func (a *reportCore) chatAttachment(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	allowed, _, caller, err := chatAccess(ctx)
	if err != nil {
		return nil, err
	}
	messageID := int64(request.GetInt("message_id", 0))
	if messageID <= 0 {
		return nil, errors.New("message_id is required: the id of a message from group_chat_messages")
	}
	attachmentID := int64(max(0, request.GetInt("attachment_id", 0)))
	position := request.GetInt("position", -1)
	maxSide := request.GetInt("max_side", chatImageDefaultSide)
	maxSide = min(max(maxSide, chatImageMinSide), chatImageDefaultSide)

	var conversationID int64
	var createdAt time.Time
	var senderID, senderName string
	rows := []chatAttachmentRow{}
	err = withReadOnlyTx(ctx, a.appDB, func(tx pgx.Tx) error {
		// The message, only if its chat passes the same gate as
		// group_chat_messages and it has not been deleted.
		err := tx.QueryRow(ctx, `
			SELECT x.conversation_id, x.created_at, x.sender_id, COALESCE(NULLIF(u.contact_name, ''), '')
			FROM messages x
			JOIN conversations c ON c.id = x.conversation_id
			LEFT JOIN users u ON u.id = x.sender_id
			WHERE x.id = $3 AND x.deleted_at IS NULL
				AND `+readableChatSQL("$1", "$2")+`;
		`, allowed, caller, messageID).Scan(&conversationID, &createdAt, &senderID, &senderName)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("no readable message %d: it doesn't exist, was deleted, or is in a chat you can't read here", messageID)
		}
		if err != nil {
			return err
		}

		// Bytes only for images: a file's contents never leave.
		q, err := tx.Query(ctx, `
			SELECT id, position, kind, content_type, file_name, size_bytes, image_width, image_height,
				CASE WHEN kind = 'image' THEN file_data END
			FROM message_attachments
			WHERE message_id = $1
				AND ($2 = 0 OR id = $2)
				AND ($3 < 0 OR position = $3)
			ORDER BY position;
		`, messageID, attachmentID, position)
		if err != nil {
			return err
		}
		defer q.Close()
		for q.Next() {
			var r chatAttachmentRow
			if err := q.Scan(&r.ID, &r.Position, &r.Kind, &r.ContentType, &r.FileName,
				&r.SizeBytes, &r.Width, &r.Height, &r.data); err != nil {
				return err
			}
			rows = append(rows, r)
		}
		return q.Err()
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		if attachmentID > 0 || position >= 0 {
			return nil, fmt.Errorf("message %d has no attachment matching that attachment_id/position", messageID)
		}
		return nil, fmt.Errorf("message %d has no attachments", messageID)
	}

	images := []mcp.Content{}
	var notSent []int64
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Kind == "image" && len(images) >= chatImageMaxPerCall:
			notSent = append(notSent, r.ID)
			r.Note = "not returned in this call: ask for it by attachment_id"
		case r.Kind == "image":
			jpg, w, h, err := downscaleToJPEG(r.data, maxSide)
			if err != nil {
				r.Note = "could not decode this image: " + err.Error()
				break
			}
			r.Returned, r.ReturnedWidth, r.ReturnedHeight = true, w, h
			images = append(images, mcp.NewImageContent(base64.StdEncoding.EncodeToString(jpg), "image/jpeg"))
		case r.Kind == "file" && isHEIC(r.ContentType, r.FileName):
			r.Note = "HEIC photo, sent as a file. HEIC isn't supported here (no decoder on the server), so the image can't be shown; ask the sender to resend it as a screenshot or JPEG."
		case r.Kind == "file":
			r.Note = "a file; its contents are not returned"
		default:
			r.Note = "a " + r.Kind + " card, not an image"
		}
		r.data = nil
	}

	summary := map[string]any{
		"generated_at":    time.Now().UTC().Format(time.RFC3339),
		"message_id":      messageID,
		"conversation_id": conversationID,
		"created_at":      createdAt.UTC().Format(time.RFC3339),
		"sender_id":       senderID,
		"attachments":     rows,
		"note":            "Images follow in attachment order, as JPEG, longest side at most max_side. width/height are the stored original's.",
	}
	if senderName != "" {
		summary["sender_name"] = senderName
	}
	if len(notSent) > 0 {
		summary["more_images"] = notSent
	}
	text, err := json.Marshal(summary)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{
		Content: append([]mcp.Content{mcp.NewTextContent(string(text))}, images...),
	}, nil
}

func isHEIC(contentType, fileName string) bool {
	contentType = strings.ToLower(contentType)
	name := strings.ToLower(fileName)
	return strings.Contains(contentType, "heic") || strings.Contains(contentType, "heif") ||
		strings.HasSuffix(name, ".heic") || strings.HasSuffix(name, ".heif")
}

// downscaleToJPEG decodes a PNG, JPEG, WebP or GIF and returns it as a JPEG
// whose longest side is at most maxSide, flattened onto white so a transparent
// PNG doesn't come out black. It never upscales.
func downscaleToJPEG(data []byte, maxSide int) ([]byte, int, int, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, errors.New("unrecognized image format")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > chatImageMaxPixels {
		return nil, 0, 0, fmt.Errorf("%s image is %dx%d, too large to decode", format, cfg.Width, cfg.Height)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("%s image is corrupt: %v", format, err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if longest := max(w, h); longest > maxSide {
		w = max(1, w*maxSide/longest)
		h = max(1, h*maxSide/longest)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	// CatmullRom keeps small UI text legible, which is the point for
	// screenshots.
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: chatImageJPEGQuality}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), w, h, nil
}
