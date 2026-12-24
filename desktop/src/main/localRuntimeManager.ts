import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import path from 'node:path';
import type { AppSettings } from '../shared/settings';
import type {
  LocalLogSource,
  LocalRuntimeLogEntry,
  LocalRuntimeStartOptions,
  LocalRuntimeState,
  LocalServiceState,
} from '../shared/localRuntime';

const MAX_LOG_ENTRIES = 400;
const DEXTER_PORT = 8765;
const ROUTER_DEFAULT_URL = 'http://127.0.0.1:11435/v1';

const DEFAULT_COLAB_LLM_ROOT = 'C:\\DriveD\\MY PROJECT\\colab-llm';
const DEFAULT_DEXTER_ROOT = 'C:\\DriveD\\MY PROJECT\\dexter-desktop-agent';

export interface LocalRuntimeManagerOptions {
  getSettings(): AppSettings;
  onState(state: LocalRuntimeState): void;
  onLog(entry: LocalRuntimeLogEntry): void;
}

function nowStamp(): string {
  const d = new Date();
  return d.toTimeString().slice(0, 8);
}

function findPythonExecutable(): string {
  const candidates = [
    process.env.ICODE_DIVE_PYTHON || '',
    'C:\\Users\\Hafidz\\AppData\\Local\\Programs\\Python\\Python312\\python.exe',
    'C:\\Users\\Hafidz\\AppData\\Local\\Programs\\Python\\Launcher\\py.exe',
    'python',
  ];
  for (const c of candidates) {
    if (!c) continue;
    if (c === 'python' || fs.existsSync(c)) {
      return c;
    }
  }
  return 'python';
}

function checkTcpPort(host: string, port: number, timeoutMs = 1200): Promise<boolean> {
  return new Promise((resolve) => {
    const socket = new net.Socket();
    let done = false;
    const finish = (ok: boolean) => {
      if (done) return;
      done = true;
      socket.destroy();
      resolve(ok);
    };
    socket.setTimeout(timeoutMs);
    socket.once('connect', () => finish(true));
    socket.once('timeout', () => finish(false));
    socket.once('error', () => finish(false));
    socket.connect(port, host);
  });
}

function httpRequestJson(
  urlStr: string,
  method: 'GET' | 'POST' = 'GET',
  body?: unknown,
  timeoutMs = 3500,
): Promise<{ status: number; text: string }> {
  return new Promise((resolve, reject) => {
    let parsed: URL;
    try {
      parsed = new URL(urlStr);
    } catch (err) {
      reject(err);
      return;
    }
    const payload = body !== undefined ? JSON.stringify(body) : undefined;
    const req = http.request(
      {
        hostname: parsed.hostname,
        port: parsed.port ? Number(parsed.port) : parsed.protocol === 'https:' ? 443 : 80,
        path: `${parsed.pathname}${parsed.search}`,
        method,
        timeout: timeoutMs,
        headers: payload
          ? {
              'Content-Type': 'application/json',
              'Content-Length': Buffer.byteLength(payload),
            }
          : undefined,
      },
      (res) => {
        let data = '';
        res.setEncoding('utf8');
        res.on('data', (chunk) => {
          data += chunk;
        });
        res.on('end', () => resolve({ status: res.statusCode ?? 0, text: data }));
      },
    );
    req.on('timeout', () => {
      req.destroy(new Error(`timeout after ${timeoutMs}ms`));
    });
    req.on('error', reject);
    if (payload) {
      req.write(payload);
    }
    req.end();
  });
}

function routerRootFromBaseUrl(baseUrl: string): string {
  const clean = (baseUrl || ROUTER_DEFAULT_URL).trim().replace(/\/+$/, '');
  return clean.endsWith('/v1') ? clean.slice(0, -3) : clean;
}

/**
 * Manages the optional local/Colab LLM runtime and local Dexter WebSocket
 * server inside iCode Dive so users can start, monitor live logs, auto-stop
 * on idle or quit, and swap planner models from one UI.
 */
export class LocalRuntimeManager {
  private colab: LocalServiceState = { status: 'stopped', message: 'Belum berjalan' };
  private dexter: LocalServiceState = { status: 'stopped', message: 'Belum berjalan' };
  private logs: LocalRuntimeLogEntry[] = [];
  private dexterProc: ChildProcess | null = null;
  private colabProc: ChildProcess | null = null;
  private managedDexter = false;
  private managedColab = false;
  private lastActivityAt = Date.now();
  private idleTimer: NodeJS.Timeout | null = null;
  private colabRoot = process.env.ICODE_DIVE_COLAB_LLM_DIR || DEFAULT_COLAB_LLM_ROOT;
  private dexterRoot = process.env.ICODE_DIVE_DEXTER_DIR || DEFAULT_DEXTER_ROOT;

  constructor(private readonly options: LocalRuntimeManagerOptions) {
    this.idleTimer = setInterval(() => {
      void this.checkIdleShutdown();
    }, 30_000);
    void this.refreshStatus();
  }

  snapshot(): LocalRuntimeState {
    const s = this.options.getSettings();
    const idleMin = Math.max(0, s.localIdleShutdownMin || 0);
    let idleRemainingSec: number | null = null;
    if (idleMin > 0 && this.colab.status === 'ready') {
      const elapsedSec = Math.floor((Date.now() - this.lastActivityAt) / 1000);
      idleRemainingSec = Math.max(0, idleMin * 60 - elapsedSec);
    }
    return {
      colab: { ...this.colab },
      dexter: { ...this.dexter },
      activeModel: s.localModel || 'gemma-4-12b-it',
      baseUrl: s.localBaseUrl || ROUTER_DEFAULT_URL,
      visionEnabled: s.localVisionEnabled !== false,
      idleShutdownMin: idleMin,
      idleRemainingSec,
      managedColab: this.managedColab,
      managedDexter: this.managedDexter,
      logs: this.logs.slice(-MAX_LOG_ENTRIES),
    };
  }

  touchActivity(): void {
    this.lastActivityAt = Date.now();
  }

  appendLog(source: LocalLogSource, level: 'info' | 'warn' | 'error', rawText: string): void {
    const lines = rawText
      .replace(/\r/g, '')
      .split('\n')
      .map((line) => line.trimEnd())
      .filter((line) => line.trim().length > 0);
    for (const line of lines) {
      const entry: LocalRuntimeLogEntry = {
        ts: nowStamp(),
        source,
        level,
        text: line.slice(0, 1200),
      };
      this.logs.push(entry);
      if (this.logs.length > MAX_LOG_ENTRIES) {
        this.logs.splice(0, this.logs.length - MAX_LOG_ENTRIES);
      }
      this.options.onLog(entry);
    }
  }

  clearLogs(): LocalRuntimeState {
    this.logs = [];
    this.emitState();
    return this.snapshot();
  }

  private emitState(): void {
    this.options.onState(this.snapshot());
  }

  async refreshStatus(): Promise<LocalRuntimeState> {
    const s = this.options.getSettings();
    const baseUrl = (s.localBaseUrl || ROUTER_DEFAULT_URL).replace(/\/+$/, '');

    const dexterUp = await checkTcpPort('127.0.0.1', DEXTER_PORT);
    if (dexterUp && this.dexter.status !== 'stopping') {
      this.dexter = { status: 'ready', message: `Aktif di port ${DEXTER_PORT}` };
    } else if (!dexterUp && this.dexter.status === 'ready') {
      this.dexter = { status: 'stopped', message: 'Tidak aktif' };
      this.managedDexter = false;
    }

    try {
      const modelsUrl = baseUrl.endsWith('/v1') ? `${baseUrl}/models` : `${baseUrl}/v1/models`;
      const res = await httpRequestJson(modelsUrl, 'GET', undefined, 2000);
      if (res.status >= 200 && res.status < 300) {
        this.colab = {
          status: 'ready',
          message: `Siap (${s.localModel || 'model'})`,
        };
      } else if (this.colab.status === 'ready') {
        this.colab = { status: 'stopped', message: 'Tidak terhubung' };
      }
    } catch {
      if (this.colab.status === 'ready') {
        this.colab = { status: 'stopped', message: 'Tidak terhubung' };
      }
    }

    this.emitState();
    return this.snapshot();
  }

  async start(opts: LocalRuntimeStartOptions = {}): Promise<LocalRuntimeState> {
    const s = this.options.getSettings();
    const wantDexter = opts.startDexter ?? true;
    const wantColab = opts.startColab ?? true;
    this.touchActivity();

    if (wantDexter) {
      await this.startDexter();
    }
    if (wantColab) {
      await this.startColab({
        model: opts.model || s.localModel || 'gemma-4-12b-it',
        baseUrl: opts.baseUrl || s.localBaseUrl || ROUTER_DEFAULT_URL,
        visionEnabled: opts.visionEnabled ?? s.localVisionEnabled ?? true,
        idleShutdownMin: opts.idleShutdownMin ?? s.localIdleShutdownMin ?? 20,
      });
    }
    return this.snapshot();
  }

  async startDexter(): Promise<LocalRuntimeState> {
    if (await checkTcpPort('127.0.0.1', DEXTER_PORT)) {
      this.dexter = { status: 'ready', message: `Aktif di port ${DEXTER_PORT}` };
      this.appendLog('dexter', 'info', `Dexter sudah aktif di ws://127.0.0.1:${DEXTER_PORT}/ws`);
      this.emitState();
      return this.snapshot();
    }

    const serverScript = path.join(this.dexterRoot, 'server', 'dexter_onnx_ws_server.py');
    if (!fs.existsSync(serverScript)) {
      this.dexter = { status: 'error', message: 'Script Dexter tidak ditemukan' };
      this.appendLog('dexter', 'error', `File tidak ditemukan: ${serverScript}`);
      this.emitState();
      return this.snapshot();
    }

    const python = findPythonExecutable();
    this.dexter = { status: 'starting', message: 'Menyalakan Dexter (WebGPU)...' };
    this.appendLog('dexter', 'info', `Memulai Dexter dari ${serverScript}`);
    this.emitState();

    try {
      const child = spawn(
        python,
        [serverScript, '--host', '127.0.0.1', '--port', String(DEXTER_PORT), '--variant', 'fp16', '--provider', 'auto'],
        {
          cwd: this.dexterRoot,
          env: { ...process.env, PYTHONIOENCODING: 'utf-8' },
          windowsHide: true,
        },
      );
      this.dexterProc = child;
      this.managedDexter = true;

      child.stdout?.on('data', (chunk: Buffer) => {
        this.appendLog('dexter', 'info', chunk.toString('utf8'));
      });
      child.stderr?.on('data', (chunk: Buffer) => {
        const text = chunk.toString('utf8');
        const level = /error|traceback|exception/i.test(text) ? 'error' : 'info';
        this.appendLog('dexter', level, text);
      });
      child.on('exit', (code) => {
        if (this.dexterProc === child) {
          this.dexterProc = null;
          this.managedDexter = false;
        }
        if (this.dexter.status !== 'stopping') {
          this.dexter = {
            status: code === 0 ? 'stopped' : 'error',
            message: code === 0 ? 'Berhenti' : `Keluar (kode ${code ?? '?'})`,
          };
          this.appendLog('dexter', code === 0 ? 'info' : 'error', `Proses Dexter berhenti (kode ${code ?? '?'})`);
          this.emitState();
        }
      });

      const deadline = Date.now() + 25_000;
      while (Date.now() < deadline) {
        if (await checkTcpPort('127.0.0.1', DEXTER_PORT, 800)) {
          this.dexter = { status: 'ready', message: `Siap di port ${DEXTER_PORT}` };
          this.appendLog('dexter', 'info', `Dexter siap di ws://127.0.0.1:${DEXTER_PORT}/ws`);
          this.emitState();
          return this.snapshot();
        }
        if (!this.dexterProc) {
          break;
        }
        await new Promise((r) => setTimeout(r, 500));
      }

      if (this.dexter.status === 'starting') {
        this.dexter = { status: 'error', message: 'Timeout menunggu port 8765' };
        this.appendLog('dexter', 'error', 'Dexter belum terbuka di port 8765 setelah 25 detik.');
        this.emitState();
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      this.dexter = { status: 'error', message: msg };
      this.appendLog('dexter', 'error', `Gagal menyalakan Dexter: ${msg}`);
      this.emitState();
    }
    return this.snapshot();
  }

  async stopDexter(): Promise<LocalRuntimeState> {
    this.dexter = { status: 'stopping', message: 'Mematikan Dexter...' };
    this.emitState();

    if (this.dexterProc) {
      try {
        this.dexterProc.kill();
      } catch {
        // ignore
      }
      this.dexterProc = null;
    } else {
      const stopScript = path.join(this.dexterRoot, 'scripts', 'stop_all.ps1');
      if (fs.existsSync(stopScript)) {
        await new Promise<void>((resolve) => {
          const p = spawn('powershell.exe', ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', stopScript], {
            windowsHide: true,
          });
          p.on('exit', () => resolve());
          p.on('error', () => resolve());
        });
      }
    }
    this.managedDexter = false;
    this.dexter = { status: 'stopped', message: 'Mati' };
    this.appendLog('dexter', 'info', 'Dexter dimatikan.');
    this.emitState();
    return this.snapshot();
  }

  private async startColab(cfg: {
    model: string;
    baseUrl: string;
    visionEnabled: boolean;
    idleShutdownMin: number;
  }): Promise<void> {
    const cleanBase = cfg.baseUrl.replace(/\/+$/, '');
    const modelsUrl = cleanBase.endsWith('/v1') ? `${cleanBase}/models` : `${cleanBase}/v1/models`;

    // 1. Reuse existing active router/endpoint if already healthy
    try {
      const check = await httpRequestJson(modelsUrl, 'GET', undefined, 2000);
      if (check.status >= 200 && check.status < 300) {
        this.colab = { status: 'ready', message: `Terhubung (${cfg.model})` };
        this.appendLog('colab', 'info', `Endpoint sudah aktif di ${cleanBase} — memakai server yang berjalan.`);
        this.touchActivity();
        this.emitState();
        return;
      }
    } catch {
      // Not up yet, proceed to boot headless
    }

    const runnerScript = path.join(this.colabRoot, 'app', 'headless_controller.py');
    if (!fs.existsSync(runnerScript)) {
      this.colab = { status: 'error', message: 'colab-llm tidak ditemukan' };
      this.appendLog('colab', 'error', `File tidak ditemukan: ${runnerScript}`);
      this.emitState();
      return;
    }

    this.colab = { status: 'starting', message: `Menyalakan ${cfg.model} di Colab...` };
    this.appendLog(
      'colab',
      'info',
      `Menyalakan Colab L4 headless | model=${cfg.model} | vision=${cfg.visionEnabled ? 'ON' : 'OFF'} | idle_off=${cfg.idleShutdownMin}m`,
    );
    this.emitState();

    // Run a lightweight inline Python bootstrap using colab-llm's existing HeadlessColabController.
    // Fast-path: if state/endpoint.json's Tailscale/tunnel URL is already alive, just start the
    // local router pointing at it in ~1s instead of re-booting Colab and risking OOM on the same GPU.
    const pyCode = `
import json, sys, time, urllib.request
from pathlib import Path
root = Path(r"${this.colabRoot.replace(/\\/g, '\\\\')}")
sys.path.insert(0, str(root))
from app.headless_controller import HeadlessColabController, _sync_local_router, load_headless_secrets
from app.local_router import LocalOpenAIRouter

api_key = load_headless_secrets().get("LLM_API_KEY", "")
router = LocalOpenAIRouter(port=11435, api_key=api_key)
try:
    r_ok, r_msg = router.start()
    print(f"[router] start={r_ok} msg={r_msg}", flush=True)
except Exception as e:
    print(f"[router] warning: {e}", flush=True)

def _sync_router_target(target_url):
    try:
        router.set_target(target_url, api_key=api_key)
    except Exception as _re:
        print(f"[router] set_target warning: {_re}", flush=True)
    try:
        _sync_local_router(target_url, api_key)
    except Exception:
        pass

ep_file = root / "state" / "endpoint.json"
if ep_file.exists():
    try:
        ep = json.loads(ep_file.read_text(encoding="utf-8"))
        tunnel = (ep.get("tunnel_url") or "").strip().rstrip("/")
        if tunnel and "127.0.0.1:11435" not in tunnel:
            headers = {"User-Agent": "icode-dive/1.0"}
            if api_key:
                headers["Authorization"] = f"Bearer {api_key}"
            models_url = tunnel if tunnel.endswith("/models") else f"{tunnel}/models"
            req = urllib.request.Request(models_url, headers=headers)
            with urllib.request.urlopen(req, timeout=4.0) as resp:
                if 200 <= resp.status < 300:
                    _sync_router_target(tunnel)
                    want_vis = ${cfg.visionEnabled ? 'True' : 'False'}
                    try:
                        root_url = tunnel[:-3] if tunnel.endswith("/v1") else tunnel
                        st_req = urllib.request.Request(f"{root_url}/_colab/status", headers=headers)
                        with urllib.request.urlopen(st_req, timeout=4.0) as sr:
                            st_data = json.loads(sr.read().decode("utf-8", errors="ignore"))
                            cur_vis = bool(st_data.get("enable_vision"))
                            if cur_vis != want_vis:
                                print(f"[headless] Vision di Colab sedang {'ON' if cur_vis else 'OFF'}, mengubah ke {'ON' if want_vis else 'OFF'}...", flush=True)
                                sw_payload = json.dumps({
                                    "engine": "llama.cpp",
                                    "model_id": ${JSON.stringify(cfg.model)},
                                    "ctx": 131072,
                                    "enable_vision": want_vis,
                                    "kv_quant": "q8_0",
                                    "parallel": 1,
                                    "use_dflash2": not want_vis,
                                }).encode("utf-8")
                                sw_headers = dict(headers)
                                sw_headers["Content-Type"] = "application/json"
                                sw_req = urllib.request.Request(f"{root_url}/_colab/switch", data=sw_payload, headers=sw_headers, method="POST")
                                with urllib.request.urlopen(sw_req, timeout=15.0) as swr:
                                    swr.read()
                                time.sleep(6.0)
                    except Exception as _ve:
                        print(f"[headless] Peringatan sinkron Vision: {_ve}", flush=True)
                    print(f"[headless] ONLINE {tunnel} (reuse active Colab)", flush=True)
                    while True:
                        time.sleep(10.0)
    except Exception as e:
        print(f"[router] tunnel lama belum aktif, lanjut cold-boot: {e}", flush=True)

ctrl = HeadlessColabController()
ok, msg = ctrl.start_async(
    model_id=${JSON.stringify(cfg.model)},
    preset="custom",
    gpu="L4",
    engine="llama.cpp",
    idle_shutdown_min=${JSON.stringify(cfg.idleShutdownMin)},
    enable_vision=${cfg.visionEnabled ? 'True' : 'False'},
    use_dflash2=${cfg.visionEnabled ? 'False' : 'True'},
)
print(f"[headless] start={ok} msg={msg}", flush=True)
if not ok:
    sys.exit(1)

printed = set()
while True:
    st = ctrl.get_state()
    logs = st.get("logs") or []
    for line in logs:
        if line not in printed:
            printed.add(line)
            print(line, flush=True)
    phase = st.get("phase")
    if phase == "online":
        base_url = st.get("base_url") or ""
        if base_url:
            _sync_router_target(base_url)
        print(f"[headless] ONLINE {base_url}", flush=True)
        break
    if phase == "error":
        print(f"[headless] ERROR {st.get('error')}", flush=True)
        sys.exit(1)
    time.sleep(2.0)

# Keep process alive while router is needed
while True:
    time.sleep(10.0)
`;

    try {
      const python = findPythonExecutable();
      const child = spawn(python, ['-u', '-c', pyCode], {
        cwd: this.colabRoot,
        env: { ...process.env, PYTHONIOENCODING: 'utf-8' },
        windowsHide: true,
      });
      this.colabProc = child;
      this.managedColab = true;

      child.stdout?.on('data', (chunk: Buffer) => {
        const text = chunk.toString('utf8');
        this.appendLog('colab', 'info', text);
        if (text.includes('[headless] ONLINE')) {
          this.colab = { status: 'ready', message: `Siap (${cfg.model})` };
          this.touchActivity();
          this.emitState();
        }
      });
      child.stderr?.on('data', (chunk: Buffer) => {
        this.appendLog('colab', 'error', chunk.toString('utf8'));
      });
      child.on('exit', (code) => {
        if (this.colabProc === child) {
          this.colabProc = null;
          this.managedColab = false;
        }
        if (this.colab.status !== 'stopping' && this.colab.status !== 'stopped') {
          this.colab = {
            status: code === 0 ? 'stopped' : 'error',
            message: code === 0 ? 'Berhenti' : `Gagal / keluar (kode ${code ?? '?'})`,
          };
          this.emitState();
        }
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      this.colab = { status: 'error', message: msg };
      this.appendLog('colab', 'error', `Gagal menyalakan Colab: ${msg}`);
      this.emitState();
    }
  }

  async stop(opts: { stopColab?: boolean; stopDexter?: boolean } = {}): Promise<LocalRuntimeState> {
    const stopColab = opts.stopColab ?? true;
    const stopDexter = opts.stopDexter ?? true;

    if (stopColab) {
      this.colab = { status: 'stopping', message: 'Mematikan Colab...' };
      this.emitState();
      const s = this.options.getSettings();
      const root = routerRootFromBaseUrl(s.localBaseUrl || ROUTER_DEFAULT_URL);
      try {
        await httpRequestJson(`${root}/_colab/shutdown_runtime`, 'POST', {}, 4000);
        this.appendLog('colab', 'info', 'Perintah matikan runtime dikirim ke Colab.');
      } catch {
        // Fallback: terminate managed process
      }
      if (this.colabProc) {
        try {
          this.colabProc.kill();
        } catch {
          // ignore
        }
        this.colabProc = null;
      }
      this.managedColab = false;
      this.colab = { status: 'stopped', message: 'Mati' };
      this.emitState();
    }

    if (stopDexter) {
      await this.stopDexter();
    }

    return this.snapshot();
  }

  private async checkIdleShutdown(): Promise<void> {
    const s = this.options.getSettings();
    const limitMin = Math.max(0, s.localIdleShutdownMin || 0);
    if (limitMin <= 0 || this.colab.status !== 'ready') {
      return;
    }
    const elapsedMs = Date.now() - this.lastActivityAt;
    if (elapsedMs >= limitMin * 60_000) {
      this.appendLog('system', 'warn', `Tidak aktif selama ${limitMin} menit — mematikan Colab & Dexter otomatis.`);
      await this.stop({ stopColab: true, stopDexter: true });
    } else {
      this.emitState();
    }
  }

  async dispose(): Promise<void> {
    if (this.idleTimer) {
      clearInterval(this.idleTimer);
      this.idleTimer = null;
    }
    const s = this.options.getSettings();
    if (s.localShutdownOnClose !== false) {
      if (this.managedColab || this.colab.status === 'ready') {
        await this.stop({ stopColab: this.managedColab, stopDexter: this.managedDexter });
      } else if (this.managedDexter) {
        await this.stopDexter();
      }
    }
  }
}
