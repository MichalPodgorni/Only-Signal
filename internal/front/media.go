package front

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"maunium.net/go/mautrix/id"

	"only-signal/internal/i18n"
)

const maxMedia = 100 << 20 // Signal's own attachment limit

// Media keeps files for as long as it takes to pass them on. Avatars are kept,
// because a group may be created long after its picture was fetched.
type Media struct{ tmp, avatars, incoming string }

func NewMedia(dataDir, signalDir string) (*Media, error) {
	m := &Media{filepath.Join(dataDir, "tmp"), filepath.Join(dataDir, "avatars"), filepath.Join(signalDir, "attachments")}
	// Anything left over belongs to a previous run.
	if err := os.RemoveAll(m.tmp); err != nil {
		return nil, err
	}
	for _, dir := range []string{m.tmp, m.avatars} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// safeName makes a name from another network safe to use as a local file name.
func safeName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r):
			return '_'
		case isHidden(r):
			return -1 // "photo‮gpj.exe" would otherwise show as "photoexe.jpg"
		}
		return r
	}, name)
	name = strings.TrimLeft(name, ".-")
	for len(name) > 120 {
		ext := filepath.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		base := []rune(strings.TrimSuffix(name, ext))
		name = string(base[:len(base)-len(base)/4-1]) + ext
	}
	name = strings.TrimRight(name, ". ") // Windows drops these, then can't find the file
	if name == "" {
		return "file"
	}
	if !filepath.IsLocal(name) { // a device name on Windows, such as NUL.txt
		return "file-" + name
	}
	return name
}

// Save stores a file and returns the URI the engine will refer to it by.
func (m *Media) Save(avatar bool, name string, fill func(*os.File) (string, error)) (id.ContentURIString, error) {
	kind, dir := "tmp", m.tmp
	if avatar {
		kind, dir = "avatar", m.avatars
	}
	key := strings.ToLower(rand.Text())
	sub := filepath.Join(dir, key)
	if err := os.Mkdir(sub, 0o700); err != nil {
		return "", err
	}
	f, err := os.OpenFile(filepath.Join(sub, ".partial"), os.O_CREATE|os.O_RDWR|os.O_EXCL, 0o600)
	if err != nil {
		os.RemoveAll(sub)
		return "", err
	}
	newName, err := fill(f)
	info, statErr := f.Stat()
	err = errors.Join(err, statErr, f.Close())
	if err == nil && info.Size() > maxMedia {
		err = i18n.Errorf("file is larger than Signal's %d MB limit", maxMedia>>20)
	}
	if err == nil {
		if newName != "" {
			name = newName
		}
		err = os.Rename(f.Name(), filepath.Join(sub, safeName(name)))
	}
	if err != nil {
		os.RemoveAll(sub)
		return "", err
	}
	return id.ContentURIString("mxc://" + server + "/" + kind + "-" + key), nil
}

func IncomingURI(attachmentID string) id.ContentURIString {
	return id.ContentURIString("mxc://" + server + "/in-" + attachmentID)
}

// Path finds the file behind a URI made by Save or IncomingURI.
func (m *Media) Path(uri id.ContentURIString) (string, error) {
	kind, key, ok := strings.Cut(strings.TrimPrefix(string(uri), "mxc://"+server+"/"), "-")
	if !ok || key == "" || key != filepath.Base(key) || strings.HasPrefix(key, ".") {
		return "", fmt.Errorf("unknown file %q", uri)
	}
	switch kind {
	case "in":
		return filepath.Join(m.incoming, key), nil
	case "tmp", "avatar":
		dir := filepath.Join(m.tmp, key)
		if kind == "avatar" {
			dir = filepath.Join(m.avatars, key)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		} else if len(entries) != 1 {
			return "", fmt.Errorf("file %q is incomplete", uri)
		}
		return filepath.Join(dir, entries[0].Name()), nil
	}
	return "", fmt.Errorf("unknown file %q", uri)
}

// Has reports whether the file is there. signal-cli also names files it couldn't fetch.
func (m *Media) Has(uri id.ContentURIString) bool {
	path, err := m.Path(uri)
	if err == nil {
		_, err = os.Stat(path)
	}
	return err == nil
}

// Discard deletes a passed-on file. Avatars stay.
func (m *Media) Discard(uri id.ContentURIString) {
	path, err := m.Path(uri)
	if err != nil {
		return
	}
	switch {
	case strings.Contains(string(uri), "/tmp-"):
		os.RemoveAll(filepath.Dir(path))
	case strings.Contains(string(uri), "/in-"):
		os.Remove(path)
	}
}

// Sweep deletes passed-on files that were never discarded, such as after an error.
func (m *Media) Sweep(olderThan time.Duration) {
	for _, dir := range []string{m.tmp, m.incoming} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > olderThan {
				os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
	}
}

// SweepPictures deletes contacts' and groups' pictures that nothing refers to any more.
// New ones stay for a day, as it takes a moment until something does.
func (m *Media) SweepPictures(used map[id.ContentURIString]bool) {
	entries, _ := os.ReadDir(m.avatars)
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && time.Since(info.ModTime()) > 24*time.Hour && !used[avatarURI(e.Name())] {
			os.RemoveAll(filepath.Join(m.avatars, e.Name()))
		}
	}
}

func avatarURI(key string) id.ContentURIString {
	return id.ContentURIString("mxc://" + server + "/avatar-" + key)
}

func (m *Media) Read(uri id.ContentURIString) ([]byte, error) {
	path, err := m.Path(uri)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxMedia+1))
	if err == nil && len(data) > maxMedia {
		err = errors.New("file is too large")
	}
	return data, err
}
