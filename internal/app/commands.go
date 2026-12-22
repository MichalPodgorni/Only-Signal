package app

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/provisionutil"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/front"
	"only-signal/internal/i18n"
)

var helpText = i18n.N(`Send these to me:

status
Which networks are connected

find anna
Search your contacts on every network (find wa anna searches only one)

chat wa +48123456789
Open a chat (a name also works if only one contact matches)

call wa anna
Send them a link to talk in the browser

chats
Every chat that has a Signal group (chats wa anna narrows it down)

show anna
Bring back a chat you hid with /hide (show alone lists them)

settings wa
Privacy settings, and where to change them

private wa
Turn off everything that can be turned off

Networks: wa (WhatsApp), fb (Messenger), ig (Instagram), tg (Telegram), dc (Discord)

Inside a chat, just write. Send /help there for what else it can do.`)

var roomHelpText = i18n.N(`Only you see this. In this chat you can send:

/call
Send them a link to talk in the browser

/who
Who is in this chat

/name Anna from work
Your own name for this chat. The others don't see it. /name alone undoes it

/hide
Stop showing this chat in Signal. Its messages stay in the original app

Anything else is sent as a message.`)

// polishCommands work as well while the bridge speaks Polish. They are written without
// accents, as many people type that way.
var polishCommands = map[string]string{
	"pomoc": "help", "szukaj": "find", "czat": "chat", "zadzwon": "call", "czaty": "chats", "pokaz": "show",
	"ustawienia": "settings", "prywatnie": "private", "kto": "who", "nazwa": "name", "ukryj": "hide",
}

// commandFor finds out which command a word stands for. The English ones always work.
func commandFor(word string) string {
	word = strings.ToLower(word)
	if i18n.Language() == "pl" {
		if command, ok := polishCommands[i18n.Plain(word)]; ok {
			return command
		}
	}
	return word
}

var shortNames = map[string]string{
	"wa": "whatsapp", "fb": "messenger", "ig": "instagram", "tg": "telegram", "dc": "discord", "facebook": "messenger",
}

// shortName is what to type for a network.
func shortName(name string) string {
	return strings.ToLower(front.Labels[name])
}

func parseNetwork(word string) (string, bool) {
	word = strings.ToLower(word)
	if full, ok := shortNames[word]; ok {
		word = full
	}
	_, ok := DisplayNames[word]
	return word, ok
}

func (a *App) handleControl(ctx context.Context, text string) {
	// Looking up contacts can take a while; don't hold up other messages.
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		a.tell(ctx, a.control(ctx, text))
	}()
}

func (a *App) control(ctx context.Context, text string) string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return i18n.T(helpText)
	}
	typed := strings.ToLower(strings.TrimPrefix(words[0], "/"))
	command := commandFor(typed)
	switch command {
	case "status":
		return a.statusText(ctx)
	case "chats":
		return a.chatsText(ctx, words[1:])
	case "show":
		return a.showText(ctx, words[1:])
	case "find", "chat", "call", "settings", "private":
	default:
		return i18n.T(helpText)
	}
	if len(words) < 2 {
		return i18n.T("Which network? For example: %s wa", typed)
	}
	name, ok := parseNetwork(words[1])
	if !ok && command == "find" {
		return a.findEverywhere(ctx, strings.Join(words[1:], " "))
	}
	if !ok {
		return i18n.T("I don't know the network %s. Use wa, fb, ig, tg or dc.", words[1])
	}
	who := strings.Join(words[2:], " ")
	switch command {
	case "settings":
		return a.settingsText(ctx, name)
	case "private":
		return a.hardenText(ctx, name)
	}
	if who == "" {
		return i18n.T("Who? For example: %s %s anna", typed, words[1])
	}
	if command == "find" {
		people, err := a.search(ctx, name, who)
		if err != nil {
			return i18n.T("Search failed: %s", i18n.Library(err.Error()))
		}
		return listPeople(people, who)
	}
	room, err := a.openChat(ctx, name, who)
	if err != nil {
		return i18n.T("Couldn't open the chat: %s", i18n.Library(err.Error()))
	}
	if command == "call" {
		if err = a.sendCallLink(ctx, room); err != nil {
			return i18n.T("Couldn't send the call link: %s", err)
		}
		return i18n.T("Call link sent. It's in the chat with %s.", room.Title())
	}
	return i18n.T("The chat with %s is in your Signal chat list.", room.Title())
}

func (a *App) statusText(ctx context.Context) string {
	var lines []string
	for _, name := range a.switchedOn() {
		st := a.networkStatus(ctx, name)
		lines = append(lines, DisplayNames[name]+": "+st.Text)
	}
	return strings.Join(lines, "\n")
}

// pickRooms narrows chats down by network, name or both: "wa anna", "wa", "anna".
func pickRooms(rooms []*front.Room, words []string) []*front.Room {
	only := ""
	if len(words) > 0 {
		if name, ok := parseNetwork(words[0]); ok {
			only, words = name, words[1:]
		}
	}
	query := strings.ToLower(strings.Join(words, " "))
	return slices.DeleteFunc(slices.Clone(rooms), func(r *front.Room) bool {
		return only != "" && r.Network != only || !strings.Contains(strings.ToLower(r.Title()), query)
	})
}

func listRooms(rooms []*front.Room) string {
	var lines []string
	for _, r := range rooms {
		lines = append(lines, "• "+r.Title()+" · "+front.Labels[r.Network])
	}
	slices.SortFunc(lines, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return shorten(lines, 50)
}

// showText brings hidden chats back, or lists them when none is named.
func (a *App) showText(ctx context.Context, words []string) string {
	hidden, err := a.Hub.Store.HiddenRooms(ctx)
	if err != nil {
		return i18n.T("Couldn't read the list of chats: %s", err)
	} else if len(hidden) == 0 {
		return i18n.T("No chat is hidden. Send /hide inside a chat to hide it.")
	}
	found := pickRooms(hidden, words)
	if len(words) == 0 {
		return i18n.T("Hidden chats:\n%s\nBring one back with: show name", listRooms(found))
	} else if len(found) == 0 {
		return i18n.T("No hidden chat matches. These are hidden:\n%s", listRooms(hidden))
	}
	if len(found) > 1 {
		query := words
		if _, ok := parseNetwork(words[0]); ok {
			query = words[1:]
		}
		exact := slices.DeleteFunc(slices.Clone(found), func(r *front.Room) bool { return !strings.EqualFold(r.Title(), strings.Join(query, " ")) })
		if len(exact) == 0 {
			return i18n.T("More than one hidden chat matches:\n%s", listRooms(found))
		}
		found = exact // chats with the very same name can't be told apart, so all of them
	}
	for _, r := range found {
		if err = a.Hub.Unhide(ctx, r.ID); err == nil {
			err = a.Hub.EnsureGroup(ctx, r.ID)
		}
		if err != nil {
			return i18n.T("Couldn't bring back %s: %s", r.Title(), err)
		}
	}
	return i18n.T("Back in your Signal chat list:\n%s", listRooms(found))
}

// chatsText lists the open chats, for all networks or one, optionally by name.
func (a *App) chatsText(ctx context.Context, words []string) string {
	rooms, err := a.Hub.Store.OpenRooms(ctx)
	if err != nil {
		return i18n.T("Couldn't read the list of chats: %s", err)
	}
	more := ""
	if hidden, err := a.Hub.Store.HiddenRooms(ctx); err == nil && len(hidden) > 0 {
		more = "\n" + i18n.T("%d hidden. Send show to list them.", len(hidden))
	}
	found := pickRooms(rooms, words)
	if len(found) == 0 && len(rooms) > 0 {
		return i18n.T("None of your chats match. Send chats to see all of them.") + more
	} else if len(found) == 0 {
		return i18n.T("No chats yet. One appears when somebody writes to you, or when you send: chat wa anna") + more
	}
	return listRooms(found) + more
}

// shorten joins lines, but says how many there are beyond the limit.
func shorten(lines []string, limit int) string {
	if len(lines) > limit {
		lines = append(slices.Clone(lines[:limit]), i18n.T("and %d more", len(lines)-limit))
	}
	return strings.Join(lines, "\n")
}

type person struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Identifiers []string `json:"identifiers"`
}

func (p person) String() string {
	name := front.CleanName(p.Name) // a name with line breaks could fake extra entries
	if name == "" {
		name = i18n.T("Unknown")
	}
	var numbers []string
	for _, ident := range p.Identifiers {
		if _, val, ok := strings.Cut(ident, ":"); ok {
			numbers = append(numbers, val)
		}
	}
	if len(numbers) == 0 {
		return name
	}
	return name + " (" + strings.Join(numbers, ", ") + ")"
}

func listPeople(people []person, query string) string {
	if len(people) == 0 {
		return i18n.T("Nobody found for %s.", query)
	}
	var lines []string
	for i, p := range people {
		if i == 15 {
			lines = append(lines, i18n.T("and %d more", len(people)-i))
			break
		}
		lines = append(lines, "• "+p.String())
	}
	return strings.Join(lines, "\n")
}

func toPeople(resp []*provisionutil.RespResolveIdentifier) []person {
	people := make([]person, 0, len(resp))
	for _, r := range resp {
		people = append(people, person{string(r.ID), r.Name, r.Identifiers})
	}
	return people
}

func filterPeople(people []person, query string) []person {
	query = strings.ToLower(query)
	return slices.DeleteFunc(people, func(p person) bool {
		return !strings.Contains(strings.ToLower(p.Name), query)
	})
}

// contacts searches the address book only. The network isn't told the query.
func contacts(ctx context.Context, login *bridgev2.UserLogin, query string) ([]person, error) {
	if _, ok := login.Client.(bridgev2.ContactListingNetworkAPI); !ok {
		return nil, nil
	}
	resp, err := provisionutil.GetContactList(ctx, login)
	if err != nil {
		return nil, err
	}
	return filterPeople(toPeople(resp.Contacts), query), nil
}

// findEverywhere looks through the address books of all connected networks. It never
// searches on the networks themselves, as that would tell each one who you look for.
func (a *App) findEverywhere(ctx context.Context, query string) string {
	networks := a.switchedOn()
	answers := make([]string, len(networks))
	var wg sync.WaitGroup
	for i, name := range networks {
		login, err := a.login(ctx, name)
		if err != nil {
			continue // not connected
		}
		if _, ok := login.Client.(bridgev2.ContactListingNetworkAPI); !ok {
			answers[i] = DisplayNames[name] + "\n" + i18n.T("Has no contact list I can look through. Send: find %s %s", shortName(name), query)
			continue
		}
		wg.Go(func() {
			people, err := contacts(ctx, login, query)
			if err != nil {
				answers[i] = DisplayNames[name] + "\n" + i18n.T("Search failed: %s", i18n.Library(err.Error()))
			} else {
				answers[i] = DisplayNames[name] + "\n" + listPeople(people, query)
			}
		})
	}
	wg.Wait()
	answers = slices.DeleteFunc(answers, func(s string) bool { return s == "" })
	if len(answers) == 0 {
		return i18n.T("No network is connected yet. Connect one in the control panel on your computer.")
	}
	return strings.Join(answers, "\n\n")
}

func (a *App) search(ctx context.Context, name, query string) ([]person, error) {
	login, err := a.login(ctx, name)
	if err != nil {
		return nil, err
	}
	// The address book is searched first: that way the query usually stays here.
	if found, err := contacts(ctx, login, query); err == nil && len(found) > 0 {
		return found, nil
	}
	if _, ok := login.Client.(bridgev2.UserSearchingNetworkAPI); ok {
		resp, err := provisionutil.SearchUsers(ctx, login, query)
		if err != nil {
			return nil, err
		}
		return toPeople(resp.Results), nil
	}
	return nil, nil
}

var phoneLike = regexp.MustCompile(`^\+?[0-9][0-9 ()./-]{5,}$`)

func (a *App) openChat(ctx context.Context, name, who string) (*front.Room, error) {
	login, err := a.login(ctx, name)
	if err != nil {
		return nil, err
	}
	identifier := who
	if phoneLike.MatchString(who) {
		identifier = strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' || r == '+' {
				return r
			}
			return -1
		}, who)
	} else if !strings.HasPrefix(who, "@") {
		people, err := a.search(ctx, name, who)
		if err != nil {
			return nil, err
		}
		exact := slices.DeleteFunc(slices.Clone(people), func(p person) bool { return !strings.EqualFold(p.Name, who) })
		if len(exact) == 1 {
			people = exact
		}
		switch len(people) {
		case 0:
			return nil, i18n.Error("nobody found with that name")
		case 1:
			identifier = people[0].ID
		default:
			return nil, i18n.Errorf("more than one person matches:\n%s", listPeople(people, who))
		}
	}
	resp, err := provisionutil.ResolveIdentifier(ctx, login, identifier, true)
	if err != nil {
		return nil, err
	} else if resp == nil || resp.DMRoomID == "" {
		return nil, i18n.Errorf("%s has no account for %s", DisplayNames[name], who)
	}
	if err = a.Hub.Unhide(ctx, resp.DMRoomID); err != nil {
		return nil, err
	}
	if err = a.Hub.EnsureGroup(ctx, resp.DMRoomID); err != nil {
		return nil, err
	}
	return a.Hub.Store.Room(ctx, resp.DMRoomID)
}

func (a *App) handleRoomCommand(ctx context.Context, room *front.Room, text string) bool {
	typed, rest, _ := strings.Cut(text, " ")
	command := commandFor(strings.TrimPrefix(typed, "/"))
	var run func(ctx context.Context) error
	switch {
	case command == "name":
		run = func(ctx context.Context) error { return a.Hub.Rename(ctx, room.ID, rest) }
	case rest != "":
		return false // "/who is that?" is meant for them
	case command == "call":
		run = func(ctx context.Context) error { return a.sendCallLink(ctx, room) }
	case command == "who":
		run = func(ctx context.Context) error {
			text, err := a.whoText(ctx, room)
			if err == nil {
				_, err = a.Hub.Say(ctx, room, text)
			}
			return err
		}
	case command == "hide":
		run = func(ctx context.Context) error {
			if err := a.Hub.Hide(ctx, room.ID); err != nil {
				return err
			}
			a.tell(ctx, i18n.T("%s · %s is hidden. You can delete its group. New messages stay in the original app, and you won't be told about them here. To undo this, send me: show %[1]s", room.Title(), front.Labels[room.Network]))
			return nil
		}
	case command == "help":
		run = func(ctx context.Context) error {
			_, err := a.Hub.Say(ctx, room, i18n.T(roomHelpText))
			return err
		}
	default:
		return false
	}
	go func() {
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := run(runCtx); err != nil {
			a.Log.Err(err).Str("command", command).Msg("Command failed")
			a.Hub.Warn(ctx, room, i18n.T("%s didn't work: %s", typed, i18n.Library(err.Error())))
		}
	}()
	return true
}

// whoText lists the people in a chat, as its Signal group only shows you and the bot.
func (a *App) whoText(ctx context.Context, room *front.Room) (string, error) {
	login, err := a.login(ctx, room.Network)
	if err != nil {
		return "", err
	}
	conn := a.Hub.Connector(room.Network)
	portal, err := conn.Bridge.GetPortalByMXID(ctx, room.ID)
	if err != nil {
		return "", err
	} else if portal == nil {
		return "", i18n.Error("chat not found")
	}
	info, err := login.Client.GetChatInfo(ctx, portal)
	if err != nil {
		return "", err
	} else if info == nil || info.Members == nil || len(info.Members.MemberMap) == 0 {
		return i18n.T("%s doesn't say who is in this chat.", DisplayNames[room.Network]), nil
	}
	lookups := 20 // names not seen before have to be asked for; don't flood the network
	var lines []string
	for user, member := range info.Members.MemberMap {
		if member.Membership != "" && member.Membership != event.MembershipJoin {
			continue
		}
		if member.IsFromMe || login.Client.IsThisUser(ctx, user) {
			lines = append(lines, "• "+i18n.T("You"))
			continue
		}
		name := front.CleanName(a.Hub.Store.GhostName(ctx, conn.FormatGhostMXID(user)))
		if name == "" && member.UserInfo != nil && member.UserInfo.Name != nil {
			name = front.CleanName(*member.UserInfo.Name)
		}
		if name == "" && lookups > 0 {
			lookups--
			if ghost, err := conn.Bridge.GetGhostByID(ctx, user); err == nil && ghost != nil {
				if found, err := login.Client.GetUserInfo(ctx, ghost); err == nil && found != nil && found.Name != nil {
					name = front.CleanName(*found.Name)
				}
			}
		}
		if name == "" {
			name = i18n.T("Unknown")
		}
		lines = append(lines, "• "+name)
	}
	count := max(len(lines), info.Members.TotalMemberCount)
	slices.SortFunc(lines, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return i18n.T("%d in this chat:\n%s", count, shorten(lines, 60)), nil
}

// callLink makes an unguessable room: knowing the link is what lets someone in.
func (a *App) callLink() string {
	return strings.TrimRight(a.Config.CallServer, "/") + "/only-signal-" + strings.ToLower(rand.Text())
}

func (a *App) sendCallLink(ctx context.Context, room *front.Room) error {
	if st := a.networkStatus(ctx, room.Network); st.Failed {
		return errors.New(DisplayNames[room.Network] + ": " + st.Text)
	}
	link := a.callLink()
	evtID, err := a.Hub.Say(ctx, room, i18n.T("📞 Sending them this call link. Tap it to join:\n%s", link))
	if err != nil {
		return err
	}
	a.sendAsOwner(ctx, room, evtID, i18n.T("Let's talk. This opens in your browser, no app needed: %s", link))
	return nil
}

type netStatus struct {
	Connected bool `json:"connected"`
	Failed    bool `json:"failed"` // it could not even be started
	// Problem is anything that keeps messages from arriving. Relogin means that only
	// connecting the account again helps.
	Problem bool   `json:"problem"`
	Relogin bool   `json:"relogin"`
	Text    string `json:"text"`
	Account string `json:"account"`
}

func (a *App) networkStatus(ctx context.Context, name string) netStatus {
	n := a.network(name)
	if n == nil {
		return netStatus{Text: i18n.T("switched off")}
	}
	a.mu.Lock()
	state, detail, startErr, downSince := n.state, n.detail, n.err, n.downSince
	a.mu.Unlock()
	if startErr != nil {
		return netStatus{Failed: true, Problem: true, Text: i18n.T("failed to start: %s", i18n.Library(startErr.Error()))}
	}
	login, err := a.login(ctx, name)
	if err != nil {
		return netStatus{Text: errNotConnected.Error()}
	}
	st := netStatus{Account: login.RemoteName}
	switch state {
	case status.StateConnected, status.StateBackfilling:
		st.Connected, st.Text = true, i18n.T("connected")
	case status.StateBadCredentials, status.StateLoggedOut:
		st.Problem, st.Relogin, st.Text = true, true, i18n.T("disconnected, connect it again")
	case status.StateTransientDisconnect, status.StateUnknownError:
		st.Problem, st.Text = true, i18n.T("connection problem, retrying")
		if !downSince.IsZero() {
			st.Text = i18n.T("no connection since %s, retrying", downSince.Format("15:04"))
		}
	default:
		st.Text = i18n.T("connecting")
	}
	if !st.Connected && detail != "" {
		st.Text += " (" + i18n.Library(detail) + ")"
	}
	return st
}
