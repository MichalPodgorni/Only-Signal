package app

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
)

// stopPatience is how long a stop waits for what is on its way, and then again for
// noting what didn't make it.
var stopPatience = 3 * time.Second

// stopNetworks first lets everything finish that can. The engine would drop whatever is
// in its queues, though WhatsApp counts those messages as delivered.
func (a *App) stopNetworks() {
	a.mu.Lock()
	started := a.started
	a.started = false
	a.mu.Unlock()
	if !started {
		return
	}
	a.drain()
	a.giveUp() // from here on, what is meant for Signal only gets noted as missed
	a.eachNetwork(func(n *network) {
		for _, login := range n.bridge.GetAllCachedUserLogins() {
			login.DisconnectWithTimeout(stopPatience) // so nothing new comes in
		}
	})
	a.drain()
	a.eachNetwork(func(n *network) { n.bridge.StopWithTimeout(stopPatience) })
	// One that never started is skipped above, but its database was opened. Windows
	// keeps open files locked, so it has to be closed as well.
	for _, name := range a.Config.Networks {
		if n := a.network(name); n.conn.Failed() != nil {
			if err := n.bridge.DB.Close(); err != nil {
				a.Log.Warn().Err(err).Str("network", name).Msg("Failed to close the database of a network that didn't start")
			}
		}
	}
}

// eachNetwork does something for all networks that run, side by side.
func (a *App) eachNetwork(do func(n *network)) {
	var wg sync.WaitGroup
	for _, name := range a.Config.Networks {
		if n := a.network(name); n.conn.Failed() == nil {
			wg.Go(func() { do(n) })
		}
	}
	wg.Wait()
}

// drain waits until every chat is done with what is in its queue, but not for long.
func (a *App) drain() {
	ctx, cancel := context.WithTimeout(context.Background(), stopPatience)
	defer cancel()
	a.eachNetwork(func(n *network) {
		logins := n.bridge.GetAllCachedUserLogins()
		if len(logins) == 0 {
			return
		}
		portals, err := n.bridge.GetAllPortals(ctx)
		if err != nil {
			a.Log.Err(err).Str("network", n.name).Msg("Failed to list the chats")
		}
		var wg sync.WaitGroup
		for _, portal := range portals {
			wg.Add(1)
			m := &marker{portal: portal.PortalKey, reached: sync.OnceFunc(wg.Done)}
			go func() {
				if !n.bridge.QueueRemoteEvent(logins[0], m).Queued {
					m.reached()
				}
			}()
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
		}
	})
	a.Hub.Settle(ctx)
}

// marker goes through a chat's queue without doing anything. When the engine gets to it,
// everything before it is done.
type marker struct {
	portal  networkid.PortalKey
	reached func()
}

func (m *marker) GetType() bridgev2.RemoteEventType               { return bridgev2.RemoteEventUnknown }
func (m *marker) GetPortalKey() networkid.PortalKey               { return m.portal }
func (m *marker) AddLogContext(c zerolog.Context) zerolog.Context { return c }
func (m *marker) GetSender() bridgev2.EventSender                 { return bridgev2.EventSender{} }
func (m *marker) PreHandle(_ context.Context, _ *bridgev2.Portal) { m.reached() }

// ShouldCreatePortal is what the engine asks instead if the chat isn't in Signal yet.
func (m *marker) ShouldCreatePortal() bool { m.reached(); return false }
