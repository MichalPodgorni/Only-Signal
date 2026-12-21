package front

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/id"
)

// The engine identifies things the way Matrix does. No Matrix server exists
// here, so IDs are simply a way to write down which Signal message is meant.
//
//	room      !whatsapp_k3v9...:signal
//	message   $<room>.<author>.<timestamp>.<part>
//	reaction  $<room>.<author>.<timestamp>.R<reactor>.<emoji in hex>[.<nonce>]
//
// <author> and <reactor> are "o" for the owner and "b" for the bridge's bot.
// The nonce tells apart people in a group who react with the same emoji.
const server = "signal"

const (
	ByOwner = 'o'
	ByBot   = 'b'
)

const (
	OwnerMXID = id.UserID("@owner:" + server)
	BotMXID   = id.UserID("@bot:" + server)
)

type Ref struct {
	Room    string
	Author  byte
	TS      int64
	Part    int
	Reactor byte // zero for messages
	Emoji   string
}

func roomKey(room id.RoomID) string {
	return strings.TrimSuffix(strings.TrimPrefix(string(room), "!"), ":"+server)
}

func MessageID(room id.RoomID, author byte, ts int64, part int) id.EventID {
	return id.EventID(fmt.Sprintf("$%s.%c.%d.%d", roomKey(room), author, ts, part))
}

func ReactionID(room id.RoomID, author byte, ts int64, reactor byte, emoji string) id.EventID {
	return id.EventID(fmt.Sprintf("$%s.%c.%d.R%c.%x", roomKey(room), author, ts, reactor, emoji))
}

func ParseID(evt id.EventID) (ref Ref, ok bool) {
	parts := strings.Split(strings.TrimPrefix(string(evt), "$"), ".")
	if len(parts) < 4 || len(parts[1]) != 1 {
		return ref, false
	}
	ts, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return ref, false
	}
	ref = Ref{Room: parts[0], Author: parts[1][0], TS: ts}
	if (len(parts) == 5 || len(parts) == 6) && len(parts[3]) == 2 && parts[3][0] == 'R' {
		emoji, err := hex.DecodeString(parts[4])
		ref.Reactor, ref.Emoji = parts[3][1], string(emoji)
		return ref, err == nil
	}
	ref.Part, err = strconv.Atoi(parts[3])
	return ref, err == nil && len(parts) == 4
}

func (c *Connector) FormatGhostMXID(user networkid.UserID) id.UserID {
	return id.UserID("@" + c.Network + "_" + base64.RawURLEncoding.EncodeToString([]byte(user)) + ":" + server)
}

func (c *Connector) ParseGhostMXID(user id.UserID) (networkid.UserID, bool) {
	s, ok := strings.CutPrefix(string(user), "@"+c.Network+"_")
	if !ok {
		return "", false
	}
	s, ok = strings.CutSuffix(s, ":"+server)
	if !ok {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	return networkid.UserID(raw), err == nil && len(raw) > 0
}
