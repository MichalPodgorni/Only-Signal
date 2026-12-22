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

	"only-signal/internal/i18n"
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

// settingsFor lists what nobody but the owner can change.
func settingsFor(name string) []Item {
	t := i18n.T
	switch name {
	case "whatsapp":
		return []Item{
			{ID: "accounts-center", Text: t("Keep WhatsApp out of Accounts Center (also called Meta Account)"), Path: t("WhatsApp > Settings > Accounts Center. If it is linked, remove it.")},
			{ID: "backup", Text: t("Encrypt your chat backup, or turn it off"), Path: t("WhatsApp > Settings > Chats > Chat backup")},
			{ID: "ip", Text: t("Protect IP address in calls, and disable link previews"), Path: t("WhatsApp > Settings > Privacy > Advanced")},
			{ID: "contacts", Text: t("Take away contacts, location, microphone and camera access"), Path: t("Phone settings > Apps > WhatsApp > Permissions")},
		}
	case "messenger":
		return []Item{
			{ID: "partners", Text: t("Don't use activity from other businesses"), Path: t("Accounts Center > Ad preferences > Manage info"), URL: "https://accountscenter.facebook.com/ad_preferences"},
			{ID: "categories", Text: t("Turn off the categories used to reach you"), Path: t("Accounts Center > Ad preferences > Manage info"), URL: "https://accountscenter.facebook.com/ad_preferences"},
			{ID: "outside-ads", Text: t("Don't show ads from Meta outside its own apps"), Path: t("Accounts Center > Ad preferences > Manage info"), URL: "https://accountscenter.facebook.com/ad_preferences"},
			{ID: "contacts", Text: t("Stop contact uploads and delete the uploaded ones"), Path: t("Accounts Center > Your information and permissions"), URL: "https://accountscenter.facebook.com/info_and_permissions"},
			{ID: "active", Text: t("Turn off active status"), Path: t("Messenger > Settings > Active status")},
			{ID: "lookup", Text: t("Let nobody look you up by phone number or email"), Path: t("Facebook > Settings > How people find and contact you"), URL: "https://www.facebook.com/settings"},
		}
	case "instagram":
		return []Item{
			{ID: "partners", Text: t("Don't use activity from other businesses"), Path: t("Accounts Center > Ad preferences > Manage info"), URL: "https://accountscenter.instagram.com/ad_preferences"},
			{ID: "contacts", Text: t("Stop contact uploads and delete the uploaded ones"), Path: t("Accounts Center > Your information and permissions"), URL: "https://accountscenter.instagram.com/info_and_permissions"},
			{ID: "private", Text: t("Make the account private"), Path: t("Instagram > Settings > Account privacy"), URL: "https://www.instagram.com/accounts/who_can_see_your_content/"},
			{ID: "active", Text: t("Turn off activity status"), Path: t("Instagram > Settings > Messages and story replies")},
		}
	case "discord":
		return []Item{
			{ID: "improve", Text: t("Turn off: Use data to improve Discord"), Path: t("Discord > User Settings > Data & Privacy")},
			{ID: "personalize", Text: t("Turn off: Use data to personalize my Discord experience"), Path: t("Discord > User Settings > Data & Privacy")},
			{ID: "sponsored", Text: t("Turn off personalized sponsored content (Quests)"), Path: t("Discord > User Settings > Data & Privacy")},
			{ID: "clips", Text: t("Turn off: Allow my voice to be recorded in Clips"), Path: t("Discord > User Settings > Data & Privacy")},
			{ID: "activity", Text: t("Don't share what you are playing"), Path: t("Discord > User Settings > Activity Privacy")},
			{ID: "contacts", Text: t("Turn contact syncing off"), Path: t("Discord app > Settings > Connections > Contact Sync")},
		}
	case "telegram":
		return []Item{
			{ID: "phone", Text: t("Phone number: Nobody"), Path: t("Telegram > Settings > Privacy and Security")},
			{ID: "seen", Text: t("Last seen: Nobody"), Path: t("Telegram > Settings > Privacy and Security")},
			{ID: "p2p", Text: t("Calls > Peer-to-peer: Never (hides your IP address)"), Path: t("Telegram > Settings > Privacy and Security")},
			{ID: "contacts", Text: t("Delete synced contacts and turn syncing off"), Path: t("Telegram > Settings > Privacy and Security > Data settings")},
		}
	}
	return nil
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
	{i18n.N("Last seen"), types.PrivacySettingTypeLastSeen, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.LastSeen }},
	{i18n.N("Online"), types.PrivacySettingTypeOnline, types.PrivacySettingMatchLastSeen, func(s types.PrivacySettings) types.PrivacySetting { return s.Online }},
	{i18n.N("Profile photo"), types.PrivacySettingTypeProfile, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.Profile }},
	{i18n.N("About"), types.PrivacySettingTypeStatus, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.Status }},
	{i18n.N("Read receipts"), types.PrivacySettingTypeReadReceipts, types.PrivacySettingNone, func(s types.PrivacySettings) types.PrivacySetting { return s.ReadReceipts }},
	{i18n.N("Who can add you to groups"), types.PrivacySettingTypeGroupAdd, types.PrivacySettingContacts, func(s types.PrivacySettings) types.PrivacySetting { return s.GroupAdd }},
	{i18n.N("Calls from strangers"), types.PrivacySettingTypeCallAdd, types.PrivacySettingKnown, func(s types.PrivacySettings) types.PrivacySetting { return s.CallAdd }},
}

var valueNames = map[types.PrivacySetting]string{
	types.PrivacySettingAll: i18n.N("everyone"), types.PrivacySettingContacts: i18n.N("contacts"), types.PrivacySettingNone: i18n.N("nobody"),
	types.PrivacySettingKnown:            i18n.N("silenced"),
	types.PrivacySettingContactBlacklist: i18n.N("contacts, except some"), types.PrivacySettingContactAllowlist: i18n.N("some contacts"),
	types.PrivacySettingUndefined: i18n.N("unknown"),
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
		sw := Switch{Name: i18n.T(w.name), Now: i18n.T(valueNames[now]), Private: isPrivate(now, w.value)}
		if sw.Now == "" {
			sw.Now = string(now)
		}
		switch {
		case w.kind == types.PrivacySettingTypeReadReceipts && now == types.PrivacySettingAll:
			sw.Now = i18n.T("on")
		case w.kind == types.PrivacySettingTypeReadReceipts && now == types.PrivacySettingNone:
			sw.Now = i18n.T("off")
		case w.kind == types.PrivacySettingTypeCallAdd && now == types.PrivacySettingAll:
			sw.Now = i18n.T("ring")
		}
		out = append(out, sw)
	}
	return out
}

var errUntouched = i18n.Error("Nothing was changed")

var errNoSwitches = i18n.Error("this network doesn't let other programs change its settings")

func (a *App) whatsapp(ctx context.Context) (*whatsapp.WhatsAppClient, error) {
	login, err := a.login(ctx, "whatsapp")
	if err != nil {
		return nil, err
	}
	client, ok := login.Client.(*whatsapp.WhatsAppClient)
	if !ok || client.Client == nil || !client.Client.IsLoggedIn() {
		return nil, i18n.Errorf("%s is %w", DisplayNames["whatsapp"], errNotConnected)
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
			errs = append(errs, fmt.Errorf("%s: %w", i18n.T(w.name), err))
		}
	}
	after, err := a.switches(ctx, name, true)
	return after, errors.Join(append(errs, err)...)
}

func (a *App) checklist(ctx context.Context, name string) []Item {
	done := map[string]bool{}
	_ = json.Unmarshal([]byte(a.Hub.Store.Get(ctx, "checklist."+name)), &done)
	items := settingsFor(name)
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
		return i18n.Error("unknown setting")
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
	b.WriteString(i18n.T("Only you can change these:") + "\n")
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
		return i18n.T("%s only lets you change these yourself. Send settings %s for the list with links.", DisplayNames[name], shortName(name))
	}
	if errors.Is(err, errUntouched) {
		return err.Error()
	}
	text := switchLines(switches)
	if err != nil {
		text += "\n" + i18n.T("Not everything worked: %s", i18n.Library(err.Error()))
	}
	return strings.TrimSpace(text)
}
