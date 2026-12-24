package providers

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/icodehq/icode-dive/sidecar/internal/live"
)

type recordingSink struct {
	mu     sync.Mutex
	events []live.Event
	ch     chan live.Event
}

func newRecordingSink() *recordingSink {
	return &recordingSink{ch: make(chan live.Event, 32)}
}

func (s *recordingSink) Emit(ev live.Event) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
	select {
	case s.ch <- ev:
	default:
	}
}

func (s *recordingSink) waitForType(t *testing.T, typ string, timeout time.Duration) live.Event {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-s.ch:
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event type %q", typ)
		}
	}
}

func (s *recordingSink) countType(typ string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, ev := range s.events {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

func TestEncodePCM16WAVHeader(t *testing.T) {
	pcm := make([]byte, 3200) // 100ms @ 16kHz mono
	wav := EncodePCM16WAV(pcm, 16000, 1)
	if len(wav) != 44+len(pcm) {
		t.Fatalf("expected length %d, got %d", 44+len(pcm), len(wav))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
		t.Fatalf("invalid RIFF/WAVE header markers")
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("expected sampleRate 16000, got %d", got)
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != 1 {
		t.Fatalf("expected channels 1, got %d", got)
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != uint32(len(pcm)) {
		t.Fatalf("expected dataSize %d, got %d", len(pcm), got)
	}
}

func TestLocalAdapterThinkingFalseAndLatestFrameOverwrite(t *testing.T) {
	var captured localChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message":       map[string]any{"role": "assistant", "content": "Halo dari lokal"},
					"finish_reason": "stop",
				},
			},
		})
	}))
	defer srv.Close()

	adapter := NewLocalAdapter()
	sink := newRecordingSink()
	sess, err := adapter.Open(context.Background(), live.Config{
		Provider: "local",
		BaseURL:  srv.URL + "/v1",
		Model:    "gemma-4-12b-it",
	}, sink)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = sess.Close(context.Background()) }()

	_ = sess.SendFrame(context.Background(), live.ImageFrame{JPEG: []byte("old-frame"), TimestampMs: 1})
	_ = sess.SendFrame(context.Background(), live.ImageFrame{JPEG: []byte("new-frame"), TimestampMs: 2})
	_ = sess.SendText(context.Background(), "Cek layar")

	ev := sink.waitForType(t, live.EventOutputText, 2*time.Second)
	if ev.Text != "Halo dari lokal" {
		t.Fatalf("unexpected output text: %q", ev.Text)
	}
	if val, ok := captured.ChatTemplateKwargs["enable_thinking"]; !ok || val != false {
		t.Fatalf("expected chat_template_kwargs.enable_thinking=false, got %+v", captured.ChatTemplateKwargs)
	}

	raw, _ := json.Marshal(captured.Messages)
	wantNew := base64.StdEncoding.EncodeToString([]byte("new-frame"))
	wantOld := base64.StdEncoding.EncodeToString([]byte("old-frame"))
	if !contains(string(raw), wantNew) || contains(string(raw), wantOld) {
		t.Fatalf("expected only latest frame in request, got %s", string(raw))
	}
}

func TestLocalAdapterInterruptSuppressesStaleToolCall(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{
							{
								"id":   "call_stale",
								"type": "function",
								"function": map[string]any{
									"name":      "dexter_act",
									"arguments": `{"instruction":"Click OK"}`,
								},
							},
						},
					},
					"finish_reason": "tool_calls",
				},
			},
		})
	}))
	defer srv.Close()

	adapter := NewLocalAdapter()
	sink := newRecordingSink()
	sess, err := adapter.Open(context.Background(), live.Config{
		Provider: "local",
		BaseURL:  srv.URL + "/v1",
	}, sink)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = sess.Close(context.Background()) }()

	_ = sess.SendText(context.Background(), "Klik tombol OK")
	<-started
	_ = sess.Interrupt(context.Background())
	close(release)
	time.Sleep(150 * time.Millisecond)

	if n := sink.countType(live.EventToolCall); n != 0 {
		t.Fatalf("expected 0 stale tool calls after Interrupt, got %d", n)
	}
}

func TestLocalAdapterApprovalPendingHoldsNewTurns(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"},
			},
		})
	}))
	defer srv.Close()

	adapter := NewLocalAdapter()
	sink := newRecordingSink()
	sess, err := adapter.Open(context.Background(), live.Config{
		Provider: "local",
		BaseURL:  srv.URL + "/v1",
	}, sink)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = sess.Close(context.Background()) }()

	approvalSess, ok := sess.(live.ApprovalModeSession)
	if !ok {
		t.Fatalf("localSession must implement live.ApprovalModeSession")
	}
	approvalSess.SetApprovalPending(true)
	_ = sess.SendText(context.Background(), "Lanjut")
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	if calls != 0 {
		t.Fatalf("expected 0 calls while approval pending, got %d", calls)
	}
	mu.Unlock()

	approvalSess.SetApprovalPending(false)
	sink.waitForType(t, live.EventOutputText, 2*time.Second)

	mu.Lock()
	if calls != 1 {
		t.Fatalf("expected 1 call after approval released, got %d", calls)
	}
	mu.Unlock()
}

func TestLocalAdapterVADDropsShortLowRMSNoise(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"},
			},
		})
	}))
	defer srv.Close()

	adapter := NewLocalAdapter()
	if adapter.opts.VADThreshold != 0.025 {
		t.Fatalf("expected VADThreshold 0.025, got %v", adapter.opts.VADThreshold)
	}
	if adapter.opts.VADMinSpeech != 450*time.Millisecond {
		t.Fatalf("expected VADMinSpeech 450ms, got %v", adapter.opts.VADMinSpeech)
	}

	sink := newRecordingSink()
	sess, err := adapter.Open(context.Background(), live.Config{
		Provider: "local",
		BaseURL:  srv.URL + "/v1",
	}, sink)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = sess.Close(context.Background()) }()

	makePCM := func(ms int, amp int16) []byte {
		samples := 16000 * ms / 1000
		buf := make([]byte, samples*2)
		for i := 0; i < samples; i++ {
			binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(amp))
		}
		return buf
	}

	// Single 50ms spike above 0.025 (amp 1000 => RMS ~0.0305), then 700ms silence.
	// Total clip duration is 750ms (>= 450ms), but average RMS is well below 0.015.
	_ = sess.SendAudio(context.Background(), live.AudioFrame{PCM: makePCM(50, 1000), SampleRate: 16000})
	time.Sleep(700 * time.Millisecond)
	_ = sess.SendAudio(context.Background(), live.AudioFrame{PCM: makePCM(700, 0), SampleRate: 16000})
	time.Sleep(150 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if calls != 0 {
		t.Fatalf("expected low-RMS noise clip to be dropped, got %d planner calls", calls)
	}
}

func TestLocalAdapterGeminiSTTAudioOnlyAndEmptyDrop(t *testing.T) {
	var sttMu sync.Mutex
	sttCalls := 0
	var sttHasImage bool
	var sttKey string
	sttSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sttMu.Lock()
		sttCalls++
		callNum := sttCalls
		sttKey = r.Header.Get("x-goog-api-key")
		sttMu.Unlock()

		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		if contains(string(raw), "image_url") || contains(string(raw), "image/jpeg") {
			sttMu.Lock()
			sttHasImage = true
			sttMu.Unlock()
		}
		text := "buka youtube timothy ronald"
		if callNum == 2 {
			text = "[EMPTY]"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"parts": []map[string]any{{"text": text}},
					},
				},
			},
		})
	}))
	defer sttSrv.Close()

	var plannerMu sync.Mutex
	var plannerTexts []string
	plannerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req localChatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		raw, _ := json.Marshal(req.Messages)
		plannerMu.Lock()
		plannerTexts = append(plannerTexts, string(raw))
		plannerMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "siap"}, "finish_reason": "stop"},
			},
		})
	}))
	defer plannerSrv.Close()

	adapter := NewLocalAdapterWithOptions(LocalOptions{
		AudioMode:  "stt_gemini",
		STTModel:   "gemini-transcribe-1",
		STTBaseURL: sttSrv.URL,
		STTAPIKey:  "test-key-123",
	})
	sink := newRecordingSink()
	sess, err := adapter.Open(context.Background(), live.Config{
		Provider: "local",
		BaseURL:  plannerSrv.URL + "/v1",
	}, sink)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = sess.Close(context.Background()) }()

	ls := sess.(*localSession)
	wav := EncodePCM16WAV(make([]byte, 3200), 16000, 1)
	ls.transcribeAndDispatchAudio(wav)
	ev := sink.waitForType(t, live.EventInputTranscript, 2*time.Second)
	if ev.Text != "buka youtube timothy ronald" {
		t.Fatalf("unexpected transcript: %q", ev.Text)
	}
	sink.waitForType(t, live.EventTurnEnd, 2*time.Second)

	// Second call returns [EMPTY] and must not trigger planner.
	ls.transcribeAndDispatchAudio(wav)
	time.Sleep(100 * time.Millisecond)

	sttMu.Lock()
	if sttHasImage {
		t.Fatalf("STT request must never contain images")
	}
	if sttKey != "test-key-123" {
		t.Fatalf("expected x-goog-api-key header, got %q", sttKey)
	}
	sttMu.Unlock()

	plannerMu.Lock()
	if len(plannerTexts) != 1 {
		t.Fatalf("expected 1 planner call (second [EMPTY] dropped), got %d", len(plannerTexts))
	}
	if !contains(plannerTexts[0], "[USER_COMMAND]: buka youtube timothy ronald") {
		t.Fatalf("expected [USER_COMMAND]: prefix in planner message, got %s", plannerTexts[0])
	}
	plannerMu.Unlock()
}

func TestLocalAdapterSmartQueueAndStopInterrupt(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var calls []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req localChatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		raw, _ := json.Marshal(req.Messages)
		mu.Lock()
		calls = append(calls, string(raw))
		callIdx := len(calls)
		mu.Unlock()

		if callIdx == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "done"}, "finish_reason": "stop"},
			},
		})
	}))
	defer srv.Close()

	adapter := NewLocalAdapter()
	sink := newRecordingSink()
	sess, err := adapter.Open(context.Background(), live.Config{
		Provider: "local",
		BaseURL:  srv.URL + "/v1",
	}, sink)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = sess.Close(context.Background()) }()

	_ = sess.SendText(context.Background(), "buka youtube timothy ronald")
	<-started
	// Follow-up while turn is in flight must queue, not cancel call 1.
	_ = sess.SendText(context.Background(), "cari video seminggu lalu")
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	if len(calls) != 1 {
		t.Fatalf("expected queued turn to wait while turnInFlight, got %d calls", len(calls))
	}
	mu.Unlock()

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(calls)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	mu.Lock()
	if len(calls) != 2 {
		t.Fatalf("expected queued turn to auto-drain after turn 1, got %d calls", len(calls))
	}
	if !contains(calls[1], "cari video seminggu lalu") {
		t.Fatalf("expected second call to include queued command, got %s", calls[1])
	}
	mu.Unlock()
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
