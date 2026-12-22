# Getting a second phone number

**English** · [Polski](second-number.pl.md)

The bot needs its own Signal account, and so its own phone number. The number only has to receive **one SMS or one call**. After that the bot runs on your computer, so you don't need a second phone.

## What to use

| Option | Good for | Watch out for |
|---|---|---|
| **Prepaid SIM or eSIM** (recommended) | Signal and WhatsApp both accept normal mobile numbers | Many countries, Poland included, require ID to register one. Top it up often enough that it isn't cancelled. |
| **A landline you own** | Costs nothing extra. Tick "Call me instead of SMS" in the panel. | Signal has you try an SMS first, then wait before it will call. |
| **A paid internet number**, such as [JMP.chat](https://jmp.chat) (open source, US and Canadian numbers) | No SIM needed | Signal may refuse it, and WhatsApp doesn't support internet numbers. |

## No number at all (new)

Signal is [testing sign-up without a phone number](https://www.privacyguides.org/news/2026/09/16/signal-enables-phone-number-less-registration-in-beta.md) in its Android beta, for a one-time fee of about $3. You would make the bot's account that way on a second phone or Android user profile, then link it with "Show QR code" in the panel. **This hasn't been tried with only-signal yet.**

## What to avoid

**Free "receive SMS online" sites and shared or rented numbers.** Someone else can receive the next code for that number and take over the bot's account. They are also often used up already.

## Keep the number

If you lose it, whoever gets it next can register it with Signal, and your bot stops working. They can't read your old messages.

## Two Signal accounts on one phone

You don't need this for only-signal. If you want it anyway, Signal allows one account per app, so you need a second copy of the app:

- **Android:** a work profile made with [Shelter](https://f-droid.org/packages/net.typeblog.shelter/) (open source), or your phone's own "Dual Messenger" or "App cloner" setting.
- **Computer:** Signal Desktop can run a second profile: `signal-desktop --user-data-dir="$HOME/.config/Signal-second"`. It still has to be linked to a phone.
