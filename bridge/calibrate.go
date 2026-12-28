package main

import (
	"context"
	"math"
	"net"
	"time"
)

// Automatischer Offset: WLED sendet kurz seine Mikrofon-Analyse. Die Verschiebung zwischen ihr und
// unserer Analyse des Originalsignals ergibt, wann der Ton wirklich bei den LEDs ankommt.

const (
	calSeconds = 24
	gridMs     = 5
	minLagMs   = -400
	maxLagMs   = 900
	// Halbes FFT-Fenster (12) + Rechenzeit (5) + mittlere Wartezeit bis zum Senden (10) in WLED.
	micProcessingMs = 27
	// Mittlere Zeit vom Paketeingang bis zum Leuchten: Abfrage (5) + halbes Bild (12) + LED-Ausgabe (8).
	renderMs = 25
)

type onset struct {
	T     int64
	Bands [bands]uint8
}

// fluxGrid legt die Pegelanstiege je Band auf ein 5-ms-Raster.
func fluxGrid(s []onset, t0 int64, n int) [bands][]float64 {
	var g [bands][]float64
	for b := range g {
		g[b] = make([]float64, n)
	}
	const width = 5 // ±25 ms
	for i := 1; i < len(s); i++ {
		if s[i].T-s[i-1].T > ms(120) {
			continue
		}
		c := int((s[i].T - t0) / ms(gridMs))
		for b := range g {
			d := float64(s[i].Bands[b]) - float64(s[i-1].Bands[b])
			if d <= 0 {
				continue
			}
			for k := -width; k <= width; k++ {
				if j := c + k; j >= 0 && j < n {
					g[b][j] += d * (1 - math.Abs(float64(k))/(width+1))
				}
			}
		}
	}
	return g
}

// findLag sucht die Verschiebung (ms), um die mic hinter ref liegt, samt Korrelation und
// Verhältnis des zweitbesten zum besten Treffer.
func findLag(ref, mic []onset, from, to int64) (lag, score, second float64) {
	n := int((to - from) / ms(gridMs))
	pad := maxLagMs/gridMs + 1
	r := fluxGrid(ref, from-ms(float64(pad*gridMs)), n+2*pad)
	m := fluxGrid(mic, from, n)
	lo, hi := minLagMs/gridMs, maxLagMs/gridMs
	corr := make([]float64, hi-lo+1)
	var used float64
	for b := range m {
		mm, ms2 := stats(m[b])
		if ms2 < 1e-6 {
			continue
		}
		used++
		for l := lo; l <= hi; l++ {
			seg := r[b][pad-l : pad-l+n]
			rm, rs := stats(seg)
			if rs < 1e-6 {
				continue
			}
			var s float64
			for i := range seg {
				s += (seg[i] - rm) * (m[b][i] - mm)
			}
			corr[l-lo] += s / float64(n) / (rs * ms2)
		}
	}
	if used == 0 {
		return 0, 0, 1
	}
	best := 0
	for i, v := range corr {
		if v > corr[best] {
			best = i
		}
	}
	for i, v := range corr {
		if d := i - best; (d > 80/gridMs || d < -80/gridMs) && v > second {
			second = v
		}
	}
	// Scheitelpunkt zwischen den Rasterpunkten bestimmen.
	fine := 0.0
	if best > 0 && best < len(corr)-1 {
		if l, c, r := corr[best-1], corr[best], corr[best+1]; l+r < 2*c {
			fine = (l - r) / (2 * (l - 2*c + r))
		}
	}
	return (float64(best+lo) + fine) * gridMs, corr[best] / used, second / math.Max(corr[best], 1e-9)
}

func stats(x []float64) (mean, sd float64) {
	for _, v := range x {
		mean += v
	}
	mean /= float64(len(x))
	for _, v := range x {
		sd += (v - mean) * (v - mean)
	}
	return mean, math.Sqrt(sd / float64(len(x)))
}

func errFewData(n int) error {
	return msg("Too little microphone data (%d packets). Does multicast 239.0.0.1 reach the container?", "Zu wenige Mikrofondaten (%d Pakete). Kommt Multicast 239.0.0.1 im Container an?", n)
}

// evalCalibration akzeptiert nur eindeutige, in beiden Hälften übereinstimmende Ergebnisse.
func evalCalibration(ref, mic []onset, from, to int64) (float64, error) {
	if float64(len(mic)) < float64(to-from)/1e9*10 {
		return 0, errFewData(len(mic))
	}
	lag, score, second := findLag(ref, mic, from, to)
	mid := (from + to) / 2
	a, _, _ := findLag(ref, mic, from, mid)
	b, _, _ := findLag(ref, mic, mid, to)
	if score < 0.15 || second > 0.9 || math.Abs(a-b) > 40 || math.Abs(a-lag) > 40 {
		return 0, msg("No clear result (match %.0f %%). Is the music audible at the microphone?", "Kein eindeutiges Ergebnis (Übereinstimmung %.0f %%). Ist die Musik am Mikrofon gut hörbar?", score*100)
	}
	return lag, nil
}

// evalPattern wertet das Testmuster aus. spread ist die Abweichung zwischen drei Teilmessungen in ms.
func evalPattern(ref, mic []onset, from, to int64) (lag, spread float64, err error) {
	if float64(len(mic)) < float64(to-from)/1e9*10 {
		return 0, 0, errFewData(len(mic))
	}
	lag, score, second := findLag(ref, mic, from, to)
	lo, hi := lag, lag
	for i := range int64(3) {
		p, _, _ := findLag(ref, mic, from+(to-from)*i/3, from+(to-from)*(i+1)/3)
		lo, hi = min(lo, p), max(hi, p)
	}
	spread = hi - lo
	if score < 0.15 || second > 0.7 || spread > 30 {
		return 0, 0, msg("No clear result (match %.0f %%, spread %.0f ms). Please turn up the speaker and avoid background noise.", "Kein eindeutiges Ergebnis (Übereinstimmung %.0f %%, Streuung %.0f ms). Bitte den Lautsprecher lauter stellen und Nebengeräusche vermeiden.", score*100, spread)
	}
	return lag, spread, nil
}

// recordMic sammelt die Mikrofonpakete des WLED-Geräts.
func recordMic(ctx context.Context, host string, port int, d time.Duration) ([]onset, error) {
	h := host
	if x, _, err := net.SplitHostPort(host); err == nil {
		h = x
	}
	ip, err := net.ResolveIPAddr("ip4", h)
	if err != nil {
		return nil, err
	}
	c, err := net.ListenMulticastUDP("udp4", interfaceTo(ip.IP), &net.UDPAddr{IP: net.IPv4(239, 0, 0, 1), Port: port})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	var out []onset
	buf := make([]byte, 256)
	end := time.Now().Add(d)
	for time.Now().Before(end) && ctx.Err() == nil {
		c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, src, err := c.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		if b, ok := decodeBands(buf[:n]); ok && src.IP.Equal(ip.IP) {
			out = append(out, onset{now(), b})
		}
	}
	return out, ctx.Err()
}

// interfaceTo findet das Netzwerkinterface, über das ip erreichbar ist.
func interfaceTo(ip net.IP) *net.Interface {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: 9})
	if err != nil {
		return nil
	}
	defer c.Close()
	local := c.LocalAddr().(*net.UDPAddr).IP
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(local) {
				return &i
			}
		}
	}
	return nil
}
