package front

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"maunium.net/go/mautrix/bridgev2"
)

// Big files go through the disk, and may be swapped for a converted copy on the way.
func TestFileTransfers(t *testing.T) {
	dir, ctx := t.TempDir(), context.Background()
	media, err := NewMedia(dir, filepath.Join(dir, "signal"))
	if err != nil {
		t.Fatal(err)
	}
	i := &intent{c: &Connector{Hub: &Hub{Media: media}}}
	converted := filepath.Join(dir, "converted")
	if err := os.WriteFile(converted, []byte("small"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, replacement, want string }{{"a.ogg", "", "the long original"}, {"../b.mp4", converted, "small"}} {
		uri, _, err := i.UploadMediaStream(ctx, "!room", 0, true, func(f io.Writer) (*bridgev2.FileStreamResult, error) {
			_, err := io.WriteString(f, "the long original")
			return &bridgev2.FileStreamResult{FileName: c.name, ReplacementFile: c.replacement}, err
		})
		if err != nil {
			t.Fatal(err)
		}
		if path, _ := media.Path(uri); filepath.Dir(filepath.Dir(path)) != media.tmp {
			t.Errorf("%s was saved at %s", c.name, path)
		}
		err = i.DownloadMediaToFile(ctx, uri, nil, false, func(f *os.File) error {
			if got, err := io.ReadAll(f); string(got) != c.want || err != nil {
				t.Errorf("%s: %q, %v", c.name, got, err)
			}
			if _, err := f.WriteString("x"); err == nil {
				t.Error("a file opened for reading could be changed")
			}
			return nil
		})
		if err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(converted); err == nil {
		t.Error("the converted copy was left behind")
	}
	broken := errors.New("connection lost")
	if _, _, err := i.UploadMediaStream(ctx, "!room", 0, false, func(io.Writer) (*bridgev2.FileStreamResult, error) { return nil, broken }); !errors.Is(err, broken) {
		t.Errorf("a failed download gave %v", err)
	}
	if left, _ := os.ReadDir(media.tmp); len(left) != 2 {
		t.Errorf("%d folders, want the 2 good files only", len(left))
	}
}
