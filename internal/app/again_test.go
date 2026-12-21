package app

import (
	"testing"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/simplevent"

	"only-signal/internal/signalcli"
)

// A message that its sender deleted must not stay in Signal because Signal was away for a
// moment.
func TestDeletionsAndReactionsAreTriedAgain(t *testing.T) {
	r := newRig(t)
	r.connect()
	first := r.firstMessage()
	tries := map[string]int{}
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, _ map[string]any) error {
			if tries[method]++; tries[method] == 1 {
				return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}
			}
			return nil
		}
	})
	r.queue(&simplevent.Reaction{EventMeta: annaDoes(bridgev2.RemoteEventReaction), TargetMessage: "m1", Emoji: "👍"})
	if p := r.signal.next(t, "sendReaction").Params; p["emoji"] != "👍" || int64(p["targetTimestamp"].(float64)) != first {
		t.Fatalf("reaction: %v", p)
	}
	r.queue(&simplevent.MessageRemove{EventMeta: annaDoes(bridgev2.RemoteEventMessageRemove), TargetMessage: "m1"})
	if p := r.signal.next(t, "remoteDelete").Params; p["groupId"] != "group-1" || int64(p["targetTimestamp"].(float64)) != first {
		t.Fatalf("deletion: %v", p)
	}
	r.quiet()
}
