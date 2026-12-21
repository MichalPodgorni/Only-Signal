package fetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func zipped(t *testing.T, name string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("hello"))
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func tarred(t *testing.T, name string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 5, Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("hello"))
	_ = w.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestEnsure(t *testing.T) {
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	for _, c := range []struct {
		label, url string
		body       []byte
		sum        string
		ok         bool
	}{
		{"zip", "/a.zip", zipped(t, "top/lib/x.jar"), "", true},
		{"tar", "/a.tar.gz", tarred(t, "top/lib/x.jar"), "", true},
		{"changed file", "/a.zip", zipped(t, "top/lib/x.jar"), sum([]byte("other")), false},
		{"zip escape", "/a.zip", zipped(t, "top/../../x.jar"), "", false},
		{"tar escape", "/a.tar.gz", tarred(t, "../../x.jar"), "", false},
	} {
		t.Run(c.label, func(t *testing.T) {
			hits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits++; _, _ = w.Write(c.body) }))
			defer srv.Close()
			if c.sum == "" {
				c.sum = sum(c.body)
			}
			dir := t.TempDir()
			a := Archive{Name: "thing", URL: srv.URL + c.url, SHA256: c.sum}
			for range 2 {
				got, err := a.Ensure(context.Background(), dir, func() {})
				if (err == nil) != c.ok {
					t.Fatalf("got error %v", err)
				}
				if c.ok {
					if raw, err := os.ReadFile(filepath.Join(got, "lib", "x.jar")); err != nil || string(raw) != "hello" {
						t.Fatalf("got %q, %v", raw, err)
					}
				}
			}
			if c.ok && hits != 1 {
				t.Errorf("downloaded %d times", hits)
			}
			entries, _ := os.ReadDir(dir)
			if want := map[bool]int{true: 1}[c.ok]; len(entries) != want {
				t.Errorf("left behind %v", entries)
			}
		})
	}
}
