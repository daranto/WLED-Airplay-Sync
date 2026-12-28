package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"io"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

func header(flags uint16, play int64, payload []byte) []byte {
	h := make([]byte, 40)
	copy(h, "SSBA")
	ne := binary.NativeEndian
	ne.PutUint16(h[4:], 1)
	ne.PutUint16(h[6:], 40)
	ne.PutUint32(h[8:], uint32(len(payload)))
	ne.PutUint16(h[20:], flags)
	ne.PutUint32(h[24:], uint32(3|(48000/2)<<6|2<<25))
	ne.PutUint64(h[32:], uint64(play))
	ne.PutUint32(h[16:], crc32.ChecksumIEEE(h))
	return h
}

func TestReader(t *testing.T) {
	p := bytes.Repeat([]byte{1, 2, 3, 4}, 500)
	copy(p[100:], "SSBA") // Zufallstreffer im Audio
	full := append(header(1, 77, p), p...)
	s := append([]byte("müllSSBA"), full...)
	s = append(s, full[:900]...) // abgeschnitten
	s = append(s, header(6, 0, nil)...)
	s = append(s, full...)
	rr := newRecordReader(bytes.NewReader(s))
	r, err := rr.next()
	if err != nil || r.PlayTime != 77 || r.Rate != 48000 || r.Channels != 2 || r.Format != 3 || !bytes.Equal(r.Payload, p) {
		t.Fatalf("erster Record: %v", err)
	}
	if _, err = rr.next(); err != errTruncated {
		t.Fatalf("erwarte errTruncated, bekam %v", err)
	}
	if r, err = rr.next(); err != nil || r.Flags != 6 {
		t.Fatalf("Marker: %v", err)
	}
	if r, err = rr.next(); err != nil || !bytes.Equal(r.Payload, p) {
		t.Fatalf("letzter Record: %v", err)
	}
	if _, err = rr.next(); err != io.EOF {
		t.Fatalf("erwarte EOF, bekam %v", err)
	}
}

func run(a *Analyzer, gen func(i int) float64, sec float64) (out []Frame) {
	const rate, n = 48000, 1024
	for b := 0; float64(b*n) < sec*rate; b++ {
		p := make([]byte, n*4)
		for i := range n {
			v := uint16(int16(gen(b*n+i) * 32000))
			binary.LittleEndian.PutUint16(p[i*4:], v)
			binary.LittleEndian.PutUint16(p[i*4+2:], v)
		}
		out = append(out, a.feed(&Record{Flags: flagTimed, PlayTime: int64(b*n) * 1e9 / rate, Rate: rate, Channels: 2, Format: 3, Payload: p})...)
	}
	return
}

func TestSine(t *testing.T) {
	for _, vol := range []float64{0.8, 0.02} {
		fs := run(newAnalyzer(1), func(i int) float64 { return vol * math.Sin(2*math.Pi*1000*float64(i)/48000) }, 3)
		f := fs[len(fs)-1]
		if math.Abs(f.MajorPeak-1000) > 3 {
			t.Errorf("MajorPeak %.1f", f.MajorPeak)
		}
		for i, v := range f.Bands {
			if (i == 7) != (v > 200) {
				t.Errorf("Pegel %.2f, Band %d = %d", vol, i, v)
			}
		}
	}
	fs := run(newAnalyzer(1), func(int) float64 { return 0 }, 1)
	if f := fs[len(fs)-1]; f.Audible || f.Bands != [bands]uint8{} {
		t.Error("Stille nicht erkannt")
	}
}

func TestBeatTiming(t *testing.T) {
	a := newAnalyzer(1)
	fs := run(a, func(i int) float64 {
		b := math.Mod(float64(i)/48000+0.25, 0.5) // Kicks bei 0,25 s + n·0,5 s
		return 0.7 * math.Exp(-b*12) * math.Sin(2*math.Pi*60*b)
	}, 20)
	n := 0
	for _, f := range fs {
		if !f.Peak || f.T < 2e9 {
			continue
		}
		n++
		d := math.Mod(float64(f.T)/1e6+250+250, 500) - 250
		if math.Abs(d) > 35 {
			t.Errorf("Beat %.0f ms daneben", d)
		}
	}
	if n < 34 || n > 37 {
		t.Errorf("%d Beats, erwarte ~36", n)
	}
}

func TestPacket(t *testing.T) {
	f := Frame{Raw: 100, Smth: 50, Peak: true, Magnitude: 4000, MajorPeak: 440}
	f.Bands[15] = 9
	b := f.encode()
	fl := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[o:])) }
	if len(b) != 44 || string(b[:6]) != "00002\x00" || fl(8) != 100 || fl(12) != 50 || b[16] != 1 || b[33] != 9 || fl(36) != 4000 || fl(40) != 440 {
		t.Fatalf("% x", b)
	}
}

func TestModePayload(t *testing.T) {
	src := `{"id":{"name":"x"},"nw":{"ins":[{"ssid":"s"}],"linked_remote":["aabb"]},"hw":{"led":{"fps":60,"rgbwm":3,"ins":[{"pin":[2]}],"matrix":{}},"btn":{}},
	"light":{"gc":{"bri":1,"col":2.8,"val":2.8}},"um":{"AudioReactive":{"enabled":true,"sync":{"port":11988,"mode":0}},"Other":{"a":1}}}`
	d := json.NewDecoder(strings.NewReader(src))
	d.UseNumber()
	var cfg obj
	if err := d.Decode(&cfg); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(modePayload(cfg, 2))
	want := `{"hw":{"led":{"fps":60,"rgbwm":3}},"light":{"gc":{"bri":1,"col":2.8,"val":2.8}},"nw":{"linked_remote":["aabb"]},"sv":false,"um":{"AudioReactive":{"enabled":true,"sync":{"mode":2,"port":11988}},"Other":{"a":1}}}`
	if string(got) != want {
		t.Fatalf("\n%s\n%s", got, want)
	}
}

// Musik mit wechselnder Dichte; das "Mikrofon" hört sie leiser, verhallt, verrauscht, mit Paket-Jitter.
func TestCalibration(t *testing.T) {
	const rate = 48000
	for _, delay := range []float64{0, 60, 180, 350} {
		rnd := rand.New(rand.NewPCG(7, uint64(delay)))
		n := 34 * rate
		dry := make([]float64, n)
		for s := 0; s < 34*8; s++ { // Achtelraster 125 ms, zufällige Schläge
			at := s * rate / 8
			kick, hat, tone := s%4 == 0, rnd.Float64() < 0.4, rnd.Float64() < 0.35
			fr := 200 * math.Pow(2, rnd.Float64()*3)
			for i := 0; i < rate/4 && at+i < n; i++ {
				x := float64(i) / rate
				if kick {
					dry[at+i] += 0.4 * math.Exp(-x*15) * math.Sin(2*math.Pi*60*x)
				}
				if hat {
					dry[at+i] += 0.08 * math.Exp(-x*50) * (rnd.Float64()*2 - 1)
				}
				if tone {
					dry[at+i] += 0.15 * math.Exp(-x*10) * math.Sin(2*math.Pi*fr*x)
				}
			}
		}
		wet := make([]float64, n)
		for i := range wet {
			for _, r := range [][2]float64{{0, 1}, {0.017, 0.5}, {0.041, 0.35}, {0.083, 0.2}} {
				if j := i - int((delay/1000+r[0])*rate); j >= 0 {
					wet[i] += 0.1 * r[1] * dry[j]
				}
			}
			wet[i] += 0.004 * (rnd.Float64()*2 - 1)
		}
		conv := func(x []float64, jitter bool) (o []onset) {
			for _, f := range run(newAnalyzer(1), func(i int) float64 {
				if i < len(x) {
					return x[i]
				}
				return 0
			}, 34) {
				at := f.T
				if jitter {
					if rnd.Float64() < 0.05 {
						continue
					}
					at += ms(micProcessingMs + rnd.Float64()*12 - 6)
				}
				o = append(o, onset{at, f.Bands})
			}
			return
		}
		ref, mic := conv(dry, false), conv(wet, true)
		lag, err := evalCalibration(ref, mic, 5e9, 29e9)
		if err != nil || math.Abs(lag-micProcessingMs-delay) > 15 {
			t.Errorf("Soll %.0f ms, gemessen %.0f ms, %v", delay, lag-micProcessingMs, err)
		}
		// Fremdes Geräusch darf keinen Offset liefern.
		noise := make([]float64, n)
		for i := range noise {
			noise[i] = 0.1 * (rnd.Float64()*2 - 1) * (1 + math.Sin(float64(i)/9000))
		}
		if l, err := evalCalibration(ref, conv(noise, true), 5e9, 29e9); err == nil {
			t.Errorf("Rauschen als %.0f ms akzeptiert", l)
		}
	}
}
