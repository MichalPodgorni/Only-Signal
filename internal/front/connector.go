package front

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"only-signal/internal/i18n"
	"only-signal/internal/signalcli"
)

// Connector is the engine's view of Signal for one network.
type Connector struct {
	*Hub
	Network string
	Bridge  *bridgev2.Bridge
	// OnStatus reports connection changes of the network account.
	OnStatus func(state *status.BridgeState)
	// Failed says why the network could not be started, if it couldn't.
	Failed func() error
	// CatchesUp is set for networks that are asked after each start for everything newer than
	// the last message that was shown.
	CatchesUp bool

	onTheWay onTheWay
}

// onTheWay holds the owner's messages that the engine hasn't finished sending, each with
// what the owner did to it since. The engine only waits five minutes for a message. After
// that it would say that there is nothing to delete, and then send the message anyway.
type onTheWay struct {
	mu     sync.Mutex
	events map[id.EventID][]*event.Event
}

func (o *onTheWay) add(msg id.EventID) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.events == nil {
		o.events = map[id.EventID][]*event.Event{}
	}
	o.events[msg] = nil
}

// keep puts evt aside until the message it is about is done, if that is still on its way.
func (o *onTheWay) keep(evt *event.Event) bool {
	if evt == nil {
		return false
	}
	msg := evt.Redacts
	if content, ok := evt.Content.Parsed.(event.Relatable); ok && msg == "" {
		if about := content.OptionalGetRelatesTo(); about != nil {
			msg = about.EventID
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	kept, ok := o.events[msg]
	if ok {
		o.events[msg] = append(kept, evt)
	}
	return ok
}

func (o *onTheWay) done(msg id.EventID) (kept []*event.Event) {
	o.mu.Lock()
	defer o.mu.Unlock()
	kept = o.events[msg]
	delete(o.events, msg)
	return kept
}

// Deliver hands something the owner did to the engine.
func (c *Connector) Deliver(ctx context.Context, evt *event.Event) {
	what := Sending{Room: evt.RoomID, At: evt.Timestamp}
	switch evt.Type {
	case event.EventMessage:
		c.onTheWay.add(evt.ID)
		what.What = i18n.N("a message")
		if evt.Content.AsMessage().RelatesTo.GetReplaceID() != "" {
			what.What = i18n.N("a correction")
		}
	case event.EventRedaction:
		if ref, ok := ParseID(evt.Redacts); ok && ref.Reactor == 0 {
			what.What = i18n.N("a deletion")
		}
	}
	if what.What != "" {
		if err := c.Store.AddSending(ctx, evt.ID, what); err != nil {
			c.Log.Err(err).Msg("Failed to note what is on its way")
		}
	}
	c.Bridge.QueueMatrixEvent(ctx, evt)
}

// delivered is called once the owner knows what became of it, or has no need to.
func (c *Connector) delivered(ctx context.Context, evt id.EventID) {
	if err := c.Store.DoneSending(context.WithoutCancel(ctx), evt); err != nil {
		c.Log.Err(err).Msg("Failed to note what has arrived")
	}
}

// comesAgain is true if a message that gets cut off now is asked for again after the next
// start. The engine goes on from the newest one it has then. So it needs to have one, and
// none that is newer than this, nor another part of the same one.
func (c *Connector) comesAgain(ctx context.Context, extra *bridgev2.MatrixSendExtra) bool {
	if !c.CatchesUp || extra == nil || extra.MessageMeta == nil {
		return false
	}
	newest, err := c.Bridge.DB.Message.GetLastPartAtOrBeforeTime(context.WithoutCancel(ctx), extra.MessageMeta.Room, time.Now().Add(10*time.Second))
	return err == nil && newest != nil && newest.ID != extra.MessageMeta.ID && !newest.Timestamp.After(extra.Timestamp)
}

var _ bridgev2.MatrixConnector = (*Connector)(nil)

var errNoDirectMedia = errors.New("direct media links are not supported")

func (c *Connector) Init(br *bridgev2.Bridge)      { c.Bridge = br }
func (c *Connector) Start(context.Context) error   { return nil }
func (c *Connector) PreStop()                      {}
func (c *Connector) Stop()                         {}
func (c *Connector) ServerName() string            { return server }
func (c *Connector) BotIntent() bridgev2.MatrixAPI { return &intent{c: c, mxid: BotMXID} }
func (c *Connector) GetCapabilities() *bridgev2.MatrixCapabilities {
	return &bridgev2.MatrixCapabilities{}
}

func (c *Connector) GhostIntent(user networkid.UserID) bridgev2.MatrixAPI {
	return &intent{c: c, mxid: c.FormatGhostMXID(user)}
}

func (c *Connector) NewUserIntent(_ context.Context, user id.UserID, token string) (bridgev2.MatrixAPI, string, error) {
	if user != OwnerMXID {
		return nil, token, nil
	}
	return &intent{c: c, mxid: OwnerMXID}, token, nil
}

func (c *Connector) SendBridgeStatus(_ context.Context, state *status.BridgeState) error {
	if c.OnStatus != nil {
		c.OnStatus(state)
	}
	return nil
}

func (c *Connector) failure() error {
	if c.Failed == nil {
		return nil
	}
	return c.Failed()
}

// slowAfter is how long a message may take to get to Signal before that is written down.
const slowAfter = 2 * time.Second

// noteIfSlow is for crashes and power cuts. The next start counts whatever was still waiting
// then as missed, unless it comes again. Most messages only take a moment, and aren't worth
// the trouble.
func (c *Connector) noteIfSlow(ctx context.Context, room id.RoomID, comesAgain func() bool) (done func()) {
	ctx = context.WithoutCancel(ctx)
	wait := slowAfter
	if c.CatchesUp && !comesAgain() {
		wait = 0 // many may be left, and each of them only takes a moment
	}
	note, noted := id.EventID("$waiting-"+rand.Text()), false
	arrived, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		for ; !noted; wait = slowAfter {
			select {
			case <-arrived:
				return
			case <-time.After(wait):
			}
			if comesAgain() {
				continue // until something newer overtakes it
			}
			if err := c.Store.AddSending(ctx, note, Sending{Room: room, At: time.Now().UnixMilli()}); err != nil {
				c.Log.Err(err).Msg("Failed to note that a message is waiting")
			}
			noted = true
		}
	}()
	return func() {
		close(arrived)
		if <-finished; noted {
			c.delivered(ctx, note)
		}
	}
}

// SendMessageStatus tells the owner when something did not get through. Silence means success.
func (c *Connector) SendMessageStatus(ctx context.Context, ms *bridgev2.MessageStatus, info *bridgev2.MessageStatusEventInfo) {
	if ms.Status == event.MessageStatusPending || ms.Status == "" {
		return
	}
	if kept := c.onTheWay.done(info.SourceEventID); len(kept) > 0 {
		// Not from here: the engine is waiting for this to return, and its queue can be full.
		go func() {
			for _, evt := range kept {
				c.Deliver(context.WithoutCancel(ctx), evt)
			}
		}()
	}
	if ms.Status == event.MessageStatusSuccess {
		c.delivered(ctx, info.SourceEventID)
		return
	}
	reason := ms.Message
	if reason == "" && ms.InternalError != nil {
		reason = ms.InternalError.Error()
	}
	if reason == "" {
		reason = string(ms.ErrorReason)
	}
	reason = i18n.Library(reason)
	missing := errors.Is(ms.InternalError, bridgev2.ErrTargetMessageNotFound)
	if missing || errors.Is(ms.InternalError, bridgev2.ErrTargetMessagePending) {
		if c.onTheWay.keep(bridgev2.GetMatrixEventFromContext(ctx)) {
			return
		}
	}
	if missing {
		if info.EventType != event.EventMessage {
			c.delivered(ctx, info.SourceEventID)
			return // deleted there, or it never arrived: there is nothing left to do
		}
		reason = i18n.T("the message you changed isn't there. Send it as a new one.")
	}
	what := i18n.N("Not delivered: %s")
	switch info.EventType {
	case event.EventReaction:
		what = i18n.N("Reaction not delivered: %s")
	case event.EventRedaction:
		what = i18n.N("Not deleted on the other side: %s")
	case event.EventMessage:
	default:
		return
	}
	text := i18n.T(what, reason)
	if _, ok := ParseID(info.SourceEventID); ok && info.EventType == event.EventMessage {
		if mine := c.recent.get(info.SourceEventID); mine != "…" {
			text += "\n" + quoteLines(mine)
		}
	}
	room, err := c.Store.Room(ctx, info.RoomID)
	if err != nil {
		c.Log.Err(err).Msg("Failed to look up chat")
	}
	go func() {
		if c.warn(ctx, room, text) {
			c.delivered(ctx, info.SourceEventID)
		}
	}()
}

func (c *Connector) quote(params map[string]any, evt id.EventID, ref Ref) {
	account, owner := c.Identity()
	author := account.ID()
	if ref.Author == ByOwner {
		author = owner
	}
	params["quoteTimestamp"] = ref.TS
	params["quoteAuthor"] = author
	params["quoteMessage"] = c.recent.get(evt)
}

func (c *Connector) GenerateContentURI(context.Context, networkid.MediaID) (id.ContentURIString, error) {
	return "", errNoDirectMedia
}
func (c *Connector) ParseContentURI(context.Context, id.ContentURIString) (networkid.MediaID, error) {
	return nil, errNoDirectMedia
}
func (c *Connector) GetPowerLevels(context.Context, id.RoomID) (*event.PowerLevelsEventContent, error) {
	return &event.PowerLevelsEventContent{Users: map[id.UserID]int{BotMXID: 100, OwnerMXID: 100}}, nil
}
func (c *Connector) GetMembers(context.Context, id.RoomID) (map[id.UserID]*event.MemberEventContent, error) {
	return map[id.UserID]*event.MemberEventContent{
		OwnerMXID: {Membership: event.MembershipJoin},
		BotMXID:   {Membership: event.MembershipJoin},
	}, nil
}
func (c *Connector) GetMemberInfo(context.Context, id.RoomID, id.UserID) (*event.MemberEventContent, error) {
	return &event.MemberEventContent{Membership: event.MembershipJoin}, nil
}
func (c *Connector) BatchSend(context.Context, id.RoomID, *mautrix.ReqBeeperBatchSend, []*bridgev2.MatrixSendExtra) (*mautrix.RespBeeperBatchSend, error) {
	return nil, errors.New("old messages are not imported")
}
func (c *Connector) GenerateDeterministicRoomID(networkid.PortalKey) id.RoomID { return "" }
func (c *Connector) GenerateDeterministicEventID(id.RoomID, networkid.PortalKey, networkid.MessageID, networkid.PartID) id.EventID {
	return ""
}
func (c *Connector) GenerateReactionEventID(id.RoomID, *database.Message, networkid.UserID, networkid.EmojiID) id.EventID {
	return ""
}

// features reports what the network accepts in this chat.
func (c *Connector) features(ctx context.Context, room *Room) *event.RoomFeatures {
	portal, err := c.Bridge.GetPortalByMXID(ctx, room.ID)
	if err != nil || portal == nil {
		return nil
	}
	user, err := c.Bridge.GetUserByMXID(ctx, OwnerMXID)
	if err != nil || user == nil {
		return nil
	}
	login, _, err := portal.FindPreferredLogin(ctx, user, true)
	if err != nil || login == nil || login.Client == nil {
		return nil
	}
	return login.Client.GetCapabilities(ctx, portal)
}

func (c *Connector) allowsCaption(ctx context.Context, room *Room, content *event.MessageEventContent) bool {
	caps := c.features(ctx, room)
	if caps == nil {
		return false
	}
	feat, ok := caps.File[content.GetCapMsgType()]
	return ok && feat.Caption.Partial()
}

// attachment describes a file from Signal in the form the network accepts best.
func (c *Connector) attachment(ctx context.Context, room *Room, att *signalcli.Attachment) *event.MessageEventContent {
	mime := strings.ToLower(att.ContentType)
	if mime == "" {
		mime = "application/octet-stream"
	}
	content := &event.MessageEventContent{
		MsgType: event.MsgFile, URL: IncomingURI(att.ID),
		Info: &event.FileInfo{MimeType: mime, Size: int(att.Size), Width: att.Width, Height: att.Height},
	}
	name := att.Filename
	if name == "" {
		name = att.ID
	}
	content.FileName, content.Body = safeName(name), safeName(name)
	kind, _, _ := strings.Cut(mime, "/")
	switch kind {
	case "image":
		content.MsgType = event.MsgImage
	case "video":
		content.MsgType = event.MsgVideo
	case "audio":
		content.MsgType = event.MsgAudio
	}
	caps := c.features(ctx, room)
	accepted := func() bool {
		if caps == nil {
			return true
		}
		feat, ok := caps.File[content.GetCapMsgType()]
		return ok && !feat.GetMimeSupport(content.Info.MimeType).Reject()
	}
	if att.IsVoiceNote && content.MsgType == event.MsgAudio {
		content.MSC3245Voice = &event.MSC3245Voice{}
		if !accepted() {
			// Phones record AAC; several networks only take Opus for voice messages.
			if uri, size, err := c.toOpus(ctx, content.URL, content.Info.MimeType); err == nil {
				c.Media.Discard(content.URL)
				content.URL, content.Info.Size, content.Info.MimeType = uri, size, "audio/ogg; codecs=opus"
				content.FileName, content.Body = "voice.ogg", "voice.ogg"
			} else {
				c.Log.Warn().Err(err).Msg("Could not convert voice message, sending it as an audio file")
			}
			if !accepted() {
				content.MSC3245Voice = nil
			}
		}
	}
	if !accepted() {
		content.MsgType = event.MsgFile
	}
	return content
}

// audioFormats are the ffmpeg readers for formats a voice message may come in.
// Left to guess, ffmpeg would also accept a playlist, and fetch the files it lists.
var audioFormats = map[string]string{
	"audio/aac": "aac", "audio/x-aac": "aac", "audio/aacp": "aac",
	"audio/mp4": "mov", "audio/m4a": "mov", "audio/x-m4a": "mov", "audio/3gpp": "mov",
	"audio/ogg": "ogg", "audio/opus": "ogg",
	"audio/mpeg": "mp3", "audio/mp3": "mp3",
	"audio/wav": "wav", "audio/x-wav": "wav", "audio/wave": "wav",
	"audio/webm": "matroska", "audio/flac": "flac", "audio/amr": "amr",
}

func (c *Connector) toOpus(ctx context.Context, uri id.ContentURIString, mime string) (id.ContentURIString, int, error) {
	mime, _, _ = strings.Cut(strings.ToLower(mime), ";")
	format, ok := audioFormats[strings.TrimSpace(mime)]
	if !ok {
		return "", 0, fmt.Errorf("can't convert %q", mime)
	}
	in, err := c.Media.Path(uri)
	if err != nil {
		return "", 0, err
	}
	size := 0
	out, err := c.Media.Save(false, "voice.ogg", func(f *os.File) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		// Exactly one reader, and no way to open anything but this one file.
		cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error",
			"-protocol_whitelist", "file", "-f", format, "-i", "file:"+in,
			"-vn", "-map_metadata", "-1", "-ac", "1", "-ar", "48000", "-c:a", "libopus", "-b:a", "32k", "-f", "ogg", "-")
		cmd.Stdout = f
		if err := cmd.Run(); err != nil {
			return "", err
		}
		end, err := f.Seek(0, io.SeekEnd)
		size = int(end)
		return "", err
	})
	return out, size, err
}
