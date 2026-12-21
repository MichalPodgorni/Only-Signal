package front

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"
)

func TestSweepDeletesOnlyOldLeftovers(t *testing.T) {
	dir := t.TempDir()
	m, err := NewMedia(dir, filepath.Join(dir, "signal"))
	if err != nil {
		t.Fatal(err)
	}
	save := func(avatar, old bool) id.ContentURIString {
		uri, err := m.Save(avatar, "a.jpg", func(f *os.File) (string, error) { return "", nil })
		if err != nil {
			t.Fatal(err)
		}
		if path, err := m.Path(uri); err != nil {
			t.Fatal(err)
		} else if before := time.Now().Add(-2 * time.Hour); old {
			if err := os.Chtimes(filepath.Dir(path), before, before); err != nil {
				t.Fatal(err)
			}
		}
		return uri
	}
	stale, fresh, avatar := save(false, true), save(false, false), save(true, true)
	m.Sweep(time.Hour)
	for uri, want := range map[id.ContentURIString]bool{stale: false, fresh: true, avatar: true} {
		if _, err := m.Path(uri); (err == nil) != want {
			t.Errorf("%s kept: %v, want %v", uri, err == nil, want)
		}
	}
}
