package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"only-signal/internal/signalcli"
)

func TestCleanNumber(t *testing.T) {
	for in, want := range map[string]string{
		"+48123456789": "+48123456789", " +48 123-456-789 ": "+48123456789", "+1 (555) 010.9999": "+15550109999",
		"0048 123 456 789": "+48123456789", "\u202a+48\u00a0123456789\u202c": "+48123456789", // copied from a contact card
		"123456789": "", "": "", "+": "", "+0123456789": "", "+48 12a 456 789": "", "+1234567890123456": "", "48123456789": "",
	} {
		got, err := cleanNumber(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("cleanNumber(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestCleanCode(t *testing.T) {
	for in, want := range map[string]string{"123-456": "123456", " 123 456 ": "123456", "012345": "012345", "12345": "", "1234567": "", "abcdef": "", "": ""} {
		got, err := cleanCode(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("cleanCode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

// The messages are the ones in signal-cli 0.14.11.
func TestRegisterErrorsAreForPeople(t *testing.T) {
	for in, want := range map[string]string{
		"Captcha required for verification, use --captcha CAPTCHA\nTo get the token, go to https://x\nAfter solving":                      "wants a captcha first",
		"Invalid captcha given.\nNext Captcha may be provided at 2026-12-20T14:00":                                                        "solve a new one and paste its link straight away. Next Captcha may be provided at 2026-12-20T14:00.",
		"Rate limit reached\nNext attempt may be tried at 2026-12-20T14:00":                                                               "wait before trying again. Next attempt may be tried at 2026-12-20T14:00.",
		"Failed to register: x: Before requesting voice verification you need to request SMS verification and wait a minute.":             "ask for an SMS first",
		"Verification failed! This number is locked with a pin. Hours remaining until reset: 12\nUse '--pin PIN_CODE' to specify the PIN": "in hours: 12",
		"Verification failed! Invalid pin, tries remaining: 3":                                                                            "tries remaining: 3",
		"Something new": "Something new",
	} {
		got := registerError(fmt.Errorf("signal-cli register: %w", &signalcli.RPCError{Code: -1, Message: in})).Error()
		if !strings.Contains(got, want) || strings.Contains(got, "--") {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
	if err := registerError(signalcli.ErrNotRunning); !errors.Is(err, signalcli.ErrNotRunning) {
		t.Errorf("got %v", err)
	}
	if registerError(nil) != nil {
		t.Error("success became an error")
	}
}

func TestPanelRegistersACleanNumber(t *testing.T) {
	r := newRig(t)
	h := r.app.Handler("secret")
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Host = "127.0.0.1:8377"
		req.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if w := post("/api/signal/register", `{"number":"+48 123 456 789","captcha":" signalcaptcha://x "}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := r.signal.next(t, "register").Params; p["account"] != "+48123456789" || p["captcha"] != "signalcaptcha://x" || p["voice"] != false {
		t.Fatalf("register: %v", p)
	}
	if w := post("/api/signal/verify", `{"number":"0048123456789","code":"123-456"}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := r.signal.next(t, "verify").Params; p["account"] != "+48123456789" || p["verificationCode"] != "123456" || p["pin"] != nil {
		t.Fatalf("verify: %v", p)
	}
	for path, body := range map[string]string{"/api/signal/register": `{"number":"123"}`, "/api/signal/verify": `{"number":"+48123456789","code":"12"}`} {
		if w := post(path, body); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s accepted %s", path, body)
		}
	}
}
