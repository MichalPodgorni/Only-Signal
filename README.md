<img src="docs/logo.svg" alt="only-signal logo" width="112">

# only-signal

**English** · [Polski](README.pl.md)

Read and answer WhatsApp, Messenger, Instagram, Telegram and Discord from Signal.

Each chat becomes its own Signal group containing you and a bot that runs on your computer. Write in the group and the other person gets a normal message in their app. They don't need to change anything.

![The control panel](docs/panel.png)

## What works

| | |
|---|---|
| Text, replies, edits, deletions, reactions | Both ways |
| Photos, videos, files, voice messages | Both ways, up to 100 MB |
| Group chats | Yes, with the sender's name above each message |
| Starting a new chat | Send the bot `chat wa +48123456789` |
| Calls | **Not forwarded.** You get a notice, and `/call` sends a browser call link |
| Privacy switches | Automatic for WhatsApp, a checklist with links for the others |
| Languages | English and Polish |

## Know this first

- **You still need an account on each network.** This replaces the app in daily use, not the account. WhatsApp also needs its app on some phone, opened now and then, or it unlinks the bridge.
- **Your account could be restricted or banned.** WhatsApp, Meta and Discord don't allow unofficial clients. Don't connect an account you can't afford to lose.
- **The companies still see some things.** Who you talk to and when always passes through their servers. Switching settings off reduces what they do with it; it doesn't make it zero.
- **Names come from the other network, and anyone can call themselves "Mom" there.** Hidden characters and line breaks are taken out of names, but check a surprising request for money the usual way.
- **Messages are decrypted on your computer** before they are encrypted again for Signal. Use disk encryption, and only run this on a computer you trust.
- **The computer must be on** for messages to go through. What was written while it was off follows when it runs again, and shows its original time. Messenger, Instagram and Discord hand over up to 500 messages per chat that way. In a chat that has no Signal group yet, only the newest may arrive, and on Discord none.

## Install

### Linux

You need systemd, [Go](https://go.dev/dl/) (the version in `go.mod`), a C compiler, and a [spare phone number](docs/second-number.md) for the bot. `ffmpeg` is recommended, for voice messages.

```sh
./scripts/install.sh
only-signal open
```

The installer also downloads [signal-cli](https://github.com/AsamK/signal-cli) if you don't have it, and checks it against a fixed checksum.

`only-signal open` gives your browser a link that works once. The panel's password changes every time the bridge starts, so after a restart, open the panel again the same way.

### Home server (ZimaOS, CasaOS, Docker)

To keep it running without leaving a PC on, run it in Docker on an x86-64 home server. [docs/homelab.md](docs/homelab.md) explains how, including moving a bridge that already runs on your PC.

### Windows

Open `only-signal.exe`. The first start downloads signal-cli and a private copy of Java (about 190 MB, checked against fixed checksums), then opens the control panel. Keep its window open: closing it stops the bridge. To get back to the panel later, open `only-signal.exe` again.

- Windows may warn about an unknown publisher, because the file isn't signed.
- To start it with Windows, press Win+R, enter `shell:startup`, and put a shortcut to `only-signal.exe` there.
- Settings are in `%AppData%\only-signal`, account data in `%LocalAppData%\only-signal`.

To build it yourself on Windows, install Go and a C compiler such as [MinGW-w64](https://www.mingw-w64.org/), then run `go build -tags goolm ./cmd/only-signal`.

### Android and iPhone

There is nothing to install except Signal. The bridge runs on your computer, and your chats show up in the normal Signal app on your phone. There is no APK, because signal-cli doesn't run as an Android app.

## Set up

The control panel guides you through it:

1. **Give the bot a Signal account.** Use a [spare number](docs/second-number.md) that can receive one SMS or call. Don't use your own number: registering it here would log your phone out of Signal.
2. **Pair your Signal.** Send the code shown in the panel to the bot. From then on it only listens to you.
3. **Connect your accounts.** WhatsApp uses a QR code or pairing code. For Messenger and Instagram, pasting cookies from a logged-in browser window is usually the most reliable. The Cookie header, a cURL command, a cookies.txt file and a JSON export all work. If a network logs you out later, the panel offers to connect it again. [Telegram](#telegram) and [Discord](#discord) have to be turned on first, under **More networks**.
4. **Press Settings** on each network, then **Turn everything off** for WhatsApp, and work through the checklist.

Signal groups appear when a chat gets its first new message. Old messages aren't imported.

You can switch between English and Polish at the top of the panel. This also changes what the bot and the terminal say. In Polish the bot understands Polish commands as well; the [Polish README](README.pl.md) lists them.

### Telegram

Telegram only lets in programs that have a key, so you make your own once, for free. Press **Turn on** next to Telegram in the panel: it explains how to get the key at <https://my.telegram.org/apps>, and checks it with Telegram before saving it. Then connect with a QR code or your phone number.

Your groups and channels come to Signal as well. Each becomes a Signal group once something new is posted in it. Send `/hide` in the ones you don't want.

### Discord

Discord is off by default, because it [forbids automating a normal account](https://discord.com/guidelines) and can ban you for it. If you accept that, press **Turn on** next to Discord in the panel, and connect with the QR code: scan it in the Discord app on your phone.

Direct messages and group DMs are bridged. Servers are only bridged if you list them under `discord_servers` in the [settings file](#where-things-are-kept), since every active channel becomes a Signal group. Writing to people who aren't your friends is blocked, as Discord treats that as spam.

Discord support comes from a development version of mautrix-discord, so expect more rough edges than with the others.

### Turning a network off

Remove it from `networks` in the settings file and restart the bridge. It then never contacts that network. To only log out, press **Disconnect** in the panel.

## Using it from Signal

Send these to the bot:

| Message | What it does |
|---|---|
| `status` | Shows which networks are connected |
| `find anna` | Searches your contacts on every connected network, without telling the networks who you look for. Messenger and Instagram have no contact list, so they need `find fb anna` or `find ig anna`. Naming a network searches only that one, and if none of your contacts match, also asks that network if it has a search |
| `chat wa anna` | Opens a chat, by name or phone number |
| `call wa anna` | Sends them a browser call link |
| `chats` | Lists the chats that have a Signal group; `chats wa anna` narrows it down |
| `show anna` | Brings back a chat you hid with `/hide`; `show` alone lists them |
| `settings wa` | Lists privacy settings and where to change them |
| `private wa` | Turns off everything that can be turned off |

Networks are `wa`, `fb`, `ig`, `tg` and `dc`. Inside a chat, these are for the bridge. Anything else, including other messages that start with `/`, goes to the other person.

| Message | What it does |
|---|---|
| `/call` | Sends a call link |
| `/who` | Lists who is in the chat, as the Signal group only shows you and the bot |
| `/name Anna from work` | Your own name for the chat, which the others don't see. `/name` alone undoes it |
| `/hide` | Stops showing the chat in Signal. Its messages, calls included, stay in the original app and you aren't told about them. `show` or `chat` brings it back. Only leaving or deleting the group doesn't last: the next message makes a new one |
| `/help` | Lists these |

## What "Turn everything off" changes

On WhatsApp: last seen, online, profile photo, About and read receipts go to nobody, only contacts can add you to groups, and calls from strangers are silenced. Settings that are already stricter are left alone, and the result is read back from WhatsApp. With read receipts off, you don't see other people's either.

Everything else, including Meta's ad settings, can only be changed by you. The panel lists those with links. Menus move, so a link may land one step away from the right page.

## Calls

Neither signal-cli nor the WhatsApp library this uses ships what's needed to carry call audio, so calls can't ring in Signal. Instead, `/call` creates a random link on a [Jitsi Meet](https://jitsi.org) server that both of you open in a browser. The public server may ask you to sign in to start a call; you can set your own server with `call_server`.

## If messages stop arriving

Open the control panel. It tells you when:

- **Signal wants a captcha.** This can happen to new accounts that send a lot. The bridge paces what it sends to make this less likely: at most about 20 messages a second for all chats together, and one a second for a while if Signal asks it to slow down. No message is dropped; the rest wait their turn.
- **Your safety number changed**, such as after reinstalling Signal. Messages wait until you confirm it was you.
- **signal-cli isn't running.** The bridge restarts it by itself when it crashes, or when it hasn't answered for a few minutes. If that doesn't help, you get a notification on your computer.
- **signal-cli is too old.** Signal stops accepting old versions after a few months. Replace it with the [newest one](https://github.com/AsamK/signal-cli/releases/latest); with the Linux installer it is in `~/.local/bin`. The bridge notices by itself.
- **The bot's account can't be reached**, such as when the computer started without internet. The bridge keeps trying, and goes on by itself.
- **A network disconnected you.** You also get a Signal message about this, and when a network can't be reached for 15 minutes.

Or run `only-signal status` in a terminal. It ends with an error code if something is wrong, and `--json` makes it readable for other programs. It leaves out phone numbers and account names.

While Signal can't be reached, each message is retried for 15 minutes. After that it stays only in the original app, and the bot tells you which chats to look in once Signal works again.

When you shut the computer down, the bridge takes a few seconds to finish what is on its way. If that isn't enough, or the power goes out, the bot tells you after the next start what to check, in both directions.

View-once photos, stickers, polls and @mentions can't be sent from Signal. You get a notice instead. Contact cards are sent as text, with the name and numbers. Animated stickers that Signal can't show arrive as their emoji. Reading a chat in Signal doesn't mark it as read in the other app. Chats you muted there still ring here, so mute their groups in Signal too.

Notices about messages that weren't delivered come in your own chat with the bot, never in a chat's group, and quote what you wrote. Contacts can only write into groups, so they can't fake one.

## Messages from your own scripts

While the bridge is running, `only-signal tell "Backup finished"` makes the bot send you that text on Signal.

## Where things are kept

| | |
|---|---|
| `~/.config/only-signal/config.yaml` | Settings |
| `~/.local/share/only-signal/` | Account keys, databases, contact pictures |

On Linux, the service can only write to these two folders, and can't read your SSH or GPG keys or Firefox profile. If you move them with `--config` or `--data`, change `ReadWritePaths` in the service file too.

That data folder gives full access to your accounts. Never share it or commit it. Message text isn't written to this program's own database, but the network libraries and signal-cli keep their own.

What the bridge stores about a message is deleted after 60 days. One slider at the bottom of the panel changes that for all networks, from 7 days to never. Signal and the original apps keep their messages. The newest message of each chat stays, because the bridge goes on from there after a break.

Logs: `journalctl --user -u only-signal`

## Development

```sh
make test
make build
make smoke
```

| Folder | What it is |
|---|---|
| `internal/front` | Presents Signal to the mautrix bridge engine as if it were a Matrix server |
| `internal/signalcli` | Runs signal-cli and talks to it |
| `internal/app` | Pairing, commands, logins, privacy switches, control panel |
| `internal/i18n` | Every text in Polish. The tests fail if one is missing |

The tests run the real engine between a simulated network and a simulated signal-cli. They don't contact any service. One of them plays random conversations with failures and restarts; `internal/app/random_test.go` says how to run it for longer. `make smoke` takes the finished program through a whole first setup, with a stand-in for signal-cli.

## Credits and licence

Built on [mautrix](https://github.com/mautrix) by Tulir Asokan and contributors, and [signal-cli](https://github.com/AsamK/signal-cli) by AsamK. Licensed under the [GNU AGPL v3](LICENSE), as mautrix's bridges are. Not affiliated with Signal, Meta, Telegram or Discord.
