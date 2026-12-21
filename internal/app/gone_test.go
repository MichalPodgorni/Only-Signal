package app

import (
	"testing"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/simplevent"

	"only-signal/internal/signalcli"
)

// Both sides can act on a message at the same moment. When there is nothing left to
// react to or delete, the owner can't do anything about it, and needs no warning.
func TestNoWarningAboutMessagesThatAreGone(t *testing.T) {
	r := newRig(t)
	r.connect()
	hello := r.firstMessage()
	heart := &signalcli.Reaction{Emoji: "❤️", TargetAuthorUUID: "bot-aci", TargetSentTimestamp: hello}
	r.from("owner", "group-1", signalcli.DataMessage{Reaction: heart})
	r.expect("react m1 ❤️")
	r.queue(&simplevent.MessageRemove{EventMeta: annaDoes(bridgev2.RemoteEventMessageRemove), TargetMessage: "m1"})
	r.signal.next(t, "remoteDelete")
	undo := *heart
	undo.IsRemove = true
	r.from("owner", "group-1", signalcli.DataMessage{Reaction: &undo})
	r.quiet()
	r.from("owner", "group-1", signalcli.DataMessage{Reaction: heart})
	r.quiet()

	// Nor is there anything to delete if it never arrived.
	failed := r.from("owner", "group-1", signalcli.DataMessage{Message: "please fail"})
	r.expectWarning("Not delivered: server said no")
	remove := signalcli.DataMessage{RemoteDelete: &struct {
		TargetTimestamp int64 `json:"targetTimestamp"`
		Timestamp       int64 `json:"timestamp"`
	}{TargetTimestamp: failed}}
	r.from("owner", "group-1", remove)
	r.quiet()
}

// A big file can take longer to send than the engine waits before it goes on. What the
// owner does to it in the meantime still counts.
func TestDeletingAMessageThatIsStillBeingSent(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.net.br.Config.AsyncEvents = true // the engine doesn't wait at all
	r.net.slow = make(chan struct{})

	wrong := r.from("owner", "group-1", signalcli.DataMessage{Message: "slow one"})
	r.edit(wrong, "slow two")
	r.quiet()
	r.net.slow <- struct{}{}
	r.expect("m.text:slow one")
	r.expect("edit mine-slow one:slow two")

	video := r.from("owner", "group-1", signalcli.DataMessage{Message: "slow three"})
	remove := signalcli.DataMessage{RemoteDelete: &struct {
		TargetTimestamp int64 `json:"targetTimestamp"`
		Timestamp       int64 `json:"timestamp"`
	}{TargetTimestamp: video}}
	r.from("owner", "group-1", remove)
	r.quiet()
	r.net.slow <- struct{}{}
	r.expect("m.text:slow three")
	r.expect("delete mine-slow three")
	r.quiet()
}

// Correcting a message that never arrived doesn't deliver it.
func TestEditingAMessageThatNeverArrived(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	failed := r.from("owner", "group-1", signalcli.DataMessage{Message: "please fail"})
	r.expectWarning("Not delivered: server said no")
	r.edit(failed, "please")
	r.expectWarning("Not delivered: the message you changed isn't there. Send it as a new one.")
	r.quiet()
}
