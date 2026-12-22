// Package fetch downloads the programs only-signal needs, and unpacks them only if
// they are exactly the files this version was made for.
package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"only-signal/internal/i18n"
)

// Archive is a .zip or .tar.gz with everything inside one top folder.
type Archive struct{ Name, URL, SHA256 string }

// Ensure returns the folder with the unpacked archive, downloading it if needed.
func (a Archive) Ensure(ctx context.Context, dir string, downloading func()) (string, error) {
	final := filepath.Join(dir, a.Name)
	if _, err := os.Stat(final); err == nil {
		return final, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	downloading()
	tmp, err := os.MkdirTemp(dir, ".new-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "archive")
	if err = a.download(ctx, file); err != nil {
		return "", i18n.Errorf("downloading %s: %w", a.Name, err)
	}
	out := filepath.Join(tmp, "out")
	if err = os.Mkdir(out, 0o700); err != nil {
		return "", err
	}
	if strings.HasSuffix(a.URL, ".zip") {
		err = unzip(file, out)
	} else {
		err = untar(file, out)
	}
	if err != nil {
		return "", i18n.Errorf("unpacking %s: %w", a.Name, err)
	}
	// Only a complete folder ever gets the final name.
	return final, os.Rename(out, final)
}

func (a Archive) download(ctx context.Context, file string) (err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return i18n.Errorf("the server answered %s", resp.Status)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), resp.Body)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != a.SHA256 {
		return i18n.Errorf("this is not the expected file (checksum %s)", got)
	}
	return nil
}

func unzip(file, out string) error {
	r, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, e := range r.File {
		if !e.Mode().IsRegular() {
			continue
		}
		src, err := e.Open()
		if err != nil {
			return err
		}
		err = write(out, e.Name, src, e.Mode())
		if err = errors.Join(err, src.Close()); err != nil {
			return err
		}
	}
	return nil
}

func untar(file, out string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	r := tar.NewReader(gz)
	for {
		e, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if e.Typeflag != tar.TypeReg {
			continue
		}
		if err = write(out, e.Name, r, e.FileInfo().Mode()); err != nil {
			return err
		}
	}
}

// write puts one file in place, leaving out the archive's top folder.
func write(out, name string, src io.Reader, mode os.FileMode) error {
	clean := path.Clean(name)
	_, rest, ok := strings.Cut(clean, "/")
	local := filepath.FromSlash(rest)
	if !ok || !filepath.IsLocal(filepath.FromSlash(clean)) || !filepath.IsLocal(local) {
		return fmt.Errorf("unexpected file name %q", name)
	}
	target := filepath.Join(out, local)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600|mode.Perm()&0o100)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	return errors.Join(err, f.Close())
}
