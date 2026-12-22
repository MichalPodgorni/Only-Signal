package front

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"go.mau.fi/util/variationselector"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"only-signal/internal/i18n"
)

// intent acts as one person: a contact, the bot, or the owner on another device.
type intent struct {
	c    *Connector
	mxid id.UserID
}

var _ bridgev2.MatrixAPI = (*intent)(nil)

func (i *intent) GetMXID() id.UserID   { return i.mxid }
func (i *intent) IsDoublePuppet() bool { return i.mxid == OwnerMXID }

func (i *intent) isGhost() bool { return i.mxid != OwnerMXID && i.mxid != BotMXID }

func (i *intent) SendMessage(ctx context.Context, roomID id.RoomID, typ event.Type, content *event.Content, extra *bridgev2.MatrixSendExtra) (*mautrix.RespSendEvent, error) {
	if since, ok := i.c.Since(ctx, i.c.Network); ok && extra != nil && !extra.Timestamp.IsZero() && extra.Timestamp.Before(since) {
		if msg, ok := content.Parsed.(*event.MessageEventContent); ok {
			i.c.Media.Discard(mediaURI(msg))
		}
		return notShown(), nil
	}
	resp, err := i.sendEvent(ctx, roomID, typ, content, extra)
	if errors.Is(err, errHidden) || errors.Is(err, errGivenUp) {
		return notShown(), nil
	}
	return resp, err
}

// errGivenUp is for a message that the owner will be told to look for in the original app.
// The engine mustn't see it as a failure: it would leave out everything that comes after it
// when it catches up with a chat.
var errGivenUp = errors.New("given up on")

// notShown is for what isn't in Signal, and never will be. The engine counts it as done,
// and knows from the ID that there is nothing to react to, edit or delete.
func notShown() *mautrix.RespSendEvent {
	return &mautrix.RespSendEvent{EventID: id.EventID(database.FakeMXIDPrefix + rand.Text())}
}

func mediaURI(msg *event.MessageEventContent) id.ContentURIString {
	if msg.File != nil {
		return msg.File.URL
	}
	return msg.URL
}

func (i *intent) sendEvent(ctx context.Context, roomID id.RoomID, typ event.Type, content *event.Content, extra *bridgev2.MatrixSendExtra) (*mautrix.RespSendEvent, error) {
	var evtID id.EventID
	var err error
	switch parsed := content.Parsed.(type) {
	case *event.MessageEventContent:
		evtID, err = i.sendMessage(ctx, roomID, parsed, extra)
	case *event.ReactionEventContent:
		evtID, err = i.react(ctx, roomID, parsed)
	case *event.RedactionEventContent:
		evtID, err = i.redact(ctx, roomID, parsed.Redacts)
	default:
		err = fmt.Errorf("%s events can't be shown in Signal", typ.Type)
	}
	if err != nil {
		return nil, err
	}
	return &mautrix.RespSendEvent{EventID: evtID}, nil
}

const editWindow = 23 * time.Hour

func render(msg *event.MessageEventContent) string {
	switch msg.MsgType {
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile, event.CapMsgSticker, "":
		if msg.FileName == "" || msg.Body == msg.FileName {
			return ""
		}
	case event.MsgLocation:
		coords, _, _ := strings.Cut(strings.TrimPrefix(msg.GeoURI, "geo:"), ";")
		if lat, lon, ok := strings.Cut(coords, ","); ok {
			lon, _, _ = strings.Cut(lon, ",")
			return strings.TrimSpace(msg.Body + "\nhttps://www.openstreetmap.org/?mlat=" + lat + "&mlon=" + lon)
		}
	}
	return msg.Body
}

// unplayable are the animated stickers that are drawn by a program, not filmed. No Signal app
// shows them, only a file that nobody can open.
var unplayable = map[string]bool{"application/x-tgsticker": true, "video/lottie+json": true, "application/was": true}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// prefix names the sender when the group itself doesn't make that clear.
func (i *intent) prefix(ctx context.Context, room *Room) string {
	switch {
	case i.IsDoublePuppet():
		return i18n.T("You, on another device")
	case i.isGhost() && !room.IsDM:
		// The name is chosen by the sender, so it must not be able to look like
		// something else, or vanish and leave the message to name its own sender.
		if name := CleanName(i.c.Store.GhostName(ctx, i.mxid)); name != "" {
			return name
		}
		return i18n.T("Unknown")
	}
	return ""
}

// lateAfter is how old a message has to be to show when it was written. Signal shows
// when the bot passed it on, which is no use for one that waited all night.
const lateAfter = 10 * time.Minute

// writtenAt is empty for a message that is recent enough.
func writtenAt(at, now time.Time) string {
	at = at.In(now.Location())
	if at.Unix() <= 0 || now.Sub(at) < lateAfter {
		return ""
	}
	return clock(at, now)
}

// clock gives the time of day, with the date unless that is today.
func clock(at, now time.Time) string {
	if at.YearDay() == now.YearDay() && at.Year() == now.Year() {
		return at.Format("15:04")
	}
	return i18n.DayAndTime(at)
}

// senderLabel puts the sender's name in bold on the first line, and the time if there
// is one. The bold part is measured on the finished text, so it covers exactly the name
// and nothing after it.
func senderLabel(name, written, body string) (string, []string) {
	body = strings.TrimSpace(body)
	label, style := name, "BOLD"
	if name == "" && written == "" {
		return body, nil
	} else if name == "" {
		label, style = i18n.T("Sent %s", written), "ITALIC"
	}
	styles := []string{fmt.Sprintf("0:%d:%s", utf16Len(label), style)}
	if name != "" && written != "" {
		label += " · " + written
	}
	if body == "" {
		return label, styles
	}
	return label + "\n" + body, styles
}

func (i *intent) sendMessage(ctx context.Context, roomID id.RoomID, msg *event.MessageEventContent, extra *bridgev2.MatrixSendExtra) (id.EventID, error) {
	room, err := i.c.Store.Room(ctx, roomID)
	if err != nil || room == nil {
		return "", errors.Join(errors.New("chat disappeared"), err)
	}
	params := map[string]any{}

	target := msg.RelatesTo.GetReplaceID()
	editing := Ref{}
	if target != "" {
		if msg.NewContent != nil {
			msg = msg.NewContent
		}
		if msg.URL != "" {
			defer i.c.Media.Discard(msg.URL)
		}
		if text := render(msg); text == "" || i.c.recent.has(target) && i.c.recent.get(target) == clip(text) {
			return target, nil // only a link preview or the file was touched
		}
		// Signal ignores edits after a day. Files can't be edited, only their text.
		if ref, ok := ParseID(target); ok && ref.Author == ByBot && msg.URL == "" && time.Since(time.UnixMilli(ref.TS)) < editWindow {
			editing = ref
			params["editTimestamp"] = i.c.Store.Newest(ctx, ByBot, ref.TS)
		}
	}

	uri := mediaURI(msg)
	text := render(msg)
	if msg.Info != nil && unplayable[msg.Info.MimeType] && uri != "" {
		i.c.Media.Discard(uri)
		if uri = ""; msg.Body != msg.FileName {
			text = msg.Body
		}
		text = strings.TrimSpace(i18n.T("%s (animated sticker)", text))
	}
	plain := text
	isCall := msg.BeeperActionMessage != nil && msg.BeeperActionMessage.Type == event.BeeperActionMessageCall
	if isCall || msg.MsgType == event.MsgNotice || msg.MsgType == event.MsgEmote {
		text = i18n.Notice(text) // written by the library, not by a person
	}
	if isCall {
		text = i18n.T("📞 %s\nCalls can't be answered in Signal. Send /call to reply with a link they can open in a browser.", text)
	}
	if target != "" && editing.TS == 0 {
		text = i18n.T("(edited) %s", text)
	}
	when := ""
	if target == "" && extra != nil {
		when = writtenAt(extra.Timestamp, time.Now())
	}
	if prefix := i.prefix(ctx, room); prefix != "" || when != "" {
		var styles []string
		text, styles = senderLabel(prefix, when, text)
		params["textStyles"] = styles
	}

	if uri != "" && target == "" {
		path, err := i.c.Media.Path(uri)
		if err != nil {
			i.c.missed(ctx, roomID, err)
			return "", errGivenUp
		}
		params["attachments"] = []string{path}
		if msg.MSC3245Voice != nil {
			params["voiceNote"] = true
		}
		defer i.c.Media.Discard(uri)
	}
	if text == "" && params["attachments"] == nil {
		text = i18n.T("(empty message)")
	}
	params["message"] = text
	if replyTo := msg.RelatesTo.GetReplyTo(); replyTo != "" && target == "" {
		if ref, ok := ParseID(replyTo); ok {
			i.c.quote(params, replyTo, ref)
		}
	}
	i.c.showing.Add(1)
	defer i.c.showing.Add(-1)
	comesAgain := func() bool { return i.c.comesAgain(ctx, extra) }
	if target == "" {
		defer i.c.noteIfSlow(ctx, roomID, comesAgain)()
	}
	ts, err := i.c.sendToRoom(ctx, roomID, params)
	if err != nil && target == "" && !errors.Is(err, errHidden) && !(i.c.isStopping() && comesAgain()) {
		i.c.missed(ctx, roomID, err)
		return "", errGivenUp
	} else if err != nil {
		return "", err
	}
	evtID := MessageID(roomID, ByBot, ts, 0)
	if editing.TS != 0 {
		i.c.edited(ctx, ByBot, editing.TS, ts)
		i.c.recent.put(target, plain)
	} else {
		i.c.recent.put(evtID, plain)
	}
	return evtID, nil
}

func (i *intent) react(ctx context.Context, roomID id.RoomID, content *event.ReactionEventContent) (id.EventID, error) {
	ref, ok := ParseID(content.RelatesTo.EventID)
	if !ok {
		return "", errors.New("reaction to an unknown message")
	}
	// The engine adds invisible characters that not every Signal app accepts.
	emoji := variationselector.FullyQualify(content.RelatesTo.Key)
	if strings.HasPrefix(emoji, "mxc://") || strings.HasPrefix(emoji, ":") {
		emoji = "❔" // a custom picture, which Signal can't show as a reaction
	}
	evtID := ReactionID(roomID, ref.Author, ref.TS, ByBot, emoji) + id.EventID("."+rand.Text())
	if err := i.setReaction(ctx, roomID, ref, emoji, false); err != nil {
		return "", err
	}
	if err := i.c.Store.AddShown(ctx, MessageID(roomID, ref.Author, ref.TS, 0), evtID); err != nil {
		i.c.Log.Err(err).Msg("Failed to remember a reaction")
	}
	return evtID, nil
}

func (i *intent) setReaction(ctx context.Context, roomID id.RoomID, ref Ref, emoji string, remove bool) error {
	account, owner := i.c.Identity()
	author := account.ID()
	if ref.Author == ByOwner {
		author = owner
	}
	return i.c.change(ctx, roomID, "sendReaction", map[string]any{
		"emoji": emoji, "targetAuthor": author, "targetTimestamp": ref.TS, "remove": remove,
	})
}

func (i *intent) redact(ctx context.Context, roomID id.RoomID, target id.EventID) (id.EventID, error) {
	ref, ok := ParseID(target)
	if !ok {
		return "", nil // a part that was never sent to Signal
	}
	fake := id.EventID("$redaction-" + rand.Text())
	if ref.Reactor == ByBot {
		left, err := i.c.Store.RemoveShown(ctx, MessageID(roomID, ref.Author, ref.TS, 0), target)
		if err != nil {
			i.c.Log.Err(err).Msg("Failed to forget a reaction")
		}
		if next, ok := ParseID(left); ok {
			return fake, i.setReaction(ctx, roomID, ref, next.Emoji, false)
		}
		return fake, i.setReaction(ctx, roomID, ref, ref.Emoji, true)
	} else if ref.Reactor != 0 || ref.Author != ByBot {
		return fake, nil // only the owner can remove their own messages and reactions
	}
	return fake, i.c.change(ctx, roomID, "remoteDelete", map[string]any{"targetTimestamp": ref.TS})
}

func (i *intent) SendState(ctx context.Context, roomID id.RoomID, _ event.Type, _ string, content *event.Content, _ time.Time) (*mautrix.RespSendEvent, error) {
	err := i.c.updateRoom(ctx, roomID, func(r *Room, params map[string]any) { applyState(i.c.Hub, r, content.Parsed, params) })
	return &mautrix.RespSendEvent{EventID: id.EventID("$state-" + rand.Text())}, err
}

func applyState(h *Hub, r *Room, parsed any, params map[string]any) {
	switch content := parsed.(type) {
	case *event.RoomNameEventContent:
		if r.Name != content.Name {
			before := groupName(r)
			r.Name = content.Name
			if after := groupName(r); after != before {
				params["name"] = after
			}
		}
	case *event.RoomAvatarEventContent:
		if r.Avatar != string(content.URL) {
			r.Avatar = string(content.URL)
			if path, err := h.Media.Path(content.URL); err == nil {
				params["avatar"] = path
			}
		}
	case *event.BeeperDisappearingTimer:
		seconds := 0
		if content != nil && content.Type != event.DisappearingTypeNone {
			seconds = int(content.Timer.Duration / time.Second)
		}
		if r.Expire != seconds {
			r.Expire = seconds
			params["expiration"] = seconds
		}
	}
}

// CreateRoom only writes the chat down. Its Signal group is made when the first
// message arrives, so linking an account with hundreds of chats stays quiet.
func (i *intent) CreateRoom(ctx context.Context, req *mautrix.ReqCreateRoom) (id.RoomID, error) {
	room := &Room{
		ID:      id.RoomID("!" + i.c.Network + "_" + strings.ToLower(rand.Text()) + ":" + server),
		Network: i.c.Network, Name: req.Name, IsDM: req.IsDirect,
	}
	for _, evt := range req.InitialState {
		applyState(i.c.Hub, room, evt.Content.Parsed, map[string]any{})
	}
	return room.ID, i.c.Store.PutRoom(ctx, room)
}

func (i *intent) DeleteRoom(ctx context.Context, roomID id.RoomID, _ bool) error {
	room, err := i.c.Store.Room(ctx, roomID)
	if err != nil || room == nil {
		return err
	}
	if room.GroupID != "" {
		i.c.leaveGroup(ctx, room.GroupID)
	}
	return i.c.Store.DeleteRoom(ctx, roomID)
}

// MarkRead shows the owner's own message as read once the contact has read it.
func (i *intent) MarkRead(ctx context.Context, _ id.RoomID, evtID id.EventID, _ time.Time) error {
	ref, ok := ParseID(evtID)
	if !i.isGhost() || !ok || ref.Author != ByOwner {
		return nil
	}
	_, owner := i.c.Identity()
	return i.c.call(ctx, "sendReceipt", map[string]any{"recipient": owner, "targetTimestamp": []int64{ref.TS}, "type": "read"}, nil)
}

func (i *intent) MarkTyping(ctx context.Context, roomID id.RoomID, _ bridgev2.TypingType, timeout time.Duration) error {
	room, err := i.c.Store.Room(ctx, roomID)
	if err != nil || room == nil || room.GroupID == "" || !i.isGhost() {
		return err
	}
	return i.c.call(ctx, "sendTyping", map[string]any{"groupId": room.GroupID, "stop": timeout <= 0}, nil)
}

func (i *intent) DownloadMedia(_ context.Context, uri id.ContentURIString, _ *event.EncryptedFileInfo) ([]byte, error) {
	return i.c.Media.Read(uri)
}

func (i *intent) DownloadMediaToFile(_ context.Context, uri id.ContentURIString, _ *event.EncryptedFileInfo, writable bool, callback func(*os.File) error) error {
	path, err := i.c.Media.Path(uri)
	if err != nil {
		return err
	}
	flag := os.O_RDONLY
	if writable {
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(path, flag, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return callback(f)
}

func (i *intent) UploadMedia(_ context.Context, roomID id.RoomID, data []byte, fileName, _ string) (id.ContentURIString, *event.EncryptedFileInfo, error) {
	uri, err := i.c.Media.Save(roomID == "", fileName, func(f *os.File) (string, error) {
		_, err := f.Write(data)
		return "", err
	})
	return uri, nil, err
}

func (i *intent) UploadMediaStream(_ context.Context, roomID id.RoomID, _ int64, _ bool, cb bridgev2.FileStreamCallback) (id.ContentURIString, *event.EncryptedFileInfo, error) {
	uri, err := i.c.Media.Save(roomID == "", "", func(f *os.File) (string, error) {
		res, err := cb(f)
		if err != nil {
			return "", err
		}
		if res.ReplacementFile != "" {
			repl, err := os.Open(res.ReplacementFile)
			if err != nil {
				return "", err
			}
			defer os.Remove(res.ReplacementFile)
			defer repl.Close()
			if err = f.Truncate(0); err != nil {
				return "", err
			} else if _, err = f.Seek(0, io.SeekStart); err != nil {
				return "", err
			} else if _, err = io.Copy(f, repl); err != nil {
				return "", err
			}
		}
		return res.FileName, nil
	})
	return uri, nil, err
}

func (i *intent) SetDisplayName(ctx context.Context, name string) error {
	return i.c.Store.SetGhostName(ctx, i.mxid, name)
}

func (i *intent) GetEvent(context.Context, id.RoomID, id.EventID) (*event.Event, error) {
	return nil, errors.New("messages are not stored")
}

// Signal has no equivalent for the rest.
func (i *intent) SetAvatarURL(context.Context, id.ContentURIString) error       { return nil }
func (i *intent) SetExtraProfileMeta(context.Context, any) error                { return nil }
func (i *intent) SetProfile(context.Context, any) error                         { return nil }
func (i *intent) MarkUnread(context.Context, id.RoomID, bool) error             { return nil }
func (i *intent) EnsureInvited(context.Context, id.RoomID, id.UserID) error     { return nil }
func (i *intent) TagRoom(context.Context, id.RoomID, event.RoomTag, bool) error { return nil }
func (i *intent) MuteRoom(context.Context, id.RoomID, time.Time) error          { return nil }
func (i *intent) EnsureJoined(context.Context, id.RoomID, ...bridgev2.EnsureJoinedParams) error {
	return nil
}
