package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Der Container spielt hier selbst per AirPlay auf einem Lautsprecher. Der Sender cliairplay garantiert,
// dass das erste Sample zu einem festen Zeitpunkt hörbar ist. Damit gilt dieselbe Zeitachse wie bei
// Musik vom iPhone, und die Messung kennt Signal und Startzeit genau.

type Speaker struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Model string `json:"model"`
	addr  string
	port  string
	txt   string
}

var (
	errAborted  = msg("The speaker stopped the playback.", "Der Lautsprecher hat die Wiedergabe abgebrochen.")
	errSendMode = msg("WLED does not switch to send mode.", "WLED wechselt nicht in den Sendemodus.")
)

var dnsEscape = regexp.MustCompile(`\\(\d{3}|.)`)

// unescape löst die Schreibweise von avahi-browse auf (\032 = Leerzeichen, dezimal je Byte).
func unescape(s string) string {
	return dnsEscape.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) == 4 {
			if n, err := strconv.Atoi(m[1:]); err == nil && n < 256 {
				return string([]byte{byte(n)})
			}
		}
		return m[1:]
	})
}

func parseSpeakers(out string, own func(net.IP) bool) []Speaker {
	list := []Speaker{}
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimRight(line, "\r\n"), ";", 10)
		if len(f) < 10 || f[0] != "=" || f[2] != "IPv4" {
			continue
		}
		ip := net.ParseIP(f[7])
		if ip == nil || own(ip) {
			continue
		}
		s := Speaker{Name: unescape(f[3]), addr: f[7], port: f[8]}
		fields := strings.Split(strings.Trim(f[9], `"`), `" "`)
		s.txt = strings.Join(fields, " ")
		for _, kv := range fields {
			k, v, _ := strings.Cut(kv, "=")
			switch k {
			case "deviceid":
				s.ID = v
			case "model":
				s.Model = v
			}
		}
		if s.ID == "" {
			s.ID = s.addr
		}
		if !slices.ContainsFunc(list, func(o Speaker) bool { return o.ID == s.ID }) {
			list = append(list, s)
		}
	}
	slices.SortFunc(list, func(a, b Speaker) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return list
}

func findSpeakers(ctx context.Context) ([]Speaker, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "avahi-browse", "-rptk", "_airplay._tcp").Output()
	if err != nil && len(out) == 0 {
		return nil, msg("Speaker search failed: %v", "Lautsprechersuche fehlgeschlagen: %v", err)
	}
	local, _ := net.InterfaceAddrs()
	return parseSpeakers(string(out), func(ip net.IP) bool {
		return slices.ContainsFunc(local, func(a net.Addr) bool {
			n, ok := a.(*net.IPNet)
			return ok && n.IP.Equal(ip)
		})
	}), nil
}

// pauseReceiver hält den eigenen Empfang an: Sender und nqptp brauchen beide UDP 319/320.
func (b *Bridge) pauseReceiver(ctx context.Context) (resume func(), err error) {
	if b.cfg.PauseFile == "" {
		return func() {}, nil
	}
	resume = func() { os.Remove(b.cfg.PauseFile) }
	if err := writeFile(b.cfg.PauseFile, nil); err != nil {
		return nil, err
	}
	for range 100 {
		if _, err := os.Stat(b.cfg.PauseFile + "d"); err == nil {
			return resume, nil
		}
		if !sleep(ctx, 100*time.Millisecond) {
			resume()
			return nil, ctx.Err()
		}
	}
	resume()
	return nil, msg("The AirPlay receiver could not be paused.", "Der AirPlay-Empfang ließ sich nicht anhalten.")
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func statusField(line, key string) string {
	for f := range strings.FieldsSeq(line) {
		if v, ok := strings.CutPrefix(f, key+"="); ok {
			return v
		}
	}
	return ""
}

// play spielt pcm (S16LE, stereo, synthRate) auf dem Lautsprecher. start ist die Hörzeit des ersten
// Samples auf der Uhr von now(). stop beendet die Sitzung und muss aufgerufen werden.
func play(ctx context.Context, bin string, s Speaker, pcm io.Reader) (start int64, done <-chan struct{}, stop func(), err error) {
	dir, err := os.MkdirTemp("", "airplay")
	if err != nil {
		return 0, nil, nil, err
	}
	fifo := filepath.Join(dir, "cmd")
	if err = syscall.Mkfifo(fifo, 0o600); err != nil {
		os.RemoveAll(dir)
		return 0, nil, nil, err
	}
	ctl, err := os.OpenFile(fifo, os.O_RDWR, 0) // RDWR blockiert nicht, solange noch niemand liest
	if err != nil {
		os.RemoveAll(dir)
		return 0, nil, nil, err
	}
	cmd := exec.Command(bin, "--protocol", "auto", "--port", s.port, "--txt", s.txt, "--name", s.Name,
		"--client-name", "WLED-Einmessung", "--samplerate", strconv.Itoa(synthRate), "--cmdpipe", fifo, s.addr)
	cmd.Stdin = pcm
	cmd.WaitDelay = time.Second
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err = cmd.Start(); err != nil {
		ctl.Close()
		os.RemoveAll(dir)
		return 0, nil, nil, err
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		pw.Close()
		close(exited)
	}()
	stop = func() {
		io.WriteString(ctl, "ACTION=STOP\n")
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			cmd.Process.Kill()
			<-exited
		}
		ctl.Close()
		os.RemoveAll(dir)
	}
	defer func() {
		if err != nil {
			stop()
			stop = nil
		}
	}()

	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			l := sc.Text()
			if strings.HasPrefix(l, "[STATUS]") || strings.HasPrefix(l, "[ERROR]") {
				if !strings.HasPrefix(l, "[STATUS] playing") { // kommt jede Sekunde
					log.Printf("[%s] %s", s.Name, l)
				}
				select {
				case lines <- l:
				default:
				}
			}
		}
		io.Copy(io.Discard, pr)
		close(lines)
	}()

	var connected, buffered, ready, asked bool
	var readyAt int64
	var clockDeadline <-chan time.Time
	timeout := time.After(25 * time.Second)
	reason := ""
	for {
		if connected && buffered && ready && !asked {
			// Mit Reserve starten, damit die Uhr des Lautsprechers sicher eingerastet ist.
			at := max(time.Now().Add(1500*time.Millisecond).UnixMilli(), readyAt+1000)
			if _, err = fmt.Fprintf(ctl, "START_UNIX_MS=%d\nACTION=START\n", at); err != nil {
				return 0, nil, nil, err
			}
			asked = true
		}
		select {
		case <-ctx.Done():
			return 0, nil, stop, ctx.Err()
		case <-timeout:
			return 0, nil, stop, msg("The speaker does not respond in time.", "Der Lautsprecher antwortet nicht rechtzeitig.")
		case <-clockDeadline:
			return 0, nil, stop, msg("The speaker's clock does not synchronise. Can it reach this container on UDP 319/320?", "Die Uhr des Lautsprechers synchronisiert sich nicht. Erreicht er den Container über UDP 319/320?")
		case l, ok := <-lines:
			if !ok {
				if reason == "" {
					reason = "connection closed"
				}
				return 0, nil, stop, msg("Speaker not usable: %s", "Lautsprecher nicht nutzbar: %s", reason)
			}
			switch {
			case strings.HasPrefix(l, "[STATUS] connected"):
				connected = true
				clockDeadline = time.After(12 * time.Second)
			case strings.HasPrefix(l, "[STATUS] audio "):
				buffered = true
			case strings.HasPrefix(l, "[STATUS] clock_ready"):
				// Bei NTP ist die Bereitschaft nicht messbar, dort gilt sie als gegeben.
				if statusField(l, "mode") == "ntp" || statusField(l, "state") == "ready" {
					ready, clockDeadline = true, nil
					readyAt, _ = strconv.ParseInt(statusField(l, "ready_at_unix_ms"), 10, 64)
				}
			case strings.HasPrefix(l, "[STATUS] started"):
				at, perr := strconv.ParseInt(statusField(l, "at_unix_ms"), 10, 64)
				if perr != nil {
					return 0, nil, stop, msg("Unexpected reply from the sender: %s", "Unerwartete Antwort des Senders: %s", l)
				}
				start = now() + at*int64(time.Millisecond) - time.Now().UnixNano()
				go func() { // Ausgabe weiter abnehmen
					for range lines {
					}
				}()
				return start, exited, stop, nil
			case strings.HasPrefix(l, "[STATUS] error"), strings.HasPrefix(l, "[ERROR]"):
				reason = strings.TrimSpace(strings.TrimPrefix(l, "[ERROR]"))
			}
		}
	}
}

// beginJob belegt den Lautsprecherbetrieb. Nur eine Aufgabe gleichzeitig, nie während Musik läuft.
func (b *Bridge) beginJob(kind, id string) (context.Context, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.job != "" || b.calHost != nil || b.testUntil > now() {
		return nil, msg("A test or measurement is already running.", "Es läuft bereits ein Test oder eine Messung.")
	}
	if b.active {
		return nil, msg("Please stop the current AirPlay playback first.", "Bitte zuerst die laufende AirPlay-Wiedergabe beenden.")
	}
	if kind == "measure" && !b.cfg.MicSwitch {
		return nil, msg("Calibration needs switching between microphone and AirPlay to be enabled.", "Zum Einmessen muss die Umschaltung zwischen Mikrofon und AirPlay eingeschaltet sein.")
	}
	if len(b.hosts) == 0 {
		return nil, msg("Please enter a WLED address first.", "Bitte zuerst eine WLED-Adresse eintragen.")
	}
	if kind == "measure" && !slices.ContainsFunc(b.hosts, func(h *host) bool { return h.hasMic && h.mode != -1 }) {
		return nil, msg("No reachable WLED with a microphone found.", "Kein erreichbares WLED mit Mikrofon gefunden.")
	}
	ctx, cancel := context.WithCancel(b.ctx)
	b.job, b.jobMsg, b.jobErr, b.jobCancel = kind, Text{"Looking for the speaker …", "Suche Lautsprecher …"}, Text{}, cancel
	return ctx, nil
}

func (b *Bridge) step(t Text) {
	b.mu.Lock()
	b.jobMsg = t
	b.mu.Unlock()
}

// startJob startet Messung ("measure") oder Ton-und-Licht-Vergleich ("listen") auf dem Lautsprecher id.
func (b *Bridge) startJob(kind, id string) error {
	ctx, err := b.beginJob(kind, id)
	if err != nil {
		return err
	}
	go func() {
		done, err := b.runJob(ctx, kind, id)
		b.mu.Lock()
		cancelled := ctx.Err() != nil
		b.jobCancel()
		b.job, b.calHost = "", nil
		b.testUntil = 0
		b.jobMsg, b.jobErr = done, Text{}
		if cancelled {
			b.jobMsg = Text{"Stopped", "Beendet"}
		} else if err != nil {
			b.jobMsg, b.jobErr = Text{}, asText(err)
			log.Printf("speaker test: %v", err)
		}
		b.quiet()
		b.mu.Unlock()
	}()
	return nil
}

// quiet beendet ein künstliches Signal sofort, ohne die Wartezeit bei Stille; b.mu muss gehalten werden.
func (b *Bridge) quiet() {
	b.flush()
	b.lastAud = now() - ms(3600e3)
}

func (b *Bridge) runJob(ctx context.Context, kind, id string) (Text, error) {
	list, err := findSpeakers(ctx)
	if err != nil {
		return Text{}, err
	}
	i := slices.IndexFunc(list, func(s Speaker) bool { return s.ID == id })
	if i < 0 {
		return Text{}, msg("The speaker can no longer be found on the network.", "Der Lautsprecher ist nicht mehr im Netz zu finden.")
	}
	sp := list[i]
	b.step(msg("Connecting to %s …", "Verbinde mit %s …", sp.Name))
	resume, err := b.pauseReceiver(ctx)
	if err != nil {
		return Text{}, err
	}
	defer resume()
	if kind == "measure" {
		return b.measure(ctx, sp)
	}
	return b.listen(ctx, sp)
}

func (b *Bridge) measure(ctx context.Context, sp Speaker) (Text, error) {
	b.mu.Lock()
	var h *host
	for _, c := range b.hosts {
		if c.hasMic && c.mode != -1 {
			h = c
			break
		}
	}
	b.calHost = h
	b.mu.Unlock()
	if h == nil {
		return Text{}, msg("No reachable WLED with a microphone found.", "Kein erreichbares WLED mit Mikrofon gefunden.")
	}
	const lead, secs, tail = 1.0, 20.0, 1.5
	pcm := patternPCM(lead + secs + tail)
	port, err := b.waitSendMode(ctx, h)
	if err != nil {
		return Text{}, err
	}
	start, done, stop, err := play(ctx, b.cfg.Sender, sp, newPCMReader(pcm))
	if err != nil {
		return Text{}, err
	}
	defer stop()
	b.step(msg("Test pattern is playing on %s, please stay quiet for about 25 seconds …", "Testmuster läuft auf %s, bitte etwa 25 Sekunden leise sein …", sp.Name))
	from := start + ms(lead*1000)
	if !sleep(ctx, time.Duration(from-now())) {
		return Text{}, ctx.Err()
	}
	mic, err := recordMic(ctx, h.addr, port, time.Duration(secs*float64(time.Second)))
	to := now()
	if err != nil {
		return Text{}, err
	}
	select {
	case <-done:
		return Text{}, errAborted
	default:
	}
	lag, spread, err := evalPattern(patternOnsets(pcm, start), mic, from, to)
	if err != nil {
		return Text{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	acoustic := lag - micProcessingMs - h.rttMs/2
	b.st.AcousticMs, b.st.CalAt, b.st.CalSpeaker = &acoustic, time.Now().Format("2006-01-02 15:04"), sp.Name
	b.calMsg = Text{}
	b.save()
	log.Printf("calibrated with %s: sound arrives %.0f ms after its nominal time, spread %.0f ms", sp.Name, acoustic, spread)
	res := msg("Done: sound arrives %.0f ms after its nominal time (spread %.0f ms).", "Fertig: Ton kommt %.0f ms nach Sollzeit an (Streuung %.0f ms).", acoustic, spread)
	if b.cfg.FixedOffset != nil {
		res.EN += " Note: a fixed offset is active in the settings, so this measurement is not used."
		res.DE += " Achtung: In den Einstellungen ist ein fester Offset aktiv, die Messung wird nicht benutzt."
	}
	return res, nil
}

func (b *Bridge) listen(ctx context.Context, sp Speaker) (Text, error) {
	const secs = 90
	pcm := metronomePCM(secs)
	start, done, stop, err := play(ctx, b.cfg.Sender, sp, newPCMReader(pcm))
	if err != nil {
		return Text{}, err
	}
	defer stop()
	b.mu.Lock()
	b.testUntil = start + ms(secs*1000)
	b.jobMsg = Text{"Sound and light are running. Move the fine adjustment until both coincide.", "Ton und Licht laufen. Mit dem Feinabgleich verschieben, bis beides zusammenfällt."}
	b.mu.Unlock()
	const block = 1024
	for i := 0; i*block*4 < len(pcm); i++ {
		pt := start + int64(i*block)*1e9/synthRate
		if d := pt - now() - ms(1000); d > 0 && !sleep(ctx, time.Duration(d)) {
			return Text{}, ctx.Err()
		}
		select {
		case <-done:
			return Text{}, errAborted
		default:
		}
		b.handle(&Record{Flags: flagTimed, PlayTime: pt, Rate: synthRate, Channels: 2, Format: 3, Payload: pcm[i*block*4 : min((i+1)*block*4, len(pcm))]})
	}
	if !sleep(ctx, time.Duration(start+ms(secs*1000)-now())) {
		return Text{}, ctx.Err()
	}
	return Text{"Finished", "Beendet"}, nil
}

// waitSendMode wartet, bis WLED seine Mikrofondaten sendet.
func (b *Bridge) waitSendMode(ctx context.Context, h *host) (int, error) {
	for range 100 {
		b.mu.Lock()
		ok, port := h.mode == modeSend, h.port
		b.mu.Unlock()
		if ok {
			return port, nil
		}
		if !sleep(ctx, 100*time.Millisecond) {
			return 0, ctx.Err()
		}
	}
	return 0, errSendMode
}
