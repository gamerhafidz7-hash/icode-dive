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
