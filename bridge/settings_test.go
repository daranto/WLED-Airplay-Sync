package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeWLED merkt sich den Sync-Modus.
func fakeWLED(t *testing.T) (string, func() int) {
	var mu sync.Mutex
	mode := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "POST" {
			var p struct {
				UM struct {
					AudioReactive struct{ Sync struct{ Mode int } }
				}
			}
			json.NewDecoder(r.Body).Decode(&p)
			mode = p.UM.AudioReactive.Sync.Mode
		}
		json.NewEncoder(w).Encode(obj{"um": obj{"AudioReactive": obj{"enabled": true, "digitalmic": obj{"type": 1}, "sync": obj{"mode": mode, "port": 11988}}}})
	}))
	t.Cleanup(s.Close)
	return strings.TrimPrefix(s.URL, "http://"), func() int { mu.Lock(); defer mu.Unlock(); return mode }
}

func waitMode(t *testing.T, what string, get func() int, want int) {
	t.Helper()
	for range 60 {
		if get() == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: Modus %d, erwartet %d", what, get(), want)
}

func TestSettingsAPI(t *testing.T) {
	h1, m1 := fakeWLED(t)
	h2, m2 := fakeWLED(t)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	def := Settings{Name: "WLED", Hosts: []string{h1}, MicSwitch: true, IdleSeconds: 15, Sensitivity: 1}
	b := newBridge(ctx, Config{Settings: def, StateFile: filepath.Join(dir, "state.json"), SettingsFile: filepath.Join(dir, "settings.json"), NameFile: filepath.Join(dir, "name")})
	b.active = true
	b.syncHosts()
	srv := b.routes(ctx)
	post := func(body string, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest("POST", "/api/settings", strings.NewReader(body)))
		if w.Code != code {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	waitMode(t, "Start", m1, modeReceive)

	for _, bad := range []string{`{"name":" "}`, `{"name":"a\"b"}`, `{"name":"$HOME"}`, `{"name":"` + strings.Repeat("ä", 26) + `"}`, `{"hosts":["a b"]}`,
		`{"hosts":["x/y"]}`, `{"hosts":["x:99999"]}`, `{"offset_ms":5000}`, `{"idle_seconds":0}`, `{"sensitivity":9}`, `{"quatsch":1}`, `kein json`} {
		post(bad, 400)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err == nil {
		t.Fatal("ungültige Eingabe wurde gespeichert")
	}

	// Gerät tauschen: altes zurück aufs Mikrofon, neues auf AirPlay.
	post(`{"name":"Küche","hosts":["http://`+h2+`/","`+h2+`",""],"offset_ms":120,"sensitivity":2}`, 200)
	waitMode(t, "entfernt", m1, modeMic)
	waitMode(t, "neu", m2, modeReceive)
	if d, _ := os.ReadFile(filepath.Join(dir, "name")); string(d) != "Küche\n" {
		t.Fatalf("Name %q", d)
	}
	got := loadSettings(b.cfg.SettingsFile, def)
	if got.Name != "Küche" || len(got.Hosts) != 1 || got.Hosts[0] != h2 || got.FixedOffset == nil || *got.FixedOffset != 120 || got.Sensitivity != 2 || got.IdleSeconds != 15 {
		t.Fatalf("gespeichert: %+v", got)
	}

	// Ältere Dateien enthalten noch auto_calibrate und müssen lesbar bleiben.
	old := filepath.Join(dir, "old.json")
	os.WriteFile(old, []byte(`{"name":"Alt","auto_calibrate":true,"mic_switch":true,"idle_seconds":20,"sensitivity":1}`), 0o644)
	if s := loadSettings(old, def); s.Name != "Alt" || s.IdleSeconds != 20 {
		t.Fatalf("alte Datei: %+v", s)
	}
	post(`{"mic_switch":false,"offset_ms":null}`, 200)
	waitMode(t, "Umschaltung aus", m2, modeMic)
	if b.cfg.FixedOffset != nil {
		t.Fatal("Offset nicht zurück auf automatisch")
	}
	post(`{"mic_switch":true}`, 200)
	waitMode(t, "Umschaltung an", m2, modeReceive)
}
