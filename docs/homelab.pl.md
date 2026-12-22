# Uruchomienie na serwerze domowym

[English](homelab.md) · **Polski**

Mostek musi działać cały czas, więc mały serwer, który jest zawsze włączony, nadaje się do tego lepiej niż komputer. Działa to na ZimaOS, CasaOS i każdym Linuksie x86-64 z Dockerem. Płytki ARM, takie jak Raspberry Pi, nie są obsługiwane, bo signal-cli ma bibliotekę natywną tylko dla x86-64. Starsze procesory wystarczą: obraz używa wersji signal-cli w Javie, która nie potrzebuje AVX2.

Panel sterowania jest dostępny tylko pod własnym adresem serwera `127.0.0.1`, więc nikt inny w Twojej sieci go nie otworzy. Z komputera otwierasz go przez SSH.

## 1. Przygotuj serwer

W ZimaOS najpierw włącz SSH w ustawieniach. Potem na komputerze:

```sh
ssh uzytkownik@serwer
sudo mkdir -p /DATA/AppData/only-signal/config /DATA/AppData/only-signal/data
sudo chown -R 1000:1000 /DATA/AppData/only-signal
sudo chmod 700 /DATA/AppData/only-signal
```

## 2. Zbuduj i uruchom

Skopiuj projekt na serwer i zbuduj go tam:

```sh
rsync -a --exclude .git --exclude /only-signal --exclude /dist ./ uzytkownik@serwer:only-signal/
ssh uzytkownik@serwer
cd only-signal/packaging
sudo docker compose up -d --build
```

Wcześniej ustaw w `packaging/docker-compose.yml` swoją strefę czasową w `TZ`, a jeśli serwer trzyma dane aplikacji gdzie indziej, także obie ścieżki `/DATA/AppData/...`.

## 3. Otwórz panel

Na komputerze:

```sh
DOCKER="sudo docker" scripts/remote-panel.sh uzytkownik@serwer
```

Pomiń `DOCKER=...`, jeśli Twój użytkownik może używać dockera bez sudo. Dalej postępuj tak, jak opisuje [README](../README.pl.md#konfiguracja).

## Przenoszenie mostka, który już działa na komputerze

Konta, grupy w Signalu i logowania można przenieść, więc nie trzeba niczego konfigurować od nowa. **Nigdy nie uruchamiaj obu naraz**: dwie kopie tych samych kont mylą Signal i WhatsApp i mogą spowodować ich odłączenie.

```sh
systemctl --user disable --now only-signal
rsync -a ~/.config/only-signal/config.yaml uzytkownik@serwer:/tmp/os-config/
rsync -a --exclude panel-token ~/.local/share/only-signal/ uzytkownik@serwer:/tmp/os-data/
ssh uzytkownik@serwer 'sudo cp -a /tmp/os-config/. /DATA/AppData/only-signal/config/ &&
  sudo cp -a /tmp/os-data/. /DATA/AppData/only-signal/data/ &&
  sudo chown -R 1000:1000 /DATA/AppData/only-signal && rm -rf /tmp/os-config /tmp/os-data'
```

Potem uruchom mostek na serwerze tak jak w kroku 2. Gdy już działa, usuń kopię z komputera, bo nadal daje dostęp do Twoich kont: `rm -rf ~/.local/share/only-signal`.

## Na co dzień

| | |
|---|---|
| Stan | `sudo docker exec only-signal only-signal status` |
| Logi | `sudo docker logs only-signal` |
| Aktualizacja | Skopiuj nowy kod, a potem uruchom `sudo docker compose up -d --build` w `packaging` |
| Ustawienia | Zmień `/DATA/AppData/only-signal/config/config.yaml`, a potem uruchom `sudo docker restart only-signal` |
| Wiadomość do siebie | `sudo docker exec only-signal only-signal tell "Kopia zapasowa gotowa"` |

Na serwerze nie ma powiadomień na pulpicie. Gdy Signal lub signal-cli przestaje działać, Docker oznacza kontener jako *unhealthy*, co widać w panelu ZimaOS. O problemach z siecią nadal dowiadujesz się z wiadomości w Signalu.

Kopię zapasową `/DATA/AppData/only-signal` trzymaj tylko w miejscu tak samo prywatnym jak serwer. Każdy, kto ma ten folder, może czytać i wysyłać wiadomości jako Ty.
