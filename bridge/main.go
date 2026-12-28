// wled-bridge analysiert die Audiodaten von Shairport-Sync und schickt sie im Takt an WLED.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envNum(k string, def, lo, hi float64) float64 {
	s := env(k, "")
	if s == "" {
		return def
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v >= lo && v <= hi) {
		log.Fatalf("%s=%q ist ungültig (erlaubt: %g bis %g)", k, s, lo, hi)
	}
	return v
}

func envBool(k string, def bool) bool {
	s := env(k, strconv.FormatBool(def))
	v, err := strconv.ParseBool(s)
	if err != nil {
		log.Fatalf("%s=%q ist ungültig (true oder false)", k, s)
	}
	return v
}

func main() {
	log.SetFlags(log.Ltime)
	log.SetPrefix("bridge ")
	cfg := Config{
		Pipe:        env("AUDIO_PIPE", "/tmp/shairport-sync-blockaudio"),
		StateFile:   env("STATE_FILE", "/data/state.json"),
		Listen:      ":" + env("WEB_PORT", "8080"),
		Name:        env("AIRPLAY_NAME", "WLED"),
		Sensitivity: envNum("SENSITIVITY", 1, 0.1, 5),
		MicSwitch:   envBool("MIC_SWITCH", true),
		AutoCal:     envBool("AUTO_CALIBRATE", true),
		Idle:        time.Duration(envNum("IDLE_SECONDS", 15, 2, 3600) * float64(time.Second)),
	}
	if s := env("OFFSET_MS", "auto"); s != "auto" {
		v := envNum("OFFSET_MS", 0, -900, 2000)
		cfg.FixedOffset = &v
	}
	seen := map[string]bool{}
	for h := range strings.SplitSeq(env("WLED_HOSTS", ""), ",") {
		h = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(h), "http://"), "/")
		if h != "" && !seen[h] {
			seen[h] = true
			cfg.Hosts = append(cfg.Hosts, h)
		}
	}
	if len(cfg.Hosts) == 0 {
		log.Print("WARNUNG: WLED_HOSTS ist leer, es wird nichts gesendet")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	b := newBridge(cfg)
	go b.readPipe(ctx)
	go b.control(ctx)
	for _, h := range b.hosts {
		go b.sendLoop(ctx, h)
		go b.controlHost(ctx, h)
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: b.routes(ctx), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatalf("Weboberfläche: %v", err)
		}
	}()
	log.Printf("bereit: WLED %v, Oberfläche %s", cfg.Hosts, cfg.Listen)
	<-ctx.Done()
	b.shutdown()
}
