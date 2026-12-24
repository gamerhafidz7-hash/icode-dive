# iCode Dive (`icodehq/icode-dive`) - Agent & Contributor Guide

iCode Dive is an open-source (Apache-2.0), voice-first, realtime computer-use harness built on a Go 1.26+ sidecar and a thin Node.js 24+ Electron shell.

## Architecture Boundaries

- **`sidecar/` (Go 1.26+)**: Owns the harness runtime, native desktop bridges, policy checks, approvals, Confirm Pill, Overlay, local task journal/history, realtime model clients, and JSON-RPC surface. Read [`docs/architecture.md`](docs/architecture.md) and [`docs/protocol.md`](docs/protocol.md) before changing the sidecar/RPC boundary.
- **`desktop/` (Node.js 24+, Electron)**: Thin UI shell for the floating Dive Bar, Console workspace, Overlay, and Confirm Pill. Interaction surfaces are excluded from model screenshots by default.
- **`agent-host/` (Node.js 24+, TypeScript)**: Independent local Agent Host service for coding-agent CLI detection, headless session/incarnation lifecycle, structured output parsing, and the profile-scoped authenticated socket protocol. It imports neither Electron nor the Go sidecar; see `docs/agent-host.md`.
- **Realtime-only loop**: Microphone audio, spoken replies, optional active-window frames, and policy-gated tool calls run through a single realtime model (Qwen-Omni-Realtime or Gemini Live). Legacy `whisper.cpp` and text-planning model paths have been removed; do not reintroduce them into runtime code.

## Trust Boundary & Security Rules

- Any change to capture scope, approval flow, tool schemas, JSON-RPC methods, storage paths, or key handling MUST be called out explicitly in the PR description and accompanied by matching updates in `docs/`.
- Never commit or paste API keys, tokens, private repository content, or personal screenshots.
- Keep pull requests narrowly scoped (one concern per PR) and branch from `master`.

## Verification Gates (from `CONTRIBUTING.md` & `.github/workflows/ci.yml`)

### Go Sidecar (`sidecar/`)
```bash
cd sidecar
gofmt -l .
go vet ./...
go test -race ./...
go build ./cmd/...
```

### Desktop Shell (`desktop/`)
```bash
cd desktop
npm ci
npm run typecheck
npm run build
```

## Local Fork Rules & Upstream Sync Workflow (`gamerhafidz7-hash/icode-dive`)

This local checkout carries custom integrations on top of `upstream` (`https://github.com/icodehq/icode-dive.git`):
- **Branch strategy:** Keep all custom work on `custom-dexter` (never commit directly to an unbranched dirty tree). Always commit local edits before running `git fetch upstream` / `git merge upstream/master` on a temporary sync branch.
- **Routine sync checklist:**
  1. `git status` — ensure clean working tree on `custom-dexter`.
  2. `git fetch upstream` — inspect `git log --oneline HEAD..upstream/master` and `git diff --stat HEAD..upstream/master`.
  3. Create a sync branch (`git checkout -b sync/upstream-vX.Y.Z`), run `git merge upstream/master`, and resolve conflicts carefully preserving the custom files listed below.
  4. Verify tests (`go test ./internal/tools ./internal/verify ./internal/live ./internal/service ./internal/desktop/windows`) and rebuild/redeploy sidecar (`npm --prefix desktop run build:sidecar` + copy to `desktop/release/win-unpacked/resources/sidecar/icode-dive-sidecar.exe` + restart `iCode Dive.exe` in the interactive Windows desktop session).
- **Protected local customizations (check carefully on every merge):**
  - `sidecar/internal/tools/dexter_act.go` (+ `dexter_act_test.go`): Dexter-1-0.8B ONNX WebSocket integration, 20s timeout, `defaultDexterMaxMicroSteps=4`, `complete`->`done` normalization, early stop on one-shot click/scroll, actual click coords (`click_norm_x`, `click_norm_y`, `cursor_norm_x`, `cursor_norm_y`).
  - `sidecar/internal/live/providers/local.go` (+ `local_test.go`): OpenAI-compatible Local/Colab adapter (`gemma-4-12b-it`, 16 kHz PCM16 voice input, `AudioOut: false`, `VideoModeFrames` 1 frame, `enable_thinking` & `reasoning_content` parsing).
  - `sidecar/internal/live/tool_bridge.go` (+ `tool_reliability_test.go`): Honest `StatusUnverified` on `VerdictContradicted`, parallel `dexter_act` rejection via `pendingDexter`, repeat-coordinate warning (`[REPEAT_COORDS]`), and one-shot `click(target.point)` fallback after Dexter failure/contradicted/repeat.
  - `sidecar/internal/desktop/windows/bridge_windows.go`: Allow read-only capture/interaction for Windows Desktop (`progman`, `workerw`) and Taskbar (`shell_traywnd`, `shell_secondarytraywnd`) without `SetForegroundWindow`.
  - `sidecar/internal/service/live.go`: Passive-screen anti-prompt-injection rule and Dexter-1 visual control instructions.
  - `desktop/src/shared/settings.ts` (+ `desktop/dist/shared/settings.js`): Default `contentProtection: false` (anti-screenshot disabled).
  - `desktop/src/main/settings.ts`: Passes `--dexter-timeout` (default `20s`) to sidecar.
  - `desktop/src/renderer/LocalRuntimeCard.tsx` (+ `SettingsView.tsx`, `localRuntime*.ts`): Local/Colab + Dexter configuration UI.
- **Safety note:** Never commit API keys, tokens, or `settings.json` secrets. Always check `settings.json` has a valid `http://...` URL in `localBaseUrl` (not a token) and `contentProtection: false` when running local tests.

## Active Roadmap / Pending Implementation Plan (Do Not Lose Track)

1. **Upstream sync (`v0.5.8` -> `v0.5.12`):** Safely merge `upstream/master` (`f26e139`, `9015932`, `c3e291b`, `43e6e21`, `08e5fd5`) while keeping all Dexter, Gemma local adapter, anti-prompt-injection, taskbar, and `contentProtection: false` changes intact.
2. **Gemma 4 12B (`local`) tool reliability:** Eliminate repeated `act(steps:[...])` schema rejections in `local` mode so Gemma calls `click` / `dexter_act` / `type` directly and keeps vision ON (`MaxImages: 1`).
3. **Low thinking for speed + visibility:** Add `reasoning_effort: "low"` (or concise thinking prompt) in `local.go` and surface `reasoning_content` from the planner so thoughts are visible during debugging.
4. **Initiative / anti-early-stop rule:** Strengthen `defaultLiveInstructions` in `sidecar/internal/service/live.go` so multi-step goals do not stop or hand control back after an intermediate screen change.
5. **Debugger & Settings UI cleanup:** Add a clear monitoring/debug view showing `User Input -> Planner Thought -> Tool Call -> Dexter Actual Click Coords -> Verifier Status`, and clearly separate Gemini Live settings from Local/Colab + Dexter settings in `SettingsView.tsx`.
6. **Live benchmark (Gemma + Dexter):** Test Gemma via user's GUI LLM (so TPS is visible) + Dexter ONNX (`ws://127.0.0.1:8765/ws`) to separate planner errors from Dexter 0.8B click errors.
