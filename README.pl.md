<img src="docs/logo.svg" alt="Logo only-signal" width="112">

# only-signal

[English](README.md) · **Polski**

Czytaj wiadomości z WhatsAppa, Messengera, Instagrama, Telegrama i Discorda w Signalu i odpisuj na nie.

Każdy czat staje się osobną grupą w Signalu, w której jesteś Ty i bot działający na Twoim komputerze. Piszesz w grupie, a druga osoba dostaje zwykłą wiadomość w swojej aplikacji. Nie musi niczego zmieniać.

![Panel sterowania](docs/panel.pl.png)

## Co działa

| | |
|---|---|
| Tekst, odpowiedzi, poprawki, usuwanie, reakcje | W obie strony |
| Zdjęcia, filmy, pliki, wiadomości głosowe | W obie strony, do 100 MB |
| Czaty grupowe | Tak, z nazwą nadawcy nad każdą wiadomością |
| Rozpoczynanie nowego czatu | Wyślij botowi `czat wa +48123456789` |
| Połączenia | **Nie są przekazywane.** Dostajesz informację, a `/zadzwoń` wysyła link do rozmowy w przeglądarce |
| Przełączniki prywatności | W WhatsAppie automatycznie, w pozostałych sieciach lista z linkami |
| Języki | Polski i angielski |

## Zanim zaczniesz

- **Konto w każdej sieci nadal jest potrzebne.** Mostek zastępuje na co dzień aplikację, a nie konto. WhatsApp musi też być zainstalowany na jakimś telefonie i otwierany od czasu do czasu, bo inaczej odłączy mostek.
- **Twoje konto może zostać ograniczone lub zablokowane.** WhatsApp, Meta i Discord nie pozwalają na nieoficjalne programy. Nie podłączaj konta, na którego utratę nie możesz sobie pozwolić.
- **Firmy nadal widzą część rzeczy.** To, z kim i kiedy piszesz, zawsze przechodzi przez ich serwery. Wyłączenie ustawień ogranicza to, co z tym robią, ale nie do zera.
- **Nazwy pochodzą z tamtych sieci, a każdy może się tam nazwać „Mama”.** Ukryte znaki i podziały wierszy są z nazw usuwane, ale niespodziewaną prośbę o pieniądze sprawdź tak jak zawsze.
- **Wiadomości są odszyfrowywane na Twoim komputerze**, zanim zostaną na nowo zaszyfrowane dla Signala. Używaj szyfrowania dysku i uruchamiaj mostek tylko na komputerze, któremu ufasz.
- **Komputer musi być włączony**, żeby wiadomości przechodziły. To, co przyszło, gdy był wyłączony, dociera po ponownym uruchomieniu i pokazuje swoją pierwotną godzinę. Messenger, Instagram i Discord oddają w ten sposób do 500 wiadomości na czat. W czacie, który nie ma jeszcze grupy w Signalu, może dotrzeć tylko najnowsza wiadomość, a w Discordzie żadna.

## Instalacja

### Linux

Potrzebujesz systemd, [Go](https://go.dev/dl/) (w wersji z `go.mod`), kompilatora C i [zapasowego numeru telefonu](docs/second-number.pl.md) dla bota. Do wiadomości głosowych przyda się `ffmpeg`.

```sh
./scripts/install.sh
only-signal open
```

Instalator pobiera też [signal-cli](https://github.com/AsamK/signal-cli), jeśli go nie masz, i sprawdza jego sumę kontrolną.

`only-signal open` otwiera w przeglądarce link, który działa jeden raz. Hasło do panelu zmienia się przy każdym uruchomieniu mostka, więc po ponownym uruchomieniu otwórz panel jeszcze raz w ten sam sposób.

### Serwer domowy (ZimaOS, CasaOS, Docker)

Żeby mostek działał bez włączonego komputera, uruchom go w Dockerze na serwerze domowym x86-64. [docs/homelab.pl.md](docs/homelab.pl.md) opisuje, jak to zrobić i jak przenieść mostek, który już działa na komputerze.

### Windows

Otwórz `only-signal.exe`. Pierwsze uruchomienie pobiera signal-cli i osobną kopię Javy (około 190 MB, z kontrolą sum), a potem otwiera panel sterowania. Nie zamykaj okna programu, bo to zatrzymuje mostek. Aby później wrócić do panelu, otwórz `only-signal.exe` jeszcze raz.

- Windows może ostrzec przed nieznanym wydawcą, bo plik nie jest podpisany.
- Aby program uruchamiał się razem z Windows, naciśnij Win+R, wpisz `shell:startup` i umieść tam skrót do `only-signal.exe`.
- Ustawienia są w `%AppData%\only-signal`, a dane kont w `%LocalAppData%\only-signal`.

Aby samodzielnie zbudować program w Windows, zainstaluj Go i kompilator C, na przykład [MinGW-w64](https://www.mingw-w64.org/), a potem uruchom `go build -tags goolm ./cmd/only-signal`.

### Android i iPhone

Poza Signalem nie trzeba niczego instalować. Mostek działa na komputerze, a czaty widać w zwykłej aplikacji Signal na telefonie. Nie ma pliku APK, bo signal-cli nie działa jako aplikacja na Androida.

## Konfiguracja

Panel sterowania prowadzi krok po kroku. Jego język przełączysz na górze strony; zmienia to też język bota i poleceń w terminalu.

1. **Daj botowi konto w Signalu.** Użyj [zapasowego numeru](docs/second-number.pl.md), który odbierze jeden SMS lub połączenie. Nie używaj własnego: rejestracja tutaj wylogowałaby Twój telefon z Signala.
2. **Sparuj swój Signal.** Wyślij botowi kod z panelu. Od tej chwili słucha tylko Ciebie.
3. **Połącz swoje konta.** WhatsApp używa kodu QR lub kodu parowania. W Messengerze i Instagramie najpewniejsze jest zwykle wklejenie ciasteczek z okna przeglądarki, w którym konto jest zalogowane. Działa nagłówek Cookie, polecenie cURL, plik cookies.txt i eksport JSON. Jeśli sieć później Cię wyloguje, panel zaproponuje ponowne połączenie. [Telegram](#telegram) i [Discord](#discord) trzeba najpierw włączyć w części **Więcej sieci**.
4. **Naciśnij Ustawienia** przy każdej sieci, potem **Wyłącz wszystko** przy WhatsAppie, i przejdź przez listę.

Grupa w Signalu pojawia się, gdy w czacie przyjdzie pierwsza nowa wiadomość. Stare wiadomości nie są importowane.

### Telegram

Telegram wpuszcza tylko programy, które mają klucz, więc raz tworzysz własny, za darmo. Naciśnij w panelu **Włącz** przy Telegramie: panel wyjaśnia, jak zdobyć klucz na <https://my.telegram.org/apps>, i zanim go zapisze, sprawdza go w Telegramie. Potem połącz konto kodem QR lub numerem telefonu.

Do Signala trafiają też Twoje grupy i kanały. Każdy staje się tam grupą, gdy pojawi się w nim coś nowego. W niechcianych wyślij `/ukryj`.

### Discord

Discord jest domyślnie wyłączony, bo [zabrania automatyzowania zwykłych kont](https://discord.com/guidelines) i może za to zablokować konto. Jeśli się na to godzisz, naciśnij w panelu **Włącz** przy Discordzie i połącz konto kodem QR: zeskanuj go w aplikacji Discord na telefonie.

Do Signala trafiają wiadomości prywatne i czaty grupowe. Serwery tylko wtedy, gdy wpiszesz je w `discord_servers` w [pliku ustawień](#gdzie-co-jest), bo każdy aktywny kanał staje się grupą w Signalu. Pisanie do osób spoza listy znajomych jest zablokowane, bo Discord traktuje to jak spam.

Obsługa Discorda pochodzi z rozwojowej wersji mautrix-discord, więc może działać mniej gładko niż pozostałe sieci.

### Wyłączanie sieci

Usuń ją z `networks` w pliku ustawień i uruchom mostek ponownie. Od tej pory w ogóle nie łączy się z tą siecią. Aby tylko się wylogować, naciśnij w panelu **Odłącz**.

## Używanie w Signalu

To możesz wysłać botowi. Działają też angielskie odpowiedniki, a polskich znaków nie trzeba wpisywać.

| Wiadomość | Co robi |
|---|---|
| `status` | Pokazuje, które sieci są połączone |
| `szukaj ania` | Szuka w Twoich kontaktach we wszystkich połączonych sieciach, nie zdradzając im, kogo szukasz. Messenger i Instagram nie mają listy kontaktów, więc potrzebują `szukaj fb ania` lub `szukaj ig ania`. Z podaną siecią szuka tylko w niej, a jeśli żaden kontakt nie pasuje, pyta też samą sieć, o ile ma ona wyszukiwarkę |
| `czat wa ania` | Otwiera czat, według nazwy lub numeru telefonu |
| `zadzwoń wa ania` | Wysyła tej osobie link do rozmowy w przeglądarce |
| `czaty` | Wypisuje czaty, które mają grupę w Signalu; `czaty wa ania` zawęża listę |
| `pokaż ania` | Przywraca czat ukryty przez `/ukryj`; samo `pokaż` wypisuje ukryte |
| `ustawienia wa` | Wypisuje ustawienia prywatności i miejsca, w których się je zmienia |
| `prywatnie wa` | Wyłącza wszystko, co da się wyłączyć |
| `pomoc` | Wypisuje te polecenia |

Sieci to `wa`, `fb`, `ig`, `tg` i `dc`. Wewnątrz czatu poniższe polecenia są dla mostka. Wszystko inne, także inne wiadomości zaczynające się od `/`, trafia do drugiej osoby.

| Wiadomość | Co robi |
|---|---|
| `/zadzwoń` | Wysyła link do rozmowy |
| `/kto` | Wypisuje, kto jest w czacie, bo grupa w Signalu pokazuje tylko Ciebie i bota |
| `/nazwa Ania z pracy` | Twoja własna nazwa czatu, której inni nie widzą. Samo `/nazwa` ją cofa |
| `/ukryj` | Przestaje pokazywać czat w Signalu. Wiadomości i połączenia zostają w oryginalnej aplikacji, a bot o nich nie informuje. Czat wraca po `pokaż` lub `czat`. Samo opuszczenie lub usunięcie grupy nie wystarcza: następna wiadomość tworzy nową |
| `/pomoc` | Wypisuje te polecenia |

## Co zmienia „Wyłącz wszystko”

W WhatsAppie: „Ostatnio widziano”, „Online”, zdjęcia profilowego, „Info” i potwierdzeń przeczytania nie widzi nikt, do grup mogą Cię dodawać tylko kontakty, a połączenia od nieznajomych są wyciszone. Ustawienia, które już są bardziej restrykcyjne, zostają bez zmian, a wynik jest odczytywany z WhatsAppa. Bez potwierdzeń przeczytania nie widzisz też cudzych.

Całą resztę, razem z ustawieniami reklam Meta, możesz zmienić tylko Ty. Panel wypisuje je z linkami. Menu bywają przenoszone, więc link może otworzyć stronę o krok od właściwej.

## Połączenia

Ani signal-cli, ani użyta tu biblioteka WhatsAppa nie mają tego, co potrzebne do przesyłania dźwięku rozmowy, więc połączenia nie mogą dzwonić w Signalu. Zamiast tego `/zadzwoń` tworzy losowy link na serwerze [Jitsi Meet](https://jitsi.org), który obie strony otwierają w przeglądarce. Publiczny serwer może poprosić o zalogowanie przed rozpoczęciem rozmowy; własny serwer ustawisz w `call_server`.

## Gdy wiadomości przestają przychodzić

Otwórz panel sterowania. Powie Ci, gdy:

- **Signal chce captchę.** Zdarza się to nowym kontom, które dużo wysyłają. Mostek dawkuje wysyłanie, żeby było to rzadsze: najwyżej około 20 wiadomości na sekundę we wszystkich czatach razem i przez pewien czas jedna na sekundę, jeśli Signal prosi o zwolnienie. Żadna wiadomość nie przepada, reszta czeka w kolejce.
- **Zmienił się Twój numer bezpieczeństwa**, na przykład po ponownej instalacji Signala. Wiadomości czekają, aż potwierdzisz, że to Ty.
- **signal-cli nie działa.** Mostek sam uruchamia go ponownie po awarii i wtedy, gdy nie odpowiada od kilku minut. Jeśli to nie pomaga, na komputerze pojawi się powiadomienie.
- **signal-cli jest za stary.** Signal po kilku miesiącach przestaje przyjmować stare wersje. Zastąp go [najnowszą](https://github.com/AsamK/signal-cli/releases/latest); po instalacji w Linuksie znajdziesz go w `~/.local/bin`. Mostek sam to zauważy.
- **Konto bota jest nieosiągalne**, na przykład gdy komputer wystartował bez internetu. Mostek próbuje dalej i sam wraca do pracy.
- **Sieć Cię odłączyła.** Dostajesz o tym też wiadomość w Signalu, tak samo jak wtedy, gdy sieć nie odpowiada od 15 minut.

Możesz też uruchomić w terminalu `only-signal status`. Kończy się kodem błędu, jeśli coś jest nie tak, a `--json` daje wynik czytelny dla innych programów. Numery telefonów i nazwy kont są w nim pominięte.

Gdy Signal jest nieosiągalny, mostek próbuje wysłać każdą wiadomość przez 15 minut. Potem zostaje tylko w oryginalnej aplikacji, a gdy Signal znów działa, bot mówi, do których czatów zajrzeć.

Przy wyłączaniu komputera mostek potrzebuje kilku sekund, żeby dokończyć to, co jest w drodze. Jeśli to za mało albo zabraknie prądu, bot po następnym uruchomieniu powie Ci, co sprawdzić w obu kierunkach.

Z Signala nie da się wysłać zdjęć do jednorazowego wyświetlenia, naklejek, ankiet ani wzmianek (@). Zamiast tego dostajesz informację. Wizytówki są wysyłane jako tekst, z nazwą i numerami. Animowane naklejki, których Signal nie umie pokazać, przychodzą jako ich emoji. Przeczytanie czatu w Signalu nie oznacza go jako przeczytanego w drugiej aplikacji. Czaty wyciszone w tamtej aplikacji tutaj nadal powiadamiają, więc wycisz też ich grupy w Signalu.

Informacje o niedostarczonych wiadomościach przychodzą w Twoim własnym czacie z botem, nigdy w grupie czatu, i cytują to, co było w wiadomości. Kontakty mogą pisać tylko w grupach, więc nie podrobią takiej informacji.

## Wiadomości z własnych skryptów

Gdy mostek działa, `only-signal tell "Kopia zapasowa gotowa"` sprawia, że bot wysyła Ci ten tekst w Signalu.

## Gdzie co jest

| | |
|---|---|
| `~/.config/only-signal/config.yaml` | Ustawienia |
| `~/.local/share/only-signal/` | Klucze kont, bazy danych, zdjęcia kontaktów |

W Linuksie usługa może zapisywać tylko w tych dwóch folderach i nie ma dostępu do Twoich kluczy SSH i GPG ani do profilu Firefoksa. Jeśli przeniesiesz foldery opcją `--config` lub `--data`, zmień też `ReadWritePaths` w pliku usługi.

Folder z danymi daje pełny dostęp do Twoich kont. Nigdy go nie udostępniaj ani nie dodawaj do repozytorium. Treść wiadomości nie trafia do bazy tego programu, ale biblioteki sieci i signal-cli mają własne bazy.

To, co mostek przechowuje o wiadomości, jest usuwane po 60 dniach. Zmienisz to jednym suwakiem na dole panelu, wspólnym dla wszystkich sieci: od 7 dni do „nigdy”. Z Signala i oryginalnych aplikacji nic nie znika. Najnowsza wiadomość każdego czatu zostaje, bo od niej mostek zaczyna po przerwie.

Logi: `journalctl --user -u only-signal`

## Rozwijanie programu

```sh
make test
make build
make smoke
```

| Folder | Co to jest |
|---|---|
| `internal/front` | Przedstawia Signal silnikowi mostków mautrix tak, jakby był serwerem Matrixa |
| `internal/signalcli` | Uruchamia signal-cli i z nim rozmawia |
| `internal/app` | Parowanie, polecenia, logowanie, przełączniki prywatności, panel sterowania |
| `internal/i18n` | Wszystkie teksty po polsku. Testy nie przechodzą, jeśli któregoś brakuje |

Testy uruchamiają prawdziwy silnik między udawaną siecią a udawanym signal-cli. Nie łączą się z żadną usługą. Jeden z nich odgrywa losowe rozmowy z awariami i ponownymi uruchomieniami; `internal/app/random_test.go` mówi, jak puścić go na dłużej. `make smoke` prowadzi gotowy program przez całą pierwszą konfigurację z udawanym signal-cli.

## Podziękowania i licencja

Program korzysta z [mautrix](https://github.com/mautrix), którego autorem jest Tulir Asokan wraz ze współtwórcami, i z [signal-cli](https://github.com/AsamK/signal-cli), którego autorem jest AsamK. Licencja: [GNU AGPL v3](LICENSE), tak jak w mostkach mautrix. Projekt nie jest powiązany z Signalem, Metą, Telegramem ani Discordem.
