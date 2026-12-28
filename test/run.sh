#!/bin/sh
# Startet den Container im Testnetz (klassisches AirPlay, da pyatv kein PTP kann) und streamt $1.
cd "$(dirname "$0")/.."
docker rm -f aw-send aw-app >/dev/null 2>&1
docker run -d --name aw-app --network awtest --cap-add=SYS_NICE -p 127.0.0.1:18080:8080 -v aw-data:/data -e AIRPLAY_NAME="Wohnzimmer LEDs" \
  -e WLED_HOSTS=aw-fake1,aw-fake2 --entrypoint sh airplay-wled:dev -c \
  'sed -i "s/^  shairport-sync &/  shairport-sync --service-type=classic \&/" /entrypoint.sh; exec /entrypoint.sh' >/dev/null
sleep 4
IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' aw-app)
docker run -d --name aw-send --network awtest -v "$1":/m.wav:ro -v "$PWD/test":/t:ro aw-pyatv python /t/send.py "$IP" /m.wav >/dev/null
