package main

import (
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
	if b.active || b.testUntil > now() {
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
	}()
	return true
}
