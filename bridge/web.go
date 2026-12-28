package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strconv"
)

//go:embed index.html
var indexHTML []byte

func (b *Bridge) status() obj {
	b.mu.Lock()
	defer b.mu.Unlock()
	hs := []obj{}
	for _, h := range b.hosts {
		hs = append(hs, obj{"host": h.addr, "mode": modeName(h.mode), "rtt_ms": h.rttMs, "offset_ms": b.offset(h), "packets": h.sent, "error": h.err})
	}
	var lv [bands]uint8
	if i := lowerBound(b.frames, now()); i < len(b.frames) {
		lv = b.frames[i].Bands
	}
	levels := make([]int, bands)
	for i, v := range lv {
		levels[i] = int(v)
	}
	return obj{"name": b.cfg.Name, "active": b.active, "hosts": hs, "levels": levels, "trim_ms": b.st.TrimMs,
		"acoustic_ms": b.st.AcousticMs, "calibrated_at": b.st.CalAt, "calibration": b.calMsg,
		"calibrated_with": b.st.CalSpeaker, "job": b.job, "job_msg": b.jobMsg, "job_err": b.jobErr, "calibrating": b.calHost != nil, "mic_switch": b.cfg.MicSwitch, "fixed_offset": b.cfg.FixedOffset != nil, "test": b.testUntil > now()}
}

func (b *Bridge) routes(ctx context.Context) http.Handler {
	m := http.NewServeMux()
	reply := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(indexHTML)
	})
	m.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, b.status()) })
	m.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		s := b.cfg.Settings.clone()
		b.mu.Unlock()
		reply(w, 200, s)
	})
	m.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		s := b.cfg.Settings.clone() // fehlende Felder bleiben unverändert
		b.mu.Unlock()
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		d.DisallowUnknownFields()
		if err := d.Decode(&s); err != nil {
			reply(w, 400, obj{"error": msg("Invalid input", "Ungültige Eingabe")})
			return
		}
		if err := s.normalize(); err != nil {
			reply(w, 400, obj{"error": asText(err)})
			return
		}
		if err := b.update(s); err != nil {
			log.Printf("settings: %v", err)
			reply(w, 500, obj{"error": asText(err)})
			return
		}
		reply(w, 200, s)
	})
	m.HandleFunc("POST /api/calibrate", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		ok := b.active && b.cfg.MicSwitch && b.testUntil < now() && b.job == ""
		if ok {
			b.calReq = true
		}
		b.mu.Unlock()
		if !ok {
			reply(w, 409, obj{"error": msg("Please start music via AirPlay on the speaker and on this device first.", "Bitte zuerst Musik per AirPlay auf Lautsprecher und diesem Gerät starten.")})
			return
		}
		reply(w, 202, obj{"ok": true})
	})
	m.HandleFunc("POST /api/calibration/reset", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.st.AcousticMs, b.st.CalAt, b.st.CalSpeaker, b.calMsg = nil, "", "", Text{}
		b.save()
		b.mu.Unlock()
		reply(w, 200, obj{"ok": true})
	})
	m.HandleFunc("GET /api/speakers", func(w http.ResponseWriter, r *http.Request) {
		l, err := findSpeakers(r.Context())
		if err != nil {
			reply(w, 500, obj{"error": asText(err)})
			return
		}
		reply(w, 200, l)
	})
	m.HandleFunc("POST /api/speaker/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		if kind == "stop" {
			b.mu.Lock()
			if b.job != "" {
				b.jobCancel()
			}
			b.mu.Unlock()
			reply(w, 200, obj{"ok": true})
			return
		}
		if kind != "measure" && kind != "listen" {
			http.NotFound(w, r)
			return
		}
		if err := b.startJob(kind, r.URL.Query().Get("id")); err != nil {
			reply(w, 409, obj{"error": asText(err)})
			return
		}
		reply(w, 202, obj{"ok": true})
	})
	m.HandleFunc("POST /api/trim", func(w http.ResponseWriter, r *http.Request) {
		v, err := strconv.ParseFloat(r.URL.Query().Get("ms"), 64)
		if err != nil || !(v >= -500 && v <= 500) {
			reply(w, 400, obj{"error": msg("ms must be between -500 and 500", "ms muss zwischen -500 und 500 liegen")})
			return
		}
		b.mu.Lock()
		b.st.TrimMs = v
		b.save()
		b.mu.Unlock()
		reply(w, 200, obj{"ok": true})
	})
	m.HandleFunc("POST /api/test", func(w http.ResponseWriter, r *http.Request) {
		if !b.runTest(ctx) {
			reply(w, 409, obj{"error": msg("Something is already playing.", "Es läuft bereits eine Wiedergabe.")})
			return
		}
		reply(w, 202, obj{"ok": true})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Fremde Webseiten dürfen nichts auslösen.
		if o := r.Header.Get("Origin"); r.Method == "POST" && o != "" {
			if u, err := url.Parse(o); err != nil || u.Host != r.Host {
				reply(w, 403, obj{"error": msg("cross-origin request rejected", "Anfrage von fremder Webseite abgelehnt")})
				return
			}
		}
		m.ServeHTTP(w, r)
	})
}
