package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/vmihailenco/msgpack/v5"

	"github.com/icodehq/icode-dive/sidecar/internal/desktop"
	"github.com/icodehq/icode-dive/sidecar/internal/model"
)

const (
	defaultDexterWSURL         = "ws://127.0.0.1:8765/ws"
	defaultDexterTimeoutMs     = 20000
	minDexterTimeoutMs         = 1000
	maxDexterTimeoutMs         = 45000
	defaultDexterMaxMicroSteps = 4
	defaultDexterMaxRounds     = 8
	dexterJPEGQuality          = 75
	dexterControlFrameHzDelay  = 50 * time.Millisecond
)

// DexterActTool delegates continuous visual mouse actions (click, double-click,
// right-click, drag/hold, scroll) to a local Dexter-1 vla_protocol (MessagePack
// over WebSocket) server such as dexter_onnx_ws_server.py.
type DexterActTool struct {
	WSURL         string
	Timeout       time.Duration
	MaxMicroSteps int
	MaxRounds     int
	Dialer        *websocket.Dialer
}

type dexterActInput struct {
	Instruction    string `json:"instruction"`
	TimeoutMs      int    `json:"timeout_ms,omitempty"`
	ExpectedEffect string `json:"expected_effect,omitempty"`
}

func (DexterActTool) Name() string { return "dexter_act" }

func (DexterActTool) Description() string {
	return "Execute a visual mouse action (click, double-click, right-click, drag or hold) using Dexter-1 VLA. For scrolling, use the native scroll tool. Provide a short English instruction (2-8 words, one mouse action)."
}

func (DexterActTool) Idempotent() bool { return false }

func (DexterActTool) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"instruction": map[string]any{
				"type":        "string",
				"description": "Short English mouse instruction (e.g., \"Click the Apply button\", \"Scroll down in the chat pane\").",
			},
			"timeout_ms": map[string]any{
				"type":        "integer",
				"description": "Optional timeout in milliseconds (1000..45000, default 20000).",
			},
			"expected_effect": map[string]any{
				"type":        "string",
				"description": "Optional description of the expected screen change for verification and safety.",
			},
		},
		"required": []string{"instruction"},
	}
}

func (t DexterActTool) Execute(ctx context.Context, call model.ToolCall, env ToolEnv) ToolResult {
	var in dexterActInput
	if err := json.Unmarshal(call.Input, &in); err != nil {
		return ToolResult{OK: false, Status: StatusRejected, Error: "invalid dexter_act input: " + err.Error()}
	}
	instruction := strings.TrimSpace(in.Instruction)
	if instruction == "" {
		return ToolResult{OK: false, Status: StatusRejected, Error: "dexter_act requires a non-empty instruction"}
	}
	if len(instruction) > 200 {
		instruction = instruction[:200]
	}

	activeWindow, err := validateActiveObservation(ctx, env)
	if err != nil {
		return ToolResult{OK: false, Status: StatusRejected, Error: err.Error()}
	}
	var baseline *desktop.ObservationSnapshot
	if env.State != nil {
		baseline = env.State.Snapshot()
	}
	var baselineThumb *desktop.Thumbnail
	var baselineImage image.Image
	if baseline != nil {
		thumb := baseline.Thumbnail
		baselineThumb = &thumb
		baselineImage = baseline.Image
	}

	timeoutMs := in.TimeoutMs
	if timeoutMs <= 0 {
		if t.Timeout > 0 {
			timeoutMs = int(t.Timeout.Milliseconds())
		} else {
			timeoutMs = defaultDexterTimeoutMs
		}
	}
	if timeoutMs < minDexterTimeoutMs {
		timeoutMs = minDexterTimeoutMs
	}
	if timeoutMs > maxDexterTimeoutMs {
		timeoutMs = maxDexterTimeoutMs
	}

	maxMicroSteps := t.MaxMicroSteps
	if maxMicroSteps <= 0 {
		maxMicroSteps = defaultDexterMaxMicroSteps
	}
	maxRounds := t.MaxRounds
	if maxRounds <= 0 {
		maxRounds = defaultDexterMaxRounds
	}

	wsURL := strings.TrimSpace(t.WSURL)
	if wsURL == "" {
		wsURL = defaultDexterWSURL
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	env.reportAction(ActionReport{
		Name:       "dexter_act",
		WindowID:   activeWindow.ID,
		WindowRect: &activeWindow.Rect,
		Text:       instruction,
	})

	dialer := t.Dialer
	if dialer == nil {
		dialer = websocket.DefaultDialer
	}
	conn, _, err := dialer.DialContext(runCtx, wsURL, nil)
	if err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: fmt.Sprintf("dexter connect failed (%s): %v", wsURL, err)}
	}
	defer func() { _ = conn.Close() }()

	closeOnDone := context.AfterFunc(runCtx, func() { _ = conn.Close() })
	defer closeOnDone()

	sessionID := fmt.Sprintf("dive-%d", time.Now().UnixNano())
	wrapConnErr := func(stage string, err error) error {
		if err == nil {
			return nil
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return fmt.Errorf("dexter_act cancelled during %s", stage)
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("dexter_act timed out after %dms during %s waiting for Dexter server (%s)", timeoutMs, stage, wsURL)
		}
		return fmt.Errorf("dexter %s failed: %w", stage, err)
	}
	writeMsg := func(msg map[string]any) error {
		b, err := msgpack.Marshal(msg)
		if err != nil {
			return err
		}
		return conn.WriteMessage(websocket.BinaryMessage, b)
	}
	readMsg := func() (map[string]any, error) {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := msgpack.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		return out, nil
	}

	// Track held mouse buttons so we always release on exit/cancel/takeover.
	leftHeld := false
	rightHeld := false
	clicked := false
	scrolled := false
	verb := strings.ToLower(instruction)
	wantsScroll := strings.HasPrefix(verb, "scroll") || strings.HasPrefix(verb, "wheel")
	wantsClick := strings.HasPrefix(verb, "click") || strings.HasPrefix(verb, "right click") ||
		strings.HasPrefix(verb, "double click") || strings.HasPrefix(verb, "left click") ||
		strings.HasPrefix(verb, "right-click") || strings.HasPrefix(verb, "double-click") || strings.HasPrefix(verb, "left-click")
	clickNormX, clickNormY := 0, 0
	curNormX, curNormY := 500, 500
	defer func() {
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer releaseCancel()
		if leftHeld {
			_, _ = env.Desktop.Execute(releaseCtx, desktop.Action{
				Type: "mouse_up", WindowID: activeWindow.ID, NormX: curNormX, NormY: curNormY, Button: "left",
			})
		}
		if rightHeld {
			_, _ = env.Desktop.Execute(releaseCtx, desktop.Action{
				Type: "mouse_up", WindowID: activeWindow.ID, NormX: curNormX, NormY: curNormY, Button: "right",
			})
		}
		_ = writeMsg(map[string]any{"type": "session_end", "session_id": sessionID})
	}()

	// vla_protocol handshake: config -> view -> warmup -> session_begin -> instruction
	rect := activeWindow.Rect
	if err := writeMsg(map[string]any{"type": "config"}); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("config send", err).Error()}
	}
	if _, err := readMsg(); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("config read", err).Error()}
	}
	if err := writeMsg(map[string]any{
		"type": "view",
		"wanted": map[string]any{
			"x": rect.X,
			"y": rect.Y,
			"w": rect.Width,
			"h": rect.Height,
		},
	}); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("view send", err).Error()}
	}
	if _, err := readMsg(); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("view read", err).Error()}
	}
	if err := writeMsg(map[string]any{"type": "warmup"}); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("warmup send", err).Error()}
	}
	if _, err := readMsg(); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("warmup read", err).Error()}
	}
	if err := writeMsg(map[string]any{"type": "session_begin", "session_id": sessionID}); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("session_begin send", err).Error()}
	}
	if _, err := readMsg(); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("session_ready read", err).Error()}
	}
	if err := writeMsg(map[string]any{"type": "instruction", "text": instruction}); err != nil {
		return ToolResult{OK: false, Status: StatusFailed, Error: wrapConnErr("instruction send", err).Error()}
	}

	startedAt := time.Now()
	statusOut := "in_progress"
	appliedSteps := 0
	var lastErr error
	var frameID int

	for round := 0; round < maxRounds; round++ {
		if err := runCtx.Err(); err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return ToolResult{OK: false, Status: StatusCancelled, Error: "dexter_act cancelled"}
			}
			lastErr = fmt.Errorf("dexter_act timed out after %dms", timeoutMs)
			break
		}

		// Capture latest frame for this round (reuse baseline on round 0 if image available).
		var jpegBytes []byte
		curRect := activeWindow.Rect
		if round == 0 && baselineImage != nil {
			jpegBytes, _ = encodeJPEG(baselineImage, dexterJPEGQuality)
		} else {
			capRes, err := env.Desktop.Capture(runCtx, desktop.CaptureRequest{WindowID: activeWindow.ID})
			if err != nil {
				lastErr = err
				break
			}
			curRect = capRes.Window.Rect
			if capRes.Image != nil {
				jpegBytes, _ = encodeJPEG(capRes.Image, dexterJPEGQuality)
			}
		}

		// Build normalized 5-element cursor state: [x, y, left, right, scroll]
		stateX, stateY := 0.5, 0.5
		if loc, ok := env.Desktop.(desktop.CursorLocator); ok {
			if cx, cy, valid := loc.CursorPosition(runCtx); valid && curRect.Width > 0 && curRect.Height > 0 {
				stateX = clamp01(float64(cx-curRect.X) / float64(curRect.Width))
				stateY = clamp01(float64(cy-curRect.Y) / float64(curRect.Height))
				curNormX = int(math.Round(stateX * 1000))
				curNormY = int(math.Round(stateY * 1000))
			}
		}
		leftVal, rightVal := 0.0, 0.0
		if leftHeld {
			leftVal = 1.0
		}
		if rightHeld {
			rightVal = 1.0
		}

		frameID++
		obs := map[string]any{
			"type":       "obs",
			"session_id": sessionID,
			"frame_id":   frameID,
			"t":          time.Since(startedAt).Seconds(),
			"state":      []float64{stateX, stateY, leftVal, rightVal, 0.0},
			"frame":      jpegBytes,
			"request":    true,
		}
		if err := writeMsg(obs); err != nil {
			lastErr = wrapConnErr("obs send", err)
			break
		}

		// Read messages until we receive the "actions" response for this round.
		var actionsMsg map[string]any
		for {
			msg, err := readMsg()
			if err != nil {
				lastErr = wrapConnErr("actions read", err)
				break
			}
			mtype, _ := msg["type"].(string)
			if mtype == "actions" {
				actionsMsg = msg
				break
			}
			if mtype == "error" {
				lastErr = fmt.Errorf("dexter server error: %v", msg["message"])
				break
			}
		}
		if actionsMsg == nil {
			break
		}

		// Apply up to maxMicroSteps rows from the Dexter actions response.
		rows := parseDexterRows(actionsMsg["rows"])
		if len(rows) > maxMicroSteps {
			rows = rows[:maxMicroSteps]
		}
		if wantsClick && !isContinuousDexterInstruction(instruction) {
			rows = trimDexterIdleTail(rows)
		}
		if wantsScroll {
			for _, row := range rows {
				if row.left >= 0.5 || row.right >= 0.5 {
					return ToolResult{Status: StatusFailed, Error: "Dexter proposed a mouse press during scroll. No press dispatched. Use native scroll with target.point."}
				}
			}
		}
		roundReleasedClick := false
		roundScrolled := false
		for _, row := range rows {
			if err := runCtx.Err(); err != nil {
				break
			}
			nx := int(math.Round(clamp01(row.x) * 1000))
			ny := int(math.Round(clamp01(row.y) * 1000))
			curNormX, curNormY = nx, ny

			if _, err := env.Desktop.Execute(runCtx, desktop.Action{
				Type: "move", WindowID: activeWindow.ID, NormX: nx, NormY: ny,
			}); err != nil {
				if errors.Is(err, desktop.ErrUserTakeover) {
					return ToolResult{OK: false, Status: StatusCancelled, Error: "user took over input during dexter_act; stopped immediately"}
				}
				lastErr = err
				break
			}

			wantLeft := row.left >= 0.5
			if wantLeft && !leftHeld {
				if _, err := env.Desktop.Execute(runCtx, desktop.Action{
					Type: "mouse_down", WindowID: activeWindow.ID, NormX: nx, NormY: ny, Button: "left",
				}); err != nil {
					if errors.Is(err, desktop.ErrUserTakeover) {
						return ToolResult{OK: false, Status: StatusCancelled, Error: "user took over input during dexter_act; stopped immediately"}
					}
					lastErr = err
					break
				}
				leftHeld = true
			} else if !wantLeft && leftHeld {
				if _, err := env.Desktop.Execute(runCtx, desktop.Action{
					Type: "mouse_up", WindowID: activeWindow.ID, NormX: nx, NormY: ny, Button: "left",
				}); err != nil {
					if errors.Is(err, desktop.ErrUserTakeover) {
						return ToolResult{OK: false, Status: StatusCancelled, Error: "user took over input during dexter_act; stopped immediately"}
					}
					lastErr = err
					break
				}
				leftHeld = false
				clicked = true
				roundReleasedClick = true
				clickNormX, clickNormY = nx, ny
			}

			wantRight := row.right >= 0.5
			if wantRight && !rightHeld {
				if _, err := env.Desktop.Execute(runCtx, desktop.Action{
					Type: "mouse_down", WindowID: activeWindow.ID, NormX: nx, NormY: ny, Button: "right",
				}); err != nil {
					if errors.Is(err, desktop.ErrUserTakeover) {
						return ToolResult{OK: false, Status: StatusCancelled, Error: "user took over input during dexter_act; stopped immediately"}
					}
					lastErr = err
					break
				}
				rightHeld = true
			} else if !wantRight && rightHeld {
				if _, err := env.Desktop.Execute(runCtx, desktop.Action{
					Type: "mouse_up", WindowID: activeWindow.ID, NormX: nx, NormY: ny, Button: "right",
				}); err != nil {
					if errors.Is(err, desktop.ErrUserTakeover) {
						return ToolResult{OK: false, Status: StatusCancelled, Error: "user took over input during dexter_act; stopped immediately"}
					}
					lastErr = err
					break
				}
				rightHeld = false
				clicked = true
				roundReleasedClick = true
				clickNormX, clickNormY = nx, ny
			}

			if math.Abs(row.scroll) >= 0.5 {
				dir := "down"
				if row.scroll > 0 {
					dir = "up"
				}
				amt := int(math.Abs(math.Round(row.scroll)))
				if amt < 1 {
					amt = 1
				}
				if _, err := env.Desktop.Execute(runCtx, desktop.Action{
					Type: "scroll", WindowID: activeWindow.ID, NormX: nx, NormY: ny, Direction: dir, Amount: amt,
				}); err != nil {
					if errors.Is(err, desktop.ErrUserTakeover) {
						return ToolResult{OK: false, Status: StatusCancelled, Error: "user took over input during dexter_act; stopped immediately"}
					}
					lastErr = err
					break
				}
				scrolled = true
				roundScrolled = true
			}

			appliedSteps++
			select {
			case <-runCtx.Done():
			case <-time.After(dexterControlFrameHzDelay):
			}
		}

		if lastErr != nil {
			break
		}
		if st, ok := actionsMsg["step_status"].(string); ok && strings.TrimSpace(st) != "" {
			statusOut = strings.ToLower(strings.TrimSpace(st))
		}
		if statusOut == "complete" {
			statusOut = "done"
		}
		if statusOut == "done" || statusOut == "impossible" {
			break
		}
		if (roundReleasedClick || roundScrolled) && !leftHeld && !rightHeld && !isContinuousDexterInstruction(instruction) {
			statusOut = "done"
			break
		}
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		return ToolResult{OK: false, Status: StatusCancelled, Error: "dexter_act cancelled"}
	}

	post, postErr := capturePostAction(ctx, env, baselineThumb, baselineImage, env.SettleDelay)
	data := map[string]any{
		"step_status":   statusOut,
		"applied_steps": appliedSteps,
		"rounds":        frameID,
		"cursor_norm_x": curNormX,
		"cursor_norm_y": curNormY,
		"clicked":       clicked,
	}
	if clicked {
		data["click_norm_x"] = clickNormX
		data["click_norm_y"] = clickNormY
	}
	res := ToolResult{
		ExpectedEffect: in.ExpectedEffect,
		ElapsedMs:      time.Since(startedAt).Milliseconds(),
		Data:           data,
	}
	if postErr == nil {
		frame := post.Frame
		window := post.Window
		res.Frame = &frame
		res.Window = &window
		if post.Diff != nil {
			changed := post.Diff.Changed
			res.Changed = &changed
			res.ChangeRatio = post.Diff.Ratio
		}
		if env.State != nil {
			res.Snapshot = env.State.Snapshot()
			if res.Snapshot != nil {
				res.ObservationID = res.Snapshot.Frame.ID
			}
		}
	}
	if statusOut == "impossible" {
		res.OK = false
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("dexter_act could not complete %q (status=impossible)", instruction)
		return res
	}
	if lastErr != nil {
		res.OK = false
		res.Status = StatusFailed
		res.Error = lastErr.Error()
		return res
	}
	// A completed inference or a moving cursor alone does not establish a click.
	if statusOut != "done" || leftHeld || rightHeld ||
		(wantsClick && !clicked) ||
		(wantsScroll && !scrolled) {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("dexter_act incomplete after %d rounds (status=%s, clicked=%t, scrolled=%t); observe before deciding whether to retry", frameID, statusOut, clicked, scrolled)
		return res
	}
	res.OK = true
	res.Status = StatusExecuted
	if clicked {
		res.Text = fmt.Sprintf("dexter_act %s (%d steps, %d rounds) clicked at norm (%d, %d)", statusOut, appliedSteps, frameID, clickNormX, clickNormY)
	} else {
		res.Text = fmt.Sprintf("dexter_act %s (%d steps, %d rounds) cursor at norm (%d, %d)", statusOut, appliedSteps, frameID, curNormX, curNormY)
	}
	return res
}

type dexterActionRow struct {
	x      float64
	y      float64
	left   float64
	right  float64
	scroll float64
}

// Dexter ONNX pads each gesture to four frames. Trim only identical, idle
// trailing positions. Preserve button transitions, double clicks and scrolling.
func trimDexterIdleTail(rows []dexterActionRow) []dexterActionRow {
	for len(rows) > 1 {
		last := rows[len(rows)-1]
		if last.left != 0 || last.right != 0 || last.scroll != 0 || last != rows[len(rows)-2] {
			break
		}
		rows = rows[:len(rows)-1]
	}
	return rows
}

func parseDexterRows(raw any) []dexterActionRow {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	rows := make([]dexterActionRow, 0, len(list))
	for _, item := range list {
		arr, ok := item.([]any)
		if !ok || len(arr) < 4 {
			continue
		}
		r := dexterActionRow{
			x:    toFloat(arr[0]),
			y:    toFloat(arr[1]),
			left: toFloat(arr[2]),
		}
		if len(arr) >= 4 {
			r.right = toFloat(arr[3])
		}
		if len(arr) >= 5 {
			r.scroll = toFloat(arr[4])
		}
		rows = append(rows, r)
	}
	return rows
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int8:
		return float64(n)
	case int16:
		return float64(n)
	case int32:
		return float64(n)
	case int64:
		return float64(n)
	case uint:
		return float64(n)
	case uint8:
		return float64(n)
	case uint16:
		return float64(n)
	case uint32:
		return float64(n)
	case uint64:
		return float64(n)
	default:
		return 0
	}
}

func isContinuousDexterInstruction(instruction string) bool {
	low := strings.ToLower(instruction)
	for _, kw := range []string{"drag", "hold", "draw", "resize", "select text"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	if img == nil {
		return nil, nil
	}
	if quality <= 0 || quality > 100 {
		quality = dexterJPEGQuality
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
