package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"

	"only-signal/internal/app"
	"only-signal/internal/config"
)

func testConfig(t *testing.T, listen string) *config.Config {
	cfg, err := config.Parse([]byte("networks: [whatsapp]"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir, cfg.Listen = t.TempDir(), listen
	return cfg
}

func TestOpenGivesTheBrowserAOneTimeCode(t *testing.T) {
	cfg := testConfig(t, "")
	token, err := app.NewPanelToken(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Hub.Store.Close()
	srv := httptest.NewServer(a.Handler(token))
	defer srv.Close()
	cfg.Listen = strings.TrimPrefix(srv.URL, "http://")

	link, err := panelLink(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(link, token) || !strings.HasPrefix(link, srv.URL+"/#") {
		t.Fatalf("link %q", link)
	}
	code := link[strings.Index(link, "#")+1:]
	for i, want := range []int{http.StatusOK, http.StatusUnauthorized} {
		resp, err := http.Post(srv.URL+"/api/session", "application/json", strings.NewReader(`{"code":"`+code+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("use %d of the link: %d, want %d", i+1, resp.StatusCode, want)
		}
	}
}

// Another program that took the port while the bridge was off must not get the
// password, and the browser must not be sent to it.
func TestOpenDoesNotTrustWhoeverHasThePort(t *testing.T) {
	var sawPassword atomic.Bool
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawPassword.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"proof":"0000","code":"trap"}`))
	}))
	defer impostor.Close()
	cfg := testConfig(t, strings.TrimPrefix(impostor.URL, "http://"))
	if _, err := app.NewPanelToken(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	if link, err := panelLink(cfg); err == nil || !strings.Contains(err.Error(), "another program") {
		t.Fatalf("opened %q, %v", link, err)
	}
	if sawPassword.Load() {
		t.Fatal("the password was sent to another program")
	}
}

func TestOpenSaysWhenNothingRuns(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t, l.Addr().String())
	l.Close()
	if _, err := panelLink(cfg); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Fatalf("got %v", err) // no password file yet
	}
	if _, err := app.NewPanelToken(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := panelLink(cfg); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Fatalf("got %v", err) // a password from before, but nothing listening
	}
}
