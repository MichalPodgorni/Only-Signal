package i18n

var polishDays = [...]string{"niedz.", "pon.", "wt.", "śr.", "czw.", "pt.", "sob."}

var polishMonths = [...]string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}

// polish has everything this program says itself. A test finds what is missing, or isn't
// in use any more.
var polish = map[string]string{
	// What the bot answers
	"Send these to me:\n\nstatus\nWhich networks are connected\n\nfind anna\nSearch your contacts on every network (find wa anna searches only one)\n\nchat wa +48123456789\nOpen a chat (a name also works if only one contact matches)\n\ncall wa anna\nSend them a link to talk in the browser\n\nchats\nEvery chat that has a Signal group (chats wa anna narrows it down)\n\nshow anna\nBring back a chat you hid with /hide (show alone lists them)\n\nsettings wa\nPrivacy settings, and where to change them\n\nprivate wa\nTurn off everything that can be turned off\n\nNetworks: wa (WhatsApp), fb (Messenger), ig (Instagram), tg (Telegram), dc (Discord)\n\nInside a chat, just write. Send /help there for what else it can do.": `Możesz mi wysłać:

status
Które sieci są połączone

szukaj ania
Szuka w Twoich kontaktach we wszystkich sieciach (szukaj wa ania szuka tylko w jednej)

czat wa +48123456789
Otwiera czat (wystarczy nazwa, jeśli pasuje tylko jeden kontakt)

zadzwoń wa ania
Wysyła tej osobie link do rozmowy w przeglądarce

czaty
Wszystkie czaty, które mają grupę w Signalu (czaty wa ania zawęża listę)

pokaż ania
Przywraca czat ukryty przez /ukryj (samo pokaż wypisuje ukryte)

ustawienia wa
Ustawienia prywatności i gdzie je zmienić

prywatnie wa
Wyłącza wszystko, co da się wyłączyć

Sieci: wa (WhatsApp), fb (Messenger), ig (Instagram), tg (Telegram), dc (Discord)

W czacie po prostu pisz. Wyślij tam /pomoc, aby zobaczyć, co jeszcze się da. Angielskie polecenia też działają.`,
	"Only you see this. In this chat you can send:\n\n/call\nSend them a link to talk in the browser\n\n/who\nWho is in this chat\n\n/name Anna from work\nYour own name for this chat. The others don't see it. /name alone undoes it\n\n/hide\nStop showing this chat in Signal. Its messages stay in the original app\n\nAnything else is sent as a message.": `Widzisz to tylko Ty. W tym czacie możesz wysłać:

/zadzwoń
Wysyła tej osobie link do rozmowy w przeglądarce

/kto
Kto jest w tym czacie

/nazwa Ania z pracy
Twoja własna nazwa tego czatu. Inni jej nie widzą. Samo /nazwa ją cofa

/ukryj
Przestaje pokazywać ten czat w Signalu. Wiadomości zostają w oryginalnej aplikacji

Wszystko inne zostanie wysłane jako wiadomość.`,
	"Which network? For example: %s wa":                        "Która sieć? Na przykład: %s wa",
	"I don't know the network %s. Use wa, fb, ig, tg or dc.":   "Nie znam sieci %s. Użyj wa, fb, ig, tg lub dc.",
	"Who? For example: %s %s anna":                             "Kto? Na przykład: %s %s ania",
	"Search failed: %s":                                        "Wyszukiwanie się nie udało: %s",
	"Nobody found for %s.":                                     "Nie znaleziono nikogo: %s.",
	"nobody found with that name":                              "nie znaleziono nikogo o tej nazwie",
	"more than one person matches:\n%s":                        "pasuje więcej niż jedna osoba:\n%s",
	"%s has no account for %s":                                 "%s nie ma konta dla: %s",
	"Has no contact list I can look through. Send: find %s %s": "Nie ma tu listy kontaktów, którą mogę przejrzeć. Wyślij: szukaj %s %s",
	"No network is connected yet. Connect one in the control panel on your computer.": "Żadna sieć nie jest jeszcze połączona. Połącz ją w panelu sterowania na komputerze.",
	"Couldn't open the chat: %s":                                                            "Nie udało się otworzyć czatu: %s",
	"The chat with %s is in your Signal chat list.":                                         "Ten czat jest na Twojej liście w Signalu: %s",
	"Couldn't send the call link: %s":                                                       "Nie udało się wysłać linku do rozmowy: %s",
	"Call link sent. It's in the chat with %s.":                                             "Link do rozmowy wysłany. Znajdziesz go w czacie: %s",
	"📞 Sending them this call link. Tap it to join:\n%s":                                    "📞 Wysyłam ten link do rozmowy. Dotknij go, aby dołączyć:\n%s",
	"Let's talk. This opens in your browser, no app needed: %s":                             "Porozmawiajmy. To otworzy się w przeglądarce, bez żadnej aplikacji: %s",
	"Couldn't read the list of chats: %s":                                                   "Nie udało się odczytać listy czatów: %s",
	"No chats yet. One appears when somebody writes to you, or when you send: chat wa anna": "Nie ma jeszcze żadnych czatów. Pojawią się, gdy ktoś do Ciebie napisze albo gdy wyślesz: czat wa ania",
	"None of your chats match. Send chats to see all of them.":                              "Żaden z Twoich czatów nie pasuje. Wyślij czaty, aby zobaczyć wszystkie.",
	"%d hidden. Send show to list them.":                                                    "Ukryte: %d. Wyślij pokaż, aby je wypisać.",
	"No chat is hidden. Send /hide inside a chat to hide it.":                               "Żaden czat nie jest ukryty. Aby ukryć czat, wyślij w nim /ukryj.",
	"Hidden chats:\n%s\nBring one back with: show name":                                     "Ukryte czaty:\n%s\nPrzywróć wybrany: pokaż nazwa",
	"No hidden chat matches. These are hidden:\n%s":                                         "Żaden ukryty czat nie pasuje. Ukryte są:\n%s",
	"More than one hidden chat matches:\n%s":                                                "Pasuje więcej niż jeden ukryty czat:\n%s",
	"Couldn't bring back %s: %s":                                                            "Nie udało się przywrócić czatu %s: %s",
	"Back in your Signal chat list:\n%s":                                                    "Znów na Twojej liście w Signalu:\n%s",
	"%s · %s is hidden. You can delete its group. New messages stay in the original app, and you won't be told about them here. To undo this, send me: show %[1]s": "%s · %s: czat ukryty. Możesz usunąć jego grupę. Nowe wiadomości zostają w oryginalnej aplikacji i nie dowiesz się o nich tutaj. Aby to cofnąć, wyślij mi: pokaż %[1]s",
	"%s didn't work: %s":                  "Polecenie %s się nie udało: %s",
	"%s doesn't say who is in this chat.": "%s nie podaje, kto jest w tym czacie.",
	"%d in this chat:\n%s":                "Osoby w tym czacie: %d\n%s",
	"You":                                 "Ty",
	"Unknown":                             "Nieznana osoba",
	"and %d more":                         "i jeszcze %d",
	"and %d more chats":                   "i jeszcze inne czaty: %d",
	"chat not found":                      "nie ma takiego czatu",

	// How a network is doing
	"connected":                        "połączono",
	"connecting":                       "łączenie",
	"connection problem, retrying":     "problem z połączeniem, próbuję dalej",
	"disconnected, connect it again":   "rozłączono, połącz ponownie",
	"failed to start: %s":              "nie udało się uruchomić: %s",
	"no connection since %s, retrying": "brak połączenia od %s, próbuję dalej",
	"not connected":                    "nie połączono konta",
	"switched off":                     "wyłączona",
	"%s is %w":                         "%s: %w",
	"%s is switched off. Turn it on in the control panel.":                                                                 "%s: ta sieć jest wyłączona. Włącz ją w panelu sterowania.",
	"⚠️ %s could not be started, so its messages don't reach you. Restarting only-signal may help.":                        "⚠️ Nie udało się uruchomić sieci %s, więc jej wiadomości do Ciebie nie docierają. Może pomóc ponowne uruchomienie only-signal.",
	"⚠️ %s has disconnected this bridge, so its messages no longer reach you. Connect it again in the control panel.":      "⚠️ %s odłączył ten mostek, więc wiadomości już do Ciebie nie docierają. Połącz konto ponownie w panelu sterowania.",
	"⚠️ %s can't be reached since %s, so its messages don't arrive. I keep trying, and will tell you when it works again.": "⚠️ %s nie odpowiada od %s, więc wiadomości nie przychodzą. Próbuję dalej i dam znać, gdy połączenie wróci.",
	"✅ %s is connected again.": "✅ %s znów działa.",
	"Reason: %s":               "Powód: %s",

	// Messages on their way
	"a chat":                 "jeden z czatów",
	"A chat that is gone":    "Czat, którego już nie ma",
	"Unnamed chat":           "Czat bez nazwy",
	"unknown chat %s":        "nieznany czat %s",
	"this chat is hidden":    "ten czat jest ukryty",
	"a message":              "wiadomość",
	"a correction":           "poprawka",
	"a deletion":             "usunięcie",
	"You, on another device": "Ty, na innym urządzeniu",
	"Sent %s":                "Wysłano %s",
	"(edited) %s":            "(edytowano) %s",
	"(empty message)":        "(pusta wiadomość)",
	"%s (animated sticker)":  "%s (animowana naklejka)",
	"📞 %s\nCalls can't be answered in Signal. Send /call to reply with a link they can open in a browser.": "📞 %s\nW Signalu nie da się odebrać tej rozmowy. Wyślij /zadzwoń, aby odpowiedzieć linkiem, który druga osoba otworzy w przeglądarce.",
	"%s wrote (accept the group invitation to answer):\n%s":                                                "%s (przyjmij zaproszenie do grupy, aby odpowiedzieć):\n%s",
	"Not delivered: %s":                                          "Nie dostarczono: %s",
	"Reaction not delivered: %s":                                 "Nie dostarczono reakcji: %s",
	"Not deleted on the other side: %s":                          "Nie usunięto po drugiej stronie: %s",
	"the message you changed isn't there. Send it as a new one.": "nie ma tam wiadomości, którą zmieniasz. Wyślij ją jako nową.",
	"⚠️ Some messages couldn't be delivered to Signal. Look in the original app for:":                                                     "⚠️ Nie udało się dostarczyć niektórych wiadomości do Signala. Zajrzyj w oryginalnej aplikacji do:",
	"⚠️ only-signal was stopped while this was on its way from you. Look in the original app whether it arrived, and do it again if not:": "⚠️ only-signal został zatrzymany, gdy to było w drodze od Ciebie. Sprawdź w oryginalnej aplikacji, czy dotarło, a jeśli nie, zrób to jeszcze raz:",
	"earlier messages are still waiting: %w":                                                         "wcześniejsze wiadomości wciąż czekają: %w",
	"this network could not be started (%s). Restarting only-signal may help.":                       "tej sieci nie udało się uruchomić (%s). Może pomóc ponowne uruchomienie only-signal.",
	"Signal didn't hand over the file. Send it again.":                                               "Signal nie przekazał pliku. Wyślij go jeszcze raz.",
	"the text is long, and Signal only handed over the start of it. Send it again, or in two parts.": "tekst jest długi, a Signal przekazał tylko jego początek. Wyślij go jeszcze raz albo w dwóch częściach.",
	"file is larger than Signal's %d MB limit":                                                       "plik przekracza limit Signala: %d MB",
	"mentions can't be sent from Signal. Write the name as text.":                                    "wzmianek nie da się wysłać z Signala. Wpisz imię zwykłym tekstem.",
	"polls can't be sent from Signal.":                                                               "ankiet nie da się wysłać z Signala.",
	"stickers can't be sent from Signal.":                                                            "naklejek nie da się wysłać z Signala.",
	"that contact card has no phone number in it. Send it as text.":                                  "w tej wizytówce nie ma numeru telefonu. Wyślij ją jako tekst.",
	"view-once files would stay visible on the other side. Send it as a normal file if that's fine.": "plik do jednorazowego wyświetlenia zostałby widoczny po drugiej stronie. Jeśli to nie przeszkadza, wyślij go jako zwykły.",

	// The bot's Signal account
	"Signal is not set up yet":                                                   "Signal nie jest jeszcze skonfigurowany",
	"the bot's Signal account can't be reached":                                  "konto bota w Signalu jest nieosiągalne",
	"the bot has a new owner or a new account":                                   "bot ma nowego właściciela albo nowe konto",
	"nobody is in the Signal group":                                              "w grupie w Signalu nikogo nie ma",
	"could not create the Signal group: %w":                                      "nie udało się utworzyć grupy w Signalu: %w",
	"Signal did not accept the message: %s":                                      "Signal nie przyjął wiadomości: %s",
	"only-signal was stopped":                                                    "only-signal został zatrzymany",
	"signal-cli is not running":                                                  "signal-cli nie działa",
	"signal-cli isn't running: %s":                                               "signal-cli nie działa: %s",
	"signal-cli stopped":                                                         "signal-cli zatrzymał się",
	"signal-cli stopped before answering":                                        "signal-cli zatrzymał się, zanim odpowiedział",
	"signal-cli stopped responding":                                              "signal-cli przestał odpowiadać",
	"signal-cli returned an unexpected link":                                     "signal-cli zwrócił nieoczekiwany link",
	"signal-cli returned no group ID":                                            "signal-cli nie podał identyfikatora grupy",
	"Messages are on hold":                                                       "Wiadomości są wstrzymane",
	"signal-cli doesn't work. Open the only-signal control panel.":               "signal-cli nie działa. Otwórz panel sterowania only-signal.",
	"Signal needs you to confirm something. Open the only-signal control panel.": "Signal prosi o potwierdzenie. Otwórz panel sterowania only-signal.",
	"✅ Paired. Only you can use this bridge.\n\nConnect your accounts in the control panel on your computer, then send help here to see what I can do.": "✅ Sparowano. Tylko Ty możesz używać tego mostka.\n\nPołącz swoje konta w panelu sterowania na komputerze, a potem wyślij tu słowo pomoc, aby zobaczyć, co potrafię.",
	"write the phone number with + and the country code, such as +48 123 456 789":                                                                       "wpisz numer telefonu z + i kierunkowym kraju, na przykład +48 123 456 789",
	"the code has six digits, such as 123-456":                                                                                      "kod ma sześć cyfr, na przykład 123-456",
	"Signal wants a captcha first. Solve it, then paste the link behind \"Open Signal\".":                                           "Signal chce najpierw captchy. Rozwiąż ją, a potem wklej link spod „Open Signal”.",
	"Signal didn't accept the captcha. They only work once and for a short time: solve a new one and paste its link straight away.": "Signal nie przyjął captchy. Każda działa tylko raz i krótko: rozwiąż nową i od razu wklej jej link.",
	"Signal wants you to wait before trying again.":                                                                                 "Signal każe poczekać przed kolejną próbą.",
	"ask for an SMS first, even if it can't arrive. Wait a minute, then ask for the call":                                           "najpierw poproś o SMS, nawet jeśli nie może dojść. Odczekaj minutę, a potem poproś o połączenie",
	"this number has a Signal PIN. Fill it in below the code, or wait until it expires, in hours: %s":                               "ten numer ma PIN w Signalu. Wpisz go pod kodem albo poczekaj, aż wygaśnie. Liczba godzin: %s",
	"there is nothing to solve right now":                                                                                           "teraz nie ma nic do rozwiązania",

	// Logging in
	"finish the Signal steps first":                                      "najpierw dokończ kroki dotyczące Signala",
	"start the login again":                                              "zacznij logowanie od nowa",
	"the login stopped without a reason":                                 "logowanie zatrzymało się bez podania powodu",
	"this took longer than %.0f minutes, so it was stopped. Start again": "trwało to dłużej niż %.0f min, więc zostało przerwane. Zacznij od nowa",
	"missing cookie: %s":                                                 "brakuje ciasteczka: %s",
	"this login doesn't take cookies":                                    "to logowanie nie przyjmuje ciasteczek",
	"this login doesn't take input":                                      "to logowanie nie przyjmuje danych",
	"nothing to submit right now":                                        "teraz nie ma czego wysłać",
	"Discord wants a captcha, which can't be shown here. Wait a while, or connect with a token instead.": "Discord chce captchy, której nie da się tu pokazać. Odczekaj trochę albo połącz konto tokenem.",
	"This way of logging in needs a browser feature the panel doesn't have. Choose another one.":         "Ten sposób logowania wymaga funkcji przeglądarki, której panel nie ma. Wybierz inny.",
	"the App api_id is a number, such as 1234567":                                                        "App api_id to liczba, na przykład 1234567",
	"the App api_hash has 32 characters, only digits and the letters a to f":                             "App api_hash ma 32 znaki: tylko cyfry i litery od a do f",
	"Telegram doesn't know this key. Copy the api_id and the api_hash again":                             "Telegram nie zna tego klucza. Skopiuj jeszcze raz api_id i api_hash",
	"couldn't check the key with Telegram: %w":                                                           "nie udało się sprawdzić klucza w Telegramie: %w",

	// Privacy settings
	"Only you can change these:": "Te możesz zmienić tylko Ty:",
	"%s only lets you change these yourself. Send settings %s for the list with links.": "%s pozwala zmienić te ustawienia tylko Tobie. Wyślij ustawienia %s, aby dostać listę z linkami.",
	"this network doesn't let other programs change its settings":                       "ta sieć nie pozwala innym programom zmieniać swoich ustawień",
	"Nothing was changed":       "Nic nie zmieniono",
	"Not everything worked: %s": "Nie wszystko się udało: %s",
	"unknown setting":           "nieznane ustawienie",
	"Last seen":                 "Ostatnio widziano",
	"Online":                    "Online",
	"Profile photo":             "Zdjęcie profilowe",
	"About":                     "Info",
	"Read receipts":             "Potwierdzenia przeczytania",
	"Who can add you to groups": "Kto może dodawać Cię do grup",
	"Calls from strangers":      "Połączenia od nieznajomych",
	"everyone":                  "wszyscy",
	"contacts":                  "kontakty",
	"nobody":                    "nikt",
	"silenced":                  "wyciszone",
	"contacts, except some":     "kontakty oprócz wybranych",
	"some contacts":             "wybrane kontakty",
	"unknown":                   "nie wiadomo",
	"on":                        "włączone",
	"off":                       "wyłączone",
	"ring":                      "dzwonią",

	"Keep WhatsApp out of Accounts Center (also called Meta Account)":    "Nie łącz WhatsAppa z Centrum kont (nazywanym też kontem Meta)",
	"WhatsApp > Settings > Accounts Center. If it is linked, remove it.": "WhatsApp > Ustawienia > Centrum kont. Jeśli jest połączone, usuń połączenie.",
	"Encrypt your chat backup, or turn it off":                           "Zaszyfruj kopię zapasową czatów albo ją wyłącz",
	"WhatsApp > Settings > Chats > Chat backup":                          "WhatsApp > Ustawienia > Czaty > Kopia zapasowa czatów",
	"Protect IP address in calls, and disable link previews":             "Włącz ochronę adresu IP w połączeniach i wyłącz podgląd linków",
	"WhatsApp > Settings > Privacy > Advanced":                           "WhatsApp > Ustawienia > Prywatność > Zaawansowane",
	"Take away contacts, location, microphone and camera access":         "Odbierz dostęp do kontaktów, lokalizacji, mikrofonu i aparatu",
	"Phone settings > Apps > WhatsApp > Permissions":                     "Ustawienia telefonu > Aplikacje > WhatsApp > Uprawnienia",
	"Don't use activity from other businesses":                           "Nie pozwalaj używać danych o Twojej aktywności od innych firm",
	"Accounts Center > Ad preferences > Manage info":                     "Centrum kont > Preferencje dotyczące reklam > Zarządzaj informacjami",
	"Turn off the categories used to reach you":                          "Wyłącz kategorie, według których trafiają do Ciebie reklamy",
	"Don't show ads from Meta outside its own apps":                      "Wyłącz reklamy Meta poza jej własnymi aplikacjami",
	"Stop contact uploads and delete the uploaded ones":                  "Wyłącz przesyłanie kontaktów i usuń już przesłane",
	"Accounts Center > Your information and permissions":                 "Centrum kont > Twoje informacje i uprawnienia",
	"Turn off active status":                                             "Wyłącz status aktywności",
	"Messenger > Settings > Active status":                               "Messenger > Ustawienia > Status aktywności",
	"Let nobody look you up by phone number or email":                    "Nie pozwalaj szukać Cię po numerze telefonu ani adresie e-mail",
	"Facebook > Settings > How people find and contact you":              "Facebook > Ustawienia > Jak można Cię znaleźć i się z Tobą skontaktować",
	"Make the account private":                                           "Ustaw konto jako prywatne",
	"Instagram > Settings > Account privacy":                             "Instagram > Ustawienia > Prywatność konta",
	"Turn off activity status":                                           "Wyłącz status aktywności",
	"Instagram > Settings > Messages and story replies":                  "Instagram > Ustawienia > Wiadomości i odpowiedzi na relacje",
	"Turn off: Use data to improve Discord":                              "Wyłącz używanie danych do ulepszania Discorda",
	"Turn off: Use data to personalize my Discord experience":            "Wyłącz używanie danych do personalizacji Discorda",
	"Turn off personalized sponsored content (Quests)":                   "Wyłącz spersonalizowane treści sponsorowane (questy)",
	"Turn off: Allow my voice to be recorded in Clips":                   "Wyłącz nagrywanie Twojego głosu w klipach",
	"Discord > User Settings > Data & Privacy":                           "Discord > Ustawienia użytkownika > Dane i prywatność",
	"Don't share what you are playing":                                   "Nie pokazuj, w co grasz",
	"Discord > User Settings > Activity Privacy":                         "Discord > Ustawienia użytkownika > Prywatność aktywności",
	"Turn contact syncing off":                                           "Wyłącz synchronizację kontaktów",
	"Discord app > Settings > Connections > Contact Sync":                "Aplikacja Discord > Ustawienia > Połączenia > Synchronizacja kontaktów",
	"Phone number: Nobody":                                               "Numer telefonu: Nikt",
	"Last seen: Nobody":                                                  "Ostatnio widziano: Nikt",
	"Calls > Peer-to-peer: Never (hides your IP address)":                "Połączenia > Peer-to-peer: Nigdy (ukrywa Twój adres IP)",
	"Delete synced contacts and turn syncing off":                        "Usuń zsynchronizowane kontakty i wyłącz synchronizację",
	"Telegram > Settings > Privacy and Security":                         "Telegram > Ustawienia > Prywatność i bezpieczeństwo",
	"Telegram > Settings > Privacy and Security > Data settings":         "Telegram > Ustawienia > Prywatność i bezpieczeństwo > Ustawienia danych",

	// The settings file
	"networks: list at least one network":                                                               "networks: wpisz co najmniej jedną sieć",
	"networks: %s is listed twice":                                                                      "networks: %s jest wpisane dwa razy",
	"networks: unknown network %q (choose from %v)":                                                     "networks: nieznana sieć %q (do wyboru: %v)",
	"telegram needs telegram_api_id and telegram_api_hash from https://my.telegram.org/apps":            "telegram wymaga telegram_api_id i telegram_api_hash ze strony https://my.telegram.org/apps",
	"discord_servers: %q is not a server ID (a long number)":                                            "discord_servers: %q to nie jest identyfikator serwera (długa liczba)",
	"call_server: must be an https:// address":                                                          "call_server: to musi być adres https://",
	"language: %q is not one of %v":                                                                     "language: %q nie jest jednym z %v",
	"keep_messages_days: must be 0 or from %d to %d":                                                    "keep_messages_days: musi być 0 albo od %d do %d",
	"listen: only addresses on this computer are allowed, such as 127.0.0.1:8377":                       "listen: dozwolone są tylko adresy tego komputera, na przykład 127.0.0.1:8377",
	"the settings file can't be changed: %w":                                                            "nie da się zmienić pliku ustawień: %w",
	"the settings file is written in a way I can't change. Do it by hand, then restart only-signal: %s": "plik ustawień jest zapisany w sposób, którego nie umiem zmienić. Zmień go ręcznie i uruchom only-signal ponownie: %s",

	// The command line
	"only-signal: your WhatsApp, Messenger, Instagram, Telegram and Discord chats, inside Signal\n\n  only-signal run       start the bridge\n  only-signal open      open the control panel in your browser\n  only-signal status    show whether everything works (--json for programs)\n  only-signal url       print a link to the control panel (works once, for 2 minutes)\n  only-signal tell      send yourself a message from the bot: only-signal tell \"Backup done\"\n  only-signal version   print the version\n\nOn Windows, opening only-signal.exe starts the bridge and the control panel.\n\nOptions:\n": `only-signal: Twoje czaty z WhatsAppa, Messengera, Instagrama, Telegrama i Discorda w Signalu

  only-signal run       uruchom mostek
  only-signal open      otwórz panel sterowania w przeglądarce
  only-signal status    pokaż, czy wszystko działa (--json dla programów)
  only-signal url       wypisz link do panelu sterowania (działa raz, przez 2 minuty)
  only-signal tell      wyślij sobie wiadomość od bota: only-signal tell "Kopia gotowa"
  only-signal version   wypisz wersję

W Windowsie otwarcie only-signal.exe uruchamia mostek i panel sterowania.

Opcje:
`,
	"settings file":                     "plik ustawień",
	"folder for accounts and databases": "folder na konta i bazy danych",
	"for status: write it for programs": "dla status: wypisz w formacie dla programów",
	"don't know what to do with %q":     "nie wiem, co zrobić z %q",
	"only-signal is running. Open the control panel with: only-signal open":                           "only-signal działa. Otwórz panel sterowania poleceniem: only-signal open",
	"only-signal isn't running. Start it with: only-signal run":                                       "only-signal nie działa. Uruchom go poleceniem: only-signal run",
	"Open the panel with: only-signal open":                                                           "Otwórz panel poleceniem: only-signal open",
	"This link was already used. Open the panel again with: only-signal open":                         "Ten link został już użyty. Otwórz panel jeszcze raz poleceniem: only-signal open",
	"could not open the panel":                                                                        "nie udało się otworzyć panelu",
	"another program is using %s, so it was not trusted. If you just updated only-signal, restart it": "adresu %s używa inny program, więc nie dostał hasła. Jeśli to było tuż po aktualizacji only-signal, uruchom go ponownie",
	"unreadable request": "nieczytelne zapytanie",
	"what should I tell you? For example: only-signal tell \"Backup done\"": "co mam przekazać? Na przykład: only-signal tell \"Kopia gotowa\"",
	"could not send it: %w":         "nie udało się tego wysłać: %w",
	"could not read the status: %w": "nie udało się odczytać stanu: %w",
	"something needs your attention. Open the control panel with: only-signal open": "coś wymaga Twojej uwagi. Otwórz panel sterowania poleceniem: only-signal open",
	"not set up: the bot has no Signal account yet":                                 "do skonfigurowania: bot nie ma jeszcze konta w Signalu",
	"not set up: your own Signal isn't paired yet":                                  "do skonfigurowania: Twój własny Signal nie jest jeszcze sparowany",
	"on hold: Signal wants a captcha":                                               "wstrzymane: Signal chce captchy",
	"on hold: your safety number changed":                                           "wstrzymane: zmienił się Twój numer bezpieczeństwa",
	"on hold: the bot's Signal account can't be reached. That's normal without an internet connection, and it keeps trying": "wstrzymane: konto bota w Signalu jest nieosiągalne. Bez internetu to normalne, program próbuje dalej",
	"First start: downloading %s. This can take a few minutes...":                                                           "Pierwsze uruchomienie: pobieram %s. To może potrwać kilka minut...",
	"downloading %s: %w":                          "pobieranie %s: %w",
	"unpacking %s: %w":                            "rozpakowywanie %s: %w",
	"the server answered %s":                      "serwer odpowiedział %s",
	"this is not the expected file (checksum %s)": "to nie jest oczekiwany plik (suma kontrolna %s)",
	"Press Enter to close this window.":           "Naciśnij Enter, aby zamknąć to okno.",
}
