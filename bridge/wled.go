package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"time"
)

const (
	modeMic     = 0
	modeSend    = 1
	modeReceive = 2

	packetLen  = 44
	syncHeader = "00002\x00"
)

// encode baut ein WLED-Audio-Sync-Paket V2.
func (f *Frame) encode() []byte {
	b := make([]byte, packetLen)
	copy(b, syncHeader)
	put := func(o int, v float64) { binary.LittleEndian.PutUint32(b[o:], math.Float32bits(float32(v))) }
	put(8, f.Raw)
	put(12, f.Smth)
	if f.Peak {
		b[16] = 1
	}
	copy(b[18:34], f.Bands[:])
	put(36, f.Magnitude)
	put(40, f.MajorPeak)
	return b
}

func decodeBands(b []byte) (r [bands]uint8, ok bool) {
	if len(b) != packetLen || string(b[:6]) != syncHeader {
		return r, false
	}
	copy(r[:], b[18:34])
	return r, true
}

var httpc = &http.Client{Timeout: 4 * time.Second}

type obj = map[string]any

func sub(o obj, path ...string) obj {
	for _, p := range path {
		o, _ = o[p].(obj)
	}
	return o
}

func num(o obj, k string, def int) int {
	if v, ok := o[k].(json.Number); ok {
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	}
	return def
}

func getJSON(ctx context.Context, url string) (obj, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	res, err := httpc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, msg("WLED replies with %s", "WLED antwortet mit %s", res.Status)
	}
	d := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	d.UseNumber()
	var o obj
	return o, d.Decode(&o)
}

type deviceInfo struct {
	Enabled bool
	Mode    int
	Port    int
	HasMic  bool
	cfg     obj
}

func readDevice(ctx context.Context, host string) (*deviceInfo, error) {
	cfg, err := getJSON(ctx, "http://"+host+"/json/cfg")
	if err != nil {
		return nil, err
	}
	ar := sub(cfg, "um", "AudioReactive")
	if ar == nil {
		return nil, msg("This WLED firmware lacks AudioReactive", "AudioReactive fehlt in dieser WLED-Firmware")
	}
	d := &deviceInfo{cfg: cfg, Mode: num(sub(ar, "sync"), "mode", 0), Port: num(sub(ar, "sync"), "port", 11988)}
	d.Enabled, _ = ar["enabled"].(bool)
	// "digitalmic" gibt es nur auf dem ESP32; 254 = nur Netzwerk, 255/-1 = keins.
	if mic := sub(ar, "digitalmic"); mic != nil {
		t := num(mic, "type", 255)
		d.HasMic = t >= 0 && t < 254
	}
	return d, nil
}

// modePayload baut das Update für den Sync-Modus. WLED setzt bei /json/cfg mehrere fehlende Werte
// auf Standard zurück (FPS, Auto-Weiß, Gamma, gekoppelte Fernbedienungen, manche Usermods).
// Deshalb werden diese unverändert mitgeschickt. "sv": false verhindert das Schreiben in den Flash.
func modePayload(cfg obj, mode int) obj {
	led := obj{}
	for _, k := range []string{"total", "maxpwr", "cct", "cr", "ic", "cb", "fps", "rgbwm"} {
		if v, ok := sub(cfg, "hw", "led")[k]; ok {
			led[k] = v
		}
	}
	p := obj{"sv": false, "hw": obj{"led": led}, "um": cfg["um"]}
	if gc := sub(cfg, "light", "gc"); gc != nil {
		p["light"] = obj{"gc": gc}
	}
	if lr, ok := sub(cfg, "nw")["linked_remote"]; ok {
		p["nw"] = obj{"linked_remote": lr}
	}
	ar := sub(cfg, "um", "AudioReactive")
	if sub(ar, "sync") == nil {
		ar["sync"] = obj{}
	}
	sub(ar, "sync")["mode"] = mode
	return p
}

func setMode(ctx context.Context, host string, d *deviceInfo, mode int) error {
	body, err := json.Marshal(modePayload(d.cfg, mode))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://"+host+"/json/cfg", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := httpc.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode == 401 {
		return msg("WLED is locked with a settings PIN", "WLED ist mit einer Einstellungs-PIN gesperrt")
	}
	if res.StatusCode != 200 {
		return msg("Mode change rejected: %s", "Moduswechsel abgelehnt: %s", res.Status)
	}
	chk, err := readDevice(ctx, host)
	if err != nil {
		return err
	}
	if chk.Mode != mode {
		return msg("Mode change not applied (is %d, should be %d)", "Moduswechsel nicht übernommen (ist %d, soll %d)", chk.Mode, mode)
	}
	return nil
}

// measureRTT misst die Netzlaufzeit über den TCP-Verbindungsaufbau (Median aus 7).
func measureRTT(host string) (time.Duration, bool) {
	addr := host
	if _, _, err := net.SplitHostPort(host); err != nil {
		addr = net.JoinHostPort(host, "80")
	}
	var v []time.Duration
	for range 7 {
		t := time.Now()
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			v = append(v, time.Since(t))
			c.Close()
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(v) < 3 {
		return 0, false
	}
	slices.Sort(v)
	return v[len(v)/2], true
}
