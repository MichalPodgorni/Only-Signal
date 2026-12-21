package front

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Store remembers which Signal group belongs to which chat, plus small settings.
// It never holds message text.
type Store struct{ db *sql.DB }

type Room struct {
	ID      id.RoomID
	Network string
	GroupID string // empty until the first message needs a group
	Name    string // what the other network calls it
	Alias   string // the owner's own name for it, if they chose one
	Avatar  string // mxc URI of a file in the avatar directory
	IsDM    bool
	Expire  int  // disappearing message timer in seconds
	Hidden  bool // the owner doesn't want this chat in Signal
}

func OpenStore(path string) (*Store, error) {
	// fullsync makes sure that a note survives a power cut right after it was written.
	db, err := sql.Open("sqlite3-fk-wal-fullsync", "file:"+filepath.ToSlash(path)+"?_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS room (
			id TEXT PRIMARY KEY, network TEXT NOT NULL, group_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '', avatar TEXT NOT NULL DEFAULT '',
			is_dm INTEGER NOT NULL DEFAULT 0, expire INTEGER NOT NULL DEFAULT 0
		);
		CREATE UNIQUE INDEX IF NOT EXISTS room_group ON room (group_id) WHERE group_id <> '';
		CREATE TABLE IF NOT EXISTS ghost (id TEXT PRIMARY KEY, name TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS setting (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS edit (
			author TEXT NOT NULL, ts INTEGER NOT NULL, original INTEGER NOT NULL, PRIMARY KEY (author, ts)
		);
		CREATE INDEX IF NOT EXISTS edit_original ON edit (author, original);
		CREATE TABLE IF NOT EXISTS own_reaction (target TEXT PRIMARY KEY, reaction TEXT NOT NULL, at INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS shown_reaction (reaction TEXT PRIMARY KEY, target TEXT NOT NULL, at INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS text_part (ts INTEGER PRIMARY KEY, part INTEGER NOT NULL, kind TEXT NOT NULL, mime TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS missed (room TEXT PRIMARY KEY, count INTEGER NOT NULL);
		CREATE INDEX IF NOT EXISTS shown_reaction_target ON shown_reaction (target);
		CREATE TABLE IF NOT EXISTS sending (
			id TEXT PRIMARY KEY, room TEXT NOT NULL, what TEXT NOT NULL, at INTEGER NOT NULL, cut_off INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO missed (room, count) SELECT room, COUNT(*) FROM sending WHERE what = '' GROUP BY room
			ON CONFLICT (room) DO UPDATE SET count = count + excluded.count;
		DELETE FROM sending WHERE what = '';
		UPDATE sending SET cut_off = 1;
	`)
	if err == nil {
		err = addColumn(db, "room", "alias", "TEXT NOT NULL DEFAULT ''")
	}
	if err == nil {
		err = addColumn(db, "room", "hidden", "INTEGER NOT NULL DEFAULT 0")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

// addColumn upgrades a database made by an older version.
func addColumn(db *sql.DB, table, column, definition string) error {
	var found int
	err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&found)
	if err != nil || found > 0 {
		return err
	}
	_, err = db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

const roomColumns = `id, network, group_id, name, alias, avatar, is_dm, expire, hidden`

func scanRoom(row interface{ Scan(...any) error }) (*Room, error) {
	r := &Room{}
	return r, row.Scan(&r.ID, &r.Network, &r.GroupID, &r.Name, &r.Alias, &r.Avatar, &r.IsDM, &r.Expire, &r.Hidden)
}

func (s *Store) getRoom(ctx context.Context, where, arg string) (*Room, error) {
	r, err := scanRoom(s.db.QueryRowContext(ctx, `SELECT `+roomColumns+` FROM room WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) Room(ctx context.Context, room id.RoomID) (*Room, error) {
	return s.getRoom(ctx, "id = ?", string(room))
}

func (s *Store) RoomByGroup(ctx context.Context, group string) (*Room, error) {
	if group == "" {
		return nil, nil
	}
	return s.getRoom(ctx, "group_id = ?", group)
}

// OpenRooms lists the chats that have a Signal group.
func (s *Store) OpenRooms(ctx context.Context) ([]*Room, error) {
	return s.rooms(ctx, `group_id <> ''`)
}

// HiddenRooms lists the chats that the owner doesn't want in Signal.
func (s *Store) HiddenRooms(ctx context.Context) ([]*Room, error) {
	return s.rooms(ctx, `hidden`)
}

func (s *Store) rooms(ctx context.Context, where string) ([]*Room, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+roomColumns+` FROM room WHERE `+where)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Room
	for rows.Next() {
		r, err := scanRoom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Pictures lists the pictures of all chats.
func (s *Store) Pictures(ctx context.Context) (map[id.ContentURIString]bool, error) {
	rows, err := s.rooms(ctx, `avatar <> ''`)
	used := map[id.ContentURIString]bool{}
	for _, r := range rows {
		used[id.ContentURIString(r.Avatar)] = true
	}
	return used, err
}

func (s *Store) PutRoom(ctx context.Context, r *Room) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO room (`+roomColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, string(r.ID), r.Network, r.GroupID, r.Name, r.Alias, r.Avatar, r.IsDM, r.Expire, r.Hidden)
	return err
}

func (s *Store) DeleteRoom(ctx context.Context, room id.RoomID) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM room WHERE id = ?`, string(room))
	return err
}

// ForgetGroups detaches all chats from their Signal groups, for a new owner.
func (s *Store) ForgetGroups(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE room SET group_id = ''`)
	return err
}

func (s *Store) GhostName(ctx context.Context, user id.UserID) string {
	var name string
	_ = s.db.QueryRowContext(ctx, `SELECT name FROM ghost WHERE id = ?`, string(user)).Scan(&name)
	return name
}

func (s *Store) SetGhostName(ctx context.Context, user id.UserID, name string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO ghost (id, name) VALUES (?, ?)`, string(user), name)
	return err
}

func (s *Store) Get(ctx context.Context, key string) string {
	var val string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM setting WHERE key = ?`, key).Scan(&val)
	return val
}

func (s *Store) Set(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO setting (key, value) VALUES (?, ?)`, key, value)
	return err
}

// Each Signal edit gets a new timestamp, and later edits, replies and deletions may
// refer to any of them. Edited remembers which message they all belong to.
func (s *Store) Edited(ctx context.Context, author byte, original, now int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO edit (author, ts, original) VALUES (?, ?, ?)`, string(author), now, original)
	return err
}

// Original returns the timestamp a message had before any edits.
func (s *Store) Original(ctx context.Context, author byte, ts int64) int64 {
	original := ts
	_ = s.db.QueryRowContext(ctx, `SELECT original FROM edit WHERE author = ? AND ts = ?`, string(author), ts).Scan(&original)
	return original
}

// Newest returns the timestamp of a message's latest edit.
func (s *Store) Newest(ctx context.Context, author byte, original int64) int64 {
	newest := original
	_ = s.db.QueryRowContext(ctx, `SELECT ts FROM edit WHERE author = ? AND original = ? ORDER BY ts DESC LIMIT 1`, string(author), original).Scan(&newest)
	return newest
}

// TextPart is where the text of one of the owner's messages went that was sent along
// with files. Signal shows them as one message, most networks don't.
type TextPart struct {
	Part int // counts the files before it
	// MsgType and MimeType describe the file it is the caption of, if it is one.
	MsgType  event.MessageType
	MimeType string
}

func (s *Store) SetTextPart(ctx context.Context, ts int64, p TextPart) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO text_part (ts, part, kind, mime) VALUES (?, ?, ?, ?)`, ts, p.Part, string(p.MsgType), p.MimeType)
	return err
}

// TextPart returns the zero value for a text that was sent by itself.
func (s *Store) TextPart(ctx context.Context, ts int64) (p TextPart) {
	_ = s.db.QueryRowContext(ctx, `SELECT part, kind, mime FROM text_part WHERE ts = ?`, ts).Scan(&p.Part, &p.MsgType, &p.MimeType)
	return p
}

// SwapOwnReaction records the owner's reaction to a message, or none if it is empty,
// and returns the one it replaces.
func (s *Store) SwapOwnReaction(ctx context.Context, target, reaction id.EventID) (old id.EventID, err error) {
	_ = s.db.QueryRowContext(ctx, `SELECT reaction FROM own_reaction WHERE target = ?`, string(target)).Scan(&old)
	if reaction == "" {
		_, err = s.db.ExecContext(ctx, `DELETE FROM own_reaction WHERE target = ?`, string(target))
	} else {
		_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO own_reaction (target, reaction, at) VALUES (?, ?, ?)`,
			string(target), string(reaction), time.Now().UnixMilli())
	}
	return old, err
}

// AddShown records another person's reaction to a message. Signal can only show one
// of them, as they all come from the bot, so the others have to be remembered.
func (s *Store) AddShown(ctx context.Context, target, reaction id.EventID) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO shown_reaction (reaction, target, at) VALUES (?, ?, ?)`,
		string(reaction), string(target), time.Now().UnixMilli())
	return err
}

// RemoveShown forgets a reaction and returns the one to show instead, if there is one.
func (s *Store) RemoveShown(ctx context.Context, target, reaction id.EventID) (next id.EventID, err error) {
	_, err = s.db.ExecContext(ctx, `DELETE FROM shown_reaction WHERE reaction = ?`, string(reaction))
	_ = s.db.QueryRowContext(ctx, `SELECT reaction FROM shown_reaction WHERE target = ? ORDER BY rowid DESC LIMIT 1`, string(target)).Scan(&next)
	return next, err
}

// AddMissed counts messages that never made it into a chat's Signal group.
func (s *Store) AddMissed(ctx context.Context, room id.RoomID, count int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO missed (room, count) VALUES (?, ?)
		ON CONFLICT (room) DO UPDATE SET count = count + excluded.count`, string(room), count)
	return err
}

// Missed returns the counts that the owner hasn't been told about.
func (s *Store) Missed(ctx context.Context) (map[id.RoomID]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT room, count FROM missed`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[id.RoomID]int{}
	for rows.Next() {
		var room id.RoomID
		var count int
		if err := rows.Scan(&room, &count); err != nil {
			return nil, err
		}
		out[room] = count
	}
	return out, rows.Err()
}

// ForgetMissed is for counts that the owner has been told about. There may be more by now.
func (s *Store) ForgetMissed(ctx context.Context, told map[id.RoomID]int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for room, count := range told {
		if _, err = tx.ExecContext(ctx, `UPDATE missed SET count = count - ? WHERE room = ?`, count, string(room)); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM missed WHERE count <= 0`); err != nil {
		return err
	}
	return tx.Commit()
}

// Sending is something the owner did that is on its way to the other network, or a message
// that is on its way to Signal.
type Sending struct {
	Room id.RoomID
	What string // such as "a message", and empty for one to Signal
	At   int64  // milliseconds
}

// AddSending remembers it until DoneSending, so that it can't get lost without a word
// when the bridge stops in between, or the computer loses power. The next start finds it
// in CutOff, or in Missed if it was on its way to Signal.
func (s *Store) AddSending(ctx context.Context, evt id.EventID, what Sending) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO sending (id, room, what, at) VALUES (?, ?, ?, ?)`,
		string(evt), string(what.Room), what.What, what.At)
	return err
}

func (s *Store) DoneSending(ctx context.Context, evt id.EventID) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sending WHERE id = ?`, string(evt))
	return err
}

// CutOff returns what was still on its way when the bridge last stopped.
func (s *Store) CutOff(ctx context.Context) (out []Sending, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT room, what, at FROM sending WHERE cut_off ORDER BY at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var one Sending
		if err := rows.Scan(&one.Room, &one.What, &one.At); err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

func (s *Store) ForgetCutOff(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sending WHERE cut_off`)
	return err
}

// Prune forgets edits and reactions that are too old to matter.
func (s *Store) Prune(ctx context.Context, olderThan time.Duration) error {
	before := time.Now().Add(-olderThan).UnixMilli()
	_, err := s.db.ExecContext(ctx, `DELETE FROM edit WHERE ts < ?`, before)
	_, err2 := s.db.ExecContext(ctx, `DELETE FROM own_reaction WHERE at < ?`, before)
	_, err3 := s.db.ExecContext(ctx, `DELETE FROM shown_reaction WHERE at < ?`, before)
	_, err4 := s.db.ExecContext(ctx, `DELETE FROM text_part WHERE ts < ?`, before)
	return errors.Join(err, err2, err3, err4)
}
