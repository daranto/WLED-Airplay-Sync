#!/bin/sh
# Startet alle Dienste. Endet einer, endet der Container, und Docker startet ihn neu.
set -eu

AIRPLAY_NAME=$(printf %s "${AIRPLAY_NAME:-WLED}" | tr -d '"\\\n' | cut -c1-50)
export AIRPLAY_NAME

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
shairport-sync & sps=$!

# Erst die Bridge beenden: Sie schaltet WLED zurück aufs Mikrofon.
trap 'stopping=1; kill -TERM $bridge 2>/dev/null || true' TERM INT

while kill -0 $bridge 2>/dev/null && kill -0 $nqptp 2>/dev/null && kill -0 $sps 2>/dev/null; do
  sleep 1 & wait $! || true
done
kill -TERM $bridge 2>/dev/null || true
while kill -0 $bridge 2>/dev/null; do sleep 0.2; done
kill -TERM $sps $nqptp 2>/dev/null || true
[ "$stopping" = 1 ] && exit 0
echo "Ein Dienst wurde unerwartet beendet." >&2
exit 1
