package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"time"
)

// synthBlock erzeugt Testmusik: Kick (120 BPM), Hi-Hat, Snare und einen langsamen Tonlauf.
func synthBlock(start, n, rate int, rnd *rand.Rand) []byte {
	out := make([]byte, n*4)
	for i := range n {
		t := float64(start+i) / float64(rate)
		beat := math.Mod(t, 0.5)
		v := 0.6 * math.Exp(-beat*12) * math.Sin(2*math.Pi*(55*beat+3*(1-math.Exp(-beat*30))))
		v += 0.10 * math.Exp(-math.Mod(t+0.25, 0.5)*40) * (rnd.Float64()*2 - 1)
		if int(t*2)%4 == 1 {
			v += 0.2 * math.Exp(-beat*18) * (rnd.Float64()*2 - 1)
		}
		v += 0.12 * math.Sin(2*math.Pi*220*math.Pow(2, math.Floor(math.Mod(t, 4)*2)/3)*t)
		s := uint16(int16(math.Max(-1, math.Min(1, v)) * 32000))
		binary.LittleEndian.PutUint16(out[i*4:], s)
		binary.LittleEndian.PutUint16(out[i*4+2:], s)
	}
	return out
}

// runTest speist 20 s Testmusik in die normale Kette ein, ganz ohne AirPlay.
func (b *Bridge) runTest(ctx context.Context) bool {
	b.mu.Lock()
	t0 := now() + ms(1000)
	if b.active || b.testUntil > now() || b.job != "" {
		b.mu.Unlock()
		return false
	}
	b.testUntil = t0 + ms(20000)
	b.mu.Unlock()
	go func() {
		const rate, n = 48000, 1024
		rnd := rand.New(rand.NewPCG(1, 2))
		for i := 0; i*n < 20*rate && ctx.Err() == nil; i++ {
			pt := t0 + int64(i*n)*1e9/rate
			if d := pt - now() - ms(1000); d > 0 {
				time.Sleep(time.Duration(d))
			}
			b.handle(&Record{Flags: flagTimed, PlayTime: pt, Rate: rate, Channels: 2, Format: 3, Payload: synthBlock(i*n, n, rate, rnd)})
		}
		sleep(ctx, time.Duration(t0+ms(20000)-now()))
		b.mu.Lock()
		b.quiet()
		b.mu.Unlock()
	}()
	return true
}

const synthRate = 44100 // AirPlay-Standardrate der Testsignale für Lautsprecher

func toPCM(x []float64) []byte {
	out := make([]byte, len(x)*4)
	for i, v := range x {
		s := uint16(int16(math.Max(-1, math.Min(1, v)) * 32000))
		binary.LittleEndian.PutUint16(out[i*4:], s)
		binary.LittleEndian.PutUint16(out[i*4+2:], s)
	}
	return out
}

func newPCMReader(p []byte) *bytes.Reader { return bytes.NewReader(p) }

// patternPCM ist das Messsignal: Schläge in unregelmäßigen Abständen und wechselnden Tonlagen.
// Weil sich nichts wiederholt, passt die Aufnahme nur bei genau einer Verschiebung.
func patternPCM(secs float64) []byte {
	n := int(secs * synthRate)
	x := make([]float64, n)
	rnd := rand.New(rand.NewPCG(20, 26))
	for t := 0.1; t < secs; t += 0.17 + 0.28*rnd.Float64() {
		at, kind := int(t*synthRate), rnd.IntN(3)
		freq := 250 * math.Pow(2, 3.5*rnd.Float64())
		for i := 0; i < synthRate/5 && at+i < n; i++ {
			s := float64(i) / synthRate
			attack := math.Min(1, s/0.002)
			v := 0.35 * math.Exp(-s*35) * math.Sin(2*math.Pi*freq*s)
			if kind == 0 {
				v += 0.5 * math.Exp(-s*22) * math.Sin(2*math.Pi*80*s)
			} else if kind == 1 {
				v += 0.3 * math.Exp(-s*60) * (rnd.Float64()*2 - 1)
			}
			x[at+i] += attack * v
		}
	}
	return toPCM(x)
}

// metronomePCM ist ein klarer Schlag pro Sekunde, gut mit den LEDs zu vergleichen.
func metronomePCM(secs int) []byte {
	x := make([]float64, secs*synthRate)
	rnd := rand.New(rand.NewPCG(1, 2))
	for i := range x {
		s := math.Mod(float64(i)/synthRate, 1)
		x[i] = 0.5*math.Exp(-s*18)*math.Sin(2*math.Pi*90*s) + 0.25*math.Exp(-s*30)*math.Sin(2*math.Pi*1200*s) +
			0.2*math.Exp(-s*90)*(rnd.Float64()*2-1)
	}
	return toPCM(x)
}

// patternOnsets analysiert pcm wie Musik; Sample 0 ist zum Zeitpunkt start hörbar.
func patternOnsets(pcm []byte, start int64) (o []onset) {
	a := newAnalyzer(1)
	const block = 4096
	for i := 0; i < len(pcm); i += block {
		pt := start + int64(i/4)*1e9/synthRate
		for _, f := range a.feed(&Record{Flags: flagTimed, PlayTime: pt, Rate: synthRate, Channels: 2, Format: 3, Payload: pcm[i:min(i+block, len(pcm))]}) {
			o = append(o, onset{f.T, f.Bands})
		}
	}
	return o
}
