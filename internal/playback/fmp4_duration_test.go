package playback

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func testBox(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	out := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(out, uint32(8+len(body))) //nolint:gosec // test fixture
	copy(out[4:], typ)
	return append(out, body...)
}

// testMvhd and testMdhd are version 0: version/flags, creation, modification,
// timescale, duration, then padding standing in for the remaining fields.
func testMvhd(scale uint32) []byte {
	return testBox("mvhd", u32(0), u32(0), u32(0), u32(scale), u32(0), make([]byte, 80))
}

func testMdhd(scale uint32) []byte {
	return testBox("mdhd", u32(0), u32(0), u32(0), u32(scale), u32(0), make([]byte, 4))
}

// testTkhd is version 0: version/flags, creation, modification, track ID,
// reserved, duration, then the rest.
func testTkhd() []byte {
	return testBox("tkhd", u32(0), u32(0), u32(0), u32(1), u32(0), u32(0), make([]byte, 60))
}

func testTrak(scale uint32) []byte {
	return testBox("trak", testTkhd(), testBox("mdia", testMdhd(scale), testBox("hdlr", make([]byte, 25))))
}

func testTrex(id uint32) []byte {
	return testBox("trex", u32(0), u32(id), u32(1), u32(0), u32(0), u32(0))
}

// testFragmentedMP4 mirrors what FFmpeg writes for a progressive remux:
// ftyp, a moov with zero durations and no mehd followed by an encoder udta,
// then fragments.
func testFragmentedMP4(afterMvex []byte) (stream, moov []byte) {
	parts := [][]byte{testMvhd(1000), testTrak(16000), testTrak(48000), testBox("mvex", testTrex(1), testTrex(2))}
	if afterMvex != nil {
		parts = append(parts, afterMvex)
	}
	moov = testBox("moov", parts...)
	ftyp := testBox("ftyp", []byte("isom\x00\x00\x02\x00isomiso6"))
	frag := bytes.Join([][]byte{testBox("moof", testBox("mfhd", u32(0), u32(1))), testBox("mdat", bytes.Repeat([]byte{0xAB}, 4096))}, nil)
	return bytes.Join([][]byte{ftyp, moov, frag, frag}, nil), moov
}

func readAllFrom(t *testing.T, r io.Reader) []byte {
	t.Helper()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return out
}

func headerDuration(t *testing.T, b []byte, box mp4Box) uint64 {
	t.Helper()
	if box.typ == "tkhd" {
		return uint64(binary.BigEndian.Uint32(b[box.body+20:]))
	}
	return uint64(binary.BigEndian.Uint32(b[box.body+16:]))
}

func TestFMP4DurationReaderPatchesMoovInPlace(t *testing.T) {
	udta := testBox("udta", testBox("meta", make([]byte, 82)))
	src, moov := testFragmentedMP4(udta)
	out := readAllFrom(t, newFMP4DurationReader(iotest.OneByteReader(bytes.NewReader(src)), 1325.5))

	if len(out) != len(src) {
		t.Fatalf("output is %d bytes, want %d: fragment offsets would move", len(out), len(src))
	}
	start, end, state := locateTopLevelMoov(out)
	if state != moovFound || end-start != len(moov) {
		t.Fatalf("moov not found at its original size: state=%v size=%d want %d", state, end-start, len(moov))
	}
	if !bytes.Equal(out[end:], src[end:]) {
		t.Fatal("bytes after the moov changed")
	}
	got := out[start:end]
	children, ok := mp4Children(got, 8, len(got))
	if !ok {
		t.Fatal("patched moov does not parse")
	}
	mvhd, _ := findBox(children, "mvhd")
	if d := headerDuration(t, got, mvhd); d != 1325500 {
		t.Errorf("mvhd duration = %d, want 1325500", d)
	}
	scales := []uint64{16000, 48000}
	i := 0
	for _, trak := range children {
		if trak.typ != "trak" {
			continue
		}
		parts, _ := mp4Children(got, trak.body, trak.end)
		tkhd, _ := findBox(parts, "tkhd")
		if d := headerDuration(t, got, tkhd); d != 1325500 {
			t.Errorf("trak %d tkhd duration = %d, want 1325500", i, d)
		}
		mdia, _ := findBox(parts, "mdia")
		media, _ := mp4Children(got, mdia.body, mdia.end)
		mdhd, _ := findBox(media, "mdhd")
		if d, want := headerDuration(t, got, mdhd), 1325500*scales[i]/1000; d != want {
			t.Errorf("trak %d mdhd duration = %d, want %d", i, d, want)
		}
		i++
	}
	mvex, ok := findBox(children, "mvex")
	if !ok {
		t.Fatal("mvex missing")
	}
	inner, ok := mp4Children(got, mvex.body, mvex.end)
	if !ok || len(inner) != 3 || inner[0].typ != "mehd" || inner[1].typ != "trex" || inner[2].typ != "trex" {
		t.Fatalf("mvex children = %+v, want mehd then two trex", inner)
	}
	if got[inner[0].body] != 1 || binary.BigEndian.Uint64(got[inner[0].body+4:]) != 1325500 {
		t.Errorf("mehd = % x, want version 1 duration 1325500", got[inner[0].start:inner[0].end])
	}
	if last := children[len(children)-1]; last.typ != "free" || last.end-last.start != len(udta)-mehdV1Size {
		t.Errorf("last moov child = %s of %d bytes, want free of %d", last.typ, last.end-last.start, len(udta)-mehdV1Size)
	}
}

func TestFMP4DurationReaderUsesWholeSiblingForMehd(t *testing.T) {
	src, _ := testFragmentedMP4(testBox("free", make([]byte, 12)))
	out := readAllFrom(t, newFMP4DurationReader(bytes.NewReader(src), 60))
	start, end, _ := locateTopLevelMoov(out)
	children, ok := mp4Children(out, start+8, end)
	if !ok || children[len(children)-1].typ != "mvex" {
		t.Fatalf("want mvex to absorb the 20-byte free box, got %+v", children)
	}
	inner, _ := mp4Children(out, children[len(children)-1].body, children[len(children)-1].end)
	if inner[0].typ != "mehd" {
		t.Fatalf("mvex first child = %s, want mehd", inner[0].typ)
	}
}

func TestFMP4DurationReaderUpdatesExistingMehd(t *testing.T) {
	mehd := testBox("mehd", u32(0), u32(0))
	moov := testBox("moov", testMvhd(1000), testTrak(90000), testBox("mvex", mehd, testTrex(1)))
	src := append(testBox("ftyp", []byte("isom")), moov...)
	out := readAllFrom(t, newFMP4DurationReader(bytes.NewReader(src), 2.5))
	start, end, _ := locateTopLevelMoov(out)
	children, _ := mp4Children(out, start+8, end)
	mvex, _ := findBox(children, "mvex")
	inner, _ := mp4Children(out, mvex.body, mvex.end)
	if d := binary.BigEndian.Uint32(out[inner[0].body+4:]); d != 2500 {
		t.Errorf("mehd duration = %d, want 2500", d)
	}
}

func TestFMP4DurationReaderSkipsMehdWithoutRoom(t *testing.T) {
	src, _ := testFragmentedMP4(nil)
	out := readAllFrom(t, newFMP4DurationReader(bytes.NewReader(src), 10))
	if len(out) != len(src) {
		t.Fatalf("size changed: %d -> %d", len(src), len(out))
	}
	start, end, _ := locateTopLevelMoov(out)
	children, _ := mp4Children(out, start+8, end)
	mvhd, _ := findBox(children, "mvhd")
	if d := headerDuration(t, out, mvhd); d != 10000 {
		t.Errorf("mvhd duration = %d, want 10000 even without room for mehd", d)
	}
	mvex, _ := findBox(children, "mvex")
	inner, _ := mp4Children(out, mvex.body, mvex.end)
	if inner[0].typ != "trex" {
		t.Errorf("mvex gained %s without room for it", inner[0].typ)
	}
}

func TestFMP4DurationReaderPassesThroughWhatItCannotPatch(t *testing.T) {
	full, _ := testFragmentedMP4(testBox("udta", make([]byte, 40)))
	cases := map[string][]byte{
		"moof before moov":      bytes.Join([][]byte{testBox("ftyp", []byte("isom")), testBox("moof", make([]byte, 8)), testBox("moov", testMvhd(1000))}, nil),
		"truncated before moov": full[:40],
		"zero-size box":         append(u32(0), []byte("ftypisom")...),
		"not mp4":               bytes.Repeat([]byte("transport stream "), 100),
		"oversized box":         append(u32(fmp4MoovPatchLimit+1), []byte("ftyp")...),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			out := readAllFrom(t, newFMP4DurationReader(bytes.NewReader(src), 100))
			if !bytes.Equal(out, src) {
				t.Fatal("output differs from input")
			}
		})
	}
}

func TestFMP4DurationReaderPassesThroughPastLimit(t *testing.T) {
	src := testBox("free", make([]byte, fmp4MoovPatchLimit-8))
	src = append(src, bytes.Repeat([]byte{1}, 4096)...)
	out := readAllFrom(t, newFMP4DurationReader(bytes.NewReader(src), 100))
	if !bytes.Equal(out, src) {
		t.Fatal("output differs from input")
	}
}

func TestFMP4DurationReaderKeepsReadErrorAfterData(t *testing.T) {
	src, _ := testFragmentedMP4(testBox("udta", make([]byte, 40)))
	boom := errors.New("ffmpeg exited")
	r := newFMP4DurationReader(io.MultiReader(bytes.NewReader(src[:100]), iotest.ErrReader(boom)), 5)
	out, err := io.ReadAll(r)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if !bytes.Equal(out, src[:100]) {
		t.Fatal("data before the error was not delivered unchanged")
	}
}

func TestNewFMP4DurationReaderWithoutDurationIsIdentity(t *testing.T) {
	src := bytes.NewReader(nil)
	if got := newFMP4DurationReader(src, 0); got != io.Reader(src) {
		t.Fatal("expected the source reader back when the duration is unknown")
	}
}

func TestRemuxOutputDurationSeconds(t *testing.T) {
	origin := 95.0
	late := 130.0
	cases := []struct {
		name    string
		runtime float64
		seek    float64
		origin  *float64
		want    float64
	}{
		{"unknown runtime", 0, 0, nil, 0},
		{"from the start", 1325.5, 0, nil, 1325.5},
		{"seek allows a GOP", 1325.5, 100, nil, 1235.5},
		{"seek near start", 600, 4, nil, 600},
		{"seek uses known origin", 1325.5, 100, &origin, 1230.5},
		{"origin after seek ignored", 1325.5, 100, &late, 1235.5},
		{"seek past end", 50, 100, nil, 0},
	}
	for _, tc := range cases {
		if got := RemuxOutputDurationSeconds(tc.runtime, tc.seek, tc.origin); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSetHeaderDurationVersion1AndUnknownVersion(t *testing.T) {
	// mvhd v1: version/flags, creation(8), modification(8), timescale, duration(8).
	mvhd := testBox("mvhd", u32(1<<24), u64(0), u64(0), u32(1000), u64(0), make([]byte, 80))
	box := mp4Box{typ: "mvhd", start: 0, end: len(mvhd), body: 8}
	if scale, ok := setHeaderDuration(mvhd, box, 12.5, 0); !ok || scale != 1000 {
		t.Fatalf("mvhd v1: scale=%d ok=%v", scale, ok)
	}
	if got := binary.BigEndian.Uint64(mvhd[8+24:]); got != 12500 {
		t.Fatalf("mvhd v1 duration = %d, want 12500", got)
	}

	// tkhd v1: version/flags, creation(8), modification(8), track ID, reserved, duration(8).
	tkhd := testBox("tkhd", u32(1<<24), u64(0), u64(0), u32(1), u32(0), u64(0), make([]byte, 60))
	box = mp4Box{typ: "tkhd", start: 0, end: len(tkhd), body: 8}
	if _, ok := setHeaderDuration(tkhd, box, 12.5, 1000); !ok {
		t.Fatal("tkhd v1 not patched")
	}
	if got := binary.BigEndian.Uint64(tkhd[8+28:]); got != 12500 {
		t.Fatalf("tkhd v1 duration = %d, want 12500", got)
	}

	unknown := testBox("mvhd", u32(2<<24), make([]byte, 120))
	before := append([]byte(nil), unknown...)
	if _, ok := setHeaderDuration(unknown, mp4Box{typ: "mvhd", start: 0, end: len(unknown), body: 8}, 12.5, 0); ok {
		t.Fatal("version 2 header was patched")
	}
	if string(unknown) != string(before) {
		t.Fatal("version 2 header was modified")
	}
}
