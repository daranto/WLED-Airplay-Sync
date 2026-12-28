package main

import (
	"math"
	"math/cmplx"
)

const (
	fftSize = 2048
	hopSec  = 512.0 / 22050 // gleiche Bildrate wie WLED (~43/s)
	bands   = 16
	gateRMS = 0.0006 // ca. -64 dBFS: darunter gilt das Signal als Stille
)

// Bandgrenzen wie in WLED AudioReactive (FFT-Bins à 22050/512 Hz) und dessen Pink-Noise-Ausgleich.
var (
	bandLo = [bands]float64{1, 2, 3, 5, 7, 10, 13, 19, 26, 33, 44, 56, 70, 86, 104, 165}
	bandHi = [bands]float64{2, 3, 5, 7, 10, 13, 19, 26, 33, 44, 56, 70, 86, 104, 165, 215}
	pink   = [bands]float64{1.70, 1.71, 1.73, 1.78, 1.68, 1.56, 1.55, 1.63, 1.79, 1.62, 1.80, 2.06, 2.47, 3.35, 6.83 * .88, 9.55 * .70}
)

// Frame ist ein Analysebild. T ist der Zeitpunkt, zu dem dieser Ton hörbar sein soll.
type Frame struct {
	T         int64
	Raw, Smth float64
	Peak      bool
	Bands     [bands]uint8
	Magnitude float64
	MajorPeak float64
	Audible   bool
}

type Analyzer struct {
	sens float64
	win  [fftSize]float64
	rate int
	buf  []float64
	t0   int64 // Abspielzeit von buf[0]
	pos  float64
	have bool

	env, magEnv, rmsEnv float64
	bandEnv, avg        [bands]float64
	smth                float64
	prevLow             [3]float64
	flux                []float64
	lastPeak            int64
}

func newAnalyzer(sens float64) *Analyzer {
	a := &Analyzer{sens: sens}
	for i := range a.win {
		a.win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/fftSize)
	}
	return a
}

// reset verwirft gepuffertes Audio; die Pegelanpassung bleibt erhalten.
func (a *Analyzer) reset() {
	a.buf, a.pos, a.have = a.buf[:0], 0, false
	a.avg, a.smth = [bands]float64{}, 0
}

func (a *Analyzer) at(i float64) int64 { return a.t0 + int64(i*1e9/float64(a.rate)) }

func (a *Analyzer) feed(rec *Record) []Frame {
	x, ok := rec.mono()
	if !ok || len(x) == 0 {
		return nil
	}
	timed := rec.Flags&flagTimed != 0
	if rec.Rate != a.rate {
		a.reset()
		a.rate = rec.Rate
	}
	if !a.have {
		if !timed {
			return nil // Vorlauf-Stille ohne Zeitbezug
		}
		a.t0, a.have = rec.PlayTime, true
	} else if timed {
		drift := rec.PlayTime - a.at(float64(len(a.buf)))
		if drift > ms(100) || drift < -ms(100) {
			a.reset()
			a.t0, a.have = rec.PlayTime, true
		} else {
			a.t0 += drift // kleinen Uhrendrift laufend übernehmen
		}
	}
	a.buf = append(a.buf, x...)

	var out []Frame
	hop := hopSec * float64(a.rate)
	for int(a.pos)+fftSize <= len(a.buf) {
		s := int(a.pos)
		out = append(out, a.analyze(a.buf[s:s+fftSize], a.at(float64(s)+fftSize/2)))
		a.pos += hop
	}
	if cut := int(a.pos); cut > 1<<14 && cut <= len(a.buf) {
		a.t0 = a.at(float64(cut))
		a.buf = append(a.buf[:0], a.buf[cut:]...)
		a.pos -= float64(cut)
	}
	return out
}

func follow(env *float64, v, floor float64) float64 {
	const rel = hopSec / 6 // Release ca. 6 s
	if v > *env {
		*env += (v - *env) * 0.4
	} else {
		*env += (v - *env) * rel
	}
	return math.Max(*env, floor)
}

func (a *Analyzer) analyze(x []float64, t int64) Frame {
	var c [fftSize]complex128
	var sq float64
	for i, v := range x {
		sq += v * v
		c[i] = complex(v*a.win[i], 0)
	}
	rms := math.Sqrt(sq / fftSize)
	f := Frame{T: t, Audible: rms > gateRMS, MajorPeak: 1}
	if !f.Audible {
		for i := range a.avg {
			a.avg[i] *= 0.7
			f.Bands[i] = uint8(a.avg[i])
		}
		a.smth *= 0.7
		f.Smth = a.smth
		a.prevLow = [3]float64{}
		return f
	}
	fft(c[:])
	var mag [fftSize / 2]float64
	for i := range mag {
		mag[i] = cmplx.Abs(c[i]) * 4 / fftSize
	}
	hz := float64(a.rate) / fftSize

	var e [bands]float64
	var top float64
	for i := range e {
		lo := bandLo[i] * 22050 / 512 / hz
		hi := bandHi[i] * 22050 / 512 / hz
		l, h := int(math.Round(lo)), int(math.Round(hi))
		h = max(h, l+1)
		for k := l; k < h && k < len(mag); k++ {
			e[i] += mag[k]
		}
		e[i] = e[i] / float64(h-l) * pink[i]
		top = math.Max(top, e[i])
	}
	env := follow(&a.env, top, 0.002)
	for i := range e {
		// Halb global, halb je Band normieren: Höhen bleiben sichtbar, der Mix bleibt erkennbar.
		be := follow(&a.bandEnv[i], e[i], env*0.03)
		v := math.Min(1023, 255*a.sens*math.Pow(e[i]/math.Sqrt(env*be), 0.75))
		if v > a.avg[i] {
			a.avg[i] += (v - a.avg[i]) * 0.75
		} else {
			a.avg[i] += (v - a.avg[i]) * 0.17
		}
		f.Bands[i] = uint8(math.Min(a.avg[i], 254))
	}

	f.Raw = math.Min(255, 200*a.sens*rms/follow(&a.rmsEnv, rms, 0.002))
	a.smth += (f.Raw - a.smth) * 0.3
	f.Smth = a.smth

	best := 1
	for k := max(1, int(40/hz)); k < len(mag)-1 && float64(k)*hz < 10000; k++ {
		if mag[k] > mag[best] {
			best = k
		}
	}
	d := 0.0
	if den := mag[best-1] - 2*mag[best] + mag[best+1]; den != 0 {
		d = 0.5 * (mag[best-1] - mag[best+1]) / den
	}
	f.MajorPeak = (float64(best) + math.Max(-.5, math.Min(.5, d))) * hz
	f.Magnitude = 4080 * a.sens * mag[best] / follow(&a.magEnv, mag[best], 0.002)

	f.Peak = a.beat(e, env, t)
	return f
}

// beat erkennt Bass-Einsätze über den spektralen Anstieg mit adaptiver Schwelle.
func (a *Analyzer) beat(e [bands]float64, env float64, t int64) bool {
	var fl float64
	for i := range a.prevLow {
		v := math.Sqrt(e[i] / env)
		fl += math.Max(0, v-a.prevLow[i])
		a.prevLow[i] = v
	}
	var mean, dev float64
	for _, v := range a.flux {
		mean += v
	}
	n := math.Max(1, float64(len(a.flux)))
	mean /= n
	for _, v := range a.flux {
		dev += (v - mean) * (v - mean)
	}
	dev = math.Sqrt(dev / n)
	a.flux = append(a.flux, fl)
	if len(a.flux) > 65 {
		a.flux = a.flux[1:]
	}
	if fl > mean+1.6*dev+0.15 && (t-a.lastPeak > ms(200) || t < a.lastPeak) {
		a.lastPeak = t
		return true
	}
	return false
}

func fft(a []complex128) {
	n := len(a)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	for l := 2; l <= n; l <<= 1 {
		w := cmplx.Rect(1, -2*math.Pi/float64(l))
		for i := 0; i < n; i += l {
			u := complex(1, 0)
			for k := i; k < i+l/2; k++ {
				p, q := a[k], a[k+l/2]*u
				a[k], a[k+l/2] = p+q, p-q
				u *= w
			}
		}
	}
}
