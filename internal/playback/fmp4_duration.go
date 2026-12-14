package playback

import (
	"encoding/binary"
	"io"
	"math"
)

// A progressive remux muxes a fragmented MP4 (frag_keyframe+delay_moov) whose
// moov FFmpeg writes before it knows how long the output will be: mvhd, tkhd
// and mdhd say 0 and mvex has no mehd. Browsers and ExoPlayer read that as an
// unknown length and play to the end of the stream, but Samsung's Tizen player
// takes it literally and reports the title complete about a second in, which
// the TV app treats as the end of the title. fmp4DurationReader writes the
// expected duration into that moov as it streams past.
//
// Every fragment's tfhd carries an absolute base_data_offset, so the moov
// must keep its exact size: the patch rewrites fields in place, and makes room
// for a mehd only by shrinking the box that follows mvex into a free box.

// fmp4MoovPatchLimit caps how much output is held back looking for the moov.
// FFmpeg's moov for a remux is a few KiB; anything past this passes through.
const fmp4MoovPatchLimit = 1 << 20

// mehdV1Size is a version 1 mehd: header, version/flags, 64-bit duration.
const mehdV1Size = 20

// RemuxOutputDurationSeconds estimates how long a progressive remux of a
// source runtimeSeconds long runs when started at seekSeconds. A seeked copy
// starts on the keyframe at or before the seek point: streamOrigin names it
// when the plan knows it; otherwise the estimate allows for a 10 s GOP. Too
// long is harmless (the stream ends at its real end); too short could make a
// player stop early. Zero means unknown.
func RemuxOutputDurationSeconds(runtimeSeconds, seekSeconds float64, streamOrigin *float64) float64 {
	if runtimeSeconds <= 0 || math.IsNaN(runtimeSeconds) || math.IsInf(runtimeSeconds, 0) {
		return 0
	}
	if seekSeconds <= 0 || math.IsNaN(seekSeconds) {
		return runtimeSeconds
	}
	start := math.Max(0, seekSeconds-10)
	if streamOrigin != nil && *streamOrigin >= 0 && *streamOrigin <= seekSeconds {
		start = *streamOrigin
	}
	if start >= runtimeSeconds {
		return 0
	}
	return runtimeSeconds - start
}

// fmp4DurationReader holds back the start of src until its moov is complete,
// patches the moov's durations, then passes everything through unchanged.
// Output it cannot parse passes through untouched.
type fmp4DurationReader struct {
	src     io.Reader
	seconds float64
	scanned bool
	pending []byte
	err     error
}

func newFMP4DurationReader(src io.Reader, seconds float64) io.Reader {
	if seconds <= 0 {
		return src
	}
	return &fmp4DurationReader{src: src, seconds: seconds}
}

func (d *fmp4DurationReader) Read(p []byte) (int, error) {
	if !d.scanned {
		d.scanned = true
		d.fill()
	}
	if len(d.pending) > 0 {
		n := copy(p, d.pending)
		d.pending = d.pending[n:]
		return n, nil
	}
	if d.err != nil {
		return 0, d.err
	}
	return d.src.Read(p)
}

func (d *fmp4DurationReader) fill() {
	chunk := make([]byte, 32<<10)
	for idle := 0; idle < 100; {
		start, end, state := locateTopLevelMoov(d.pending)
		switch state {
		case moovFound:
			patchMoovDuration(d.pending[start:end], d.seconds)
			return
		case moovAbsent:
			return
		}
		if d.err != nil || len(d.pending) >= fmp4MoovPatchLimit {
			return
		}
		n, err := d.src.Read(chunk)
		if n == 0 && err == nil {
			idle++ // a reader stuck returning (0, nil): stop waiting and pass through
		}
		d.pending = append(d.pending, chunk[:n]...)
		if err != nil {
			d.err = err
		}
	}
}

type moovScanState int

const (
	moovNeedMore moovScanState = iota
	moovFound
	moovAbsent
)

// locateTopLevelMoov finds a complete top-level moov at the start of b.
// moovAbsent means it cannot come: media data or a malformed box came first.
func locateTopLevelMoov(b []byte) (int, int, moovScanState) {
	off := 0
	for {
		if len(b)-off < 8 {
			return 0, 0, moovNeedMore
		}
		size := uint64(binary.BigEndian.Uint32(b[off:]))
		typ := string(b[off+4 : off+8])
		hdr := uint64(8)
		if size == 1 {
			if len(b)-off < 16 {
				return 0, 0, moovNeedMore
			}
			size = binary.BigEndian.Uint64(b[off+8:])
			hdr = 16
		}
		if size < hdr || size > fmp4MoovPatchLimit {
			return 0, 0, moovAbsent
		}
		switch typ {
		case "moof", "mdat", "sidx":
			return 0, 0, moovAbsent
		}
		end := off + int(size)
		if end > len(b) {
			return 0, 0, moovNeedMore
		}
		if typ == "moov" {
			return off, end, moovFound
		}
		off = end
	}
}

type mp4Box struct {
	typ        string
	start, end int // the whole box
	body       int // first byte after the header
}

// mp4Children parses the boxes that exactly fill b[from:to].
func mp4Children(b []byte, from, to int) ([]mp4Box, bool) {
	var boxes []mp4Box
	for off := from; off < to; {
		if to-off < 8 {
			return nil, false
		}
		size := int64(binary.BigEndian.Uint32(b[off:]))
		hdr := int64(8)
		if size == 1 {
			if to-off < 16 {
				return nil, false
			}
			size = int64(binary.BigEndian.Uint64(b[off+8:])) //nolint:gosec // bounded below
			hdr = 16
		}
		if size < hdr || size > int64(to-off) {
			return nil, false
		}
		boxes = append(boxes, mp4Box{typ: string(b[off+4 : off+8]), start: off, end: off + int(size), body: off + int(hdr)})
		off += int(size)
	}
	return boxes, true
}

func findBox(boxes []mp4Box, typ string) (mp4Box, bool) {
	for _, b := range boxes {
		if b.typ == typ {
			return b, true
		}
	}
	return mp4Box{}, false
}

// patchMoovDuration writes seconds into moov (the whole box) in place,
// keeping its size. It reports whether the movie duration was written.
func patchMoovDuration(moov []byte, seconds float64) bool {
	children, ok := mp4Children(moov, 8, len(moov))
	if !ok || len(moov) < 8 || binary.BigEndian.Uint32(moov) == 1 {
		return false
	}
	mvhd, ok := findBox(children, "mvhd")
	if !ok {
		return false
	}
	movieScale, ok := setHeaderDuration(moov, mvhd, seconds, 0)
	if !ok {
		return false
	}
	for _, trak := range children {
		if trak.typ != "trak" {
			continue
		}
		parts, ok := mp4Children(moov, trak.body, trak.end)
		if !ok {
			continue
		}
		if tkhd, ok := findBox(parts, "tkhd"); ok {
			_, _ = setHeaderDuration(moov, tkhd, seconds, movieScale)
		}
		if mdia, ok := findBox(parts, "mdia"); ok {
			if media, ok := mp4Children(moov, mdia.body, mdia.end); ok {
				if mdhd, ok := findBox(media, "mdhd"); ok {
					_, _ = setHeaderDuration(moov, mdhd, seconds, 0)
				}
			}
		}
	}
	setFragmentDuration(moov, children, scaledDuration(seconds, movieScale))
	return true
}

// setHeaderDuration sets the duration field of an mvhd, mdhd (timescale 0:
// the box's own) or tkhd (the movie's timescale). It returns the timescale used.
func setHeaderDuration(b []byte, box mp4Box, seconds float64, timescale uint32) (uint32, bool) {
	if box.end-box.body < 4 {
		return 0, false
	}
	if b[box.body] > 1 {
		return 0, false
	}
	v1 := b[box.body] == 1
	var scaleAt, durAt int
	switch {
	case box.typ == "tkhd" && v1:
		durAt = box.body + 28
	case box.typ == "tkhd":
		durAt = box.body + 20
	case v1:
		scaleAt, durAt = box.body+20, box.body+24
	default:
		scaleAt, durAt = box.body+12, box.body+16
	}
	width := 4
	if v1 {
		width = 8
	}
	if durAt+width > box.end {
		return 0, false
	}
	if scaleAt != 0 {
		timescale = binary.BigEndian.Uint32(b[scaleAt:])
	}
	if timescale == 0 {
		return 0, false
	}
	d := scaledDuration(seconds, timescale)
	if v1 {
		binary.BigEndian.PutUint64(b[durAt:], d)
	} else if d <= math.MaxUint32 {
		binary.BigEndian.PutUint32(b[durAt:], uint32(d))
	}
	return timescale, true
}

func scaledDuration(seconds float64, timescale uint32) uint64 {
	d := math.Ceil(seconds * float64(timescale))
	if d >= math.MaxUint64 {
		return math.MaxUint64
	}
	return uint64(d)
}

// setFragmentDuration gives mvex the mehd that announces the whole stream's
// duration. FFmpeg writes none, so room is taken from the box right after
// mvex (FFmpeg's udta encoder tag, or padding), which becomes a free box.
func setFragmentDuration(moov []byte, children []mp4Box, duration uint64) {
	for i, mvex := range children {
		if mvex.typ != "mvex" || mvex.body != mvex.start+8 {
			continue
		}
		inner, ok := mp4Children(moov, mvex.body, mvex.end)
		if !ok {
			return
		}
		if mehd, ok := findBox(inner, "mehd"); ok {
			at := mehd.body + 4
			if moov[mehd.body] == 1 && at+8 <= mehd.end {
				binary.BigEndian.PutUint64(moov[at:], duration)
			} else if at+4 <= mehd.end && duration <= math.MaxUint32 {
				binary.BigEndian.PutUint32(moov[at:], uint32(duration))
			}
			return
		}
		if i+1 >= len(children) {
			return
		}
		next := children[i+1]
		switch next.typ {
		case "udta", "free", "skip":
		default:
			return
		}
		spare := (next.end - next.start) - mehdV1Size
		if spare != 0 && spare < 8 {
			return
		}
		trex := append([]byte(nil), moov[mvex.body:mvex.end]...)
		out := moov[mvex.start:next.end]
		binary.BigEndian.PutUint32(out, uint32(mvex.end-mvex.start+mehdV1Size)) //nolint:gosec // bounded by the 1 MiB moov limit
		copy(out[4:], "mvex")
		mehd := out[8 : 8+mehdV1Size]
		binary.BigEndian.PutUint32(mehd, mehdV1Size)
		copy(mehd[4:], "mehd")
		binary.BigEndian.PutUint32(mehd[8:], 1<<24) // version 1, no flags
		binary.BigEndian.PutUint64(mehd[12:], duration)
		copy(out[8+mehdV1Size:], trex)
		if spare > 0 {
			free := out[8+mehdV1Size+len(trex):]
			binary.BigEndian.PutUint32(free, uint32(spare)) //nolint:gosec // bounded by the 1 MiB moov limit
			copy(free[4:], "free")
			clear(free[8:])
		}
		return
	}
}
