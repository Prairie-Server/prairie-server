package llm

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// wyomingRequest is what the fake server heard on one connection.
type wyomingRequest struct {
	transcribe map[string]any
	audioBytes int
}

// fakeWyoming answers every connection's audio, or describe, with reply.
func fakeWyoming(t *testing.T, reply func(connection int) string) (string, func() []wyomingRequest) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var requests []wyomingRequest
	var done sync.WaitGroup
	done.Go(func() {
		for connection := 0; ; connection++ {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			request, ok := hearWyoming(conn)
			if ok {
				mu.Lock()
				requests = append(requests, request)
				mu.Unlock()
				_, _ = io.WriteString(conn, reply(connection))
			}
			_ = conn.Close()
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		done.Wait()
	})
	return "tcp://" + listener.Addr().String(), func() []wyomingRequest {
		mu.Lock()
		defer mu.Unlock()
		return requests
	}
}

func hearWyoming(conn net.Conn) (wyomingRequest, bool) {
	var request wyomingRequest
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return request, false
		}
		var event wyomingEvent
		if json.Unmarshal(line, &event) != nil {
			return request, false
		}
		data := make([]byte, event.DataLength)
		if _, err := io.ReadFull(reader, data); err != nil {
			return request, false
		}
		if _, err := io.CopyN(io.Discard, reader, event.PayloadLength); err != nil {
			return request, false
		}
		switch event.Type {
		case "transcribe":
			_ = json.Unmarshal(data, &request.transcribe)
		case "audio-chunk":
			request.audioBytes += int(event.PayloadLength)
		case "audio-stop", "describe":
			return request, true
		}
	}
}

// wavOf is a 1 kHz mono WAV with one constant level per tenth of a second.
func wavOf(levels []int16) []byte {
	const rate = 1000
	var pcm []byte
	for _, level := range levels {
		for range rate / 10 {
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(level))
		}
	}
	wav := append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), 16, 0, 0, 0, 1, 0, 1, 0)
	wav = binary.LittleEndian.AppendUint32(wav, rate)
	wav = binary.LittleEndian.AppendUint32(wav, rate*2)
	wav = append(wav, 2, 0, 16, 0)
	wav = append(wav, "data\xff\xff\xff\xff"...) // ffmpeg's placeholder size
	return append(wav, pcm...)
}

func loud(tenths int) []int16 {
	levels := make([]int16, tenths)
	for i := range levels {
		levels[i] = 5000
	}
	return levels
}

func wyomingClient(address string) *Client {
	return NewClient(Config{ASRBaseURL: address, ASRModel: "small"})
}

func TestTranscribeWyomingSplitsAtQuietAndShiftsTimes(t *testing.T) {
	levels := loud(400) // 40 s
	levels[250] = 0     // quiet from 25.0 to 25.1 s
	address, requests := fakeWyoming(t, func(connection int) string {
		if connection == 0 {
			return `{"type":"transcript","data":{"text":"One","language":"fr","segments":[{"start":1,"end":2.5,"text":" One "}]}}` + "\n"
		}
		return `{"type":"unknown"}` + "\n" +
			`{"type":"transcript","data":{"text":"Two","language":"en","segments":[{"start":0.5,"end":99,"text":"Two"}]}}` + "\n"
	})
	result, err := wyomingClient(address).Transcribe(t.Context(), TranscribeRequest{Filename: "a.wav", Audio: wavOf(levels), Language: "fr-CA"})
	if err != nil {
		t.Fatal(err)
	}
	heard := requests()
	if len(heard) != 2 || heard[0].audioBytes != 25050*2 || heard[1].audioBytes != 14950*2 {
		t.Fatalf("requests = %+v, want a cut at 25.05 s", heard)
	}
	if got := heard[0].transcribe; got["timestamps"] != true || got["language"] != "fr" || got["name"] != "small" {
		t.Fatalf("transcribe = %v", got)
	}
	if result.Language != "fr" || len(result.Segments) != 2 {
		t.Fatalf("result = %+v", result)
	}
	if got := result.Segments[0]; got.Start != 1 || got.End != 2.5 || got.Text != "One" {
		t.Fatalf("first segment = %+v", got)
	}
	if got := result.Segments[1]; got.Start != 25.55 || got.End != 40 {
		t.Fatalf("second segment = %+v, want 25.55 to 40", got)
	}
}

func TestTranscribeWyomingSilenceIsNotAnError(t *testing.T) {
	address, _ := fakeWyoming(t, func(int) string {
		return `{"type":"transcript","data":{"text":"","language":"auto","segments":[]}}` + "\n"
	})
	result, err := wyomingClient(address).Transcribe(t.Context(), TranscribeRequest{Filename: "a.wav", Audio: wavOf(loud(10))})
	if err != nil || len(result.Segments) != 0 || result.Language != "" {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}

func TestTranscribeWyomingNeedsTimes(t *testing.T) {
	address, requests := fakeWyoming(t, func(int) string {
		return `{"type":"transcript","data":{"text":"Hello"}}` + "\n"
	})
	_, err := wyomingClient(address).Transcribe(t.Context(), TranscribeRequest{Filename: "a.wav", Audio: wavOf(loud(10))})
	if !errors.Is(err, ErrTimedSegmentsUnsupported) || len(requests()) != 1 {
		t.Fatalf("err = %v after %d requests", err, len(requests()))
	}
}

func TestTranscribeWyomingReportsServerErrors(t *testing.T) {
	address, _ := fakeWyoming(t, func(int) string {
		return `{"type":"error","data":{"text":"GPU is out of memory"}}` + "\n" +
			`{"type":"transcript","data":{"text":""}}` + "\n"
	})
	// The context ends during the first retry's wait.
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	_, err := wyomingClient(address).Transcribe(ctx, TranscribeRequest{Filename: "a.wav", Audio: wavOf(loud(10))})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || !strings.Contains(err.Error(), "GPU is out of memory") {
		t.Fatalf("err = %v", err)
	}
}

func TestListModelsWyoming(t *testing.T) {
	info := `{"asr":[{"models":[{"name":"small"},{"name":"base"},{"name":"small"}]}],"tts":[]}`
	header, _ := json.Marshal(wyomingEvent{Type: "info", DataLength: int64(len(info))})
	address, _ := fakeWyoming(t, func(int) string { return string(header) + "\n" + info })
	models, err := ListModels(t.Context(), ModelListingWyoming, address, "")
	if err != nil || len(models) != 2 || models[0].ID != "base" || models[1].Kind != ModelKindSpeech {
		t.Fatalf("models = %+v, err = %v", models, err)
	}
}

func TestListModelsWyomingRejectsOtherProtocols(t *testing.T) {
	address, _ := fakeWyoming(t, func(int) string { return "HTTP/1.1 400 Bad Request\r\n" })
	if _, err := ListModels(t.Context(), ModelListingWyoming, address, ""); !errors.Is(err, ErrModelListingUnsupported) {
		t.Fatalf("err = %v", err)
	}
}
