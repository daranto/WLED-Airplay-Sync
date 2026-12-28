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
	// Umgebungsvariablen sind nur Startwerte. Sobald auf der Webseite gespeichert wurde, gilt die Datei.
	def := Settings{
		Name:        env("AIRPLAY_NAME", "WLED"),
		Hosts:       strings.Split(env("WLED_HOSTS", ""), ","),
		MicSwitch:   envBool("MIC_SWITCH", true),
		AutoCal:     envBool("AUTO_CALIBRATE", true),
		IdleSeconds: envNum("IDLE_SECONDS", 15, 2, 3600),
		Sensitivity: envNum("SENSITIVITY", 1, 0.1, 5),
	}
	if s := env("OFFSET_MS", "auto"); s != "auto" {
		v := envNum("OFFSET_MS", 0, -900, 2000)
		def.FixedOffset = &v
	}
	if err := def.normalize(); err != nil {
		log.Fatalf("Umgebungsvariablen: %v", err)
	}
	cfg := Config{
		Pipe:         env("AUDIO_PIPE", "/tmp/shairport-sync-blockaudio"),
		StateFile:    env("STATE_FILE", "/data/state.json"),
		SettingsFile: env("SETTINGS_FILE", "/data/settings.json"),
		NameFile:     env("NAME_FILE", ""),
		PauseFile:    env("PAUSE_FILE", ""),
		Sender:       env("AIRPLAY_SENDER", "/opt/cliairplay/cliairplay"),
		Listen:       ":" + env("WEB_PORT", "8080"),
	}
	cfg.Settings = loadSettings(cfg.SettingsFile, def)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	b := newBridge(ctx, cfg)
	if err := b.publishName(cfg.Name); err != nil {
		log.Fatalf("AirPlay-Name: %v", err)
	}
	hosts := cfg.Hosts
	b.mu.Lock()
	b.syncHosts()
	b.mu.Unlock()
	go b.readPipe(ctx)
	go b.control(ctx)
	srv := &http.Server{Addr: cfg.Listen, Handler: b.routes(ctx), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatalf("Weboberfläche: %v", err)
		}
	}()
	log.Printf("bereit: WLED %v, Oberfläche %s", hosts, cfg.Listen)
	if len(hosts) == 0 {
		log.Print("Noch kein WLED eingetragen, bitte auf der Weboberfläche nachholen")
	}
	<-ctx.Done()
	b.shutdown()
}
