# WLED-Airplay-Sync

AirPlay-2-Empfänger im Container: analysiert die Musik live und schickt sie zeitgenau als
WLED Audio Sync (V2) an WLED. Beim Abspielen schaltet WLED auf AirPlay, danach zurück aufs Mikrofon.

    iPhone ─┬─ AirPlay 2 ─► Sonos (Ton)
            └─ AirPlay 2 ─► shairport-sync ─► wled-bridge ─ UDP 11988 ─► WLED

## Voraussetzungen

- WLED 16.1.0, dort AudioReactive **aktiviert** (Config → Usermods). Den Sync-Modus stellt die Bridge selbst um.
- Container, iPhone, Sonos und WLED im selben Netz/VLAN.

## Installation auf Unraid

1. Template im Unraid-Terminal holen:

       wget -O /boot/config/plugins/dockerMan/templates-user/my-airplay-wled.xml https://raw.githubusercontent.com/daranto/WLED-Airplay-Sync/main/unraid/airplay-wled.xml

2. Docker → Add Container → Template `airplay-wled`. Netzwerk `br0`, eine freie feste IP eintragen.
3. Oberfläche öffnen (`http://<Container-IP>:8080`), WLED-Adresse eintragen, speichern und „Testsignal starten". Die LEDs reagieren ohne Ton.

Das Image `ghcr.io/daranto/wled-airplay-sync:latest` (x86-64) baut GitHub Actions bei jeder Änderung auf `main`.
Updates erscheinen in Unraid wie bei anderen Containern. Selbst bauen: `docker build -t airplay-wled .`

## Benutzung

Am iPhone im AirPlay-Menü Sonos **und** „WLED" auswählen, in WLED einen Effekt mit ♪ oder ♫ wählen.

**Einmessen:** Auf der Oberfläche einen AirPlay-Lautsprecher in der Nähe der LEDs wählen und „Automatisch einmessen"
drücken. Der Container spielt dort etwa 25 s lang ein Testmuster, WLED hört mit seinem Mikrofon zu, und aus der
Verschiebung ergibt sich der Offset. Der Lautsprecher nutzt seine aktuelle Lautstärke und muss am Mikrofon gut hörbar sein.

**Prüfen:** „Ton und Licht vergleichen" spielt einen Schlag pro Sekunde und lässt die LEDs dazu blitzen. Mit dem Regler
„Feinabgleich" lässt sich der Rest nach Gehör verschieben, das wirkt sofort.

Währenddessen ist der Container am iPhone nicht auswählbar. Wurde nie eingemessen, versucht er es beim ersten Abspielen
mit der laufenden Musik (abschaltbar), sonst gilt ein Schätzwert.

## Einstellungen

Alles wird auf der Weboberfläche eingestellt und gilt sofort: AirPlay-Name, WLED-Adressen, Empfindlichkeit,
Mikrofon-Umschaltung, Wartezeit, automatisches Einmessen und fester Offset. Gespeichert wird in `/data/settings.json`.

Für Compose lassen sich Startwerte als Variablen setzen. Sie gelten nur, bis zum ersten Mal auf der Oberfläche
gespeichert wurde: `AIRPLAY_NAME`, `WLED_HOSTS` (mit Komma getrennt), `SENSITIVITY`, `MIC_SWITCH`, `IDLE_SECONDS`,
`AUTO_CALIBRATE`, `OFFSET_MS` (`auto` oder Zahl). Immer als Variable: `WEB_PORT` (Standard 8080) und `ENABLE_AVAHI`.

## Fehlersuche

- **„WLED" fehlt im AirPlay-Menü:** anderes VLAN oder mDNS blockiert.
- **Wiedergabe startet nicht:** UDP 319/320 prüfen (nur ein AirPlay-2-Empfänger pro IP).
- **Kein Lautsprecher in der Liste:** mDNS prüfen. Apple TV und Macs können eine Kopplung verlangen und sind dann nicht nutzbar.
- **„Uhr des Lautsprechers synchronisiert sich nicht":** UDP 319/320 zwischen Lautsprecher und Container ist blockiert.
- **Einmessen meldet „zu wenige Mikrofondaten":** Multicast `239.0.0.1` kommt nicht an, IGMP-Snooping bzw. Querier prüfen.
- **WLED mit Einstellungs-PIN:** Die Umschaltung wird abgelehnt.
- Die Oberfläche hat keine Anmeldung und gehört nur ins Heimnetz.

## Technik

- Der Moduswechsel läuft über `/json/cfg` mit `"sv": false`: kein Schreiben in den Flash, nach einem
  WLED-Neustart ist wieder das Mikrofon aktiv. Werte, die WLED bei Teil-Updates zurücksetzen würde
  (FPS, Auto-Weiß, Gamma, Fernbedienungen), schickt die Bridge unverändert mit.
- Tests: `docker run --rm -v "$PWD/bridge":/src -w /src golang:1.26-alpine go test ./...`
- `test/` enthält WLED-Attrappe und AirPlay-Testsender (klassisches AirPlay). AirPlay 2 lässt sich mit einem zweiten Container als Lautsprecher testen..
- Zum Einmessen liegt im Image [cliairplay](https://github.com/music-assistant/airplay-cli) von Music Assistant (GPL-3.0,
  Lizenztexte unter `/opt/cliairplay`). Es läuft als eigenes Programm; solange ruht der AirPlay-Empfang, weil beide UDP 319/320 brauchen.
