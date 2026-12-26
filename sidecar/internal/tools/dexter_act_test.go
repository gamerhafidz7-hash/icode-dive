package tools

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/vmihailenco/msgpack/v5"

	"github.com/icodehq/icode-dive/sidecar/internal/desktop"
	"github.com/icodehq/icode-dive/sidecar/internal/model"
)

type fakeDexterBridge struct {
	mu         sync.Mutex
	win        desktop.WindowInfo
	img        image.Image
	actions    []desktop.Action
	takeoverAt int
	executeErr error
}

func (b *fakeDexterBridge) ActiveWindow(context.Context) (desktop.WindowInfo, error) {
	return b.win, nil
}
func (b *fakeDexterBridge) FocusWindow(context.Context, string) error { return nil }
func (b *fakeDexterBridge) Capture(context.Context, desktop.CaptureRequest) (desktop.CaptureResult, error) {
	return desktop.CaptureResult{Window: b.win, Image: b.img}, nil
}
func (b *fakeDexterBridge) WaitForChange(context.Context, desktop.WaitRequest) (desktop.ChangeResult, error) {
	return desktop.ChangeResult{Changed: true}, nil
}
func (b *fakeDexterBridge) Execute(_ context.Context, action desktop.Action) (desktop.ActionResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.actions = append(b.actions, action)
	if b.takeoverAt > 0 && len(b.actions) >= b.takeoverAt {
		return desktop.ActionResult{}, desktop.ErrUserTakeover
	}
	if b.executeErr != nil {
		return desktop.ActionResult{}, b.executeErr
	}
	return desktop.ActionResult{OK: true}, nil
}

func startMockDexterServer(t *testing.T, stepStatus string, rows [][]float64) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var msg map[string]any
			if err := msgpack.Unmarshal(raw, &msg); err != nil {
				return
			}
			write := func(out map[string]any) {
				b, _ := msgpack.Marshal(out)
				_ = conn.WriteMessage(websocket.BinaryMessage, b)
			}
			switch msg["type"] {
			case "config":
				write(map[string]any{"type": "server_config"})
			case "view":
				write(map[string]any{"type": "view_set"})
			case "warmup":
				write(map[string]any{"type": "warmup_done"})
			case "session_begin":
				write(map[string]any{"type": "session_ready", "session_id": msg["session_id"]})
			case "obs":
				write(map[string]any{"type": "obs_ack", "session_id": msg["session_id"], "frame_id": msg["frame_id"]})
				write(map[string]any{
					"type":        "actions",
					"session_id":  msg["session_id"],
					"rows":        rows,
					"step_status": stepStatus,
				})
			case "session_end":
				write(map[string]any{"type": "session_ended", "session_id": msg["session_id"]})
				return
			}
		}
	}))
}

func newTestDexterEnv(bridge desktop.Bridge, win desktop.WindowInfo, img image.Image) ToolEnv {
	state := NewRunState()
	thumb := desktop.ThumbnailFromImage(img)
	frame := desktop.Frame{ID: "f1", WindowID: win.ID, Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}
	state.RecordObservationWithImage(&win, &frame, &thumb, nil, img)
	return ToolEnv{
		Desktop:     bridge,
		State:       state,
		SettleDelay: 0,
	}
}

func TestDexterActDoneImpossibleAndTakeover(t *testing.T) {
	win := desktop.WindowInfo{ID: "w1", Rect: desktop.Rect{X: 0, Y: 0, Width: 800, Height: 600}, DPIScale: 1}
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))

	t.Run("done", func(t *testing.T) {
		srv := startMockDexterServer(t, "done", [][]float64{{0.25, 0.5, 1, 0, 0}, {0.25, 0.5, 0, 0, 0}})
		defer srv.Close()
		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		bridge := &fakeDexterBridge{win: win, img: img}
		tool := DexterActTool{WSURL: wsURL, Timeout: 5 * time.Second, MaxMicroSteps: 3, MaxRounds: 4}
		res := tool.Execute(context.Background(), model.ToolCall{
			Name:  "dexter_act",
			Input: json.RawMessage(`{"instruction":"Click Apply"}`),
		}, newTestDexterEnv(bridge, win, img))
		if !res.OK || res.Status != StatusExecuted {
			t.Fatalf("expected OK executed, got ok=%v status=%s err=%s", res.OK, res.Status, res.Error)
		}
		if len(bridge.actions) < 3 {
			t.Fatalf("expected move + mouse_down + mouse_up actions, got %d", len(bridge.actions))
		}
	})

	t.Run("impossible", func(t *testing.T) {
		srv := startMockDexterServer(t, "impossible", [][]float64{{0.5, 0.5, 0, 0, 0}})
		defer srv.Close()
		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		bridge := &fakeDexterBridge{win: win, img: img}
		tool := DexterActTool{WSURL: wsURL, Timeout: 5 * time.Second, MaxMicroSteps: 3, MaxRounds: 4}
		res := tool.Execute(context.Background(), model.ToolCall{
			Name:  "dexter_act",
			Input: json.RawMessage(`{"instruction":"Click nonexistent button"}`),
		}, newTestDexterEnv(bridge, win, img))
		if res.OK || res.Status != StatusFailed {
			t.Fatalf("expected failed result for impossible, got ok=%v status=%s", res.OK, res.Status)
		}
	})

	t.Run("user takeover", func(t *testing.T) {
		srv := startMockDexterServer(t, "in_progress", [][]float64{{0.3, 0.3, 0, 0, 0}})
		defer srv.Close()
		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		bridge := &fakeDexterBridge{win: win, img: img, takeoverAt: 1, executeErr: errors.New("unused")}
		tool := DexterActTool{WSURL: wsURL, Timeout: 5 * time.Second, MaxMicroSteps: 3, MaxRounds: 4}
		res := tool.Execute(context.Background(), model.ToolCall{
			Name:  "dexter_act",
			Input: json.RawMessage(`{"instruction":"Move to target"}`),
		}, newTestDexterEnv(bridge, win, img))
		if res.OK || res.Status != StatusCancelled {
			t.Fatalf("expected cancelled on ErrUserTakeover, got ok=%v status=%s err=%s", res.OK, res.Status, res.Error)
		}
	})
}

func TestDexterIncompleteGestures(t *testing.T) {
	win := desktop.WindowInfo{ID: "w", Rect: desktop.Rect{Width: 240, Height: 160}, DPIScale: 1}
	img := image.NewRGBA(image.Rect(0, 0, 240, 160))
	for _, tc := range []struct {
		name, instruction, status string
		press                     float64
	}{
		{"exhausted", "Move to button", "none", 0},
		{"motion only", "Click Start", "complete", 0},
		{"no scroll", "Scroll down", "done", 0},
		{"still held", "Click Start", "done", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := startMockDexterServer(t, tc.status, [][]float64{{0.5, 0.5, tc.press, 0, 0}})
			defer srv.Close()
			bridge := &fakeDexterBridge{win: win, img: img}
			tool := DexterActTool{WSURL: "ws" + strings.TrimPrefix(srv.URL, "http"), MaxRounds: 1}
			raw, _ := json.Marshal(map[string]string{"instruction": tc.instruction})
			r := tool.Execute(context.Background(), model.ToolCall{Name: "dexter_act", Input: raw}, newTestDexterEnv(bridge, win, img))
			if r.OK || r.Status != StatusFailed || r.Data["clicked"] != false || !strings.Contains(r.Error, "incomplete") {
				t.Fatalf("unexpected outcome: %+v", r)
			}
			if tc.press == 1 && bridge.actions[len(bridge.actions)-1].Type != "mouse_up" {
				t.Fatal("missing cleanup release")
			}
		})
	}
}

func TestTrimDexterIdleTail(t *testing.T) {
	idle := dexterActionRow{x: 0.5, y: 0.3}
	down := idle
	down.left = 1
	scroll := idle
	scroll.scroll = -1
	for _, tc := range []struct {
		name string
		rows []dexterActionRow
		want int
	}{
		{"empty", nil, 0},
		{"move", []dexterActionRow{idle, idle, idle, idle}, 1},
		{"click", []dexterActionRow{down, idle, idle, idle}, 2},
		{"double", []dexterActionRow{down, idle, down, idle}, 4},
		{"held", []dexterActionRow{down, down}, 2},
		{"wheel", []dexterActionRow{scroll, scroll}, 2},
		{"different positions", []dexterActionRow{idle, {x: 0.4, y: 0.3}}, 2},
	} {
		if got := len(trimDexterIdleTail(tc.rows)); got != tc.want {
			t.Errorf("%s: got %d rows, want %d", tc.name, got, tc.want)
		}
	}
}

func TestScrollNeverPressesMouse(t *testing.T) {
	win := desktop.WindowInfo{ID: "w", Rect: desktop.Rect{Width: 320, Height: 180}, DPIScale: 1}
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for _, button := range []int{2, 3} {
		row := []float64{0.5, 0.5, 0, 0, 0}
		row[button] = 1
		srv := startMockDexterServer(t, "complete", [][]float64{row})
		defer srv.Close()
		b := &fakeDexterBridge{win: win, img: img}
		tool := DexterActTool{WSURL: "ws" + strings.TrimPrefix(srv.URL, "http")}
		result := tool.Execute(context.Background(), model.ToolCall{Name: "dexter_act", Input: json.RawMessage(`{"instruction":"Scroll down page"}`)}, newTestDexterEnv(b, win, img))
		if result.OK || len(b.actions) != 0 || !strings.Contains(result.Error, "native scroll") {
			t.Fatalf("unexpected actions %v: %s", b.actions, result.Error)
		}
	}
}
