# syntax=docker/dockerfile:1
ARG ALPINE_VERSION=3.23.4

FROM alpine:$ALPINE_VERSION AS build-base
RUN apk add --no-cache build-base git pkgconf autoconf automake libtool linux-headers xxd

# Kleines FFmpeg nur mit den AirPlay-Decodern (ALAC, AAC, PCM)
FROM build-base AS ffmpeg
ARG FFMPEG_BRANCH=release/8.1
RUN apk add --no-cache nasm
RUN git clone --depth=1 -b "$FFMPEG_BRANCH" https://github.com/FFmpeg/FFmpeg /src
WORKDIR /src
RUN ./configure --prefix=/usr/local --disable-static --enable-shared --disable-programs \
      --disable-everything --disable-doc --disable-iconv --disable-avdevice --disable-avfilter \
      --disable-swscale --disable-network --disable-iamf --disable-pixelutils \
      --enable-decoder=alac,aac,pcm_s16be,pcm_s16le --enable-small \
 && make -j"$(nproc)" && make DESTDIR=/out install

FROM build-base AS nqptp
ARG NQPTP_VERSION=1.2.9
RUN git clone --depth=1 -b "$NQPTP_VERSION" https://github.com/mikebrady/nqptp /src
WORKDIR /src
RUN autoreconf -i && ./configure && make -j"$(nproc)"

FROM build-base AS shairport
ARG SHAIRPORT_VERSION=5.9
RUN apk add --no-cache avahi-dev libconfig-dev libgcrypt-dev libplist-dev libplist-util \
      openssl-dev libsodium-dev popt-dev soxr-dev util-linux-dev
COPY --from=ffmpeg /out/ /
RUN git clone --depth=1 -b "$SHAIRPORT_VERSION" https://github.com/mikebrady/shairport-sync /src
WORKDIR /src
RUN autoreconf -i \
 && ./configure --sysconfdir=/etc --with-blockaudio --with-soxr --with-avahi \
      --with-ssl=openssl --with-airplay-2 \
 && make -j"$(nproc)" && strip shairport-sync

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS bridge
ARG TARGETARCH
WORKDIR /src
COPY bridge/ .
RUN CGO_ENABLED=0 GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /wled-bridge .

# AirPlay-Sender fürs Einmessen (GPL-3.0, github.com/music-assistant/airplay-cli). Er braucht glibc,
# deshalb liegen seine Bibliotheken getrennt vom Alpine-System daneben.
FROM debian:trixie-slim AS sender
ARG TARGETARCH
ARG CLIAIRPLAY_VERSION=0.5.35
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl libstdc++6
RUN set -eu; case "$TARGETARCH" in \
      amd64) a=x86_64; s=9aa4c397aa4ce9a621ffa881fc27ad002b416b5a8c836cb4f524b7b243532d6c ;; \
      arm64) a=aarch64; s=92e355a6b19604b3cbe511469b53de9edb8e9956bb7a3a8da5c99341c6ea63d1 ;; \
      *) echo "nicht unterstützt: $TARGETARCH"; exit 1 ;; esac; \
    mkdir -p /opt/cliairplay/lib; cd /opt/cliairplay; \
    u=https://github.com/music-assistant/airplay-cli/releases/download/v$CLIAIRPLAY_VERSION; \
    curl -fsSL -o cliairplay.bin "$u/cliairplay-linux-$a"; echo "$s  cliairplay.bin" | sha256sum -c; \
    curl -fsSLO "$u/LICENSE"; curl -fsSLO "$u/LICENSE-LGPL-2.1"; curl -fsSLO "$u/THIRD_PARTY_NOTICES.md"; \
    chmod +x cliairplay.bin; \
    ldd cliairplay.bin | grep -o '/[^ ]*' | xargs -I{} cp -L {} lib/; \
    printf '#!/bin/sh\nexec /opt/cliairplay/lib/%s --library-path /opt/cliairplay/lib /opt/cliairplay/cliairplay.bin "$@"\n' \
      "$(ls lib | grep '^ld-linux')" > cliairplay; chmod +x cliairplay; ./cliairplay --check

FROM alpine:$ALPINE_VERSION
RUN apk add --no-cache avahi avahi-tools dbus libconfig libgcrypt libplist libcrypto3 libsodium \
      libuuid popt soxr tini tzdata \
 && rm -f /etc/avahi/services/*.service && mkdir -p /run/dbus /data
COPY --from=ffmpeg /out/usr/local/lib/ /usr/local/lib/
COPY --from=nqptp /src/nqptp /usr/local/bin/
COPY --from=shairport /src/shairport-sync /usr/local/bin/
COPY --from=bridge /wled-bridge /usr/local/bin/
COPY --from=sender /opt/cliairplay/ /opt/cliairplay/
COPY rootfs/ /
RUN chmod +x /entrypoint.sh
ENV WEB_PORT=8080 ENABLE_AVAHI=1 TZ=Europe/Berlin
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s \
  CMD wget -qO /dev/null "http://127.0.0.1:${WEB_PORT}/api/status" && { [ -e /run/airplay-pause ] || pidof nqptp shairport-sync >/dev/null; }
ENTRYPOINT ["/sbin/tini", "--", "/entrypoint.sh"]
