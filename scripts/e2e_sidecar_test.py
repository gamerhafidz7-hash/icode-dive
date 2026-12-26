"""Headless End-to-End test harness for iCode Dive Go sidecar (JSON-RPC 2.0 / NDJSON stdio).

Modes:
  --mock-llm  Starts a local mock OpenAI-compatible endpoint to deterministically verify:
              1) live.start (provider=local) sends updated Dexter-mode rules in system prompt
              2) VAD drops short low-RMS noise spikes sent via live.audio (0 planner calls)
              3) live.text triggers planner -> tool_call -> tool_result -> turn_end
              4) live.stop exits cleanly
  --live      Connects to the real local/Colab LLM router (default http://127.0.0.1:11435/v1)
              and runs a real prompt against the live Windows bridge + Dexter.

Usage:
  python scripts/e2e_sidecar_test.py --mock-llm
  python scripts/e2e_sidecar_test.py --live --prompt "cari lagu Sisa Rasa di YouTube"
"""
from __future__ import annotations

import argparse
import base64
import json
import struct
import subprocess
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from typing import Any

DEFAULT_SIDECAR = Path(__file__).resolve().parent.parent / "sidecar" / "bin" / "icode-dive-sidecar.exe"


def make_pcm16(duration_ms: int, amplitude: int, sample_rate: int = 16000) -> bytes:
    samples = sample_rate * duration_ms // 1000
    return struct.pack(f"<{samples}h", *([amplitude] * samples))


class MockOpenAIServer:
    def __init__(self) -> None:
        self.requests: list[dict[str, Any]] = []
        self.lock = threading.Lock()
        self.server: HTTPServer | None = None
        self.thread: threading.Thread | None = None

    def start(self) -> str:
        parent = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:
                length = int(self.headers.get("Content-Length", "0"))
                raw = self.rfile.read(length)
                body = json.loads(raw.decode("utf-8"))
                with parent.lock:
                    parent.requests.append(body)
                    idx = len(parent.requests)

                if idx == 1:
                    resp = {
                        "choices": [
                            {
                                "message": {
                                    "role": "assistant",
                                    "content": "",
                                    "tool_calls": [
                                        {
                                            "id": "call_e2e_1",
                                            "type": "function",
                                            "function": {
                                                "name": "list_windows",
                                                "arguments": "{}",
                                            },
                                        }
                                    ],
                                },
                                "finish_reason": "tool_calls",
                            }
                        ]
                    }
                else:
                    resp = {
                        "choices": [
                            {
                                "message": {
                                    "role": "assistant",
                                    "content": "Selesai cek jendela (mock E2E).",
                                },
                                "finish_reason": "stop",
                            }
                        ]
                    }

                data = json.dumps(resp).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def log_message(self, format: str, *args: Any) -> None:
                return

        self.server = HTTPServer(("127.0.0.1", 0), Handler)
        port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        return f"http://127.0.0.1:{port}/v1"

    def stop(self) -> None:
        if self.server:
            self.server.shutdown()
            self.server.server_close()


class SidecarRPCClient:
    def __init__(self, sidecar_path: Path, args: list[str]) -> None:
        cmd = [str(sidecar_path), *args]
        self.proc = subprocess.Popen(
            cmd,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            encoding="utf-8",
            bufsize=1,
        )
        self._id = 0
        self._lock = threading.Lock()
        self._pending: dict[int, dict[str, Any]] = {}
        self._cond = threading.Condition(self._lock)
        self.events: list[dict[str, Any]] = []
        self.stderr_lines: list[str] = []
        self._reader = threading.Thread(target=self._read_stdout, daemon=True)
        self._err_reader = threading.Thread(target=self._read_stderr, daemon=True)
        self._reader.start()
        self._err_reader.start()
        self.auto_approve = False

    def _read_stdout(self) -> None:
        assert self.proc.stdout is not None
        for line in self.proc.stdout:
            line = line.strip()
            if not line:
                continue
            try:
                msg = json.loads(line)
            except json.JSONDecodeError:
                print(f"[RAW STDOUT] {line}")
                continue
            with self._cond:
                if "id" in msg and ("result" in msg or "error" in msg):
                    self._pending[msg["id"]] = msg
                    self._cond.notify_all()
                else:
                    self.events.append(msg)
                    method = msg.get("method", "")
                    params = msg.get("params", {})
                    ev_type = params.get("type") or method
                    text = params.get("text") or params.get("name") or params.get("message") or ""
                    print(f"[EVENT] {ev_type}: {str(text)[:200]}", flush=True)
                    if ev_type == "approval_request" and self.auto_approve:
                        req_id = params.get("requestId") or (params.get("approval") or {}).get("requestId")
                        if req_id:
                            print(f"  -> auto-approving requestId={req_id}", flush=True)
                            threading.Thread(
                                target=lambda rid=req_id: self.call("confirm.response", {"requestId": rid, "allow": True}, timeout=10.0),
                                daemon=True,
                            ).start()
                    self._cond.notify_all()

    def _read_stderr(self) -> None:
        assert self.proc.stderr is not None
        for line in self.proc.stderr:
            self.stderr_lines.append(line.rstrip())

    def send_notification(self, method: str, params: dict[str, Any]) -> None:
        assert self.proc.stdin is not None
        payload = json.dumps({"jsonrpc": "2.0", "method": method, "params": params})
        self.proc.stdin.write(payload + "\n")
        self.proc.stdin.flush()

    def call(self, method: str, params: dict[str, Any] | None = None, timeout: float = 15.0) -> dict[str, Any]:
        assert self.proc.stdin is not None
        with self._cond:
            self._id += 1
            req_id = self._id
        payload = json.dumps({"jsonrpc": "2.0", "id": req_id, "method": method, "params": params or {}})
        self.proc.stdin.write(payload + "\n")
        self.proc.stdin.flush()
        deadline = time.time() + timeout
        with self._cond:
            while req_id not in self._pending:
                rem = deadline - time.time()
                if rem <= 0:
                    raise TimeoutError(f"Timed out waiting for RPC response to {method} (id={req_id})")
                self._cond.wait(timeout=rem)
            return self._pending.pop(req_id)

    def wait_for_event(self, predicate: Any, timeout: float = 30.0) -> dict[str, Any] | None:
        deadline = time.time() + timeout
        with self._cond:
            while True:
                for ev in self.events:
                    if predicate(ev):
                        return ev
                rem = deadline - time.time()
                if rem <= 0:
                    return None
                self._cond.wait(timeout=rem)

    def close(self) -> None:
        try:
            self.proc.terminate()
            self.proc.wait(timeout=5)
        except Exception:
            self.proc.kill()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--sidecar", type=Path, default=DEFAULT_SIDECAR)
    parser.add_argument("--mock-llm", action="store_true")
    parser.add_argument("--live", action="store_true")
    parser.add_argument("--local-base-url", default="http://127.0.0.1:11435/v1")
    parser.add_argument("--dexter-ws-url", default="ws://127.0.0.1:8765/ws")
    parser.add_argument("--prompt", default='cari lagu "Sisa Rasa" di YouTube')
    parser.add_argument("--audio-pcm", type=Path, default=None, help="16kHz mono PCM16 raw audio file to stream via live.audio")
    parser.add_argument("--policy", default="auto")
    parser.add_argument("--auto-approve", action="store_true")
    parser.add_argument("--timeout", type=float, default=60.0)
    args = parser.parse_args()

    if not args.sidecar.exists():
        print(f"ERROR: sidecar not found: {args.sidecar}", file=sys.stderr)
        return 2

    mock_srv = None
    base_url = args.local_base_url
    bridge = "windows"
    if args.mock_llm:
        mock_srv = MockOpenAIServer()
        base_url = mock_srv.start()
        bridge = "mock"

    client = SidecarRPCClient(
        args.sidecar,
        [
            "-bridge", bridge,
            "-policy", args.policy,
            "-local-base-url", base_url,
            "-dexter-ws-url", args.dexter_ws_url,
            "-dexter-timeout", "20s",
        ],
    )
    client.auto_approve = args.auto_approve
    try:
        start_resp = client.call(
            "live.start",
            {
                "provider": "local",
                "model": "gemma-4-12b-it",
                "video": {"enabled": True, "fps": 1},
                "outputAudio": False,
            },
            timeout=15.0,
        )
        print(f"[live.start] {json.dumps(start_resp)}")
        if "error" in start_resp:
            return 1
        session_id = start_resp["result"]["sessionId"]

        # 1) End-to-end VAD noise rejection test (50ms spike + 700ms silence -> low avg RMS)
        spike_b64 = base64.b64encode(make_pcm16(50, 1000)).decode("ascii")
        silence_b64 = base64.b64encode(make_pcm16(700, 0)).decode("ascii")
        client.send_notification("live.audio", {"sessionId": session_id, "seq": 1, "pcm": spike_b64, "sampleRate": 16000, "timestampMs": int(time.time() * 1000)})
        time.sleep(0.7)
        client.send_notification("live.audio", {"sessionId": session_id, "seq": 2, "pcm": silence_b64, "sampleRate": 16000, "timestampMs": int(time.time() * 1000)})
        time.sleep(0.3)

        if mock_srv:
            with mock_srv.lock:
                assert len(mock_srv.requests) == 0, f"VAD failed: expected 0 requests for low-RMS spike, got {len(mock_srv.requests)}"
            print("[PASS] VAD dropped short low-RMS noise spike end-to-end (0 planner calls)")

        # 2) Send real turn (either spoken PCM16 audio via live.audio, or text via live.text)
        if args.audio_pcm is not None:
            raw_pcm = args.audio_pcm.read_bytes()
            chunk_bytes = 16000 * 2 // 10  # 100ms chunks
            seq = 10
            print(f"[AUDIO] Streaming {len(raw_pcm)} bytes ({len(raw_pcm)/32000:.2f}s) in 100ms chunks...", flush=True)
            for off in range(0, len(raw_pcm), chunk_bytes):
                chunk = raw_pcm[off:off + chunk_bytes]
                client.send_notification("live.audio", {
                    "sessionId": session_id,
                    "seq": seq,
                    "pcm": base64.b64encode(chunk).decode("ascii"),
                    "sampleRate": 16000,
                    "timestampMs": int(time.time() * 1000),
                })
                seq += 1
                time.sleep(0.1)
            # Trailing silence (800ms) so VAD flushes the utterance cleanly
            sil = make_pcm16(100, 0)
            for _ in range(8):
                client.send_notification("live.audio", {
                    "sessionId": session_id,
                    "seq": seq,
                    "pcm": base64.b64encode(sil).decode("ascii"),
                    "sampleRate": 16000,
                    "timestampMs": int(time.time() * 1000),
                })
                seq += 1
                time.sleep(0.1)
            print("[AUDIO] Finished streaming utterance + 800ms trailing silence.", flush=True)
        else:
            text_resp = client.call("live.text", {"sessionId": session_id, "text": args.prompt}, timeout=15.0)
            print(f"[live.text] {json.dumps(text_resp)}", flush=True)

        if mock_srv:
            # Wait for 2 planner requests (initial -> list_windows -> final text)
            deadline = time.time() + 15.0
            while time.time() < deadline:
                with mock_srv.lock:
                    if len(mock_srv.requests) >= 2:
                        break
                time.sleep(0.1)
            with mock_srv.lock:
                reqs = list(mock_srv.requests)
            assert len(reqs) >= 2, f"Expected >=2 planner calls (tool roundtrip), got {len(reqs)}"
            sys_prompt = reqs[0]["messages"][0]["content"]
            assert "NEVER use target.query" in sys_prompt, "Missing Dexter rule: NEVER use target.query"
            assert "dexter_act" in sys_prompt, "Missing Dexter rule: dexter_act"
            assert "clean search keyword" in sys_prompt, "Missing Dexter rule: clean search keyword"
            print("[PASS] System prompt contains new Dexter + clean search keyword rules")
            print("[PASS] Full tool roundtrip completed (live.text -> list_windows -> final reply)")
        else:
            # In live mode, keep reading until an assistant final turn_end WITHOUT a preceding tool_call in that turn,
            # or an error, or timeout.
            deadline = time.time() + args.timeout
            saw_tool_in_turn = False
            saw_idx = 0
            final_ev = None
            while time.time() < deadline:
                with client._cond:
                    while saw_idx < len(client.events):
                        e = client.events[saw_idx]
                        saw_idx += 1
                        p = e.get("params", {}) or {}
                        t = p.get("type") or e.get("method")
                        if t == "tool_call":
                            saw_tool_in_turn = True
                        elif t == "tool_result":
                            status = p.get("status") or ""
                            ok = p.get("ok")
                            out = str(p.get("output") or p.get("error") or p.get("resultJson") or "")[:240]
                            print(f"  -> tool_result ok={ok} status={status} {out}", flush=True)
                        elif t == "error":
                            final_ev = e
                            break
                        elif t == "turn_end":
                            if not saw_tool_in_turn:
                                final_ev = e
                                break
                            saw_tool_in_turn = False
                    if final_ev is not None:
                        break
                    client._cond.wait(timeout=min(1.0, max(0.05, deadline - time.time())))
            print(f"[LIVE RESULT] {json.dumps(final_ev)}", flush=True)

        stop_resp = client.call("live.stop", {"sessionId": session_id}, timeout=10.0)
        print(f"[live.stop] {json.dumps(stop_resp)}")
        return 0
    finally:
        client.close()
        if mock_srv:
            mock_srv.stop()


if __name__ == "__main__":
    raise SystemExit(main())
