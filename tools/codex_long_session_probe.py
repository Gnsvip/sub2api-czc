"""Observe a real Codex client on loopback. No account, upstream, or user data."""
import json
import os
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


def probe(case):
    turns = []

    class Stub(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_POST(self):
            data = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            if not self.path.endswith(("/responses", "/responses/compact")):
                self.send_error(404)
                return
            compact = self.path.endswith("/compact") or b'"compaction_trigger"' in data
            turns.append("compact" if compact else "ordinary")
            if len(turns) > 5:
                self.send_error(400)
                return
            error = dict(code="context_length_exceeded", type="invalid_request_error",
                         message="Your input exceeds the context window of this model. Please adjust your input and try again.",
                         param="input")
            if case == "413":
                error.update(code="request_too_large", message="Use /compact or start a new session.")
            if len(turns) == 1 and case in ("400", "413"):
                self.send_response(int(case))
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps({"error": error}).encode())
                return
            item = dict(type="compaction", id="cmp_mock", encrypted_content="mock")
            if self.path.endswith("/compact"):
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps({"output": [item]}).encode())
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()

            def send(name, **payload):
                data = json.dumps(dict(type=name, **payload))
                self.wfile.write(f"event: {name}\ndata: {data}\n\n".encode())

            if len(turns) == 1 and case == "sse":
                send("response.failed", response={"status": "failed", "error": error})
                return
            if not compact:
                item = dict(type="message", id="msg_mock", role="assistant", status="completed",
                            content=[dict(type="output_text", text="LOOPBACK_OK", annotations=[])])
            send("response.created", response={"id": "resp_mock", "status": "in_progress"})
            send("response.output_item.added", output_index=0, item=item)
            send("response.output_item.done", output_index=0, item=item)
            send("response.completed", response={"id": "resp_mock", "status": "completed", "output": [item]})

    with tempfile.TemporaryDirectory() as tmp, ThreadingHTTPServer(("127.0.0.1", 0), Stub) as http:
        threading.Thread(target=http.serve_forever, daemon=True).start()
        root = Path(tmp)
        (root / "config.toml").write_text(f"""
model = "gpt-5.4"
model_provider = "loopback"
[model_providers.loopback]
name = "loopback"
base_url = "http://127.0.0.1:{http.server_port}/v1"
wire_api = "responses"
request_max_retries = 0
stream_max_retries = 0
supports_websockets = false
[analytics]
enabled = false
""")
        try:
            result = subprocess.run(["codex", "exec", "--ephemeral", "--skip-git-repo-check",
                                     "--sandbox", "read-only", "Reply only LOOPBACK_OK. Do not use tools."],
                                    cwd=tmp, env=dict(PATH=os.environ["PATH"], HOME=tmp, CODEX_HOME=tmp,
                                                      HTTP_PROXY="http://127.0.0.1:1", HTTPS_PROXY="http://127.0.0.1:1",
                                                      NO_PROXY="127.0.0.1,localhost"),
                                    timeout=45, capture_output=True)
        finally:
            http.shutdown()
        if not turns:
            raise RuntimeError("Client did not reach mock: " + result.stderr.decode(errors="replace")[-700:])
        ok = result.returncode == 0 and b"LOOPBACK_OK" in result.stdout
        print(json.dumps(dict(case=case, requests=turns, completed=ok, exit_code=result.returncode,
                              compact_then_resume=ok and turns == ["ordinary", "compact", "ordinary"])))
        if case == "control" and not ok:
            raise RuntimeError(result.stderr.decode(errors="replace")[-700:])
        if len(turns) > 5:
            raise RuntimeError("Client loop")


if __name__ == "__main__":
    for scenario in ("control", "sse", "400", "413"):
        probe(scenario)
