"""Exercise the real Codex app-server with an isolated, synthetic screenshot history.

The Go integration test owns both ingress URLs. Only the Responses model is a
stub. It requires the original tool calls, issues a fresh checkpoint, and will
not answer a follow-up unless Codex actually installs that checkpoint.
"""
import argparse
import base64
import hashlib
import json
import os
import queue
import random
import re
import struct
import subprocess
import tempfile
import threading
import tomllib
import zlib
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


MIB = 1 << 20
PICTURES = 13
TASK = "RECOVERY_TASK_79"
FOLLOWUP = "RESUME_TEST_79"
ANSWER = "RECOVERY_COMPLETE_79"
TEMPLATE = """
model = "gpt-5.4"
model_provider = "sub2api"
model_context_window = 272000
model_auto_compact_token_limit = 18000
web_search = "live"
[model_providers.sub2api]
name = "Sub2API"
base_url = "http://127.0.0.1:1"
wire_api = "responses"
experimental_bearer_token = "sk-loopback-only"
requires_openai_auth = false
supports_websockets = false
http_headers = { "x-openai-actor-authorization" = "local-image-extension" }
[model_providers.sub2api.capabilities]
remote_compaction = "v2"
"""


def check(condition, message):
    if not condition:
        raise RuntimeError(message)


def screenshot(index):
    # Valid, distinct RGB PNGs. Incompressible pixels prevent a tiny repetitive
    # string from substituting for an actual 52 MiB ingress upload.
    def chunk(tag, body):
        return struct.pack(">I", len(body)) + tag + body + struct.pack(">I", zlib.crc32(tag + body))

    rand = random.Random(index)
    pixels = b"".join(b"\0" + rand.randbytes(3072) for _ in range(1024))
    header = struct.pack(">IIBBBBB", 1024, 1024, 8, 2, 0, 0, 0)
    png = (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
           + chunk(b"IDAT", zlib.compress(pixels, 0)) + chunk(b"IEND", b""))
    return "data:image/png;base64," + base64.b64encode(png).decode("ascii")


def send_event(handler, kind, **fields):
    payload = json.dumps(dict(type=kind, **fields))
    handler.wfile.write(f"event: {kind}\ndata: {payload}\n\n".encode())


class Model(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        self.server.calls.append("unexpected")
        try:
            check(self.path in ("/responses", "/v1/responses"), "unexpected model path")
            length = int(self.headers.get("Content-Length", 0))
            check(0 < length <= 96 * MIB, "missing or invalid model content length")
            body = self.rfile.read(length)
            items = json.loads(body)["input"]
            types = [i.get("type") for i in items]
            compact = "compaction_trigger" in types
            kind = "compact" if compact else "ordinary"
            self.server.calls[-1] = kind
            print(f"model={kind} bytes={len(body)} items={len(items)}", flush=True)
            if compact:
                check(self.server.calls == ["compact"], "duplicate or late compaction")
                check(50 * MIB < len(body) < 60 * MIB, "wrong old-history size")
                check(TASK.encode() in body and types.count("compaction_trigger") == 1,
                      "missing task or incorrect V2 trigger count")
                pairs = [(i["type"], i.get("call_id")) for i in items
                         if i.get("type") in ("function_call", "function_call_output")]
                check(pairs == [(k, f"call_{n}") for n in range(PICTURES)
                                for k in ("function_call", "function_call_output")],
                      "missing or unpaired tool calls")
                hashes = [hashlib.sha256(p["image_url"].encode()).digest()
                          for i in items if i["type"] == "function_call_output"
                          for p in i["output"] if p["type"] == "input_image"]
                check(hashes == self.server.hashes, "changed screenshot payloads")
                self.server.checkpoint = os.urandom(24).hex()
                result = dict(type="compaction", id="cmp_test",
                              encrypted_content=self.server.checkpoint)
            else:
                check(self.server.calls == ["compact", "ordinary"], "unexpected ordinary request")
                check(len(body) < MIB and b"data:image/" not in body, "history was not compacted")
                check([i["encrypted_content"] for i in items if i["type"] == "compaction"]
                      == [self.server.checkpoint], "missing or mismatched compacted history")
                check(FOLLOWUP.encode() in body, "missing follow-up prompt")
                result = dict(type="message", id="msg_ok", role="assistant", status="completed",
                              content=[dict(type="output_text", text=ANSWER, annotations=[])])
        except Exception as exc:
            self.server.failures.append(str(exc)[:180])
            self.send_error(400)
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        rid = "resp_" + os.urandom(8).hex()
        send_event(self, "response.created", response=dict(id=rid, status="in_progress"))
        send_event(self, "response.output_item.added", output_index=0, item=result)
        send_event(self, "response.output_item.done", output_index=0, item=result)
        send_event(self, "response.completed", response=dict(id=rid, status="completed", output=[result]))


class Client:
    def __init__(self, process):
        self.process = process
        self.serial = 0
        self.queue = queue.Queue()
        self.events = []
        threading.Thread(target=self.read, daemon=True).start()

    def read(self):
        try:
            for line in self.process.stdout:
                self.queue.put(json.loads(line))
        finally:
            self.queue.put(None)

    def send(self, **payload):
        self.process.stdin.write(json.dumps(payload).encode() + b"\n")
        self.process.stdin.flush()

    def rpc(self, method, **params):
        self.serial += 1
        self.send(id=self.serial, method=method, params=params)
        while True:
            packet = self.queue.get(timeout=60)
            check(packet is not None, f"app-server exited during {method}")
            if packet.get("id") == self.serial and "method" not in packet:
                check("result" in packet, f"{method}: {str(packet.get('error'))[:240]}")
                return packet["result"]
            self.events.append(packet)

    def turn(self, method, **params):
        self.events.clear()
        self.rpc(method, threadId=self.thread, **params)
        seen = []
        while True:
            event = self.events.pop(0) if self.events else self.queue.get(timeout=60)
            check(event is not None, "app-server exited during turn")
            payload = event.get("params", {})
            if payload.get("threadId") != self.thread:
                continue
            if event["method"] in ("error", "turn/completed", "item/completed"):
                seen.append(payload)
            if event["method"] == "turn/completed":
                status = payload["turn"]["status"]
                print(f"{method} status={status} error={str(payload['turn'].get('error'))[:220]}", flush=True)
                return status, json.dumps(seen)

    def seed(self, images):
        self.rpc("initialize", clientInfo=dict(name="codex_cli_rs", version="0.179.0"),
                 capabilities=dict(experimentalApi=True))
        self.send(method="initialized")
        result = self.rpc("thread/start", ephemeral=True, sandbox="read-only", approvalPolicy="never")
        self.thread = result["thread"]["id"]
        self.rpc("thread/inject_items", threadId=self.thread,
                 items=[dict(type="message", role="user", content=[dict(type="input_text", text=TASK)])])
        for n, url in enumerate(images):
            self.rpc("thread/inject_items", threadId=self.thread, items=[
                dict(type="function_call", call_id=f"call_{n}", name="view_image", arguments="{}"),
                dict(type="function_call_output", call_id=f"call_{n}",
                     output=[dict(type="input_image", image_url=url)])])


@contextmanager
def app_server(template, ingress, automatic):
    check(re.fullmatch(r"http://127\.0\.0\.1:[0-9]+(?:/v1)?", ingress), "loopback only")
    config = template.replace("http://127.0.0.1:1\"", ingress.removesuffix("/v1") + '"')
    if not automatic:
        config = re.sub(r"(?m)^model_auto_compact_token_limit\s*=\s*18000\s*$", "", config)
    parsed = tomllib.loads(config)
    provider = parsed["model_providers"][parsed["model_provider"]]
    check(provider["base_url"] == ingress.removesuffix("/v1"), "incorrect test base URL")
    check(provider["experimental_bearer_token"] == "sk-loopback-only", "non-test credentials")
    check(provider["capabilities"]["remote_compaction"] == "v2", "missing V2 support")
    check(parsed.get("model_auto_compact_token_limit") == (18000 if automatic else None),
          "wrong compaction limit")
    with tempfile.TemporaryDirectory() as home, tempfile.TemporaryFile() as errors:
        Path(home, "config.toml").write_text(config)
        env = dict(PATH=os.environ["PATH"], HOME=home, CODEX_HOME=home,
                   HTTP_PROXY="http://127.0.0.1:1", HTTPS_PROXY="http://127.0.0.1:1",
                   NO_PROXY="127.0.0.1,localhost")
        with subprocess.Popen(["codex", "-c", "analytics.enabled=false",
                               "app-server", "--listen", "stdio://"],
                              cwd=home, env=env, stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE, stderr=errors) as process:
            try:
                yield Client(process)
            except Exception:
                errors.seek(0)
                print(errors.read().decode(errors="replace")[-700:], flush=True)
                raise
            finally:
                process.stdin.close()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.terminate()
                    try:
                        process.wait(timeout=2)
                    except subprocess.TimeoutExpired:
                        process.kill()


def run(args):
    template = args.config.read_text() if args.config else TEMPLATE
    images = [screenshot(n) for n in range(PICTURES)]
    with ThreadingHTTPServer(("127.0.0.1", args.upstream_port), Model) as upstream:
        upstream.hashes = [hashlib.sha256(image.encode()).digest() for image in images]
        threading.Thread(target=upstream.serve_forever, daemon=True).start()
        for case, url in (("legacy", args.legacy), ("manual", args.guarded), ("automatic", args.guarded)):
            upstream.calls, upstream.failures = [], []
            print(f"scenario={case} pictures={len(images)}", flush=True)
            try:
                with app_server(template, url, case == "automatic") as client:
                    client.seed(images)
                    prompt = [dict(type="text", text=FOLLOWUP)]
                    if case == "legacy":
                        for method, params in (("turn/start", {"input": prompt}), ("thread/compact/start", {})):
                            status, events = client.turn(method, **params)
                            check("413" in events and ANSWER not in events, f"{method} missing 413")
                        check(not upstream.calls, "legacy Nginx let a large request through")
                    else:
                        if case == "manual":
                            status, _ = client.turn("thread/compact/start")
                            check(status == "completed" and upstream.calls == ["compact"],
                                  "manual compact did not complete")
                        status, events = client.turn("turn/start", input=prompt)
                        check(status == "completed" and ANSWER in events, "missing model answer")
                        check(upstream.calls == ["compact", "ordinary"], "incorrect submission count")
                    check(not upstream.failures, "model checks failed")
            finally:
                print(json.dumps(dict(case=case, calls=upstream.calls, failures=upstream.failures)), flush=True)
        upstream.shutdown()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--legacy", required=True)
    parser.add_argument("--guarded", required=True)
    parser.add_argument("--upstream-port", type=int, required=True)
    parser.add_argument("--config", type=Path, default=os.environ.get("CODEX_CC_TEST_CONFIG"))
    run(parser.parse_args())
