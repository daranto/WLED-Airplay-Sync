#!/bin/sh
# Startet alle Dienste. Endet einer, endet der Container, und Docker startet ihn neu.
set -eu

# Hier hinterlegt die Bridge den auf der Webseite eingestellten AirPlay-Namen.
export NAME_FILE=/run/airplay-name
# Existiert diese Datei, hält die Bridge den Empfang an, um selbst zu senden (Bestätigung: Datei + "d").
export PAUSE_FILE=/run/airplay-pause
rm -f "$NAME_FILE" "$PAUSE_FILE" "${PAUSE_FILE}d"

# Feste Geräte-ID: Die Container-MAC kann sich bei einem Update ändern oder dem Host gehören.
mkdir -p /data
if ! grep -qE '^0x[0-9A-F]{12}$' /data/device-id 2>/dev/null; then
  echo "0x02$(head -c5 /dev/urandom | od -An -tx1 | tr -d ' \n' | tr a-f A-F)" > /data/device-id
fi
AIRPLAY_DEVICE_ID=$(cat /data/device-id)
sed "s/@DEVICE_ID@/${AIRPLAY_DEVICE_ID}L/" /etc/shairport-sync.conf.in > /etc/shairport-sync.conf

if [ "${ENABLE_AVAHI:-1}" = 1 ]; then
  rm -f /run/dbus/dbus.pid /run/dbus/pid /run/avahi-daemon/pid
  dbus-uuidgen --ensure
  dbus-daemon --system
  avahi-daemon --daemonize --no-chroot
fi

PIPE=/tmp/shairport-sync-blockaudio
[ -p "$PIPE" ] || mkfifo "$PIPE"

stopping=0
wled-bridge & bridge=$!
nqptp & nqptp=$!
sleep 1
while [ ! -s "$NAME_FILE" ] && kill -0 $bridge 2>/dev/null; do sleep 0.2; done

start_airplay() {
  name=$(cat "$NAME_FILE" 2>/dev/null || echo WLED)
  export AIRPLAY_NAME="$name"
  shairport-sync & sps=$!
}
stop_proc() {
  kill -TERM $1 2>/dev/null || true
  i=0
  while kill -0 $1 2>/dev/null && [ $i -lt 25 ]; do sleep 0.2; i=$((i+1)); done
  kill -KILL $1 2>/dev/null || true
}
start_airplay

# Erst die Bridge beenden: Sie schaltet WLED zurück aufs Mikrofon.
trap 'stopping=1; kill -TERM $bridge 2>/dev/null || true' TERM INT

while kill -0 $bridge 2>/dev/null && kill -0 $nqptp 2>/dev/null && kill -0 $sps 2>/dev/null; do
  sleep 1 & wait $! || true
  if [ "$stopping" = 0 ] && [ "$(cat "$NAME_FILE")" != "$name" ]; then
    echo "AirPlay-Name geändert, starte den Empfang neu"
    stop_proc $sps
    start_airplay
  fi
  if [ "$stopping" = 0 ] && [ -e "$PAUSE_FILE" ]; then
    stop_proc $sps
    stop_proc $nqptp
    touch "${PAUSE_FILE}d"
    while [ -e "$PAUSE_FILE" ] && [ "$stopping" = 0 ] && kill -0 $bridge 2>/dev/null; do sleep 0.3 & wait $! || true; done
    rm -f "${PAUSE_FILE}d"
    [ "$stopping" = 0 ] || break
    nqptp & nqptp=$!
    sleep 1
    start_airplay
  fi
done
kill -TERM $bridge 2>/dev/null || true
while kill -0 $bridge 2>/dev/null; do sleep 0.2; done
kill -TERM $sps $nqptp 2>/dev/null || true
[ "$stopping" = 1 ] && exit 0
echo "Ein Dienst wurde unerwartet beendet." >&2
exit 1
