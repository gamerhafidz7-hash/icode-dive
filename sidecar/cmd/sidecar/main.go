package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/icodehq/icode-dive/sidecar/internal/clarification"
	"github.com/icodehq/icode-dive/sidecar/internal/config"
	"github.com/icodehq/icode-dive/sidecar/internal/desktop"
	linuxbridge "github.com/icodehq/icode-dive/sidecar/internal/desktop/linux"
	macosbridge "github.com/icodehq/icode-dive/sidecar/internal/desktop/macos"
	winbridge "github.com/icodehq/icode-dive/sidecar/internal/desktop/windows"
	"github.com/icodehq/icode-dive/sidecar/internal/live"
	liveproviders "github.com/icodehq/icode-dive/sidecar/internal/live/providers"
	"github.com/icodehq/icode-dive/sidecar/internal/policy"
	"github.com/icodehq/icode-dive/sidecar/internal/protocol"
	"github.com/icodehq/icode-dive/sidecar/internal/rpc"
	"github.com/icodehq/icode-dive/sidecar/internal/rpcapi"
	"github.com/icodehq/icode-dive/sidecar/internal/service"
	"github.com/icodehq/icode-dive/sidecar/internal/store"
)

const shutdownTimeout = 2 * time.Second

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	defaults := config.Default()
	fs := flag.NewFlagSet("sidecar", flag.ContinueOnError)
	fs.SetOutput(stderr)
	bridgeName := fs.String("bridge", envOrDefault("ICODE_DIVE_BRIDGE", config.BridgeAuto), "desktop bridge: auto, mock, fixture, windows, linux, or macos")
	dataDir := fs.String("data-dir", envOrDefault("ICODE_DIVE_DATA_DIR", defaults.DataDir), "data directory for runs and frames")
	policyFlag := fs.String("policy", envOrDefault("ICODE_DIVE_POLICY", defaults.Policy), "policy mode: dry-run, review, or auto")
	maxDuration := fs.Duration("max-duration", defaults.MaxDuration, "maximum realtime session duration (0 disables)")
	maxActions := fs.Int("max-actions", defaults.MaxActions, "maximum side-effect actions per session")
	minActionInterval := fs.Duration("min-action-interval", defaults.MinActionInterval, "minimum interval between side-effect actions")
	approvalTimeout := fs.Duration("approval-timeout", defaults.ApprovalTimeout, "time to wait for approval responses")
	disableFeatures := fs.String("disable-features", envOrDefault("ICODE_DIVE_DISABLE_FEATURES", ""), "comma-separated safety features to disable for ablation: stale, verifier, fencing, risk")
	groundingURL := fs.String("grounding-url", envOrDefault("ICODE_DIVE_GROUNDING_URL", ""), "OpenAI-compatible vision endpoint for target.query grounding (empty disables)")
	groundingModel := fs.String("grounding-model", envOrDefault("ICODE_DIVE_GROUNDING_MODEL", ""), "vision model id for target.query grounding")
	groundingKeyEnv := fs.String("grounding-key-env", envOrDefault("ICODE_DIVE_GROUNDING_KEY_ENV", defaults.GroundingAPIKeyEnv), "environment variable holding the grounding API key")
	groundingTimeout := fs.Duration("grounding-timeout", defaults.GroundingTimeout, "grounding request timeout")
	groundingMinConfidence := fs.Float64("grounding-min-confidence", defaults.GroundingMinConfidence, "minimum grounding confidence (0-1)")
	groundingMaxWidth := fs.Int("grounding-max-width", defaults.GroundingMaxWidth, "maximum screenshot dimension sent to the grounding model")
	groundingMode := fs.String("grounding-mode", envOrDefault("ICODE_DIVE_GROUNDING_MODE", defaults.GroundingMode), "grounding target mode: prefer or require (query-only tool schema)")
	clarifyGate := fs.String("clarify-gate", envOrDefault("ICODE_DIVE_CLARIFY_GATE", defaults.ClarifyGate), "clarification gate mode: off, shadow, or enforce")
	clarifyURL := fs.String("clarify-url", envOrDefault("ICODE_DIVE_CLARIFY_URL", ""), "OpenAI-compatible text endpoint for model-assisted clarification (empty uses rules only)")
	clarifyModel := fs.String("clarify-model", envOrDefault("ICODE_DIVE_CLARIFY_MODEL", ""), "text model id for model-assisted clarification")
	clarifyKeyEnv := fs.String("clarify-key-env", envOrDefault("ICODE_DIVE_CLARIFY_KEY_ENV", defaults.ClarifyAPIKeyEnv), "environment variable holding the clarification API key")
	clarifyTimeout := fs.Duration("clarify-timeout", defaults.ClarifyTimeout, "clarification analyzer timeout")
	localBaseURL := fs.String("local-base-url", envOrDefault("ICODE_DIVE_LOCAL_BASE_URL", defaults.LocalBaseURL), "OpenAI-compatible base URL for local/Colab planner (e.g. colab-llm router)")
	localModel := fs.String("local-model", envOrDefault("ICODE_DIVE_LOCAL_MODEL", defaults.LocalModel), "model id for local/Colab planner")
	localThinking := fs.Bool("local-thinking", envBool("ICODE_DIVE_LOCAL_THINKING"), "enable model thinking by default for local planner (Gemma 4)")
	localAudioMode := fs.String("local-audio-mode", envOrDefault("ICODE_DIVE_LOCAL_AUDIO_MODE", defaults.LocalAudioMode), "audio input mode for local planner: stt_gemini, native, or off")
	localSTTModel := fs.String("local-stt-model", envOrDefault("ICODE_DIVE_LOCAL_STT_MODEL", defaults.LocalSTTModel), "Google AI Studio STT model id when local-audio-mode=stt_gemini")
	dexterWSURL := fs.String("dexter-ws-url", envOrDefault("ICODE_DIVE_DEXTER_WS_URL", defaults.DexterWSURL), "WebSocket URL for local Dexter-1 vla_protocol server")
	dexterTimeout := fs.Duration("dexter-timeout", defaults.DexterTimeout, "default timeout per dexter_act instruction")
	dexterMaxMicroSteps := fs.Int("dexter-max-micro-steps", defaults.DexterMaxMicroSteps, "max micro steps applied per Dexter actions response")
	dexterMaxRounds := fs.Int("dexter-max-rounds", defaults.DexterMaxRounds, "max observation/inference rounds per dexter_act call")
	dexterForAll := fs.Bool("dexter-for-all", envBool("ICODE_DIVE_DEXTER_FOR_ALL"), "route visual actions through dexter_act for cloud providers too (e.g. Gemini AI Studio)")
	enableMockProvider := fs.Bool("enable-mock-provider", envBool("ICODE_DIVE_ENABLE_MOCK_PROVIDER"), "expose the offline mock realtime provider (demo/evaluation/conformance)")
	probeDesktop := fs.Bool("probe-desktop", false, "capture the active window once, print JSON metadata, and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	policyMode, err := policy.ParseMode(*policyFlag)
	if err != nil {
		fmt.Fprintf(stderr, "policy config error: %v\n", err)
		return 2
	}
	if *maxDuration < 0 || *maxActions < 0 || *minActionInterval < 0 || *approvalTimeout < 0 {
		fmt.Fprintln(stderr, "policy limits must not be negative")
		return 2
	}
	features, err := config.ParseDisabledFeatures(*disableFeatures)
	if err != nil {
		fmt.Fprintf(stderr, "feature config error: %v\n", err)
		return 2
	}
	clarifyMode, err := clarification.ParseMode(*clarifyGate)
	if err != nil {
		fmt.Fprintf(stderr, "clarification config error: %v\n", err)
		return 2
	}
	if *groundingTimeout <= 0 || *clarifyTimeout <= 0 || *dexterTimeout <= 0 {
		fmt.Fprintln(stderr, "model request timeouts must be positive")
		return 2
	}
	if *dexterMaxMicroSteps <= 0 || *dexterMaxRounds <= 0 {
		fmt.Fprintln(stderr, "dexter step and round limits must be positive")
		return 2
	}
	if *groundingMinConfidence <= 0 || *groundingMinConfidence > 1 {
		fmt.Fprintln(stderr, "grounding-min-confidence must be between 0 and 1")
		return 2
	}
	if *groundingMaxWidth <= 0 {
		fmt.Fprintln(stderr, "grounding-max-width must be positive")
		return 2
	}
	parsedGroundingMode, err := config.ParseGroundingMode(*groundingMode)
	if err != nil {
		fmt.Fprintf(stderr, "grounding config error: %v\n", err)
		return 2
	}
	if err := validateModelEndpoint("grounding", *groundingURL, *groundingModel); err != nil {
		fmt.Fprintf(stderr, "grounding config error: %v\n", err)
		return 2
	}
	if err := validateModelEndpoint("clarification", *clarifyURL, *clarifyModel); err != nil {
		fmt.Fprintf(stderr, "clarification config error: %v\n", err)
		return 2
	}

	cfg := defaults
	cfg.Policy = string(policyMode)
	cfg.MaxDuration = *maxDuration
	cfg.MaxActions = *maxActions
	cfg.MinActionInterval = *minActionInterval
	cfg.ApprovalTimeout = *approvalTimeout
	cfg.Features = features
	cfg.GroundingURL = strings.TrimSpace(*groundingURL)
	cfg.GroundingModel = strings.TrimSpace(*groundingModel)
	cfg.GroundingAPIKeyEnv = strings.TrimSpace(*groundingKeyEnv)
	cfg.GroundingTimeout = *groundingTimeout
	cfg.GroundingMinConfidence = *groundingMinConfidence
	cfg.GroundingMaxWidth = *groundingMaxWidth
	cfg.GroundingMode = parsedGroundingMode
	cfg.ClarifyGate = string(clarifyMode)
	cfg.ClarifyURL = strings.TrimSpace(*clarifyURL)
	cfg.ClarifyModel = strings.TrimSpace(*clarifyModel)
	cfg.ClarifyAPIKeyEnv = strings.TrimSpace(*clarifyKeyEnv)
	cfg.ClarifyTimeout = *clarifyTimeout
	cfg.LocalBaseURL = strings.TrimSpace(*localBaseURL)
	cfg.LocalModel = strings.TrimSpace(*localModel)
	cfg.LocalThinking = *localThinking
	cfg.LocalAudioMode = strings.TrimSpace(*localAudioMode)
	cfg.LocalSTTModel = strings.TrimSpace(*localSTTModel)
	cfg.DexterWSURL = strings.TrimSpace(*dexterWSURL)
	cfg.DexterTimeout = *dexterTimeout
	cfg.DexterMaxMicroSteps = *dexterMaxMicroSteps
	cfg.DexterMaxRounds = *dexterMaxRounds
	cfg.DexterForAll = *dexterForAll
	if dir := strings.TrimSpace(*dataDir); dir != "" {
		cfg.DataDir = dir
	}

	resolvedBridge, activeBridge, bridgeErr := resolveBridge(*bridgeName)
	if bridgeErr != nil {
		fmt.Fprintf(stderr, "bridge config error: %v\n", bridgeErr)
		return 2
	}
	cfg.Bridge = resolvedBridge

	if *probeDesktop {
		return runProbeDesktop(activeBridge, cfg.DataDir, stdout, stderr)
	}

	svc := service.New(cfg, activeBridge)
	if *enableMockProvider {
		svc.RegisterLiveAdapter(live.NewMockAdapter())
	}
	svc.RegisterLiveAdapter(liveproviders.NewQwenAdapter())
	svc.RegisterLiveAdapter(liveproviders.NewGeminiAdapter())
	svc.RegisterLiveAdapter(liveproviders.NewLocalAdapterWithOptions(liveproviders.LocalOptions{
		DefaultBaseURL: cfg.LocalBaseURL,
		DefaultModel:   cfg.LocalModel,
		EnableThinking: cfg.LocalThinking,
		AudioMode:      cfg.LocalAudioMode,
		STTModel:       cfg.LocalSTTModel,
	}))
	srv := buildServer(stdin, stdout, svc)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ctx)
	}()

	var serveErr error
	select {
	case serveErr = <-serveErrCh:
	case <-ctx.Done():
	}

	if err := svc.Shutdown(shutdownTimeout); err != nil {
		fmt.Fprintf(stderr, "shutdown timeout: %v\n", err)
		if serveErr == nil {
			serveErr = err
		}
	}
	if serveErr != nil {
		fmt.Fprintf(stderr, "rpc server error: %v\n", serveErr)
		return 1
	}
	return 0
}

func envOrDefault(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func validateModelEndpoint(name, rawURL, model string) error {
	base := strings.TrimSpace(rawURL)
	model = strings.TrimSpace(model)
	if base == "" {
		if model != "" {
			return fmt.Errorf("%s model requires %s-url", name, name)
		}
		return nil
	}
	if model == "" {
		return fmt.Errorf("%s-url requires %s-model", name, name)
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("invalid %s-url %q", name, rawURL)
	}
	return nil
}

func resolveBridge(name string) (string, desktop.Bridge, error) {
	normalized := strings.ToLower(strings.TrimSpace(name))
	switch normalized {
	case config.BridgeAuto:
		switch runtime.GOOS {
		case "windows":
			return resolveBridge(config.BridgeWindows)
		case "linux":
			return resolveBridge(config.BridgeLinux)
		case "darwin":
			return resolveBridge(config.BridgeMacOS)
		default:
			return "", nil, fmt.Errorf("%w: no automatic desktop bridge for %s", desktop.ErrUnsupportedPlatform, runtime.GOOS)
		}
	case config.BridgeMock:
		return config.BridgeMock, desktop.NewMockBridge(), nil
	case config.BridgeFixture:
		bridge, err := desktop.NewFixtureBridge()
		if err != nil {
			return "", nil, err
		}
		return config.BridgeFixture, bridge, nil
	case config.BridgeWindows:
		bridge, err := winbridge.New()
		if err != nil {
			return "", nil, err
		}
		return config.BridgeWindows, bridge, nil
	case config.BridgeLinux:
		bridge, err := linuxbridge.New()
		if err != nil {
			return "", nil, err
		}
		return config.BridgeLinux, bridge, nil
	case config.BridgeMacOS:
		bridge, err := macosbridge.New()
		if err != nil {
			return "", nil, err
		}
		return config.BridgeMacOS, bridge, nil
	default:
		return "", nil, fmt.Errorf("unknown bridge %q (want %q, %q, %q, %q, %q, or %q)", name, config.BridgeAuto, config.BridgeMock, config.BridgeFixture, config.BridgeWindows, config.BridgeLinux, config.BridgeMacOS)
	}
}

func runProbeDesktop(bridge desktop.Bridge, dataDir string, stdout, stderr io.Writer) int {
	ctx := context.Background()
	window, err := bridge.ActiveWindow(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "probe active window: %v\n", err)
		return 1
	}
	capture, err := bridge.Capture(ctx, desktop.CaptureRequest{WindowID: window.ID})
	if err != nil {
		fmt.Fprintf(stderr, "probe capture: %v\n", err)
		return 1
	}
	if capture.Window.ID == "" {
		capture.Window = window
	}

	runID := fmt.Sprintf("probe-%d", time.Now().UnixMilli())
	framesDir := filepath.Join(dataDir, "runs", runID, "frames")
	frames, err := store.NewFileFrameStore(store.FileFrameStoreOptions{Dir: framesDir})
	if err != nil {
		fmt.Fprintf(stderr, "probe frame store: %v\n", err)
		return 1
	}
	frame, err := frames.Save(store.FrameMeta{
		WindowID: capture.Window.ID,
		Scale:    capture.Window.DPIScale,
	}, capture.Image)
	if err != nil {
		fmt.Fprintf(stderr, "probe save frame: %v\n", err)
		return 1
	}

	payload := struct {
		Window desktop.WindowInfo `json:"window"`
		Frame  desktop.Frame      `json:"frame"`
	}{
		Window: capture.Window,
		Frame:  frame,
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		fmt.Fprintf(stderr, "probe output: %v\n", err)
		return 1
	}
	return 0
}

func buildServer(in io.Reader, out io.Writer, svc *service.Service) *rpc.Server {
	srv := rpc.NewServer(in, out)
	svc.SetLiveSink(func(ev live.Event) error {
		return srv.Notify(protocol.EventLiveEvent, ev)
	})
	rpcapi.Register(srv, svc)
	return srv
}
