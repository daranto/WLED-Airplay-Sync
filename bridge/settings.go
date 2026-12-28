package main

import (
	"encoding/json"
	"errors"
	"fmt"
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
	AutoCal     bool     `json:"auto_calibrate"`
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
			return nil, fmt.Errorf("„%s“ ist keine gültige WLED-Adresse", h)
		}
		if _, p, err := net.SplitHostPort(h); err == nil {
			if n, _ := strconv.Atoi(p); n < 1 || n > 65535 {
				return nil, fmt.Errorf("„%s“ hat einen ungültigen Port", h)
			}
		}
		out = append(out, h)
	}
	if len(out) > 16 {
		return nil, errors.New("höchstens 16 WLED-Adressen sind möglich")
	}
	return out, nil
}

// normalize räumt Eingaben auf und prüft sie.
func (s *Settings) normalize() error {
	s.Name = strings.TrimSpace(s.Name)
	switch {
	case s.Name == "" || !utf8.ValidString(s.Name):
		return errors.New("Der AirPlay-Name fehlt")
	case len(s.Name) > maxName:
		return fmt.Errorf("Der AirPlay-Name ist zu lang (höchstens %d Zeichen, Umlaute zählen doppelt)", maxName)
	case strings.ContainsFunc(s.Name, badNameRune):
		return errors.New("Der AirPlay-Name darf keines dieser Zeichen enthalten: \" \\ $ % `")
	}
	var err error
	if s.Hosts, err = cleanHosts(s.Hosts); err != nil {
		return err
	}
	if o := s.FixedOffset; o != nil && !(*o >= -900 && *o <= 2000) {
		return errors.New("Der feste Offset muss zwischen -900 und 2000 ms liegen")
	}
	if !(s.IdleSeconds >= 2 && s.IdleSeconds <= 3600) {
		return errors.New("Die Wartezeit muss zwischen 2 und 3600 Sekunden liegen")
	}
	if !(s.Sensitivity >= 0.1 && s.Sensitivity <= 5) {
		return errors.New("Die Empfindlichkeit muss zwischen 0,1 und 5 liegen")
	}
	return nil
}

// loadSettings liest gespeicherte Werte; fehlt die Datei, gelten die Startwerte def.
func loadSettings(file string, def Settings) Settings {
	d, err := os.ReadFile(file)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Einstellungen unlesbar, nutze Startwerte: %v", err)
		}
		return def
	}
	s := def.clone()
	if err = json.Unmarshal(d, &s); err == nil {
		err = s.normalize()
	}
	if err != nil {
		log.Printf("Einstellungen ungültig, nutze Startwerte: %v", err)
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
		return fmt.Errorf("nicht gespeichert: %w", err)
	}
	b.mu.Lock()
	renamed := s.Name != b.cfg.Name
	b.cfg.Settings = s.clone()
	b.an.sens = s.Sensitivity
	b.syncHosts()
	b.mu.Unlock()
	log.Print("Einstellungen geändert")
	if renamed {
		return b.publishName(s.Name)
	}
	return nil
}
