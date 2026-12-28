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

2. Docker → Add Container → Template `airplay-wled`. Netzwerk `br0`, eine freie feste IP und die WLED-Adresse eintragen.
3. Oberfläche öffnen (`http://<Container-IP>:8080`) und „Testsignal starten". Die LEDs reagieren ohne Ton.

Das Image `ghcr.io/daranto/wled-airplay-sync:latest` (x86-64) baut GitHub Actions bei jeder Änderung auf `main`.
Updates erscheinen in Unraid wie bei anderen Containern. Selbst bauen: `docker build -t airplay-wled .`

## Benutzung

Am iPhone im AirPlay-Menü Sonos **und** „WLED" auswählen, in WLED einen Effekt mit ♪ oder ♫ wählen.

**Einmessen:** Beim ersten Abspielen sendet WLED etwa 25 s lang seine Mikrofondaten. Aus der Verschiebung zum
Original berechnet die Bridge den Offset und speichert ihn. Dafür muss die Musik am Mikrofon hörbar sein.
Nach einem Wechsel von Lautsprecher oder Standort „Neu einmessen" drücken. Klappt es nicht, wird ein
Schätzwert benutzt; der Regler „Feinabgleich" hilft in beiden Fällen.

## Einstellungen

| Variable | Standard | Bedeutung |
|---|---|---|
| `WLED_HOSTS` | – | IP(s) der Controller, mit Komma getrennt |
| `AIRPLAY_NAME` | `WLED` | Name im AirPlay-Menü |
| `MIC_SWITCH` | `true` | automatische Umschaltung; bei `false` in WLED selbst „Receive" einstellen |
| `AUTO_CALIBRATE` | `true` | beim ersten Abspielen einmessen |
| `OFFSET_MS` | `auto` | feste Zahl schaltet die Automatik ab |
| `IDLE_SECONDS` | `15` | Stille bis zur Rückkehr zum Mikrofon |
| `SENSITIVITY` | `1` | Stärke der Effekte, 0.1 bis 5 |
| `WEB_PORT` | `8080` | Port der Oberfläche |

## Fehlersuche

- **„WLED" fehlt im AirPlay-Menü:** anderes VLAN oder mDNS blockiert.
- **Wiedergabe startet nicht:** UDP 319/320 prüfen (nur ein AirPlay-2-Empfänger pro IP).
- **Einmessen meldet „zu wenige Mikrofondaten":** Multicast `239.0.0.1` kommt nicht an, IGMP-Snooping bzw. Querier prüfen.
- **WLED mit Einstellungs-PIN:** Die Umschaltung wird abgelehnt.
- Die Oberfläche hat keine Anmeldung und gehört nur ins Heimnetz.

## Technik

- Der Moduswechsel läuft über `/json/cfg` mit `"sv": false`: kein Schreiben in den Flash, nach einem
  WLED-Neustart ist wieder das Mikrofon aktiv. Werte, die WLED bei Teil-Updates zurücksetzen würde
  (FPS, Auto-Weiß, Gamma, Fernbedienungen), schickt die Bridge unverändert mit.
- Tests: `docker run --rm -v "$PWD/bridge":/src -w /src golang:1.26-alpine go test ./...`
- `test/` enthält WLED-Attrappe und AirPlay-Testsender (klassisches AirPlay; der PTP-Teil von AirPlay 2 braucht ein Apple-Gerät).
