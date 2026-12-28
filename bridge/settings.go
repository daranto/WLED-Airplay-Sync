package main

import (
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxName = 50 // Bytes; mDNS erlaubt 63 inklusive Geräte-ID

// Settings sind alle Werte, die sich auf der Webseite ändern lassen.
type Settings struct {
	Name        string   `json:"name"`
	Hosts       []string `json:"hosts"`
	MicSwitch   bool     `json:"mic_switch"`
	FixedOffset *float64 `json:"offset_ms"` // null = automatisch
	IdleSeconds float64  `json:"idle_seconds"`
	Sensitivity float64  `json:"sensitivity"`
}

func (s Settings) clone() Settings {
	s.Hosts = slices.Clone(s.Hosts)
	if s.FixedOffset != nil {
		v := *s.FixedOffset
		s.FixedOffset = &v
	}
	return s
}

// Zeichen, die in der Shairport-Konfiguration eine Bedeutung haben.
func badNameRune(r rune) bool { return unicode.IsControl(r) || strings.ContainsRune("\"\\$%`", r) }

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$`)

func cleanHosts(in []string) ([]string, error) {
	out := []string{}
	for _, h := range in {
		h = strings.ToLower(strings.TrimSpace(h))
		h = strings.TrimRight(strings.TrimPrefix(h, "http://"), "/")
		if h == "" || slices.Contains(out, h) {
			continue
		}
		if len(h) > 253 || !hostRe.MatchString(h) {
			return nil, msg("“%s” is not a valid WLED address", "„%s“ ist keine gültige WLED-Adresse", h)
		}
		if _, p, err := net.SplitHostPort(h); err == nil {
			if n, _ := strconv.Atoi(p); n < 1 || n > 65535 {
				return nil, msg("“%s” has an invalid port", "„%s“ hat einen ungültigen Port", h)
			}
		}
		out = append(out, h)
	}
	if len(out) > 16 {
		return nil, msg("At most 16 WLED addresses are possible", "Höchstens 16 WLED-Adressen sind möglich")
	}
	return out, nil
}

// normalize räumt Eingaben auf und prüft sie.
func (s *Settings) normalize() error {
	s.Name = strings.TrimSpace(s.Name)
	switch {
	case s.Name == "" || !utf8.ValidString(s.Name):
		return msg("The AirPlay name is missing", "Der AirPlay-Name fehlt")
	case len(s.Name) > maxName:
		return msg("The AirPlay name is too long (at most %d characters, special characters count more)", "Der AirPlay-Name ist zu lang (höchstens %d Zeichen, Umlaute zählen doppelt)", maxName)
	case strings.ContainsFunc(s.Name, badNameRune):
		return Text{"The AirPlay name must not contain any of these characters: \" \\ $ % `", "Der AirPlay-Name darf keines dieser Zeichen enthalten: \" \\ $ % `"}
	}
	var err error
	if s.Hosts, err = cleanHosts(s.Hosts); err != nil {
		return err
	}
	if o := s.FixedOffset; o != nil && !(*o >= -900 && *o <= 2000) {
		return msg("The fixed offset must be between -900 and 2000 ms", "Der feste Offset muss zwischen -900 und 2000 ms liegen")
	}
	if !(s.IdleSeconds >= 2 && s.IdleSeconds <= 3600) {
		return msg("The waiting time must be between 2 and 3600 seconds", "Die Wartezeit muss zwischen 2 und 3600 Sekunden liegen")
	}
	if !(s.Sensitivity >= 0.1 && s.Sensitivity <= 5) {
		return msg("The sensitivity must be between 0.1 and 5", "Die Empfindlichkeit muss zwischen 0,1 und 5 liegen")
	}
	return nil
}

// loadSettings liest gespeicherte Werte; fehlt die Datei, gelten die Startwerte def.
func loadSettings(file string, def Settings) Settings {
	d, err := os.ReadFile(file)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("settings unreadable, using defaults: %v", err)
		}
		return def
	}
	s := def.clone()
	if err = json.Unmarshal(d, &s); err == nil {
		err = s.normalize()
	}
	if err != nil {
		log.Printf("settings invalid, using defaults: %v", err)
		return def
	}
	return s
}

// writeFile ersetzt eine Datei in einem Schritt.
func writeFile(file string, d []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", d, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// publishName übergibt den AirPlay-Namen an entrypoint.sh, das Shairport-Sync damit (neu) startet.
func (b *Bridge) publishName(name string) error {
	if b.cfg.NameFile == "" {
		return nil
	}
	return writeFile(b.cfg.NameFile, []byte(name+"\n"))
}

// update speichert neue Einstellungen und wendet sie ohne Neustart an.
func (b *Bridge) update(s Settings) error {
	b.setMu.Lock()
	defer b.setMu.Unlock()
	d, _ := json.MarshalIndent(s, "", "  ")
	if err := writeFile(b.cfg.SettingsFile, d); err != nil {
		return msg("Not saved: %v", "Nicht gespeichert: %v", err)
	}
	b.mu.Lock()
	renamed := s.Name != b.cfg.Name
	b.cfg.Settings = s.clone()
	b.an.sens = s.Sensitivity
	b.syncHosts()
	b.mu.Unlock()
	log.Print("settings changed")
	if renamed {
		return b.publishName(s.Name)
	}
	return nil
}
