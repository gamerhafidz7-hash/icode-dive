# Rencana Modifikasi `icode-dive` (v0.5.8): Local Planner `Gemma 4 12B` + Mouse Executor `Dexter-1 0.8B`

> **Dokumen handoff untuk AI/developer sesi baru.** Berisi arsitektur target, hasil audit codebase `icode-dive`, daftar file yang harus disentuh, gotcha teknis penting, serta urutan eksekusi dan pengujian. Dokumen ini sengaja **tidak berisi kode implementasi detail** agar AI pelaksana dapat menulis kode sesuai konvensi terbaru repository saat bekerja.

---

## 1. Ringkasan Tujuan & Klarifikasi Model

### Tujuan
Mengganti ketergantungan pada API cloud `Gemini Live` (yang terbatas kuota free tier dan sering salah klik karena tidak punya model grounding aktif secara default) dengan stack **100% lokal** di dalam harness `icode-dive`:
- **Otak / Planner + Native Vision + Native Audio Input:** **`google/gemma-4-12B-it`** (arsitektur *Unified / Encoder-Free*, Apache 2.0) dijalankan lokal via **`llama-server`** (`llama.cpp`) atau **`vLLM`**.
- **Tangan / Mata Mouse (VLA Executor):** **`SteelmanLabs/Dexter-1-0.8B`** (Apache 2.0) dijalankan via **`dexter-server`** (atau opsi akselerator **`WaveCut/Dexter-1-0.8B-NInfer-all`** yang kompatibel protokol).
- **Tetap mempertahankan seluruh guardrail `icode-dive`:** `ToolBridge`, `policy.Engine`, `Confirm Pill` (approval), `sceneFresh` check, `verifier`, `loopGuard`, `clarification` gate, `act` batching, jurnal/replay, dan delegasi coding `dispatch_harness_task`.

### Klarifikasi Penting Penamaan Model
- User sempat menulis `"gema-412b-it"` → yang dimaksud adalah **`google/gemma-4-12B-it`** (`Gemma4UnifiedForConditionalGeneration`).
- User sempat menulis `"dexter-x"` → per Desember 2026 **tidak ada rilis resmi bernama `Dexter-X`** dari Steelman Labs. Model resmi yang ada adalah **`SteelmanLabs/Dexter-1-0.8B`** (repo: `Steelman-Labs/dexter`, berbasis `Hcompany/Holo-3.1-0.8B` / `Qwen 3.5 0.8B`). Konfirmasi ulang ke user bila ia merujuk ke fork/alias internal tertentu.

---

## 2. Fakta Kunci Tentang Kedua Model

### A. `google/gemma-4-12B-it` (Planner Lokal)
- **Arsitektur:** Dense 12B *encoder-free unified* — potongan gambar dan frame audio 16 kHz masuk langsung ke backbone LLM tanpa tower encoder vision/audio terpisah → latensi multimodal lebih rendah dan hemat memori.
- **Modalitas:**
  - **IN:** Teks, gambar, video (frame), dan **audio native** (klip ≤30 detik per request).
  - **OUT:** Teks dan *native function/tool calling*. **Tidak ada speech output / TTS native.**
- **Bahasa:** Pre-trained 140+ bahasa; dukungan **Bahasa Indonesia** baik untuk memahami suara & membalas teks.
- **Ukuran & VRAM (estimasi Q4):**
  - `unsloth/gemma-4-12b-it-GGUF:UD-Q4_K_XL`: ~7,1 GB + ~0,2 GB `mmproj` → total runtime ≈ **9,1 GB VRAM** (plus KV cache sesuai context).
  - Ideal untuk GPU **16 GB+ VRAM** (atau unified memory ≥16–24 GB) saat dijalankan bersama Dexter-1 (~2–3 GB).
- **Mode *Thinking* (SANGAT PENTING):**
  - Gemma 4 adalah *thinking model* secara default. Jika tidak dimatikan, jawaban bisa masuk ke `reasoning_content` sementara `content` kosong dan latensi membengkak.
  - **Default di `llama-server`:** kirim `chat_template_kwargs: {"enable_thinking": false}` (atau flag server `--chat-template-kwargs '{"enable_thinking":false}'`).
  - Aktifkan `enable_thinking: true` **hanya** saat error recovery / tugas sulit bila diperlukan.
- **Catatan Runtime:**
  - **`llama-server` (`llama.cpp`)** adalah pilihan lintas-OS terbaik (CUDA/Vulkan/Metal) untuk `gemma-4-12B-it` karena mendukung `/v1/chat/completions` dengan `image_url`, `input_audio`, tool calling (`--jinja`), dan file `mmproj`.
  - Pastikan versi `llama.cpp` yang dipakai sudah mendukung routing `input_audio` untuk Gemma 4 Unified (bug lama di build awal 2026 sempat mengembalikan HTTP 500 untuk `input_audio`).
  - **Hindari mengandalkan Ollama** untuk audio input Gemma 4 kecuali sudah diverifikasi di versi terpasang (isu dukungan audio Gemma 4 di Ollama belum stabil).
  - Format audio OpenAI-compatible di `llama-server`: `type: "input_audio"` dengan `input_audio: { data: "<base64>", format: "wav" }` dalam format **16 kHz mono PCM16 WAV**.

### B. `SteelmanLabs/Dexter-1-0.8B` (VLA Mouse Executor)
- **Bukan model grounding koordinat statis.** Dexter-1 adalah model *Vision-Language-Action (VLA)* yang membaca instruksi pendek + frame terbaru + frame 200 ms sebelumnya + crop di sekitar kursor + histori mouse 2 detik terakhir, lalu langsung menggerakkan mouse (`move`, `hold`/drag, `click`, `double click`, `right click`, `scroll up`, `scroll down`) dan mengembalikan status (`in progress` / `done` / `impossible`).
- **Batasan:**
  - **Tidak mengetik keyboard** dan **tidak melakukan perencanaan panjang / error recovery**.
  - Butuh GPU yang cukup kencang untuk kualitas gestur baik (pada kelas RTX 4090 sekitar ~90–133 ms/step di server PyTorch; pada CPU saja ~9 detik/step sehingga tidak layak untuk gestur mulus).
  - Estimasi VRAM kecil: ~2–3 GB (BF16/INT8).
- **Protokol Server:**
  - Server resmi: `uv run dexter-server serve --host 127.0.0.1 --port 8765 --device cuda:0` (WebSocket: `ws://127.0.0.1:8765/ws`).
  - Protokol wire menggunakan spesifikasi **`vla_protocol` (v106+) berbasis binary MessagePack over WebSocket** dari repo `Steelman-Labs/dexter` — **bukan** JSON OpenAI `/v1/chat/completions`.
  - **Wajib:** AI pelaksana harus membaca spesifikasi wire schema langsung dari repo `Steelman-Labs/dexter` (jangan menebak nama field MessagePack).
- **Opsi Akselerator (Desember 2026):**
  - **`WaveCut/Dexter-1-0.8B-NInfer-all`** (`ninfer-serve`, RTX 3090/4090/5090) berbicara dengan protokol WebSocket `dexter-server` yang sama, memangkas latensi step secara drastis (contoh di RTX 3090 INT8: ~29,6 ms frame baru, ~17,2 ms kursor bergerak, ~5,2 ms diam) dan juga menyediakan endpoint `POST /v1/step`.
- **Catatan Bahasa:**
  - Percakapan dengan user tetap **Bahasa Indonesia**, namun instruksi pendek yang dikirim Gemma 4 ke Dexter-1 sebaiknya dalam **Bahasa Inggris ringkas** (mis. `"Click the Apply button"`, `"Scroll down on the main pane"`), karena distribusi training Dexter-1 berfokus pada instruksi mouse singkat berbahasa Inggris.
- **Catatan OS (Windows):**
  - Jika user memakai Windows, cek dukungan client/worker `dexter-windows` di `Steelman-Labs/dexter` atau opsi menjalankan `dexter-server` di **WSL2 (CUDA)** dan menggerakkan kursor dari sisi Windows native (pola yang juga dipakai komunitas seperti `windows-computer-use-mcp` / `Touchdown`).

---

## 3. Prinsip Pembagian Tugas di Runtime

1. **Accessibility-first (jika tersedia):** Jika `observe` mengembalikan tabel elemen UI (`e1`, `e2`, ...), tetap utamakan `target.element_id` untuk klik/fokus yang instan dan 100% akurat tanpa inferensi tambahan.
2. **Mouse visual / drag / scroll presisi / elemen tanpa accessibility ID:** Delegasikan ke tool baru **`dexter_act(instruction, timeout_ms, expected_effect)`**.
3. **Keyboard & navigasi langsung:** Tetap gunakan `type`, `press`, `open_app` (by name), `open_url`, `list_windows`, `focus_window` bawaan sidecar.
4. **Tugas coding / terminal:** Tetap gunakan `dispatch_harness_task` (Agent Host) — jangan mengklik IDE piksel demi piksel.
5. **Ambiguitas / pertanyaan murni:** Tetap jawab langsung dari frame terbaru atau panggil `ask_clarification` tanpa menyentuh desktop.

---

## 4. Arsitektur Target & Alur Data

```text
[Electron UI: Dive Bar / Console / Overlay / Confirm Pill]
        │  (JSON-RPC 2.0 over NDJSON stdio)
        ▼
[Go Sidecar: service.Service + live.Manager]
        ├── FrameScheduler (active window capture → JPEG in-memory → dedup SHA-256)
        ├── Audio Input Stream (PCM16 mono 16 kHz, 20 ms frames)
        │
        ├── live/providers/local.go  (Adapter + Session + ApprovalModeSession)
        │       ├── Local VAD (detect speech start/end, max clip ≤30 s)
        │       ├── Wrap PCM16 → 16 kHz mono WAV (44-byte header)
        │       ├── Keep ONLY latest JPEG frame (overwrite, never queue stale frames)
        │       └── HTTP POST /v1/chat/completions (enable_thinking: false default)
        │                 │
        │                 ▼
        │       [llama-server: google/gemma-4-12B-it + mmproj]
        │                 │ (text + tool calls)
        │                 ▼
        │       (Optional) Local TTS (e.g. OmniVoice 0.6B for ID) → EventOutputAudio
        │
        └── live/ToolBridge (serial worker, generation fencing)
                ├── Validate schema + normalizeToolInput
                ├── clarification gate & loopGuard (2x no-change limit)
                ├── policy.Engine (dry-run / review / auto + destructiveReason!)
                ├── sceneFresh preflight & Confirm Pill approval wait (+ drift check)
                ├── Tools:
                │     ├── observe / observe_region / wait_for_change / list_windows / focus_window
                │     ├── type / press / open_app / open_url / act (batch up to 8 steps)
                │     ├── click / scroll / drag (element_id or optional grounding fallback)
                │     ├── dispatch_harness_task / resolve_harness_choice / etc.
                │     └── dexter_act  ──(WebSocket vla_protocol / MessagePack)──►
                │                           [dexter-server / ninfer-serve: Dexter-1 0.8B]
                │                           (drives cursor directly over live frames)
                ├── Post-action CaptureNow + diff + verifier.Assess
                └── Journal / Replay (runs/<id>/journal.jsonl)
```

---

## 5. Peta Codebase `icode-dive` Saat Ini (Hasil Audit)

Semua file berikut sudah diperiksa dan menjadi landasan rencana ini:

| File | Peran & Temuan Penting |
|---|---|
| `sidecar/internal/live/provider.go` | Interface sangat ringkas: `Adapter` (`Info`, `Open`), `Session` (`SendAudio`, `SendFrame`, `SendText`, `SendToolResult`, `Interrupt`, `Close`), dan opsional `ApprovalModeSession` (`SetApprovalPending(bool)`). |
| `sidecar/internal/live/types.go` | Mendefinisikan `Event`, `AudioFrame` (PCM16 mono 16 kHz), `ImageFrame` (JPEG), `ToolResult`, `Config` (sudah punya `BaseURL`, `Grounder`, `DefinitionOptions`), `Capabilities` (`MaxFPS`, `VADModes`, `VideoMode`). |
| `sidecar/internal/live/manager.go` | Mengelola maksimal 1 sesi aktif. `AppendAudio` sudah non-blocking (drop frame terlama jika queue 64 penuh). Memanggil `scheduler.CaptureNow` sebelum `SendText`. Menghubungkan `EventApprovalRequest` ke `SetApprovalPending(true)`. |
| `sidecar/internal/live/runtime.go` | Meneruskan `deps.Grounder` (bisa di-override `cfg.Grounder`) dan `cfg.DefinitionOptions` ke `tools.ToolEnv`. Menjalankan `FrameScheduler` dan `ToolBridge`. Mencatat event ke `journal.jsonl`. |
| `sidecar/internal/live/frame_scheduler.go` | Capture jendela aktif, encode JPEG in-memory, dedup SHA-256 (heartbeat 5 detik), `acquireSendSlot` skip frame saat sibuk kecuali `force=true`. |
| `sidecar/internal/live/media/frame.go` | `DefaultMaxDimension = 1280`, `DefaultQuality = 70`. Tidak perlu batas 256 KB seperti Qwen Cloud pada adapter lokal. |
| `sidecar/internal/live/tool_bridge.go` | Antrean serial dengan fencing `generation`, `sceneFresh` (ID/Rect/DPI/aspect ratio + thumbnail drift `0.01`), `loopGuard` (blok setelah 2 aksi identik tanpa perubahan), `clarification` gate, `malformedCallLimit = 3`, `normalizeToolInput` (unwrap double-encoded JSON/code fence/array tunggal), `verifier` + `applyVerdictToResult`, `CaptureNow` otomatis setelah side-effect/observe. **`screenDependentTools`** harus diupdate! |
| `sidecar/internal/live/act.go` | Batch hingga 8 langkah tool per giliran model. **`actAllowedTools`** harus diupdate! |
| `sidecar/internal/live/providers/gemini.go` | Contoh adapter paling bersih (~450 baris). `MaxFPS: 1`, `VADModes: ["auto"]`. |
| `sidecar/internal/live/providers/qwen.go` | Penuh workaround khusus Alibaba Cloud (`qwenSilenceFrameSize = 640`, batas base64 `256 KB`, ACK `conversation.item.created`, `qwenRepairTruncatedArguments`). **Jangan numpang `qwen.go` untuk model lokal.** Bisa dijadikan referensi implementasi `ApprovalModeSession` dan handling interrupt. |
| `sidecar/internal/live/providers/doubao.go` | Referensi tambahan; tidak mendukung `SendText`. |
| `sidecar/internal/grounding/grounding.go` | Interface `Grounder` (`Locate(ctx, Request) (Result, error)`) dengan koordinat ternormalisasi `0..1000`. |
| `sidecar/internal/grounding/openai.go` | Grounder OpenAI-compatible dengan cache SHA-256 (20 dtk), dedup inflight, crop ROI, fail-closed `minConfidence = 0.55`. Meminta JSON ketat `{found, point, bounds, confidence, label}`. **Tidak cocok langsung untuk protokol Dexter-1**, tapi bisa tetap dipakai sebagai fallback jika menjalankan model grounding statis seperti `Holo-3.1-4B`. |
| `sidecar/internal/tools/target.go` | Mendukung `element_id`, `point`, `bounds`, `query`, `frame_id`, `roi`. Saat `GroundingRequireQuery: true`, properti `point` dan `bounds` otomatis disembunyikan dari schema `click`/`scroll`/`drag`. Mempunyai `validateTargetStillFresh` (diff patch 48×48 piksel). |
| `sidecar/internal/tools/actions.go` | Shared helper `validateActiveObservation`, `executeAndObserveReported`, `capturePostAction`, `ErrUserTakeover` → `StatusCancelled`. Catatan kecil: `TypeTool` dan `PressTool` masih memanggil `targetSchema(DefinitionOptions{})` (belum meneruskan `opts`). |
| `sidecar/internal/tools/elements.go` | Normalisasi maksimal 150 elemen accessibility (`e1..e150`), menyensor field `Sensitive`, dan revalidasi `findElementMatch`. |
| `sidecar/internal/tools/registry.go` & `tool.go` | Registrasi tool dan `ToolOptionsProvider`. |
| `sidecar/internal/policy/policy.go` | **`IsSideEffect`** default `true` untuk tool baru (bagus!). **Gotcha keamanan:** **`destructiveReason()`** hanya memeriksa `case "click", "scroll", "drag", "move":` pada key `"query"` dan `"expected_effect"`. Wajib tambah `case "dexter_act":`! |
| `sidecar/internal/service/service.go` | Mendaftarkan semua tool ke `tools.NewRegistry(...)`. Membuat `live.NewRegistry()` kosong (adapter asli didaftarkan di luar `service/`, kemungkinan `cmd/`). **`groundingForSession`** hanya auto-enable grounder untuk provider `"qwen"` — itulah sebabnya Gemini Live default-nya tidak punya grounder dan sering salah klik! |
| `sidecar/internal/service/live.go` | Menyimpan `defaultLiveInstructions` dan mengisi `cfg.Tools`, `cfg.Grounder`, `cfg.DefinitionOptions`. |

---

## 6. File yang Harus Diinspeksi AI Pelaksana di Awal Sesi

Sebelum menulis kode, periksa dulu bagian repository yang belum diaudit di dokumen ini:
1. **`sidecar/cmd/...`** — lokasi pemanggilan `RegisterLiveAdapter` (`NewGeminiAdapter`, `NewQwenAdapter`, `NewDoubaoAdapter`) dan flags/env startup.
2. **`sidecar/internal/config/...`** — struct `config.Config`, default values, env parsing, dan penyimpanan konfigurasi UI.
3. **`sidecar/internal/desktop/...`** — kontrak `desktop.Bridge`, `CaptureRequest`, `CaptureResult`, `CursorLocator`, `WindowInfo` (DPI mapping, exclude overlay dari capture, mekanisme `ErrUserTakeover`).
4. **`sidecar/internal/protocol/...`** & handler JSON-RPC — jika ingin menambah konfigurasi/status baru yang dikirim ke UI.
5. **`sidecar/internal/clarification/...`** — cek apakah `clarification.NewOpenAI` langsung bisa diarahkan ke `llama-server` lokal bila diinginkan.
6. **UI Electron (halaman Settings / Provider selector)** — jika ingin opsi provider `"local"` dan konfigurasi endpoint Gemma 4 + Dexter-1 muncul di dropdown UI.
7. **Repo eksternal `Steelman-Labs/dexter`** — baca spesifikasi exact `vla_protocol` (binary MessagePack WebSocket), cara inisialisasi sesi, format frame/timestamp/cursor history, response status (`in progress` / `done` / `impossible`), serta cara build/run client di OS user.

---

## 7. Rencana Implementasi Bertahap

### Phase 0 — Verifikasi & Siapkan Runtime Lokal (Di Luar Go Sidecar)
1. **Jalankan `gemma-4-12B-it`** lewat `llama-server` (direkomendasikan) pada port lokal (mis. `127.0.0.1:8080`):
   - Pastikan file model GGUF (`UD-Q4_K_XL` / `Q4_K_M`) **dan** `mmproj` keduanya termuat (cek log server memuat dukungan vision & audio).
   - Aktifkan `--jinja` untuk chat template & tool calling.
   - Uji 3 permintaan `curl` ke `/v1/chat/completions`:
     1. Teks + `enable_thinking: false` (pastikan balasan di `content`, bukan kosong/`reasoning_content`).
     2. Gambar screenshot (`image_url` base64 JPEG).
     3. Audio 16 kHz mono WAV Bahasa Indonesia (`input_audio`) + verifikasi transkrip/pemahaman.
     4. Tool calling sederhana dengan JSON schema.
2. **Jalankan `Dexter-1 0.8B`**:
   - Jalankan `dexter-server` (`127.0.0.1:8765`, `--device cuda:0`) atau `WaveCut/Dexter-1-0.8B-NInfer-all` jika GPU NVIDIA RTX 30/40/50 series.
   - Verifikasi satu aksi mouse percobaan pada jendela uji aman (bukan aplikasi sensitif).
3. **Verifikasi headroom VRAM & suhu:** pastikan total VRAM Gemma 4 12B + KV cache + Dexter-1 tidak memicu offload berlebihan ke RAM/CPU.

### Phase 1 — Konfigurasi & Registrasi Provider `local`
1. Tambahkan field konfigurasi opsional di `config.Config` (dan env var sesuai pola repo `ICODE_DIVE_*`):
   - Endpoint & nama model planner lokal (default `http://127.0.0.1:8080/v1`, model alias).
   - Flag toggle *thinking* (default `false`; opsional fallback `true` saat recovery).
   - Endpoint WebSocket Dexter-1 (mis. `ws://127.0.0.1:8765/ws`), timeout default per instruksi, dan max steps per panggilan `dexter_act`.
   - Opsi konfigurasi VAD lokal (threshold energi/Silero, silence end-of-turn ms, max clip ≤30 s).
   - Opsi resolusi/kualitas capture untuk mode lokal (evaluasi menaikkan dari `1280/Q70` bila VRAM & latensi mengizinkan).
   - Opsi endpoint TTS lokal (opsional; fase lanjutan).
2. Daftarkan `liveproviders.NewLocalAdapter()` di tempat adapter lain didaftarkan (`cmd/`).

### Phase 2 — Implementasi Adapter `live/providers/local.go`
Buat file baru `sidecar/internal/live/providers/local.go` yang mengimplementasikan `live.Adapter`, `live.Session`, dan `live.ApprovalModeSession` (tanpa bergantung pada `qwen.go` atau `gemini.go`):
1. **`Info()` / `Capabilities`:**
   - ID: `"local"`, Name: `"Local (Gemma 4 12B)"`.
   - `AudioInRates: []int{16000}`, `VideoMode: live.VideoModeFrames`, `VADModes: []string{"local"}`, `ToolCalling: true`.
   - `AudioOut`: `false` untuk MVP (atau `true` hanya jika plugin TTS lokal diaktifkan).
   - `MaxFPS`: sesuaikan realistis (mis. `1` atau `2` untuk capture terbaru — ingat frame hanya disimpan, tidak di-push ke LLM setiap detik).
2. **Manajemen Frame (`SendFrame`):**
   - Simpan **hanya 1 frame JPEG terbaru** (overwrite mutex-protected). Jangan menumpuk antrean frame ke LLM lokal.
3. **Manajemen Audio & VAD (`SendAudio`):**
   - Buffer incoming 16 kHz mono PCM16 frames.
   - Jalankan VAD lokal (mulai dari VAD ringan / WebRTC / energi+hangover yang bisa diganti Silero VAD) untuk mendeteksi awal & akhir ucapan.
   - Batasi durasi klip ≤ **30 detik** (batas audio Gemma 4).
   - Bungkus raw PCM16 menjadi **WAV 16 kHz mono** (header RIFF 44 byte di memori, tanpa menyentuh disk).
   - Hormati `SetApprovalPending(true)`: saat menunggu approval Confirm Pill, tetap izinkan transkripsi/deteksi kata konfirmasi jika diperlukan, tetapi **tahan** pengiriman turn tool-calling baru ke planner sampai flag di-reset `false`.
4. **Loop Percakapan & Riwayat Pesan:**
   - Pertahankan sliding window riwayat pesan terstruktur (system prompt + turn user/assistant + tool call/result) dengan pemangkasan gambar lama (hanya sertakan 1–2 frame JPEG terbaru dalam request aktif agar KV cache/VRAM hemat dan latensi rendah!).
   - Setiap request ke `/v1/chat/completions` default memakai `chat_template_kwargs.enable_thinking = false`.
   - Saat user menekan/mengirim teks (`SendText`) atau ucapan selesai (VAD end-of-turn): kirim `input_audio` (atau teks) + frame JPEG terbaru + `tools` definitions.
   - Saat `SendToolResult` diterima: kirim hasil tool kembali ke percakapan agar planner memutuskan langkah selanjutnya atau menutup giliran dengan balasan ringkas.
   - Emit normalized `live.Event` secara akurat (`EventInputTranscript` bila ada, `EventOutputText`, `EventToolCall`, `EventTurnEnd`, `EventError`).
5. **Cancellation & Barge-in (`Interrupt`, `Close`):**
   - Gunakan `context.WithCancel` per in-flight HTTP request agar `Interrupt()` langsung membatalkan inferensi `llama-server` yang sedang berjalan dan mencegah tool call basi masuk ke `ToolBridge`.
   - Catatan: selalu tangani kasus output tool call yang dibungkus markdown/JSON string (meski `ToolBridge` sudah punya `normalizeToolInput`, tetap pastikan parser OpenAI `tool_calls` bersih).
6. **Opsional — TTS Lokal (Fase Lanjutan):**
   - Jika user menginginkan balasan suara Bahasa Indonesia, tambahkan modul TTS terpisah (mis. `OmniVoice` 0.6B) yang mengubah `EventOutputText` final menjadi PCM16 24 kHz → `EventOutputAudio`.

### Phase 3 — Implementasi Tool `sidecar/internal/tools/dexter_act.go`
**Rekomendasi utama:** Jangan memaksa Dexter-1 masuk ke kontrak `grounding.Grounder` (karena itu mematikan fitur gerak kontinu, drag, hold, dan scroll reaktifnya). Buat tool khusus **`dexter_act`**:
1. **Schema input:**
   - `instruction` (string, wajib, max ~200 char): instruksi mouse singkat dalam bahasa Inggris (mis. `"Click the Apply button"`, `"Drag the volume slider to 75%"`, `"Scroll down in the chat pane"`).
   - `timeout_ms` (integer, opsional, default mis. `8000`, range aman mis. `1000..25000`).
   - `expected_effect` (string, opsional, max 300 char): dipakai oleh `verifier` dan `policy.destructiveReason`.
2. **Sifat tool:** `Idempotent() = false`.
3. **Alur `Execute`:**
   - Jalankan `validateActiveObservation(ctx, env)` dan simpan baseline (`Thumbnail` + `Image`) sebelum eksekusi (mengikuti pola `executeAndObserveReported` di `tools/actions.go` agar kebal race condition dengan `FrameScheduler`).
   - Kirim `ActionReport` awal untuk UI overlay (jika sesuai).
   - Hubungkan/gunakan ulang client WebSocket ke `dexter-server` (`ws://127.0.0.1:8765/ws`) sesuai spesifikasi `vla_protocol` dari `Steelman-Labs/dexter`.
   - **Penting soal pembatalan / takeover:** pantau `ctx.Done()` (untuk `Interrupt()`/`Stop()`) **dan** deteksi pergerakan mouse manusia (`ErrUserTakeover`) agar Dexter-1 segera melepas kontrol mouse dan mengembalikan `StatusCancelled` dengan pesan instruksi berhenti.
   - Jangan membiarkan Dexter-1 berjalan melewati batas `timeout_ms` atau batas langkah maksimum.
   - Tangani hasil status:
     - `done` → lakukan `capturePostAction` (poll stabilisasi), kembalikan `OK: true`, `Frame`, `Window`, `Snapshot`, `Changed`, `ChangeRatio`.
     - `impossible` → kembalikan `OK: false` (`StatusFailed` atau pesan jelas) agar planner Gemma 4 melakukan error recovery (mis. `observe`, `scroll`, atau `ask_clarification`).
   - Pastikan semua interaksi Dexter-1 tetap membatasi area / memvalidasi `window.ID` aktif bila memungkinkan, dan **tidak** mengklik jendela UI `icode-dive` sendiri.

*(Catatan opsi alternatif: jika user ternyata juga ingin fallback koordinat statis untuk `click`/`scroll`/`drag` via `target.query`, jalankan model grounding kecil seperti `Holo-3.1-4B` di `grounding.OpenAI`, atau jadikan `grounding.Grounder` dimatikan dengan `GroundingMode = "off"` saat semua aksi mouse sudah memakai `dexter_act`.)*

### Phase 4 — Patch Integrasi Wajib di Harness
Checklist tepat 5+1 lokasi:
1. **`sidecar/internal/live/tool_bridge.go`**
   - Tambahkan `"dexter_act": true` pada map `screenDependentTools`.
2. **`sidecar/internal/live/act.go`**
   - Tambahkan `"dexter_act": true` pada map `actAllowedTools` (agar planner dapat mem-batch mis. `dexter_act("click search input")` → `type("...")` → `press(["enter"])` dalam 1 giliran!).
3. **`sidecar/internal/policy/policy.go` (WAJIB — KEAMANAN!)**
   - `IsSideEffect("dexter_act")` sudah otomatis `true` (masuk `default:`).
   - Di `destructiveReason()`, tambahkan `case "dexter_act":` dan periksa key **`"instruction"`** serta **`"expected_effect"`** dengan `containsDestructiveToken(..., destructiveWords)`. Tanpa patch ini, mode `auto` bisa mengeksekusi aksi berbahaya seperti `"Click delete account"` tanpa Confirm Pill!
   - Evaluasi pula apakah perlu menambahkan padanan kata destruktif Bahasa Indonesia ringan bila planner kadang mengisi `expected_effect` dalam Bahasa Indonesia (mis. `hapus`, `kirim`, `bayar`, `beli`, `izinkan`).
4. **`sidecar/internal/service/service.go`**
   - Daftarkan `tools.DexterActTool{...}` di `tools.NewRegistry(...)`.
   - Evaluasi `groundingForSession`: atur eksplisit apakah untuk provider `"local"` grounding statis dimatikan (`off`) atau memakai fallback `GroundingURL`.
5. **`sidecar/internal/service/live.go`**
   - Perbarui `defaultLiveInstructions` khusus saat provider `"local"` / `dexter_act` aktif:
     - Jelaskan pemisahan tugas: *tetap prefer `target.element_id` jika tabel accessibility sudah akurat*; untuk klik visual/drag/scroll, **panggil `dexter_act` dengan `instruction` pendek berbahasa Inggris**; untuk ketik/shortcut gunakan `type`/`press`.
     - Tegaskan balasan ke user tetap mengikuti bahasa user (**Bahasa Indonesia**), ringkas, dan tidak menebak koordinat `point` secara manual.
     - Jika `dexter_act` mengembalikan `impossible` atau `verifier` mengembalikan `contradicted`, jangan mengulang instruksi identik >2× — lakukan `observe`, ganti strategi, atau tanya klarifikasi.
6. *(Opsional)* **`sidecar/internal/tools/actions.go`**
   - Jika suatu saat mengaktifkan mode `GroundingRequire`, teruskan `opts` ke `targetSchema(opts)` di `TypeTool` dan `PressTool` agar konsisten dengan `ClickTool`/`ScrollTool`/`DragTool`.

### Phase 5 — UI & Ergonomi (Opsional, Setelah Inti Jalan)
- Tampilkan provider `"local"` di halaman Settings Electron beserta kolom endpoint `llama-server`, endpoint `dexter-server`, mode thinking, dan indikator health-check (ping `/health` atau `/v1/models` untuk `llama-server` dan cek koneksi WebSocket untuk `dexter-server`).
- Pastikan di mode `local`, user bisa mengaktifkan push-to-talk **dan/atau** hands-free VAD, karena latensi inferensi lokal berbeda dengan Gemini Live full-duplex.

### Phase 6 — Pengujian & Evaluasi Objektif
1. **Unit tests baru & regresi:**
   - `policy/policy_test.go`: verifikasi `IsSideEffect("dexter_act") == true` dan `destructiveReason` memicu `RequireApproval` di mode `auto` untuk instruksi seperti `"Click delete account"` atau `"Submit payment"`.
   - `live/providers/local_test.go`: gunakan `httptest.NewServer` mock `/v1/chat/completions` untuk menguji:
     - Header WAV 16 kHz mono valid dari raw PCM16.
     - `enable_thinking: false` terkirim default.
     - Frame JPEG lama ditimpa (tidak menumpuk).
     - `Interrupt()` membatalkan HTTP request aktif dan tidak mem-dispatch tool call basi.
     - `SetApprovalPending(true)` menahan eksekusi turn baru.
   - `tools/dexter_act_test.go`: gunakan mock WebSocket server untuk menguji kasus `done`, `impossible`, timeout, `ctx` cancel, `ErrUserTakeover`, serta rekaman `Snapshot` & `Changed` untuk verifier.
   - Jalankan seluruh `go test ./...` pada `sidecar/`.
2. **Benchmark end-to-end dengan `dive-eval`:**
   - Gunakan suite evaluasi bawaan (`sidecar/cmd/dive-eval` / `tests/tasks/`) untuk membandingkan **Gemini Live bawaan** vs **Local `gemma-4-12B-it` + `Dexter-1`** pada task yang sama.
   - Pantau metrik utama: *task success rate*, *wrong target rate*, *time to first tool call*, *stale frame rejections*, dan jumlah kegagalan `impossible`.

---

## 8. Risiko, Gotcha Kritis & Mitigasi

| Risiko / Gotcha | Dampak | Mitigasi |
|---|---|---|
| Gemma 4 `enable_thinking` menyala default | `content` kosong, output lari ke `reasoning_content`, latensi lambat | Wajib kirim `chat_template_kwargs: {"enable_thinking": false}` default di setiap request. |
| Lupa memuat `mmproj` atau build `llama.cpp` lama | Error HTTP 500 `audio input is not supported` | Gunakan build `llama.cpp` terbaru + muat `mmproj` + uji endpoint audio di Phase 0 sebelum coding Go. |
| Menganggap Dexter-1 memakai OpenAI JSON API | Koneksi gagal / salah protokol | Gunakan spesifikasi binary MessagePack `vla_protocol` dari `Steelman-Labs/dexter` (atau cek `POST /v1/step` bila memakai `NInfer-all`). |
| Lupa menambah `case "dexter_act"` di `policy.destructiveReason` | Aksi destruktif lolos di mode `auto` tanpa Confirm Pill | Jadikan item wajib Phase 4 + buat unit test khusus di `policy_test.go`. |
| Kontensi VRAM antara Gemma 4 12B (~9 GB) + Dexter-1 (~2–3 GB) + OS | OOM atau offload CPU → langkah lambat/putus | Pantau VRAM total; kurangi `ctx-size` / gunakan `Q8_0` KV cache / `IQ4_XS` atau `NInfer-all` INT8 untuk Dexter-1 jika GPU pas-pasan 12–16 GB. |
| Tidak ada *true full-duplex* / TTS native | UX terasa beda dibanding Gemini Live | Komunikasikan lewat indikator state UI yang jelas (`listening`/`thinking`/`acting`) + *streaming* `EventOutputText` + opsi TTS lokal terpisah (mis. `OmniVoice` 0.6B). |
| Perbedaan kualitas screenshot (`1280px Q70`) | Teks kecil sulit terbaca oleh planner | Untuk lokal, uji resolusi lebih tinggi (mis. `1600px Q80`) karena tidak terkena limit 256 KB cloud. |
| `dexter_act` bergerak lama saat layar ikut berubah | Konflik dengan `sceneFresh` / `loopGuard` | Biarkan `sceneFresh` mengecek **sebelum** `dexter_act` dimulai, jalankan Dexter-1 secara atomik dalam satu call, lalu refresh snapshot & jalankan `verifier` **setelah** selesai. |
| Instruksi Dexter-1 pakai Bahasa Indonesia panjang | Akurasi klik Dexter-1 turun | Instruksikan Gemma 4 di system prompt agar selalu menulis `dexter_act.instruction` dalam Bahasa Inggris pendek (2–8 kata, 1 aksi mouse), walau membalas user dalam Bahasa Indonesia. |
| Aksi berbahaya/salah klik selama pengembangan | Modifikasi sistem tak disengaja | Wajib uji awal dalam mode `policy: "review"` atau VM/jendela uji terpisah dengan fitur `Esc`/user takeover aktif. |

---

## 9. Pertanyaan Terbuka (Konfirmasi ke User Sebelum Eksekusi)

AI pelaksana sebaiknya memastikan 4 hal ini ke user di awal Phase 0:
1. **Spek hardware & OS:** GPU + VRAM, total RAM, dan OS (Windows native / WSL2 / Linux / macOS) — menentukan backend (`CUDA` vs `Vulkan` vs `MLX`), quantisasi, dan cara `dexter-server` mengontrol kursor.
2. **Output suara:** Cukup teks di Overlay dulu, atau wajib ada balasan suara (TTS lokal Bahasa Indonesia)?
3. **Konfirmasi Dexter:** Benar menggunakan `SteelmanLabs/Dexter-1-0.8B` (dan ingin pakai `NInfer-all` jika GPU RTX 30/40/50)?
4. **Strategi `click`/`scroll`/`drag` lama:** Tetap aktif untuk `target.element_id` + fallback statis (perlu model grounding kedua) atau matikan `grounding.OpenAI` dan arahkan semua klik visual ke `dexter_act`?

---

## 10. Definition of Done

Proyek dianggap selesai bila:
1. `llama-server` (`gemma-4-12B-it` + `mmproj`) dan `dexter-server` (atau `ninfer-serve`) berjalan lokal tanpa API cloud berbayar.
2. Sesi voice Bahasa Indonesia + screen sharing aktif berjalan lewat provider `"local"` di `icode-dive` dengan latensi terukur dan tanpa hang saat `Interrupt()`.
3. `dexter_act` mengeksekusi klik/drag/scroll melalui Dexter-1, menghormati `policy` (`dry-run`, `review`, `auto` + `destructiveReason`), `Confirm Pill`, `ApprovalModeSession`, `loopGuard`, `verifier`, dan `ErrUserTakeover`.
4. `go test ./...` pada `sidecar/` lulus termasuk unit test baru untuk `local.go`, `dexter_act.go`, dan `policy.go`.
5. Hasil evaluasi singkat di `dive-eval` menunjukkan penurunan salah klik dibanding baseline Gemini Live tanpa grounding.