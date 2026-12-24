package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	Version       = "0.5.12"
	BridgeAuto    = "auto"
	BridgeMock    = "mock"
	BridgeFixture = "fixture"
	BridgeWindows = "windows"
	BridgeLinux   = "linux"
	BridgeMacOS   = "macos"

	PolicyDryRun = "dry-run"
	PolicyReview = "review"
	PolicyAuto   = "auto"

	ClarifyOff     = "off"
	ClarifyShadow  = "shadow"
	ClarifyEnforce = "enforce"

	GroundingOff     = "off"
	GroundingPrefer  = "prefer"
	GroundingRequire = "require"

	DefaultLocalBaseURL        = "http://127.0.0.1:11435/v1"
	DefaultLocalModel          = "gemma-4-12b-it"
	DefaultLocalAudioMode      = "stt_gemini"
	DefaultLocalSTTModel       = "gemini-transcribe-1"
	DefaultDexterWSURL         = "ws://127.0.0.1:8765/ws"
	DefaultDexterTimeout       = 20 * time.Second
	DefaultDexterMaxMicroSteps = 4
	DefaultDexterMaxRounds     = 8
)

// Features controls safety mechanisms that can be disabled for evaluation
// ablation. Production defaults enable all of them.
type Features struct {
	StaleCheck bool
	Verifier   bool
	Fencing    bool
	RiskGate   bool
}

func DefaultFeatures() Features {
	return Features{StaleCheck: true, Verifier: true, Fencing: true, RiskGate: true}
}

// ParseDisabledFeatures returns the default feature set with the named
// features disabled.
func ParseGroundingMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", GroundingPrefer:
		return GroundingPrefer, nil
	case GroundingRequire:
		return GroundingRequire, nil
	case GroundingOff:
		return GroundingOff, nil
	default:
		return "", fmt.Errorf("unknown grounding mode %q (want off, prefer, or require)", raw)
	}
}

func ParseDisabledFeatures(raw string) (*Features, error) {
	features := DefaultFeatures()
	for _, part := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		switch name {
		case "stale":
			features.StaleCheck = false
		case "verifier":
			features.Verifier = false
		case "fencing":
			features.Fencing = false
		case "risk":
			features.RiskGate = false
		default:
			return nil, fmt.Errorf("unknown feature %q (want stale, verifier, fencing, or risk)", name)
		}
	}
	return &features, nil
}

// Config is the minimal sidecar configuration exposed over RPC.
type Config struct {
	Version string `json:"version"`
	Bridge  string `json:"bridge,omitempty"`
	Policy  string `json:"policy"`

	MaxDuration       time.Duration `json:"-"`
	MaxActions        int           `json:"-"`
	MinActionInterval time.Duration `json:"-"`
	ApprovalTimeout   time.Duration `json:"-"`
	DataDir           string        `json:"-"`

	Features *Features `json:"-"`

	GroundingURL           string        `json:"-"`
	GroundingModel         string        `json:"-"`
	GroundingAPIKeyEnv     string        `json:"-"`
	GroundingTimeout       time.Duration `json:"-"`
	GroundingMinConfidence float64       `json:"-"`
	GroundingMaxWidth      int           `json:"-"`
	GroundingMode          string        `json:"-"`

	ClarifyGate      string        `json:"-"`
	ClarifyURL       string        `json:"-"`
	ClarifyModel     string        `json:"-"`
	ClarifyAPIKeyEnv string        `json:"-"`
	ClarifyTimeout   time.Duration `json:"-"`

	LocalBaseURL        string        `json:"-"`
	LocalModel          string        `json:"-"`
	LocalThinking       bool          `json:"-"`
	LocalAudioMode      string        `json:"-"`
	LocalSTTModel       string        `json:"-"`
	DexterWSURL         string        `json:"-"`
	DexterTimeout       time.Duration `json:"-"`
	DexterMaxMicroSteps int           `json:"-"`
	DexterMaxRounds     int           `json:"-"`
	DexterForAll        bool          `json:"-"`
}

func featureDefaults() *Features {
	f := DefaultFeatures()
	return &f
}

func Default() Config {
	return Config{
		Version:                Version,
		Bridge:                 BridgeAuto,
		Policy:                 PolicyReview,
		MaxDuration:            30 * time.Minute,
		MaxActions:             50,
		MinActionInterval:      250 * time.Millisecond,
		ApprovalTimeout:        5 * time.Minute,
		DataDir:                DefaultDataDir(),
		Features:               featureDefaults(),
		GroundingAPIKeyEnv:     "ICODE_DIVE_GROUNDING_API_KEY",
		GroundingTimeout:       20 * time.Second,
		GroundingMinConfidence: 0.55,
		GroundingMaxWidth:      1280,
		GroundingMode:          GroundingPrefer,
		ClarifyGate:            ClarifyEnforce,
		ClarifyAPIKeyEnv:       "ICODE_DIVE_CLARIFY_API_KEY",
		ClarifyTimeout:         3 * time.Second,
		LocalBaseURL:           DefaultLocalBaseURL,
		LocalModel:             DefaultLocalModel,
		LocalThinking:          false,
		LocalAudioMode:         DefaultLocalAudioMode,
		LocalSTTModel:          DefaultLocalSTTModel,
		DexterWSURL:            DefaultDexterWSURL,
		DexterTimeout:          DefaultDexterTimeout,
		DexterMaxMicroSteps:    DefaultDexterMaxMicroSteps,
		DexterMaxRounds:        DefaultDexterMaxRounds,
	}
}

func DefaultDataDir() string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "iCode Dive")
	}
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "iCode Dive")
	}
	return filepath.Join(os.TempDir(), "iCode Dive")
}
