import { useEffect, useMemo, useRef, useState } from 'react';
import type { AppSettings } from '../shared/settings';
import type {
  LocalLogSource,
  LocalRuntimeLogEntry,
  LocalRuntimeState,
  LocalServiceStatus,
} from '../shared/localRuntime';

interface LocalRuntimeCardProps {
  form: AppSettings;
  onChange: <K extends keyof AppSettings>(key: K, value: AppSettings[K]) => void;
}

function statusLabel(status: LocalServiceStatus): string {
  switch (status) {
    case 'ready':
      return 'Siap';
    case 'starting':
      return 'Memulai…';
    case 'stopping':
      return 'Mematikan…';
    case 'error':
      return 'Error';
    default:
      return 'Mati';
  }
}

function statusTone(status: LocalServiceStatus): 'ready' | 'warn' | 'idle' | 'error' {
  switch (status) {
    case 'ready':
      return 'ready';
    case 'starting':
    case 'stopping':
      return 'warn';
    case 'error':
      return 'error';
    default:
      return 'idle';
  }
}

function formatCountdown(seconds: number | null): string | null {
  if (seconds === null || !Number.isFinite(seconds)) return null;
  const clamped = Math.max(0, Math.floor(seconds));
  const mm = Math.floor(clamped / 60);
  const ss = clamped % 60;
  return `${String(mm).padStart(2, '0')}:${String(ss).padStart(2, '0')}`;
}

function formatLogTime(iso: string): string {
  if (/^\d{2}:\d{2}:\d{2}$/.test(iso)) return iso;
  try {
    const date = new Date(iso);
    if (Number.isNaN(date.getTime())) return iso;
    return date.toLocaleTimeString('id-ID', { hour12: false });
  } catch {
    return iso.slice(11, 19) || iso;
  }
}

export default function LocalRuntimeCard({ form, onChange }: LocalRuntimeCardProps) {
  const [runtime, setRuntime] = useState<LocalRuntimeState | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [logFilter, setLogFilter] = useState<'all' | LocalLogSource>('all');
  const [copied, setCopied] = useState(false);
  const logEndRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    let mounted = true;
    window.dive.localRuntime
      .state()
      .then((next) => {
        if (mounted && next) setRuntime(next);
      })
      .catch(() => undefined);

    const offState = window.dive.localRuntime.onState((next) => {
      if (mounted) setRuntime(next);
    });
    const offLog = window.dive.localRuntime.onLog((entry: LocalRuntimeLogEntry) => {
      if (!mounted) return;
      setRuntime((prev) => {
        if (!prev) return prev;
        const nextLogs = [...prev.logs, entry];
        if (nextLogs.length > 400) {
          nextLogs.splice(0, nextLogs.length - 400);
        }
        return { ...prev, logs: nextLogs };
      });
    });

    return () => {
      mounted = false;
      offState();
      offLog();
    };
  }, []);

  const filteredLogs = useMemo(() => {
    const logs = runtime?.logs ?? [];
    if (logFilter === 'all') return logs;
    return logs.filter((entry) => entry.source === logFilter);
  }, [runtime?.logs, logFilter]);

  useEffect(() => {
    logEndRef.current?.scrollIntoView({ block: 'end' });
  }, [filteredLogs.length]);

  const colabStatus = runtime?.colab.status ?? 'stopped';
  const dexterStatus = runtime?.dexter.status ?? 'stopped';
  const colabRunning = colabStatus === 'ready' || colabStatus === 'starting';
  const dexterRunning = dexterStatus === 'ready' || dexterStatus === 'starting';
  const countdown = formatCountdown(runtime?.idleRemainingSec ?? null);
  const isLocalProvider = form.liveProvider === 'local';

  async function runAction(action: () => Promise<LocalRuntimeState | null>) {
    setBusy(true);
    setError(null);
    try {
      const next = await action();
      if (next) setRuntime(next);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCopyLogs() {
    const text = filteredLogs
      .map((entry) => `[${formatLogTime(entry.ts)}] [${entry.source.toUpperCase()}] ${entry.text}`)
      .join('\n');
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      setError('Gagal menyalin log ke clipboard.');
    }
  }

  return (
    <section className="settings-card" data-card="local-runtime">
      <div className="settings-card-title">
        {isLocalProvider
          ? 'Runtime Lokal / Colab & Dexter'
          : 'Dexter (Mouse Visual) & Runtime Lokal'}
      </div>

      <div className="settings-field-hint" style={{ marginBottom: 10 }}>
        {isLocalProvider
          ? 'Jalankan otak model lokal (Colab L4 / OpenAI-compatible) dan Dexter langsung dari sini tanpa buka PowerShell atau GUI lain.'
          : 'Aktifkan Dexter agar Google AI Studio (Gemini) juga bisa menggerakkan mouse secara visual di layar PC kamu.'}
      </div>

      <div className="settings-summary-grid" style={{ marginBottom: 12 }}>
        <div>
          <span className="task-meta-label">Colab / Model</span>
          <span className={`live-readiness is-${statusTone(colabStatus)}`} style={{ marginTop: 2 }}>
            <span className="live-readiness-dot" aria-hidden="true" />
            <span>
              {statusLabel(colabStatus)}
              {runtime?.colab.message ? ` · ${runtime.colab.message}` : ''}
            </span>
          </span>
        </div>
        <div>
          <span className="task-meta-label">Dexter (PC)</span>
          <span className={`live-readiness is-${statusTone(dexterStatus)}`} style={{ marginTop: 2 }}>
            <span className="live-readiness-dot" aria-hidden="true" />
            <span>
              {statusLabel(dexterStatus)}
              {runtime?.dexter.message ? ` · ${runtime.dexter.message}` : ''}
            </span>
          </span>
        </div>
      </div>

      {countdown && (
        <div className="settings-field-hint" style={{ marginBottom: 10 }}>
          Auto-mati saat idle dalam <span className="ev-mono">{countdown}</span>
        </div>
      )}

      {error && (
        <div className="error-banner" style={{ marginBottom: 10 }}>
          {error}
        </div>
      )}

      <div className="settings-update-row" style={{ marginBottom: 14, flexWrap: 'wrap', gap: 8 }}>
        <div className="settings-update-actions" style={{ flexWrap: 'wrap', gap: 8 }}>
          <button
            type="button"
            className="small-button active"
            data-action="local-runtime-start"
            disabled={busy || colabStatus === 'starting'}
            onClick={() =>
              void runAction(() =>
                window.dive.localRuntime.start({
                  model: form.localModel,
                  baseUrl: form.localBaseUrl,
                  visionEnabled: form.localVisionEnabled,
                  idleShutdownMin: form.localIdleShutdownMin,
                  startColab: true,
                  startDexter: form.dexterEnabled,
                }),
              )
            }
          >
            {colabStatus === 'starting' ? 'Memulai Lokal…' : 'Jalankan Lokal'}
          </button>
          <button
            type="button"
            className="small-button"
            data-action="local-runtime-stop"
            disabled={busy || (!colabRunning && !dexterRunning)}
            onClick={() =>
              void runAction(() =>
                window.dive.localRuntime.stop({ stopColab: true, stopDexter: true }),
              )
            }
          >
            Matikan Lokal
          </button>
          {!dexterRunning ? (
            <button
              type="button"
              className="small-button"
              data-action="dexter-start"
              disabled={busy}
              onClick={() => void runAction(() => window.dive.localRuntime.startDexter())}
            >
              Nyalakan Dexter
            </button>
          ) : (
            <button
              type="button"
              className="small-button"
              data-action="dexter-stop"
              disabled={busy}
              onClick={() => void runAction(() => window.dive.localRuntime.stopDexter())}
            >
              Matikan Dexter
            </button>
          )}
        </div>
      </div>

      <div className="settings-form-grid" style={{ marginBottom: 12 }}>
        <div className="settings-field" data-field="localBaseUrl">
          <div className="settings-field-head">
            <span className="settings-field-label">Alamat Server Lokal / Colab</span>
          </div>
          <div className="settings-control">
            <input
              type="text"
              data-setting="localBaseUrl"
              value={form.localBaseUrl}
              placeholder="http://127.0.0.1:11435/v1"
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => onChange('localBaseUrl', event.target.value)}
            />
          </div>
          <div className="settings-field-hint">
            Endpoint OpenAI-compatible (default router colab-llm).
          </div>
        </div>

        <div className="settings-field" data-field="localModel">
          <div className="settings-field-head">
            <span className="settings-field-label">Nama Model (Bebas Ganti)</span>
          </div>
          <div className="settings-control">
            <input
              type="text"
              data-setting="localModel"
              value={form.localModel}
              placeholder="gemma-4-12b-it"
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => onChange('localModel', event.target.value)}
            />
          </div>
          <div className="settings-field-hint">
            Bisa diganti ke model lokal lain kapan saja (mis. gemma-4-12b-it, qwen, dll.).
          </div>
        </div>

        <div className="settings-field" data-field="dexterWsUrl">
          <div className="settings-field-head">
            <span className="settings-field-label">Alamat WebSocket Dexter</span>
          </div>
          <div className="settings-control">
            <input
              type="text"
              data-setting="dexterWsUrl"
              value={form.dexterWsUrl}
              placeholder="ws://127.0.0.1:8765/ws"
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => onChange('dexterWsUrl', event.target.value)}
            />
          </div>
        </div>

        <div className="settings-field" data-field="localIdleShutdownMin">
          <div className="settings-field-head">
            <span className="settings-field-label">Auto-mati saat idle (menit)</span>
          </div>
          <div className="settings-control">
            <input
              type="number"
              min={0}
              max={240}
              data-setting="localIdleShutdownMin"
              value={form.localIdleShutdownMin}
              onChange={(event) => {
                const parsed = Number.parseInt(event.target.value, 10);
                onChange('localIdleShutdownMin', Number.isFinite(parsed) && parsed >= 0 ? parsed : 0);
              }}
            />
          </div>
          <div className="settings-field-hint">
            Isi 0 jika tidak ingin auto-mati otomatis.
          </div>
        </div>
      </div>

      <div className="settings-live-options" style={{ marginBottom: 12 }}>
        <label className="settings-toggle">
          <input
            type="checkbox"
            data-setting="dexterEnabled"
            checked={Boolean(form.dexterEnabled)}
            onChange={(event) => onChange('dexterEnabled', event.target.checked)}
          />
          <span className="settings-toggle-track" aria-hidden="true">
            <span className="settings-toggle-thumb" />
          </span>
          <span className="settings-toggle-copy">
            <span className="settings-field-label">Gunakan Dexter untuk aksi visual</span>
            <span className="settings-field-hint">
              Berlaku untuk model Lokal/Colab maupun Google AI Studio (Gemini).
            </span>
          </span>
        </label>

        <label className="settings-toggle">
          <input
            type="checkbox"
            data-setting="localVisionEnabled"
            checked={Boolean(form.localVisionEnabled)}
            onChange={(event) => onChange('localVisionEnabled', event.target.checked)}
          />
          <span className="settings-toggle-track" aria-hidden="true">
            <span className="settings-toggle-thumb" />
          </span>
          <span className="settings-toggle-copy">
            <span className="settings-field-label">Vision aktif (mmproj)</span>
            <span className="settings-field-hint">
              Muat modul penglihatan layar saat menjalankan Colab L4.
            </span>
          </span>
        </label>

        <label className="settings-toggle">
          <input
            type="checkbox"
            data-setting="localShutdownOnClose"
            checked={Boolean(form.localShutdownOnClose)}
            onChange={(event) => onChange('localShutdownOnClose', event.target.checked)}
          />
          <span className="settings-toggle-track" aria-hidden="true">
            <span className="settings-toggle-thumb" />
          </span>
          <span className="settings-toggle-copy">
            <span className="settings-field-label">Matikan otomatis saat aplikasi ditutup</span>
            <span className="settings-field-hint">
              Otomatis hentikan Colab & Dexter yang dikelola iCode Dive saat keluar.
            </span>
          </span>
        </label>
      </div>

      <details className="live-advanced" open={colabStatus === 'starting' || colabStatus === 'error' || dexterStatus === 'error'}>
        <summary>Log Live ({filteredLogs.length})</summary>
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            flexWrap: 'wrap',
            gap: 8,
            marginTop: 8,
            marginBottom: 8,
          }}
        >
          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
            {(['all', 'colab', 'dexter', 'system'] as const).map((source) => (
              <button
                key={source}
                type="button"
                className={`small-button ${logFilter === source ? 'active' : ''}`}
                onClick={() => setLogFilter(source)}
              >
                {source === 'all'
                  ? 'Semua'
                  : source === 'colab'
                    ? 'Colab'
                    : source === 'dexter'
                      ? 'Dexter'
                      : 'Sistem'}
              </button>
            ))}
          </div>
          <div style={{ display: 'flex', gap: 6 }}>
            <button
              type="button"
              className="small-button"
              disabled={filteredLogs.length === 0}
              onClick={() => void handleCopyLogs()}
            >
              {copied ? 'Tersalin!' : 'Salin Log'}
            </button>
            <button
              type="button"
              className="small-button"
              disabled={(runtime?.logs.length ?? 0) === 0}
              onClick={() => void runAction(() => window.dive.localRuntime.clearLogs())}
            >
              Bersihkan Log
            </button>
          </div>
        </div>
        <div
          className="ev-mono"
          style={{
            maxHeight: 220,
            overflowY: 'auto',
            padding: 10,
            borderRadius: 8,
            border: '1px solid var(--border-subtle, rgba(255,255,255,0.1))',
            background: 'rgba(0,0,0,0.28)',
            fontSize: 11.5,
            lineHeight: 1.45,
            whiteSpace: 'pre-wrap',
            wordBreak: 'break-word',
          }}
        >
          {filteredLogs.length === 0 ? (
            <span style={{ opacity: 0.6 }}>Belum ada log live.</span>
          ) : (
            filteredLogs.map((entry, idx) => (
              <div
                key={`${entry.ts}-${idx}`}
                style={{
                  color:
                    entry.level === 'error'
                      ? '#ff8080'
                      : entry.level === 'warn'
                        ? '#ffd27d'
                        : undefined,
                }}
              >
                <span style={{ opacity: 0.55 }}>[{formatLogTime(entry.ts)}]</span>{' '}
                <span style={{ opacity: 0.75 }}>[{entry.source.toUpperCase()}]</span>{' '}
                {entry.text}
              </div>
            ))
          )}
          <div ref={logEndRef} />
        </div>
      </details>
    </section>
  );
}
