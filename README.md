# WLED-Airplay-Sync

**English** · [Deutsch](#deutsch)

An AirPlay 2 receiver in a Docker container that makes [WLED](https://kno.wled.ge) react to your music, in sync with
your speakers. It analyses the audio stream directly instead of listening through a microphone, and sends the result to
WLED as Audio Sync (V2).

    iPhone ─┬─ AirPlay 2 ─► speakers (sound)
            └─ AirPlay 2 ─► this container ─ audio analysis ─► WLED (light)

<img src="docs/screenshot.jpg" alt="Web interface" width="480">

- **Back to the microphone by itself:** WLED switches to AirPlay during playback and back to its microphone afterwards.
- **Measured offset:** the container plays a test pattern on an AirPlay speaker, WLED listens, and the delay is set for you.
- **Everything in the web interface**, in English and German.

> **Status:** Developed against WLED 16.1.0 and tested with simulated WLED devices and AirPlay 2 between two containers.
> Feedback from real setups is welcome.

## Requirements

- WLED with AudioReactive **enabled** (Config → Usermods). The container sets the sync mode itself.
- Container, iPhone, speakers and WLED on the same network/VLAN.
- An x86-64 Docker host. Automatic calibration also needs a microphone on the WLED controller.

## Installation with Docker

Works on any x86-64 Linux host. Docker Desktop on macOS and Windows is not suitable, because AirPlay discovery and timing
need direct access to your network.

**Option A: host network.** The simplest way, if UDP 319/320 are free on the host:

```bash
mkdir airplay-wled && cd airplay-wled
wget https://raw.githubusercontent.com/daranto/WLED-Airplay-Sync/main/docker-compose.yml
docker compose up -d
```

Or without Compose:

```bash
docker run -d --name airplay-wled --network host --cap-add SYS_NICE --restart unless-stopped \
  -v airplay-wled:/data ghcr.io/daranto/wled-airplay-sync:latest
```

If the host already runs Avahi (check with `systemctl is-active avahi-daemon`), set `ENABLE_AVAHI=0` and enable the two
commented volumes in the Compose file. The container then uses the host's Avahi.

**Option B: own IP address.** Use [docker-compose.macvlan.yml](docker-compose.macvlan.yml) if another AirPlay receiver or
PTP service runs on the host. Adjust interface, subnet, gateway and address first. The host itself cannot reach a macvlan
container, so open the web interface from another device. This normally does not work over Wi-Fi.

Then open `http://<ip>:8080` (host address for option A, container address for option B), enter your WLED address and save.

A host firewall must allow the home network to reach the container: TCP 7000 and 8080, UDP 319, 320, 5353 and 11988, plus
the dynamic ports AirPlay negotiates (32768–60999).

Update: `docker compose pull && docker compose up -d`

## Installation on Unraid

1. Fetch the template in the Unraid terminal:

       wget -O /boot/config/plugins/dockerMan/templates-user/my-airplay-wled.xml https://raw.githubusercontent.com/daranto/WLED-Airplay-Sync/main/unraid/airplay-wled.xml

2. Docker → Add Container → template `airplay-wled`. Use network `br0` and enter a free static IP.
3. Open `http://<container-ip>:8080`, enter your WLED address and save.

## Usage

1. **Calibrate once:** choose an AirPlay speaker near the LEDs and press “Calibrate automatically”. The test pattern plays
   for about 25 seconds at the speaker's current volume and must be clearly audible at the WLED microphone.
2. **Check:** “Compare sound and light” plays one beat per second while the LEDs flash. Use “Fine adjustment” to shift what is left.
3. **Play:** select your speakers **and** this device in the AirPlay menu, and choose a WLED effect marked ♪ or ♫.

Calibrate again after changing speakers or moving them. During calibration the device disappears from the AirPlay menu.

## Settings

Changes apply immediately and are stored in `/data/settings.json`. Initial values can be set as environment variables. They
are used until you save in the web interface for the first time: `AIRPLAY_NAME`, `WLED_HOSTS` (comma-separated),
`SENSITIVITY`, `MIC_SWITCH`, `IDLE_SECONDS`, `OFFSET_MS` (`auto` or a number).
Always read from the environment: `WEB_PORT` (default 8080), `ENABLE_AVAHI` and `TZ`.

## Troubleshooting

- **Device or speakers missing:** different VLAN, or mDNS is blocked.
- **Playback does not start, or the speaker's clock does not synchronise:** check UDP 319/320. Only one AirPlay 2 receiver per IP address.
- **Too little microphone data:** multicast `239.0.0.1` does not arrive. Check IGMP snooping and the querier.
- **Apple TV or Mac as calibration speaker:** they may require pairing, which is not supported.
- **WLED with a settings PIN:** switching is rejected.

## How it works

- The mode is changed through `/json/cfg` with `"sv": false`, so nothing is written to flash. After a WLED restart the
  microphone is active again. Values that WLED would reset on partial updates are sent along unchanged.
- [Shairport Sync](https://github.com/mikebrady/shairport-sync) and [NQPTP](https://github.com/mikebrady/nqptp) receive the
  audio, a small Go program (`bridge/`) analyses it, and [cliairplay](https://github.com/music-assistant/airplay-cli) plays the test pattern.
- Build: `docker build -t airplay-wled .` · Tests: `docker run --rm -v "$PWD/bridge":/src -w /src golang:1.26-alpine go test ./...`

## Disclaimer

- **Flashing lights:** music-reactive effects can trigger seizures in people with photosensitive epilepsy.
- **No warranty:** use at your own risk. The authors are not liable for damage to devices, installations or data.
- **Home network only:** the web interface has no login. Do not expose it to the internet.
- **Not affiliated:** this is an independent hobby project, not affiliated with or endorsed by Apple, Sonos, WLED, Unraid or
  Music Assistant. AirPlay, iPhone and Apple TV are trademarks of Apple Inc. All other names belong to their respective owners.
- Much of this project was written with the help of AI (Claude).

## License

The code in this repository is under the [MIT License](LICENSE). The container image also contains third-party software
under its own licenses, among others NQPTP (GPL-2.0), cliairplay (GPL-3.0, texts in `/opt/cliairplay`), FFmpeg (LGPL),
Shairport Sync and Alpine Linux packages. The [Dockerfile](Dockerfile) lists sources and versions.

---

# Deutsch

[English](#wled-airplay-sync) · **Deutsch**

Ein AirPlay-2-Empfänger als Docker-Container, der [WLED](https://kno.wled.ge) synchron zu deinen Lautsprechern auf Musik
reagieren lässt. Er analysiert den Ton direkt, statt über ein Mikrofon mitzuhören, und schickt das Ergebnis als Audio Sync
(V2) an WLED.

- **Von selbst zurück zum Mikrofon:** Beim Abspielen schaltet WLED auf AirPlay, danach wieder aufs Mikrofon.
- **Gemessener Offset:** Der Container spielt ein Testmuster auf einem AirPlay-Lautsprecher, WLED hört zu, der Versatz wird automatisch gesetzt.
- **Alles auf der Weboberfläche**, auf Deutsch und Englisch.

> **Stand:** Entwickelt für WLED 16.1.0, getestet mit simulierten WLED-Geräten und AirPlay 2 zwischen zwei Containern.
> Rückmeldungen aus echten Umgebungen sind willkommen.

## Voraussetzungen

- WLED mit **aktiviertem** AudioReactive (Config → Usermods). Den Sync-Modus stellt der Container selbst um.
- Container, iPhone, Lautsprecher und WLED im selben Netz/VLAN.
- Ein Docker-Host mit x86-64. Das automatische Einmessen braucht außerdem ein Mikrofon am WLED-Controller.

## Installation mit Docker

Läuft auf jedem Linux-Host mit x86-64. Docker Desktop unter macOS und Windows eignet sich nicht, weil AirPlay für Suche und
Zeitabgleich direkten Zugang zum Netzwerk braucht.

**Variante A: Host-Netzwerk.** Der einfachste Weg, wenn UDP 319/320 auf dem Host frei sind:

```bash
mkdir airplay-wled && cd airplay-wled
wget https://raw.githubusercontent.com/daranto/WLED-Airplay-Sync/main/docker-compose.yml
docker compose up -d
```

Oder ohne Compose:

```bash
docker run -d --name airplay-wled --network host --cap-add SYS_NICE --restart unless-stopped \
  -v airplay-wled:/data ghcr.io/daranto/wled-airplay-sync:latest
```

Läuft auf dem Host schon Avahi (prüfen mit `systemctl is-active avahi-daemon`), in der Compose-Datei `ENABLE_AVAHI=0` setzen
und die beiden auskommentierten Volumes aktivieren. Der Container nutzt dann das Avahi des Hosts.

**Variante B: eigene IP-Adresse.** Die [docker-compose.macvlan.yml](docker-compose.macvlan.yml) nehmen, wenn auf dem Host
schon ein AirPlay-Empfänger oder PTP-Dienst läuft. Vorher Interface, Subnetz, Gateway und Adresse anpassen. Der Host selbst
erreicht einen macvlan-Container nicht, die Weboberfläche also von einem anderen Gerät öffnen. Über WLAN klappt das meist nicht.

Danach `http://<IP>:8080` öffnen (Variante A: Adresse des Hosts, Variante B: Adresse des Containers), WLED-Adresse eintragen und speichern.

Eine Firewall auf dem Host muss dem Heimnetz Zugriff erlauben: TCP 7000 und 8080, UDP 319, 320, 5353 und 11988, dazu die
von AirPlay ausgehandelten dynamischen Ports (32768–60999).

Aktualisieren: `docker compose pull && docker compose up -d`

## Installation auf Unraid

1. Template im Unraid-Terminal holen:

       wget -O /boot/config/plugins/dockerMan/templates-user/my-airplay-wled.xml https://raw.githubusercontent.com/daranto/WLED-Airplay-Sync/main/unraid/airplay-wled.xml

2. Docker → Add Container → Template `airplay-wled`. Netzwerk `br0` und eine freie feste IP eintragen.
3. `http://<Container-IP>:8080` öffnen, WLED-Adresse eintragen und speichern.

## Benutzung

1. **Einmal einmessen:** Einen AirPlay-Lautsprecher bei den LEDs wählen und „Automatisch einmessen“ drücken. Das Testmuster
   läuft etwa 25 Sekunden in der aktuellen Lautstärke und muss am WLED-Mikrofon gut hörbar sein.
2. **Prüfen:** „Ton und Licht vergleichen“ spielt einen Schlag pro Sekunde, dazu blitzen die LEDs. Den Rest verschiebt der „Feinabgleich“.
3. **Abspielen:** Im AirPlay-Menü die Lautsprecher **und** dieses Gerät auswählen, in WLED einen Effekt mit ♪ oder ♫.

Nach einem Wechsel von Lautsprecher oder Standort neu einmessen. Währenddessen verschwindet das Gerät aus dem AirPlay-Menü.

## Einstellungen

Änderungen gelten sofort und liegen in `/data/settings.json`. Startwerte lassen sich als Umgebungsvariablen setzen. Sie gelten,
bis zum ersten Mal auf der Weboberfläche gespeichert wurde: `AIRPLAY_NAME`, `WLED_HOSTS` (mit Komma getrennt),
`SENSITIVITY`, `MIC_SWITCH`, `IDLE_SECONDS`, `OFFSET_MS` (`auto` oder eine Zahl).
Immer aus der Umgebung kommen `WEB_PORT` (Standard 8080), `ENABLE_AVAHI` und `TZ`.

## Fehlersuche

- **Gerät oder Lautsprecher fehlen:** anderes VLAN oder mDNS blockiert.
- **Wiedergabe startet nicht oder die Uhr des Lautsprechers synchronisiert sich nicht:** UDP 319/320 prüfen. Nur ein AirPlay-2-Empfänger pro IP-Adresse.
- **Zu wenige Mikrofondaten:** Multicast `239.0.0.1` kommt nicht an. IGMP-Snooping und Querier prüfen.
- **Apple TV oder Mac zum Einmessen:** Sie können eine Kopplung verlangen, das wird nicht unterstützt.
- **WLED mit Einstellungs-PIN:** Die Umschaltung wird abgelehnt.

## Haftungsausschluss

- **Blitzendes Licht:** Musikgesteuerte Effekte können bei Menschen mit photosensitiver Epilepsie Anfälle auslösen.
- **Keine Gewähr:** Benutzung auf eigene Gefahr. Keine Haftung für Schäden an Geräten, Installationen oder Daten.
- **Nur im Heimnetz:** Die Weboberfläche hat keine Anmeldung und gehört nicht ins Internet.
- **Unabhängig:** Dies ist ein privates Hobbyprojekt ohne Verbindung zu Apple, Sonos, WLED, Unraid oder Music Assistant.
  AirPlay, iPhone und Apple TV sind Marken der Apple Inc., alle anderen Namen gehören ihren jeweiligen Inhabern.
- Große Teile des Projekts sind mit Hilfe von KI (Claude) entstanden.

## Lizenz

Der Code in diesem Repository steht unter der [MIT-Lizenz](LICENSE). Das Container-Image enthält zusätzlich Software Dritter
unter eigenen Lizenzen, unter anderem NQPTP (GPL-2.0), cliairplay (GPL-3.0, Texte unter `/opt/cliairplay`), FFmpeg (LGPL),
Shairport Sync und Alpine-Pakete. Quellen und Versionen stehen im [Dockerfile](Dockerfile).
