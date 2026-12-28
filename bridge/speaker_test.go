package main

import (
	"math"
	"math/rand/v2"
	"net"
	"testing"
)

func TestParseSpeakers(t *testing.T) {
	out := `+;eth0;IPv4;K\195\188che;_airplay._tcp;local
=;eth0;IPv6;K\195\188che;_airplay._tcp;local;s.local;fe80::1;7000;"deviceid=AA"
=;eth0;IPv4;K\195\188che\032oben;_airplay._tcp;local;s.local;10.0.0.5;7000;"model=Picture frame" "deviceid=AA:BB" "features=0x445F8A00,0x801C340"
=;eth0;IPv4;WLED;_airplay._tcp;local;x.local;10.0.0.9;7000;"deviceid=CC"
=;eth0;IPv4;Bad\032OG;_airplay._tcp;local;b.local;10.0.0.6;7000;"deviceid=DD" "model=Bookshelf"
`
	l := parseSpeakers(out, func(ip net.IP) bool { return ip.String() == "10.0.0.9" })
	if len(l) != 2 || l[0].Name != "Bad OG" || l[1].Name != "Küche oben" || l[1].ID != "AA:BB" || l[1].Model != "Picture frame" ||
		l[1].addr != "10.0.0.5" || l[1].txt != "model=Picture frame deviceid=AA:BB features=0x445F8A00,0x801C340" {
		t.Fatalf("%+v", l)
	}
}

// Raumhall, Rauschen, Musikbett und unregelmäßige Pakete dürfen die Messung kaum verschieben.
func TestPattern(t *testing.T) {
	pcm := patternPCM(22.5)
	dry := (&Record{Rate: synthRate, Channels: 2, Format: 3, Payload: pcm})
	x, _ := dry.mono()
	ref := patternOnsets(pcm, 0)
	for _, delay := range []float64{-40, 0, 35, 153, 400} {
		rnd := rand.New(rand.NewPCG(3, uint64(delay+100)))
		wet := make([]float64, len(x))
		for i := range wet {
			for _, r := range [][2]float64{{0, 1}, {0.013, 0.5}, {0.037, 0.35}, {0.071, 0.25}} {
				if j := i - int((delay/1000+r[0])*synthRate); j >= 0 && j < len(x) {
					wet[i] += 0.1 * r[1] * x[j]
				}
			}
			wet[i] += 0.003 * (rnd.Float64()*2 - 1)
		}
		mic := []onset{}
		for _, o := range patternOnsets(toPCM(wet), 0) {
			if rnd.Float64() > 0.05 && o.T > 1e9 && o.T < 21e9 {
				mic = append(mic, onset{o.T + ms(micProcessingMs+rnd.Float64()*12-6), o.Bands})
			}
		}
		lag, spread, err := evalPattern(ref, mic, 1e9, 21e9)
		t.Logf("Soll %.0f, gemessen %.1f, Streuung %.1f, %v", delay, lag-micProcessingMs, spread, err)
		if err != nil || math.Abs(lag-micProcessingMs-delay) > 12 {
			t.Errorf("Soll %.0f ms, gemessen %.1f ms, %v", delay, lag-micProcessingMs, err)
		}
	}
	// Reines Rauschen wird abgelehnt.
	rnd := rand.New(rand.NewPCG(5, 5))
	noise := make([]float64, len(x))
	for i := range noise {
		noise[i] = 0.1 * (rnd.Float64()*2 - 1) * (1 + math.Sin(float64(i)/9000))
	}
	if l, _, err := evalPattern(ref, patternOnsets(toPCM(noise), 0), 1e9, 21e9); err == nil {
		t.Errorf("Rauschen als %.0f ms akzeptiert", l)
	}
}
