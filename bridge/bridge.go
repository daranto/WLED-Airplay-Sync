package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net"
	"os"
	"slices"
	"sync"
	"time"
)

type Config struct {
	Settings     // durch b.mu geschützt
	Pipe         string
	StateFile    string
	SettingsFile string
	NameFile     string
	PauseFile    string // vorhanden = entrypoint.sh hält den Empfang an
	Sender       string // Pfad zu cliairplay
	Listen       string
}

// State überlebt Neustarts in /data.
type State struct {
	AcousticMs *float64       `json:"acoustic_ms,omitempty"` // gemessene Schallverzögerung am Mikrofon
	CalAt      string         `json:"calibrated_at,omitempty"`
	CalSpeaker string         `json:"calibrated_with,omitempty"`
	TrimMs     float64        `json:"trim_ms"`
	Original   map[string]int `json:"original_mode"` // Sync-Modus vor der ersten Übernahme
}

type host struct {
	addr   string
	mode   int // zuletzt bestätigter Modus, -1 = unbekannt
	port   int
	hasMic bool
	rttMs  float64
	err    string
	sent   uint64
	gone   bool // aus den Einstellungen entfernt
	cancel context.CancelFunc
}

type Bridge struct {
	cfg   Config
	ctx   context.Context
	an    *Analyzer
	setMu sync.Mutex // serialisiert Änderungen der Einstellungen

	mu        sync.Mutex
	st        State
	frames    []Frame
	lastAud   int64 // Abspielzeit des letzten hörbaren Bildes
	hosts     []*host
	calHost   *host
	calMsg    string
	calReq    bool
	calTries  int
	nextCal   int64
	activeAt  int64
	active    bool
	testUntil int64
	job       string // "", "measure" oder "listen"
	jobMsg    string
	jobErr    string
	jobCancel context.CancelFunc
	wake      chan struct{}
}

func newBridge(ctx context.Context, cfg Config) *Bridge {
	b := &Bridge{cfg: cfg, ctx: ctx, an: newAnalyzer(cfg.Sensitivity), wake: make(chan struct{}, 1), lastAud: math.MinInt64 / 2}
	if d, err := os.ReadFile(cfg.StateFile); err == nil {
		if err := json.Unmarshal(d, &b.st); err != nil {
			log.Printf("Statusdatei unlesbar, beginne neu: %v", err)
		}
	}
	if b.st.Original == nil {
		b.st.Original = map[string]int{}
	}
	return b
}

// syncHosts gleicht die laufenden Geräte mit den Einstellungen ab; b.mu muss gehalten werden.
func (b *Bridge) syncHosts() {
	var hs []*host
	for _, a := range b.cfg.Hosts {
		i := slices.IndexFunc(b.hosts, func(h *host) bool { return h.addr == a })
		if i >= 0 {
			hs = append(hs, b.hosts[i])
			continue
		}
		ctx, cancel := context.WithCancel(b.ctx)
		h := &host{addr: a, mode: -1, port: 11988, cancel: cancel}
		hs = append(hs, h)
		go b.sendLoop(ctx, h)
		go b.controlHost(ctx, h)
	}
	for _, h := range b.hosts {
		if !slices.Contains(hs, h) {
			h.gone = true
			h.cancel()
		}
	}
	b.hosts = hs
}

// save schreibt den Status; b.mu muss gehalten werden.
func (b *Bridge) save() {
	d, _ := json.MarshalIndent(b.st, "", "  ")
	if err := writeFile(b.cfg.StateFile, d); err != nil {
		log.Printf("Status nicht gespeichert: %v", err)
	}
}

func (b *Bridge) kick() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// ---- Audioeingang ----

func (b *Bridge) handle(rec *Record) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rec.Flags&(flagFlush|flagStop) != 0 {
		b.flush()
	}
	fs := b.an.feed(rec)
	if len(fs) == 0 {
		return
	}
	b.frames = append(b.frames, fs...)
	for _, f := range fs {
		if f.Audible {
			b.lastAud = max(b.lastAud, f.T)
		}
	}
	if !b.active && fs[len(fs)-1].Audible {
		b.kick()
	}
	// 45 s Verlauf für die Kalibrierung behalten.
	if cut := now() - ms(45000); b.frames[0].T < cut-ms(5000) {
		i := 0
		for i < len(b.frames) && b.frames[i].T < cut {
			i++
		}
		b.frames = append([]Frame(nil), b.frames[i:]...)
	}
}

// flush verwirft alles noch nicht Abgespielte; b.mu muss gehalten werden.
func (b *Bridge) flush() {
	b.an.reset()
	t := now()
	i := len(b.frames)
	for i > 0 && b.frames[i-1].T > t {
		i--
	}
	b.frames = b.frames[:i]
	b.lastAud = min(b.lastAud, t)
}

func (b *Bridge) readPipe(ctx context.Context) {
	for ctx.Err() == nil {
		f, err := os.Open(b.cfg.Pipe) // blockiert, bis Shairport-Sync schreibt
		if err != nil {
			log.Printf("Pipe: %v", err)
			time.Sleep(2 * time.Second)
			continue
		}
		rr := newRecordReader(f)
		for {
			rec, err := rr.next()
			if errors.Is(err, errTruncated) {
				rec, err = &Record{Flags: flagFlush | flagStop}, nil
			}
			if err != nil {
				if err != io.EOF {
					log.Printf("Pipe: %v", err)
				}
				break
			}
			b.handle(rec)
		}
		f.Close()
		b.handle(&Record{Flags: flagFlush | flagStop})
	}
}

// ---- Ausgabe ----

// offset liefert ms zwischen Soll-Abspielzeit und Absenden; b.mu muss gehalten werden.
func (b *Bridge) offset(h *host) float64 {
	if b.cfg.FixedOffset != nil {
		return *b.cfg.FixedOffset + b.st.TrimMs
	}
	o := -h.rttMs/2 - renderMs + b.st.TrimMs
	if b.st.AcousticMs != nil {
		o += *b.st.AcousticMs
	}
	return o
}

func (b *Bridge) sendLoop(ctx context.Context, h *host) {
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		log.Fatalf("UDP: %v", err)
	}
	defer c.Close()
	name := h.addr
	if x, _, err := net.SplitHostPort(name); err == nil {
		name = x
	}
	var dst *net.UDPAddr
	var resolved time.Time
	last := now()
	zeros := 0
	var lastSend int64
	for ctx.Err() == nil {
		if dst == nil || time.Since(resolved) > time.Minute {
			if ip, err := net.ResolveIPAddr("ip4", name); err == nil {
				dst = &net.UDPAddr{IP: ip.IP}
			}
			resolved = time.Now()
		}
		b.mu.Lock()
		off := ms(b.offset(h))
		recv := h.mode == modeReceive || !b.cfg.MicSwitch
		port := h.port
		t := now()
		wait := ms(5)
		var out *Frame
		peak := false
		// Neuestes fälliges Bild; Beats aus übersprungenen Bildern nicht verlieren.
		for i := lowerBound(b.frames, last+1); i < len(b.frames); i++ {
			f := b.frames[i]
			due := f.T + off
			if due > t {
				wait = min(wait, due-t)
				break
			}
			last = f.T
			if t-due < ms(80) {
				peak = peak || f.Peak
				out = &f
			}
		}
		b.mu.Unlock()
		if last > t+ms(5000) {
			last = t
		}
		if out != nil {
			out.Peak = peak
			zeros = 8
		} else if zeros > 0 && t-lastSend > ms(60) {
			// WLED hält den letzten Pegel: nach dem Ende ausdrücklich Stille senden.
			out = &Frame{MajorPeak: 1}
			zeros--
		}
		if out != nil && dst != nil && recv {
			dst.Port = port
			if _, err := c.WriteToUDP(out.encode(), dst); err == nil {
				b.mu.Lock()
				h.sent++
				b.mu.Unlock()
			}
			lastSend = t
		}
		time.Sleep(time.Duration(wait))
	}
}

func lowerBound(f []Frame, t int64) int {
	lo, hi := 0, len(f)
	for lo < hi {
		if m := (lo + hi) / 2; f[m].T < t {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

// ---- Steuerung: Mikrofon <-> AirPlay ----

// desired liefert den Soll-Modus; b.mu muss gehalten werden.
func (b *Bridge) desired(h *host) int {
	if managed := b.cfg.MicSwitch && !h.gone; managed && h == b.calHost {
		return modeSend
	} else if managed && b.active {
		return modeReceive
	}
	if b.st.Original[h.addr] == modeSend {
		return modeSend
	}
	if !h.hasMic {
		return modeReceive // ohne Mikrofon gibt es nichts zurückzuschalten
	}
	return modeMic
}

func (b *Bridge) apply(ctx context.Context, h *host) {
	fail := func(err error) {
		b.mu.Lock()
		if h.err != err.Error() {
			log.Printf("[%s] %v", h.addr, err)
		}
		h.err = err.Error()
		h.mode = -1
		b.mu.Unlock()
	}
	d, err := readDevice(ctx, h.addr)
	if err != nil {
		fail(err)
		return
	}
	b.mu.Lock()
	h.hasMic, h.port = d.HasMic, d.Port
	if _, ok := b.st.Original[h.addr]; !ok {
		b.st.Original[h.addr] = d.Mode
		b.save()
	}
	want := b.desired(h)
	b.mu.Unlock()
	if !d.Enabled {
		fail(errors.New("AudioReactive ist in WLED deaktiviert (Config → Usermods)"))
		return
	}
	if d.Mode != want {
		if err := setMode(ctx, h.addr, d, want); err != nil {
			fail(err)
			return
		}
		log.Printf("[%s] %s", h.addr, modeName(want))
	}
	b.mu.Lock()
	h.mode, h.err = want, ""
	b.mu.Unlock()
}

func modeName(m int) string {
	switch m {
	case modeMic:
		return "Mikrofon"
	case modeSend:
		return "Mikrofon (sendet)"
	case modeReceive:
		return "AirPlay"
	}
	return "unbekannt"
}

func (b *Bridge) controlHost(ctx context.Context, h *host) {
	var lastCheck, lastRTT time.Time
	defer func() {
		// Aus den Einstellungen entfernt: Gerät zurück aufs Mikrofon schalten.
		b.mu.Lock()
		release := h.gone && h.mode != -1
		b.mu.Unlock()
		if release {
			c, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			b.apply(c, h)
		}
	}()
	for ctx.Err() == nil {
		b.mu.Lock()
		want, known, act, auto := b.desired(h), h.mode, b.active, b.cfg.MicSwitch
		b.mu.Unlock()
		since := time.Since(lastCheck)
		// Aktiv regelmäßig prüfen: Nach einem WLED-Neustart ist dort wieder das Mikrofon aktiv.
		if auto && (known == -1 && since > 5*time.Second || known != -1 && known != want || act && since > 30*time.Second) {
			b.apply(ctx, h)
			lastCheck = time.Now()
		} else if !auto && known != -1 {
			// Umschaltung wurde abgeschaltet: einmal zurückstellen, danach nicht mehr anfassen.
			b.apply(ctx, h)
			lastCheck = time.Time{}
			b.mu.Lock()
			if !b.cfg.MicSwitch {
				h.mode = -1
			}
			b.mu.Unlock()
		}
		if time.Since(lastRTT) > 2*time.Minute {
			if r, ok := measureRTT(h.addr); ok {
				b.mu.Lock()
				h.rttMs = float64(r.Microseconds()) / 1000
				b.mu.Unlock()
			}
			lastRTT = time.Now()
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (b *Bridge) control(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.wake:
		case <-time.After(200 * time.Millisecond):
		}
		b.mu.Lock()
		t := now()
		act := b.lastAud > t-ms(b.cfg.IdleSeconds*1000)
		if act != b.active {
			b.active = act
			if act {
				b.activeAt, b.calTries, b.nextCal = t, 0, t+ms(8000)
			}
			log.Printf("AirPlay-Wiedergabe: %v", act)
		}
		auto := b.cfg.AutoCal && b.cfg.FixedOffset == nil && b.st.AcousticMs == nil && b.calTries < 3 && t > b.nextCal && t > b.testUntil
		if b.active && b.cfg.MicSwitch && b.calHost == nil && (b.calReq || auto) {
			b.calReq = false
			b.calTries++
			for _, h := range b.hosts {
				if h.hasMic && h.mode == modeReceive {
					b.calHost = h
					b.calMsg = "läuft …"
					go b.calibrate(ctx, h)
					break
				}
			}
			if b.calHost == nil {
				b.calMsg = "nicht möglich: kein erreichbares WLED mit Mikrofon"
				b.nextCal = t + ms(30000)
			}
		}
		b.mu.Unlock()
	}
}

func (b *Bridge) calibrate(ctx context.Context, h *host) {
	acoustic, err := b.runCalibration(ctx, h)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calHost = nil
	b.nextCal = now() + ms(60000)
	if err != nil {
		b.calMsg = "fehlgeschlagen: " + err.Error()
	} else {
		b.st.AcousticMs = &acoustic
		b.st.CalSpeaker = ""
		b.st.CalAt = time.Now().Format("2006-01-02 15:04")
		b.calMsg = "erfolgreich"
		b.save()
	}
	log.Printf("Kalibrierung %s (Schallverzögerung %.0f ms)", b.calMsg, acoustic)
}

func (b *Bridge) runCalibration(ctx context.Context, h *host) (float64, error) {
	for i := 0; ; i++ { // auf den Wechsel in den Sendemodus warten
		b.mu.Lock()
		ok, port := h.mode == modeSend, h.port
		b.mu.Unlock()
		if ok {
			time.Sleep(1500 * time.Millisecond) // Pegelregelung einschwingen lassen
			from := now()
			mic, err := recordMic(ctx, h.addr, port, calSeconds*time.Second)
			if err != nil {
				return 0, err
			}
			to := now()
			b.mu.Lock()
			ref := make([]onset, len(b.frames))
			for i, f := range b.frames {
				ref[i] = onset{f.T, f.Bands}
			}
			rtt, act := h.rttMs, b.active
			b.mu.Unlock()
			if !act {
				return 0, errors.New("Wiedergabe wurde unterbrochen")
			}
			lag, err := evalCalibration(ref, mic, from, to)
			if err != nil {
				return 0, err
			}
			return lag - micProcessingMs - rtt/2, nil
		}
		if i > 100 {
			return 0, errors.New("WLED wechselt nicht in den Sendemodus")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// shutdown schaltet beim Beenden zurück aufs Mikrofon.
func (b *Bridge) shutdown() {
	b.mu.Lock()
	b.active, b.calHost = false, nil
	hosts, auto := b.hosts, b.cfg.MicSwitch
	b.mu.Unlock()
	if !auto {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, h := range hosts {
		wg.Go(func() { b.apply(ctx, h) })
	}
	wg.Wait()
}
