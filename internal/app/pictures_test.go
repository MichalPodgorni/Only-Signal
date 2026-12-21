package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/id"
)

// Every time a contact changes their picture, the old one used to stay on the disk for
// good.
func TestReplacedPicturesAreDeleted(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	ctx := context.Background()
	ghost, err := r.net.br.GetGhostByID(ctx, "anna")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(r.app.Config.DataDir, "avatars")
	files := func() map[string]bool {
		out := map[string]bool{}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			out[e.Name()] = true
		}
		return out
	}
	change := func(picture string) (added string) {
		before := files()
		ghost.UpdateInfo(ctx, &bridgev2.UserInfo{Avatar: &bridgev2.Avatar{
			ID: networkid.AvatarID(picture), Get: func(context.Context) ([]byte, error) { return []byte(picture), nil },
		}})
		for name := range files() {
			if !before[name] {
				added = name
			}
		}
		if added == "" {
			t.Fatalf("picture %s was not saved", picture)
		}
		return added
	}
	chat, longAgo, justNow, current := change("for the chat"), change("first"), change("second"), change("third")
	rooms, err := r.app.Hub.Store.OpenRooms(ctx)
	if err != nil || len(rooms) != 1 {
		t.Fatal(rooms, err)
	}
	rooms[0].Avatar = "mxc://signal/avatar-" + chat
	if err = r.app.Hub.Store.PutRoom(ctx, rooms[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = r.app.Hub.Media.Read(id.ContentURIString(rooms[0].Avatar)); err != nil {
		t.Fatal(err)
	}
	age := func(name string) {
		long := time.Now().Add(-48 * time.Hour)
		if err := os.Chtimes(filepath.Join(dir, name), long, long); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{chat, longAgo, current} {
		age(name)
	}
	if err := r.app.sweepPictures(ctx); err != nil {
		t.Fatal(err)
	}
	left := files()
	if left[longAgo] || !left[justNow] || !left[current] || !left[chat] {
		t.Errorf("replaced long ago: %v, replaced just now: %v, the contact's: %v, the chat's: %v", left[longAgo], left[justNow], left[current], left[chat])
	}
	// A network that is switched off may be switched on again.
	if err := os.WriteFile(filepath.Join(r.app.Config.DataDir, "telegram.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	age(justNow)
	if err := r.app.sweepPictures(ctx); err != nil {
		t.Fatal(err)
	}
	if !files()[justNow] {
		t.Error("deleted a picture without knowing whether a network that is switched off needs it")
	}
}
