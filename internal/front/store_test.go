package front

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "go.mau.fi/util/dbutil/litestream"
)

// A database from before chats could be renamed must keep its chats.
func TestOldDatabaseIsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite3-fk-wal", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE room (
			id TEXT PRIMARY KEY, network TEXT NOT NULL, group_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '', avatar TEXT NOT NULL DEFAULT '',
			is_dm INTEGER NOT NULL DEFAULT 0, expire INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO room VALUES ('!a:signal', 'whatsapp', 'g1', 'Anna', 'mxc://signal/avatar-x', 1, 60)`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	ctx := context.Background()
	for range 2 { // the second time there is nothing left to upgrade
		s, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.RoomByGroup(ctx, "g1")
		if err != nil || r == nil || *r != (Room{ID: "!a:signal", Network: "whatsapp", GroupID: "g1", Name: "Anna", Avatar: "mxc://signal/avatar-x", IsDM: true, Expire: 60}) {
			t.Fatalf("%+v, %v", r, err)
		}
		s.Close()
	}
}

func TestPruneKeepsWhatIsRecent(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, now := context.Background(), time.Now().UnixMilli()
	for ts, original := range map[int64]int64{1000: 900, now: now - 5} {
		if err := s.Edited(ctx, ByOwner, original, ts); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Prune(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := s.Original(ctx, ByOwner, 1000); got != 1000 {
		t.Errorf("the old edit is still there: %d", got)
	}
	if got := s.Original(ctx, ByOwner, now); got != now-5 {
		t.Errorf("the new edit is gone: %d", got)
	}
	if got := s.Original(ctx, ByBot, now); got != now {
		t.Errorf("the bot's message was mixed up with the owner's: %d", got)
	}
}
