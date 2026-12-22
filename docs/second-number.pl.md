# Skąd wziąć drugi numer telefonu

[English](second-number.md) · **Polski**

Bot potrzebuje własnego konta w Signalu, a więc i własnego numeru telefonu. Numer musi odebrać tylko **jeden SMS lub jedno połączenie**. Potem bot działa na Twoim komputerze, więc drugi telefon nie jest potrzebny.

## Czego użyć

| Możliwość | Zalety | Na co uważać |
|---|---|---|
| **Karta prepaid lub eSIM** (zalecane) | Signal i WhatsApp przyjmują zwykłe numery komórkowe | W wielu krajach, także w Polsce, do rejestracji potrzebny jest dokument. Doładowuj ją na tyle często, żeby nie wygasła. |
| **Własny telefon stacjonarny** | Nic dodatkowo nie kosztuje. Zaznacz w panelu „Zadzwoń zamiast SMS-a”. | Signal najpierw każe spróbować SMS-a i odczekać, zanim zadzwoni. |
| **Płatny numer internetowy**, na przykład [JMP.chat](https://jmp.chat) (otwarty kod, numery z USA i Kanady) | Nie potrzeba karty SIM | Signal może go odrzucić, a WhatsApp nie obsługuje numerów internetowych. |

## Zupełnie bez numeru (nowość)

Signal [testuje rejestrację bez numeru telefonu](https://www.privacyguides.org/news/2026/09/16/signal-enables-phone-number-less-registration-in-beta.md) w wersji beta na Androida, za jednorazową opłatą około 3 dolarów. Konto bota zakłada się wtedy na drugim telefonie lub w osobnym profilu użytkownika Androida, a potem łączy przyciskiem „Pokaż kod QR” w panelu. **Nikt jeszcze nie sprawdził tego z only-signal.**

## Czego unikać

**Darmowych stron do odbierania SMS-ów oraz numerów współdzielonych i wynajmowanych.** Ktoś inny może odebrać następny kod dla tego numeru i przejąć konto bota. Takie numery bywają też od dawna zużyte.

## Zachowaj ten numer

Jeśli go stracisz, następna osoba, która go dostanie, może zarejestrować go w Signalu i bot przestanie działać. Twoich starych wiadomości nie przeczyta.

## Dwa konta Signala na jednym telefonie

Do only-signal nie jest to potrzebne. Jeśli mimo to chcesz je mieć, Signal pozwala na jedno konto w aplikacji, więc potrzebna jest jej druga kopia:

- **Android:** profil służbowy utworzony w [Shelter](https://f-droid.org/packages/net.typeblog.shelter/) (otwarty kod) albo wbudowana funkcja telefonu, zwykle „Dual Messenger” lub „Klonowanie aplikacji”.
- **Komputer:** Signal Desktop może działać z drugim profilem: `signal-desktop --user-data-dir="$HOME/.config/Signal-second"`. I tak trzeba go połączyć z telefonem.
