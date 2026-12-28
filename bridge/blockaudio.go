package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

// Leser für das "blockaudio"-Format von Shairport-Sync (ADVANCED TOPICS/BlockAudio.md).

const (
	flagTimed = 1
	flagFlush = 2
	flagStop  = 4

	baHeaderLen  = 40
	maxHeaderLen = 1024
	maxPayload   = 8 << 20
)

var baMagic = []byte("SSBA")

type Record struct {
	Flags    uint16
	PlayTime int64
	Rate     int
	Channels int
	Format   int
	Payload  []byte
}

type recordReader struct{ r *bufio.Reader }

func newRecordReader(r io.Reader) *recordReader {
	return &recordReader{bufio.NewReaderSize(r, 256<<10)}
}

// headerAt prüft, ob b mit einem gültigen Header beginnt, und liefert dessen Länge.
func headerAt(b []byte) (int, bool) {
	if len(b) < baHeaderLen || !bytes.Equal(b[:4], baMagic) {
		return 0, false
	}
	hl := int(binary.NativeEndian.Uint16(b[6:]))
	if hl < baHeaderLen || hl > maxHeaderLen || len(b) < hl {
		return 0, false
	}
	h := bytes.Clone(b[:hl])
	want := binary.NativeEndian.Uint32(h[16:])
	clear(h[16:20])
	return hl, crc32.ChecksumIEEE(h) == want
}

var errTruncated = errors.New("abgeschnittener Record")

// next liefert den nächsten Record. errTruncated heißt: Teil-Record verworfen,
// wie Flush+Stop behandeln und weiterlesen.
func (rr *recordReader) next() (*Record, error) {
	var hl int
	for {
		b, err := rr.r.Peek(baHeaderLen)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(b[:4], baMagic) {
			if n := int(binary.NativeEndian.Uint16(b[6:])); n > baHeaderLen && n <= maxHeaderLen {
				if b, err = rr.r.Peek(n); err != nil {
					return nil, err
				}
			}
			var ok bool
			if hl, ok = headerAt(b); ok {
				break
			}
		}
		rr.r.Discard(1)
	}
	h := make([]byte, hl)
	if _, err := io.ReadFull(rr.r, h); err != nil {
		return nil, err
	}
	plen := binary.NativeEndian.Uint32(h[8:])
	if plen > maxPayload {
		return nil, errTruncated
	}
	f := binary.NativeEndian.Uint32(h[24:])
	rec := &Record{
		Flags:    binary.NativeEndian.Uint16(h[20:]),
		PlayTime: int64(binary.NativeEndian.Uint64(h[32:])),
		Format:   int(f & 0x3f),
		Rate:     int(f>>6&0x7ffff) * 2,
		Channels: int(f >> 25 & 0x7f),
	}
	// Stückweise lesen: Steckt im Payload ein neuer Header, wurde der Record abgeschnitten.
	rec.Payload = make([]byte, 0, plen)
	for uint32(len(rec.Payload)) < plen {
		b, err := rr.r.Peek(1)
		if err != nil {
			return nil, err
		}
		n := min(rr.r.Buffered(), int(plen)-len(rec.Payload))
		b, _ = rr.r.Peek(n)
		if i := bytes.Index(b, baMagic); i >= 0 {
			if hb, err := rr.r.Peek(i + baHeaderLen); err == nil {
				if _, ok := headerAt(hb[i:]); ok {
					rr.r.Discard(i)
					return nil, errTruncated
				}
			}
			b, _ = rr.r.Peek(i + 1) // Zufallstreffer: nur bis dahin übernehmen
		} else if n > 3 && len(rec.Payload)+n < int(plen) {
			b = b[:n-3] // Magic könnte über die Puffergrenze gehen
		}
		rec.Payload = append(rec.Payload, b...)
		rr.r.Discard(len(b))
	}
	return rec, nil
}

// mono dekodiert den Payload zu Mono-Samples in [-1, 1].
func (r *Record) mono() ([]float64, bool) {
	size := map[int]int{3: 2, 5: 4, 7: 3, 9: 4}[r.Format] // S16_LE, S24_LE, S24_3LE, S32_LE
	if size == 0 || r.Channels == 0 || r.Rate < 8000 {
		return nil, false
	}
	step := size * r.Channels
	out := make([]float64, len(r.Payload)/step)
	for i := range out {
		var sum float64
		for c := 0; c < r.Channels; c++ {
			p := r.Payload[i*step+c*size:]
			switch r.Format {
			case 3:
				sum += float64(int16(binary.LittleEndian.Uint16(p))) / (1 << 15)
			case 5:
				sum += float64(int32(binary.LittleEndian.Uint32(p)<<8)) / (1 << 31)
			case 7:
				sum += float64(int32(uint32(p[0])<<8|uint32(p[1])<<16|uint32(p[2])<<24)) / (1 << 31)
			case 9:
				sum += float64(int32(binary.LittleEndian.Uint32(p))) / (1 << 31)
			}
		}
		out[i] = sum / float64(r.Channels)
	}
	return out, true
}
