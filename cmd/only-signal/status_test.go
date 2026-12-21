package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"only-signal/internal/app"
)

func TestStatusOfARunningBridge(t *testing.T) {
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
	var out bytes.Buffer
	if err := printStatus(cfg, true, &out); !errors.Is(err, errUnhealthy) {
		t.Fatalf("a bridge without an account counted as healthy: %v", err)
	}
	var r report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || !r.Running || r.OK || !strings.HasPrefix(r.Signal, "not set up") {
		t.Fatalf("%s %v", out.String(), err)
	}
}

func TestStatusWhenNothingRuns(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t, l.Addr().String())
	l.Close()
	var out bytes.Buffer
	if err := printStatus(cfg, true, &out); !errors.Is(err, app.ErrNotRunning) || !strings.Contains(out.String(), `"running":false`) {
		t.Fatalf("%q %v", out.String(), err)
	}
}

func TestReportLeavesOutPrivateThings(t *testing.T) {
	st := &app.State{HasAccount: true, Paired: true, Account: "+48111222333", PairCode: "SECRETXX", Networks: nil}
	raw, err := json.Marshal(makeReport(st))
	if err != nil || strings.Contains(string(raw), "48111222333") || strings.Contains(string(raw), "SECRETXX") {
		t.Fatalf("%s %v", raw, err)
	}
	if !makeReport(st).OK {
		t.Error("a working bridge without networks is not a fault")
	}
	st.Blocked = "captcha"
	if r := makeReport(st); r.OK || !strings.Contains(r.Signal, "captcha") {
		t.Errorf("%+v", r)
	}
}

func TestNoInternetIsNotTheSameAsNotSetUp(t *testing.T) {
	r := makeReport(&app.State{HasAccount: true, Paired: true, AccountAway: true})
	if r.OK || !strings.Contains(r.Signal, "internet") || strings.Contains(r.Signal, "not set up") {
		t.Errorf("%+v", r)
	}
}

func TestWhichNetworksCountAsAFault(t *testing.T) {
	for network, ok := range map[string]bool{
		`{"loggedIn":true,"status":{"connected":true}}`:   true,
		`{"loggedIn":true,"status":{"connected":false}}`:  false,
		`{"loggedIn":false,"status":{"connected":false}}`: true, // never connected
		`{"loggedIn":false,"status":{"failed":true}}`:     false,
	} {
		var st app.State
		if err := json.Unmarshal([]byte(`{"hasAccount":true,"paired":true,"networks":[`+network+`]}`), &st); err != nil {
			t.Fatal(err)
		}
		if got := makeReport(&st).OK; got != ok {
			t.Errorf("%s: healthy is %v, want %v", network, got, ok)
		}
	}
}
