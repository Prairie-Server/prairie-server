package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Wyoming is Home Assistant's voice protocol: one JSON header line per event,
// then an optional JSON data block and an optional binary payload, over TCP.
// Its transcripts carry no times, so Prairie asks for them with an extra
// "timestamps" field that other servers ignore; a server that ignores it fails
// with ErrTimedSegmentsUnsupported.

const (
	wyomingScheme = "tcp://"
	// wyomingWindowSeconds is the longest audio sent in one connection. Whisper
	// hears 30 seconds at a time and servers refuse or cut longer audio.
	wyomingWindowSeconds = 29
	// wyomingQuietSearchSeconds is how much of a window's end is searched for a
	// quiet spot to cut at, so a cut rarely lands inside a word.
	wyomingQuietSearchSeconds = 8
	wyomingListTimeout        = 15 * time.Second

	maxWyomingHeaderBytes = 1 << 20
	maxWyomingDataBytes   = 16 << 20
	// maxWyomingEvents bounds the replies read while waiting for one.
	maxWyomingEvents = 100_000
)

func isWyomingURL(baseURL string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(baseURL)), wyomingScheme)
}

type wyomingEvent struct {
	Type          string          `json:"type"`
	Data          json.RawMessage `json:"data,omitempty"`
	DataLength    int64           `json:"data_length,omitempty"`
	PayloadLength int64           `json:"payload_length,omitempty"`
}

// wyomingConn is one connection. Its failures are *url.Error values, so they
// classify like an HTTP provider's.
type wyomingConn struct {
	ctxErr  func() error // why the context ended, nil while it is live
	address string
	conn    net.Conn
	r       *bufio.Reader
	stop    func() bool
}

func dialWyoming(ctx context.Context, baseURL string) (*wyomingConn, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Port() == "" || parsed.Hostname() == "" {
		return nil, &permanentError{errors.New("a Wyoming address must look like tcp://host:port")}
	}
	w := &wyomingConn{ctxErr: ctx.Err, address: wyomingScheme + parsed.Host}
	dialer := net.Dialer{Timeout: 15 * time.Second}
	w.conn, err = dialer.DialContext(ctx, "tcp", parsed.Host)
	if err != nil {
		return nil, w.fail("Dial", err)
	}
	w.r = bufio.NewReaderSize(w.conn, 64<<10)
	w.stop = context.AfterFunc(ctx, func() { _ = w.conn.Close() })
	return w, nil
}

func (w *wyomingConn) close() {
	w.stop()
	_ = w.conn.Close()
}

// fail wraps a transport error. A canceled context closes the connection, so
// its cause replaces the "closed connection" error that produces.
func (w *wyomingConn) fail(op string, err error) error {
	if ctxErr := w.ctxErr(); ctxErr != nil {
		err = ctxErr
	}
	return &url.Error{Op: op, URL: w.address, Err: err}
}

func (w *wyomingConn) send(out io.Writer, eventType string, data any, payload []byte) error {
	event := wyomingEvent{Type: eventType, PayloadLength: int64(len(payload))}
	var encoded []byte
	if data != nil {
		var err error
		if encoded, err = json.Marshal(data); err != nil {
			return err
		}
		event.DataLength = int64(len(encoded))
	}
	header, err := json.Marshal(event)
	if err != nil {
		return err
	}
	for _, part := range [][]byte{header, {'\n'}, encoded, payload} {
		if _, err := out.Write(part); err != nil {
			return w.fail("Write", err)
		}
	}
	return nil
}

// read returns the next event with its data. Binary payloads are discarded:
// nothing Prairie asks for sends one.
func (w *wyomingConn) read() (wyomingEvent, error) {
	var event wyomingEvent
	var line []byte
	for {
		part, err := w.r.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > maxWyomingHeaderBytes {
			return event, fmt.Errorf("%w: a Wyoming event header is too long", ErrUnusableResponse)
		}
		if err == nil {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return event, w.fail("Read", err)
		}
	}
	if err := json.Unmarshal(line, &event); err != nil || event.Type == "" {
		return event, &permanentError{fmt.Errorf("%w: the server does not speak the Wyoming protocol", ErrUnusableResponse)}
	}
	if event.DataLength < 0 || event.DataLength > maxWyomingDataBytes || event.PayloadLength < 0 {
		return event, fmt.Errorf("%w: a Wyoming event has a bad length", ErrUnusableResponse)
	}
	if event.DataLength > 0 {
		event.Data = make([]byte, event.DataLength)
		if _, err := io.ReadFull(w.r, event.Data); err != nil {
			return event, w.fail("Read", err)
		}
	}
	if event.PayloadLength > 0 {
		if _, err := io.CopyN(io.Discard, w.r, event.PayloadLength); err != nil {
			return event, w.fail("Read", err)
		}
	}
	return event, nil
}

// await reads until an event of the wanted type and decodes its data. Unknown
// events are skipped, as the protocol asks; an error event is a failure even
// though servers follow it with an empty transcript.
func (w *wyomingConn) await(eventType string, into any) error {
	for range maxWyomingEvents {
		event, err := w.read()
		if err != nil {
			return err
		}
		switch event.Type {
		case "error":
			var failure struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(event.Data, &failure)
			return &HTTPError{
				StatusCode: http.StatusBadGateway,
				InResponse: true,
				message:    "Wyoming server reported an error: " + Truncate(failure.Text, 300),
			}
		case eventType:
			if err := json.Unmarshal(event.Data, into); err != nil {
				return fmt.Errorf("%w: decode Wyoming %s: %w", ErrUnusableResponse, eventType, err)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: the Wyoming server never sent a %s", ErrUnusableResponse, eventType)
}

type wyomingTranscript struct {
	Text     string `json:"text"`
	Language string `json:"language"`
	// Segments is absent when the server ignored the request for times.
	Segments *[]struct {
		Start *float64 `json:"start"`
		End   *float64 `json:"end"`
		Text  string   `json:"text"`
	} `json:"segments"`
}

// transcribeWyoming transcribes a WAV file in windows of at most
// wyomingWindowSeconds, one connection each.
func (c *Client) transcribeWyoming(ctx context.Context, cfg Config, m meter, hint string, wav []byte) (*Transcription, error) {
	audio, err := parsePCM16WAV(wav)
	if err != nil {
		return nil, fmt.Errorf("prepare audio for the Wyoming server: %w", err)
	}
	result := &Transcription{Language: hint}
	languageHeard := false
	for offset := 0; offset < len(audio.data); {
		window := audio.nextWindow(offset)
		start, length := audio.seconds(offset), audio.seconds(len(window))
		offset += len(window)

		reply, err := c.transcribeWyomingWindow(ctx, cfg, hint, audio, window)
		if err != nil {
			return nil, err
		}
		c.record(ctx, m, apiUsage{}, length, nil)
		for _, segment := range reply.Segments {
			if segment.Start >= length {
				continue
			}
			segment.Start += start
			segment.End = start + min(segment.End, length)
			result.Segments = append(result.Segments, segment)
		}
		// A silent window's language is a guess; the first one with speech wins.
		if !languageHeard && len(reply.Segments) > 0 && reply.Language != "" {
			result.Language, languageHeard = reply.Language, true
		}
	}
	return result, nil
}

// transcribeWyomingWindow sends one window, retrying like doReaderWithRetry.
func (c *Client) transcribeWyomingWindow(ctx context.Context, cfg Config, hint string, audio pcmAudio, window []byte) (*Transcription, error) {
	const maxAttempts = 6
	var lastErr error
	for attempt := range maxAttempts {
		if err := attemptGateFrom(ctx)(ctx); err != nil {
			return nil, err
		}
		result, err := exchangeWyoming(ctx, cfg, hint, audio, window)
		if err == nil {
			return result, nil
		}
		if permanent, ok := errors.AsType[*permanentError](err); ok {
			return nil, permanent.err
		}
		lastErr = fmt.Errorf("transcription over Wyoming failed: %w", err)
		if attempt == maxAttempts-1 {
			break
		}
		if waitErr := sleepCtx(ctx, time.Duration(attempt+1)*time.Second); waitErr != nil {
			return nil, errors.Join(lastErr, waitErr)
		}
	}
	return nil, lastErr
}

func exchangeWyoming(ctx context.Context, cfg Config, hint string, audio pcmAudio, window []byte) (*Transcription, error) {
	w, err := dialWyoming(ctx, cfg.ASRBaseURL)
	if err != nil {
		return nil, err
	}
	defer w.close()

	request := map[string]any{"name": cfg.ASRModel, "timestamps": true}
	if hint != "" {
		request["language"] = hint
	}
	format := map[string]any{"rate": audio.rate, "width": 2, "channels": audio.channels}
	out := bufio.NewWriterSize(w.conn, 64<<10)
	if err := w.send(out, "transcribe", request, nil); err != nil {
		return nil, err
	}
	if err := w.send(out, "audio-start", format, nil); err != nil {
		return nil, err
	}
	second := audio.rate * audio.frameBytes()
	for rest := window; len(rest) > 0; {
		chunk := rest[:min(second, len(rest))]
		rest = rest[len(chunk):]
		if err := w.send(out, "audio-chunk", format, chunk); err != nil {
			return nil, err
		}
	}
	if err := w.send(out, "audio-stop", nil, nil); err != nil {
		return nil, err
	}
	if err := out.Flush(); err != nil {
		return nil, w.fail("Write", err)
	}

	var reply wyomingTranscript
	if err := w.await("transcript", &reply); err != nil {
		return nil, err
	}
	return reply.transcription(cfg.ASRModel)
}

func (t wyomingTranscript) transcription(model string) (*Transcription, error) {
	noTimes := func() error {
		return &permanentError{fmt.Errorf("the Wyoming server returned text without timed segments (model %q): %w: %w",
			model, ErrTimedSegmentsUnsupported, ErrUnusableResponse)}
	}
	if t.Segments == nil {
		return nil, noTimes()
	}
	result := &Transcription{}
	if !strings.EqualFold(t.Language, "auto") {
		result.Language = t.Language
	}
	for _, segment := range *t.Segments {
		text := strings.TrimSpace(segment.Text)
		if text == "" {
			continue
		}
		if segment.Start == nil || segment.End == nil || *segment.Start < 0 || *segment.End <= *segment.Start {
			return nil, &permanentError{fmt.Errorf("%w: the Wyoming server returned a segment with bad times", ErrUnusableResponse)}
		}
		result.Segments = append(result.Segments, TranscriptionSegment{Start: *segment.Start, End: *segment.End, Text: text})
	}
	if len(result.Segments) == 0 && strings.TrimSpace(t.Text) != "" {
		return nil, noTimes()
	}
	return result, nil
}

// listWyomingModels asks the server to describe itself.
func listWyomingModels(ctx context.Context, baseURL string) ([]ListedModel, error) {
	ctx, cancel := context.WithTimeout(ctx, wyomingListTimeout)
	defer cancel()
	w, err := dialWyoming(ctx, baseURL)
	if err != nil {
		return nil, unwrapPermanent(err)
	}
	defer w.close()
	if err := w.send(w.conn, "describe", nil, nil); err != nil {
		return nil, err
	}
	var info struct {
		ASR []struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		} `json:"asr"`
	}
	if err := w.await("info", &info); err != nil {
		if errors.Is(err, ErrUnusableResponse) {
			return nil, ErrModelListingUnsupported
		}
		return nil, err
	}
	var models []ListedModel
	for _, program := range info.ASR {
		for _, model := range program.Models {
			models = append(models, ListedModel{ID: model.Name, Kind: ModelKindSpeech})
		}
	}
	return models, nil
}

func unwrapPermanent(err error) error {
	if permanent, ok := errors.AsType[*permanentError](err); ok {
		return permanent.err
	}
	return err
}

// pcmAudio is 16-bit little-endian PCM.
type pcmAudio struct {
	rate     int
	channels int
	data     []byte
}

func (a pcmAudio) frameBytes() int { return a.channels * 2 }

func (a pcmAudio) seconds(byteCount int) float64 {
	return float64(byteCount/a.frameBytes()) / float64(a.rate)
}

// parsePCM16WAV reads a WAV file. A data size past the end of the file is
// accepted, because ffmpeg writes a placeholder when it cannot seek back.
func parsePCM16WAV(wav []byte) (pcmAudio, error) {
	var audio pcmAudio
	if len(wav) < 12 || !bytes.Equal(wav[:4], []byte("RIFF")) || !bytes.Equal(wav[8:12], []byte("WAVE")) {
		return audio, errors.New("not a WAV file")
	}
	for rest := wav[12:]; len(rest) >= 8; {
		id, size := string(rest[:4]), int64(binary.LittleEndian.Uint32(rest[4:8]))
		rest = rest[8:]
		body := rest[:min(size, int64(len(rest)))]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return audio, errors.New("the WAV format is incomplete")
			}
			if binary.LittleEndian.Uint16(body) != 1 || binary.LittleEndian.Uint16(body[14:]) != 16 {
				return audio, errors.New("the WAV file is not 16-bit PCM")
			}
			audio.channels = int(binary.LittleEndian.Uint16(body[2:]))
			audio.rate = int(binary.LittleEndian.Uint32(body[4:]))
		case "data":
			if audio.channels == 0 || audio.rate == 0 {
				return audio, errors.New("the WAV file has no usable format")
			}
			audio.data = body[:len(body)-len(body)%audio.frameBytes()]
			if len(audio.data) == 0 {
				return audio, errors.New("the WAV file has no audio")
			}
			return audio, nil
		}
		// Chunks are padded to an even length.
		rest = rest[min(size+size%2, int64(len(rest))):]
	}
	return audio, errors.New("the WAV file has no audio")
}

// nextWindow returns the audio to send from offset: everything left when it
// fits, otherwise up to the quietest moment near the longest window's end.
func (a pcmAudio) nextWindow(offset int) []byte {
	rest := a.data[offset:]
	second := a.rate * a.frameBytes()
	if len(rest) <= wyomingWindowSeconds*second {
		return rest
	}
	step := max(a.rate/10, 1) * a.frameBytes() // a tenth of a second
	end := wyomingWindowSeconds * second
	cut, quietest := end, math.Inf(1)
	for at := end - wyomingQuietSearchSeconds*second; at+step <= end; at += step {
		var energy float64
		for i := at; i < at+step; i += 2 {
			sample := float64(int16(binary.LittleEndian.Uint16(rest[i:]))) //nolint:gosec // G115: PCM samples are signed 16-bit; this only reinterprets the bits
			energy += sample * sample
		}
		// Ties go to the later spot, which keeps windows long.
		if energy <= quietest {
			quietest = energy
			cut = at + step/a.frameBytes()/2*a.frameBytes()
		}
	}
	return rest[:cut]
}
