package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	whatsapp "go.mau.fi/mautrix-whatsapp/pkg/connector"
	"go.mau.fi/whatsmeow/types"
)

// Switch is a privacy setting read from, and changeable on, the live account.
type Switch struct {
	Name    string `json:"name"`
	Now     string `json:"now"`
	Private bool   `json:"private"`
}

// Item is a setting the company only lets you change in its own app or site.
type Item struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Path string `json:"path"`
	URL  string `json:"url,omitempty"`
	Done bool   `json:"done"`
}

// SettingsURL is where the "Open settings" button goes. WhatsApp has no settings
// page on the web: its switches are in the panel, the rest are in the phone app.
var SettingsURL = map[string]string{
	"messenger": "https://accountscenter.facebook.com/",
	"instagram": "https://accountscenter.instagram.com/",
	"telegram":  "tg://settings/privacy",
	"discord":   "https://discord.com/channels/@me",
}

var checklists = map[string][]Item{
	"whatsapp": {
		{ID: "accounts-center", Text: "Keep WhatsApp out of Accounts Center (also called Meta Account)", Path: "WhatsApp > Settings > Accounts Center. If it is linked, remove it."},
		{ID: "backup", Text: "Encrypt your chat backup, or turn it off", Path: "WhatsApp > Settings > Chats > Chat backup"},
		{ID: "ip", Text: "Protect IP address in calls, and disable link previews", Path: "WhatsApp > Settings > Privacy > Advanced"},
		{ID: "contacts", Text: "Take away contacts, location, microphone and camera access", Path: "Phone settings > Apps > WhatsApp > Permissions"},
	},
	"messenger": {
		{ID: "partners", Text: "Don't use activity from other businesses", Path: "Accounts Center > Ad preferences > Manage info", URL: "https://accountscenter.facebook.com/ad_preferences"},
		{ID: "categories", Text: "Turn off the categories used to reach you", Path: "Accounts Center > Ad preferences > Manage info", URL: "https://accountscenter.facebook.com/ad_preferences"},
		{ID: "outside-ads", Text: "Don't show ads from Meta outside its own apps", Path: "Accounts Center > Ad preferences > Manage info", URL: "https://accountscenter.facebook.com/ad_preferences"},
		{ID: "contacts", Text: "Stop contact uploads and delete the uploaded ones", Path: "Accounts Center > Your information and permissions", URL: "https://accountscenter.facebook.com/info_and_permissions"},
		{ID: "active", Text: "Turn off active status", Path: "Messenger > Settings > Active status"},
		{ID: "lookup", Text: "Let nobody look you up by phone number or email", Path: "Facebook > Settings > How people find and contact you", URL: "https://www.facebook.com/settings"},
	},
	"instagram": {
		{ID: "partners", Text: "Don't use activity from other businesses", Path: "Accounts Center > Ad preferences > Manage info", URL: "https://accountscenter.instagram.com/ad_preferences"},
		{ID: "contacts", Text: "Stop contact uploads and delete the uploaded ones", Path: "Accounts Center > Your information and permissions", URL: "https://accountscenter.instagram.com/info_and_permissions"},
		{ID: "private", Text: "Make the account private", Path: "Instagram > Settings > Account privacy", URL: "https://www.instagram.com/accounts/who_can_see_your_content/"},
		{ID: "active", Text: "Turn off activity status", Path: "Instagram > Settings > Messages and story replies"},
	},
	"discord": {
		{ID: "improve", Text: "Turn off: Use data to improve Discord", Path: "Discord > User Settings > Data & Privacy"},
		{ID: "personalize", Text: "Turn off: Use data to personalize my Discord experience", Path: "Discord > User Settings > Data & Privacy"},
		{ID: "sponsored", Text: "Turn off personalized sponsored content (Quests)", Path: "Discord > User Settings > Data & Privacy"},
		{ID: "clips", Text: "Turn off: Allow my voice to be recorded in Clips", Path: "Discord > User Settings > Data & Privacy"},
		{ID: "activity", Text: "Don't share what you are playing", Path: "Discord > User Settings > Activity Privacy"},
		{ID: "contacts", Text: "Turn contact syncing off", Path: "Discord app > Settings > Connections > Contact Sync"},
	},
	"telegram": {
		{ID: "phone", Text: "Phone number: Nobody", Path: "Telegram > Settings > Privacy and Security"},
		{ID: "seen", Text: "Last seen: Nobody", Path: "Telegram > Settings > Privacy and Security"},
		{ID: "p2p", Text: "Calls > Peer-to-peer: Never (hides your IP address)", Path: "Telegram > Settings > Privacy and Security"},
		{ID: "contacts", Text: "Delete synced contacts and turn syncing off", Path: "Telegram > Settings > Privacy and Security > Data settings"},
	},
}

// The strictest value WhatsApp offers for each switch, except for two: group
// invites stay open to contacts, and who may message you is left alone, so that
// people can still reach you.
var whatsappPrivate = []struct {
	name  string
	kind  types.PrivacySettingType
	value types.PrivacySetting
	read  func(types.PrivacySettings) types.PrivacySetting
}{
	{"Last seen", types.PrivacySettingTypeLastSeen, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.LastSeen }},
	{"Online", types.PrivacySettingTypeOnline, types.PrivacySettingMatchLastSeen, func(s types.PrivacySettings) types.PrivacySetting { return s.Online }},
	{"Profile photo", types.PrivacySettingTypeProfile, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.Profile }},
	{"About", types.PrivacySettingTypeStatus, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.Status }},
	{"Read receipts", types.PrivacySettingTypeReadReceipts, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.ReadReceipts }},
	{"Who can add you to groups", types.PrivacySettingTypeGroupAdd, types.PrivacySettingContacts, func(s types.PrivacySettings) types.PrivacySetting { return s.GroupAdd }},
	{"Calls from strangers", types.PrivacySettingTypeCallAdd, types.PrivacySettingKnown, func(s types.PrivacySettings) types.PrivacySetting { return s.CallAdd }},
}

var valueNames = map[types.PrivacySetting]string{
	types.PrivacySettingAll: "everyone", types.PrivacySettingContacts: "contacts", types.PrivacySettingNone: "nobody",
	types.PrivacySettingKnown:            "silenced",
	types.PrivacySettingContactBlacklist: "contacts, except some", types.PrivacySettingContactAllowlist: "some contacts",
	types.PrivacySettingUndefined: "unknown",
}

// isPrivate is true for the wanted value and for anything stricter.
func isPrivate(now, wanted types.PrivacySetting) bool {
	switch now {
	case wanted, types.PrivacySettingNone:
		return true
	case types.PrivacySettingContactBlacklist, types.PrivacySettingContactAllowlist:
		return wanted == types.PrivacySettingContacts
	}
	return false
}

func whatsappSwitches(s types.PrivacySettings) []Switch {
	var out []Switch
	for _, w := range whatsappPrivate {
		now := w.read(s)
		if now == types.PrivacySettingMatchLastSeen {
			now = s.LastSeen
		}
		sw := Switch{Name: w.name, Now: valueNames[now], Private: isPrivate(now, w.value)}
		if sw.Now == "" {
			sw.Now = string(now)
		}
		switch {
		case w.kind == types.PrivacySettingTypeReadReceipts && now == types.PrivacySettingAll:
			sw.Now = "on"
		case w.kind == types.PrivacySettingTypeReadReceipts && now == types.PrivacySettingNone:
			sw.Now = "off"
		case w.kind == types.PrivacySettingTypeCallAdd && now == types.PrivacySettingAll:
			sw.Now = "ring"
		}
		out = append(out, sw)
	}
	return out
}

var errUntouched = errors.New("Nothing was changed")

var errNoSwitches = errors.New("this network doesn't let other programs change its settings")

func (a *App) whatsapp(ctx context.Context) (*whatsapp.WhatsAppClient, error) {
	login, err := a.login(ctx, "whatsapp")
	if err != nil {
		return nil, err
	}
	client, ok := login.Client.(*whatsapp.WhatsAppClient)
	if !ok || client.Client == nil || !client.Client.IsLoggedIn() {
		return nil, fmt.Errorf("WhatsApp is %w", errNotConnected)
	}
	return client, nil
}

func (a *App) switches(ctx context.Context, name string, fresh bool) ([]Switch, error) {
	if name != "whatsapp" {
		return nil, errNoSwitches
	}
	wa, err := a.whatsapp(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	settings, err := wa.Client.TryFetchPrivacySettings(ctx, fresh)
	if err != nil {
		return nil, err
	}
	return whatsappSwitches(*settings), nil
}

// harden sets every switch to its private value, then reads them back from the
// server so that what is reported is what is really set.
func (a *App) harden(ctx context.Context, name string) ([]Switch, error) {
	if name != "whatsapp" {
		return nil, errNoSwitches
	}
	wa, err := a.whatsapp(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUntouched, err)
	}
	before, err := wa.Client.TryFetchPrivacySettings(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUntouched, err)
	}
	current := *before
	var errs []error
	for _, w := range whatsappPrivate {
		if isPrivate(w.read(current), w.value) {
			continue // never loosen something that is already stricter
		}
		if _, err := wa.Client.SetPrivacySetting(ctx, w.kind, w.value); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", w.name, err))
		}
	}
	after, err := a.switches(ctx, name, true)
	return after, errors.Join(append(errs, err)...)
}

func (a *App) checklist(ctx context.Context, name string) []Item {
	done := map[string]bool{}
	_ = json.Unmarshal([]byte(a.Hub.Store.Get(ctx, "checklist."+name)), &done)
	items := append([]Item(nil), checklists[name]...)
	for i := range items {
		items[i].Done = done[items[i].ID]
	}
	return items
}

func (a *App) tick(ctx context.Context, name, item string, value bool) error {
	done := map[string]bool{}
	known := false
	for _, i := range a.checklist(ctx, name) {
		if i.ID == item {
			i.Done, known = value, true
		}
		if i.Done {
			done[i.ID] = true
		}
	}
	if !known {
		return errors.New("unknown setting")
	}
	raw, err := json.Marshal(done)
	if err != nil {
		return err
	}
	return a.Hub.Store.Set(ctx, "checklist."+name, string(raw))
}

func switchLines(switches []Switch) string {
	var b strings.Builder
	for _, s := range switches {
		mark := "⚠️"
		if s.Private {
			mark = "✅"
		}
		fmt.Fprintf(&b, "%s %s: %s\n", mark, s.Name, s.Now)
	}
	return b.String()
}

func (a *App) settingsText(ctx context.Context, name string) string {
	var b strings.Builder
	if switches, err := a.switches(ctx, name, true); err == nil {
		b.WriteString(switchLines(switches) + "\n")
	}
	b.WriteString("Only you can change these:\n")
	for _, item := range a.checklist(ctx, name) {
		mark := "◻️"
		if item.Done {
			mark = "✅"
		}
		b.WriteString(mark + " " + item.Text + "\n" + item.Path + "\n")
		if item.URL != "" {
			b.WriteString(item.URL + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

func (a *App) hardenText(ctx context.Context, name string) string {
	switches, err := a.harden(ctx, name)
	if errors.Is(err, errNoSwitches) {
		return DisplayNames[name] + " only lets you change these yourself. Send settings " + name + " for the list with links."
	}
	if errors.Is(err, errUntouched) {
		return err.Error()
	}
	text := switchLines(switches)
	if err != nil {
		text += "\nNot everything worked: " + err.Error()
	}
	return strings.TrimSpace(text)
}
