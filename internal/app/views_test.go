package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
	"maunium.net/go/mautrix/bridgev2"
)

// What the panel is told to show for each step of a login.
func TestLoginViews(t *testing.T) {
	show := func(kind bridgev2.LoginDisplayType, data string) loginView {
		s := loginSession{step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeDisplayAndWait,
			DisplayAndWaitParams: &bridgev2.LoginDisplayAndWaitParams{Type: kind, Data: data}}}
		return s.view()
	}
	if v := show(bridgev2.LoginDisplayTypeCode, "WXYZ-1234"); v.State != "code" || v.Code != "WXYZ-1234" {
		t.Errorf("code: %+v", v)
	}
	if v := show(bridgev2.LoginDisplayTypeNothing, ""); v.State != "wait" {
		t.Errorf("nothing to show: %+v", v)
	}
	v := show(bridgev2.LoginDisplayTypeQR, "2@secret")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v.Image, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if img, err := png.Decode(bytes.NewReader(raw)); v.State != "qr" || err != nil || img.Bounds().Dx() != 320 {
		t.Errorf("QR code: %s, %v", v.State, err)
	}
	form := loginSession{step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, UserInputParams: &bridgev2.LoginUserInputParams{
		Fields: []bridgev2.LoginInputDataField{{Type: bridgev2.LoginInputFieldTypePassword, ID: "pw"}, {Type: bridgev2.LoginInputFieldTypePhoneNumber, ID: "phone"}}}}}
	if v := form.view(); v.State != "form" || len(v.Fields) != 2 || !v.Fields[0].Secret || v.Fields[1].Secret {
		t.Errorf("form: %+v", v)
	}
	for want, s := range map[string]*loginSession{
		"wait": {}, "done": {step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}}, "error": {err: errors.New("wrong code"), busy: true},
	} {
		if v := s.view(); v.State != want {
			t.Errorf("%s: %+v", want, v)
		}
	}
	if v := (&loginSession{step: &bridgev2.LoginStep{Type: "something new"}}).view(); v.State != "error" || !strings.Contains(v.Error, "another one") {
		t.Errorf("unknown step: %+v", v)
	}
}

func TestPrivacySwitches(t *testing.T) {
	const (
		all, none, contacts = types.PrivacySettingAll, types.PrivacySettingNone, types.PrivacySettingContacts
		except, some        = types.PrivacySettingContactBlacklist, types.PrivacySettingContactAllowlist
	)
	for _, c := range []struct {
		now, wanted types.PrivacySetting
		want        bool
	}{
		{all, none, false}, {contacts, none, false}, {except, none, false}, {some, none, false}, {none, none, true},
		{all, contacts, false}, {contacts, contacts, true}, {except, contacts, true}, {some, contacts, true}, {none, contacts, true},
		{types.PrivacySettingUndefined, none, false}, {types.PrivacySettingUndefined, contacts, false},
	} {
		if got := isPrivate(c.now, c.wanted); got != c.want {
			t.Errorf("%q when %q is wanted: %v", c.now, c.wanted, got)
		}
	}
	open := types.PrivacySettings{LastSeen: all, Online: all, Profile: contacts, Status: all, ReadReceipts: all, GroupAdd: contacts, CallAdd: all}
	want := "⚠️ Last seen: everyone\n⚠️ Online: everyone\n⚠️ Profile photo: contacts\n⚠️ About: everyone\n⚠️ Read receipts: on\n" +
		"✅ Who can add you to groups: contacts\n⚠️ Calls from strangers: ring\n"
	if got := switchLines(whatsappSwitches(open)); got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
	if got := whatsappSwitches(types.PrivacySettings{LastSeen: "brand_new"})[0]; got.Now != "brand_new" || got.Private {
		t.Errorf("a value WhatsApp added later: %+v", got)
	}
}

func TestHardeningNeedsAConnection(t *testing.T) {
	r := newRig(t)
	if got := r.app.hardenText(context.Background(), "whatsapp"); !strings.HasPrefix(got, "Nothing was changed: ") {
		t.Errorf("got %q", got)
	}
}

func TestLinkingByQRCode(t *testing.T) {
	r := newRig(t)
	r.connect()
	offer := func(link string) error {
		r.signal.mu.Lock()
		r.signal.link = link
		r.signal.mu.Unlock()
		return r.app.linkSignal(context.Background())
	}
	if err := offer("https://evil.example"); err == nil {
		t.Error("a link that isn't Signal's was accepted")
	}
	if err := offer("sgnl://linkdevice?uuid=1"); err != nil {
		t.Fatal(err)
	}
	if p := r.signal.next(t, "finishLink").Params; p["deviceLinkUri"] != "sgnl://linkdevice?uuid=1" {
		t.Fatalf("finishLink: %v", p)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.app.mu.Lock()
		uri, problem := r.app.linkURI, r.app.linkErr
		r.app.mu.Unlock()
		if problem != "" || time.Now().After(deadline) {
			t.Fatalf("still showing %q, problem %q", uri, problem)
		} else if uri == "" {
			break
		}
	}
}
