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

FROM alpine:$ALPINE_VERSION
RUN apk add --no-cache avahi avahi-tools dbus libconfig libgcrypt libplist libcrypto3 libsodium \
      libuuid popt soxr tini tzdata \
 && rm -f /etc/avahi/services/*.service && mkdir -p /run/dbus /data
COPY --from=ffmpeg /out/usr/local/lib/ /usr/local/lib/
COPY --from=nqptp /src/nqptp /usr/local/bin/
COPY --from=shairport /src/shairport-sync /usr/local/bin/
COPY --from=bridge /wled-bridge /usr/local/bin/
COPY rootfs/ /
RUN chmod +x /entrypoint.sh
ENV AIRPLAY_NAME=WLED WLED_HOSTS= MIC_SWITCH=true AUTO_CALIBRATE=true OFFSET_MS=auto \
    SENSITIVITY=1 IDLE_SECONDS=15 WEB_PORT=8080 ENABLE_AVAHI=1 TZ=Europe/Berlin
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s \
  CMD wget -qO /dev/null "http://127.0.0.1:${WEB_PORT}/api/status" && pidof nqptp shairport-sync >/dev/null
ENTRYPOINT ["/sbin/tini", "--", "/entrypoint.sh"]
