"""Exercise the real Codex app-server with an isolated, synthetic screenshot history.

The Go integration test owns both ingress URLs. The Responses stub requires the
original image digests, issues a fresh checkpoint or summary, and will not
answer a follow-up unless Codex actually installs that checkpoint or summary.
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
import sys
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
AGAIN = "SECOND_PROMPT_79"
SECOND_ANSWER = "SECOND_RESPONSE_79"
PASTED = "pasted-before-limit"
COPY = "recover-copy"
LARGE = "manual-99m"
SCENARIOS = ("legacy", "no-retry", "manual", "automatic", "user-images", PASTED, COPY, LARGE)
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
stream_max_retries = 0
request_max_retries = 0
http_headers = { "x-openai-actor-authorization" = "local-image-extension" }
capabilities.remote_compaction = "v2"
"""


def check(condition, message):
    if not condition:
        raise RuntimeError(message)


def screenshot(index, size=1024):
    # Valid, distinct RGB PNGs. Incompressible pixels prevent a tiny repetitive
    # string from substituting for an actual 52 MiB ingress upload.
    def chunk(tag, body):
        return struct.pack(">I", len(body)) + tag + body + struct.pack(">I", zlib.crc32(tag + body))

    rand = random.Random(index)
    pixels = b"".join(b"\0" + rand.randbytes(3 * size) for _ in range(size))
    header = struct.pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0)
    png = (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
           + chunk(b"IDAT", zlib.compress(pixels, 0)) + chunk(b"IEND", b""))
    return "data:image/png;base64," + base64.b64encode(png).decode("ascii")


def send_event(handler, kind, **fields):
    payload = json.dumps(dict(type=kind, **fields))
    handler.wfile.write(f"event: {kind}\ndata: {payload}\n\n".encode())


def image_digests(items):
    hashes = []
    for item in items:
        parts = item.get("output") if item["type"] == "function_call_output" else item.get("content")
        if isinstance(parts, list):
            hashes.extend(hashlib.sha256(p["image_url"].encode()).digest()
                          for p in parts if p.get("type") == "input_image")
    return hashes


class Model(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        self.server.calls.append("unexpected")
        try:
            check(self.path in ("/responses", "/v1/responses"), "unexpected model path")
            length = int(self.headers.get("Content-Length", 0))
            large = self.server.case == LARGE
            check(0 < length <= (128 if large else 96) * MIB, "missing or invalid model content length")
            body = self.rfile.read(length)
            items = json.loads(body)["input"]
            types = [i.get("type") for i in items]
            local = self.server.case == PASTED
            compact = "compaction_trigger" in types
            summary = local and b"CONTEXT CHECKPOINT COMPACTION" in body
            kind = "compact" if compact else ("summary" if summary else "ordinary")
            self.server.calls[-1] = kind
            images = image_digests(items)
            print(f"model={kind} bytes={len(body)} items={len(items)} images={len(images)}", flush=True)
            if self.server.case == COPY:
                check(self.server.calls == ["ordinary"], "offline copy attempted extra inference")
                check(images == self.server.hashes[-1:], "wrong latest screenshot in copy")
                check(len(body) < 5*MIB and TASK.encode() in body and FOLLOWUP.encode() in body,
                      "missing original task or follow-up")
                check(all(f"Screenshot {n}".encode() in body for n in range(PICTURES)),
                      "user message lost")
                check(body.count(b"Local screenshot #") == PICTURES-1, "unmarked archived screenshot")
                result = dict(type="message", id="msg_copy", role="assistant", status="completed",
                              content=[dict(type="output_text", text=ANSWER, annotations=[])])
            elif summary:
                check(self.server.calls == ["summary"], "duplicate or late local summary")
                check(44 * MIB < len(body) < 50 * MIB, "local summary exceeds original ceiling")
                check(images == self.server.hashes, "user screenshots missing before summarization")
                check(TASK.encode() in body and FOLLOWUP.encode() not in body,
                      "wrong history selected for automatic summary")
                self.server.checkpoint = "SUMMARY_" + os.urandom(24).hex()
                result = dict(type="message", id="msg_summary", role="assistant", status="completed",
                              content=[dict(type="output_text", text=self.server.checkpoint,
                                            annotations=[])])
            elif compact:
                check(not local, "unexpected V2 invocation on local-summary profile")
                check(self.server.calls == ["compact"], "duplicate or late compaction")
                low, high = (99, 100) if large else (50, 60)
                check(low * MIB < len(body) < high * MIB, "wrong old-history size")
                check(TASK.encode() in body and types.count("compaction_trigger") == 1,
                      "missing task or incorrect V2 trigger count")
                pairs = [(i["type"], i.get("call_id")) for i in items
                         if i.get("type") in ("function_call", "function_call_output")]
                expected_pairs = [] if self.server.case == "user-images" else [
                    (k, f"call_{n}") for n in range(PICTURES)
                    for k in ("function_call", "function_call_output")]
                check(pairs == expected_pairs,
                      "missing or unpaired tool calls")
                check(images == self.server.hashes, "changed historical screenshots")
                self.server.checkpoint = os.urandom(24).hex()
                result = dict(type="compaction", id="cmp_test",
                              encrypted_content=self.server.checkpoint)
            else:
                start = "summary" if local else "compact"
                second = self.server.calls == [start, "ordinary", "ordinary"]
                with_current = self.server.case in ("automatic", PASTED)
                check(self.server.calls == [start, "ordinary"] or (second and with_current),
                      "unexpected ordinary request")
                check(len(body) < MIB, "history was not compacted")
                expected = [self.server.current] if with_current else []
                check(images == expected, "current screenshot lost, duplicated or changed")
                if local:
                    check(body.count(self.server.checkpoint.encode()) == 1 and TASK.encode() in body,
                          "client discarded the original task or the returned summary")
                else:
                    check([i["encrypted_content"] for i in items if i["type"] == "compaction"]
                          == [self.server.checkpoint], "missing or mismatched compacted history")
                check(FOLLOWUP.encode() in body, "missing follow-up prompt")
                if second:
                    check(AGAIN.encode() in body and ANSWER.encode() in body, "missing prior answer")
                result = dict(type="message", id="msg_" + str(len(self.server.calls)),
                              role="assistant", status="completed", content=[
                                  dict(type="output_text", text=SECOND_ANSWER if second else ANSWER,
                                       annotations=[])])
        except Exception as exc:
            self.server.failures.append(str(exc) if isinstance(exc, RuntimeError) else type(exc).__name__)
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
                error = str(payload["turn"].get("error"))
                codes = sorted(set(re.findall(r"\b[45]\d\d\b", error)))
                print(f"{method} status={status} error_codes={codes}", flush=True)
                return status, json.dumps(seen)

    def seed(self, images, user_images, persistent=False):
        self.rpc("initialize", clientInfo=dict(name="codex_cli_rs", version="0.179.0"),
                 capabilities=dict(experimentalApi=True))
        self.send(method="initialized")
        result = self.rpc("thread/start", ephemeral=not persistent, sandbox="read-only", approvalPolicy="never")
        self.thread = result["thread"]["id"]
        self.rpc("thread/inject_items", threadId=self.thread,
                 items=[dict(type="message", role="user", content=[dict(type="input_text", text=TASK)])])
        for n, url in enumerate(images):
            image = dict(type="input_image", image_url=url)
            if user_images:
                items = [dict(type="message", role="user", content=[
                    dict(type="input_text", text=f"Screenshot {n}"), image])]
            else:
                items = [
                    dict(type="function_call", call_id=f"call_{n}", name="view_image", arguments="{}"),
                    dict(type="function_call_output", call_id=f"call_{n}", output=[image])]
            self.rpc("thread/inject_items", threadId=self.thread, items=items)


@contextmanager
def app_server(template, ingress, case):
    check(re.fullmatch(r"http://127\.0\.0\.1:[0-9]+(?:/v1)?", ingress), "loopback only")
    config = template.replace("http://127.0.0.1:1\"", ingress.removesuffix("/v1") + '"')
    automatic = case in ("automatic", "user-images", PASTED)
    if not automatic:
        config = re.sub(r"(?m)^model_auto_compact_token_limit\s*=\s*18000\s*$", "", config)
    if case == "legacy" or (case == PASTED and template == TEMPLATE):
        config = re.sub(r"(?m)^capabilities\.remote_compaction\s*=.*$", "", config)
    if case == "legacy":
        config = re.sub(r"(?m)^(?:stream|request)_max_retries\s*=.*$", "", config)
    parsed = tomllib.loads(config)
    provider = parsed["model_providers"][parsed["model_provider"]]
    check(provider["base_url"] == ingress.removesuffix("/v1"), "incorrect test base URL")
    check(provider["experimental_bearer_token"] == "sk-loopback-only", "non-test credentials")
    compact = provider.get("capabilities", {}).get("remote_compaction")
    check(compact == (None if case in ("legacy", PASTED) else "v2"), "wrong V2 configuration")
    for k in ("stream_max_retries", "request_max_retries"):
        check(provider.get(k) == (None if case == "legacy" else 0), "wrong retry policy")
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
                client = Client(process)
                client.home = Path(home)
                yield client
            except Exception:
                errors.seek(0)
                diagnostic = errors.read().decode(errors="replace")[-700:]
                print(re.sub("[A-Za-z0-9+/=]{64,}", "[omitted]", diagnostic), flush=True)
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


def recover_copy(client, upstream, images):
    client.seed(images, True, persistent=True)
    status, events = client.turn("turn/start", input=[dict(type="text", text="COPY_ATTEMPT")])
    check(status == "failed" and "413" in events and not upstream.calls, "original was not blocked")
    client.rpc("thread/unsubscribe", threadId=client.thread)
    candidates = list(client.home.rglob(f"rollout-*-{client.thread}.jsonl"))
    check(len(candidates) == 1, "no unique persisted rollout")
    source = candidates[0]
    def original_digest():
        with source.open("rb") as stream:
            return hashlib.file_digest(stream, "sha256").digest()

    before = original_digest()
    schema = set()
    with source.open("rb") as stream:
        for line in stream:
            event = json.loads(line)
            obj = event["payload"]
            schema.add((event["type"], obj.get("type", "")))
    print(f"persisted bytes={source.stat().st_size} schema={sorted(schema)}", flush=True)
    command = [sys.executable, str(Path(__file__).with_name("codex_screenshot_copy.py")), str(source)]
    def run_tool(*args):
        p = subprocess.run(command + list(args), timeout=45, capture_output=True)
        check(p.returncode == 0, "copy: " + p.stderr.decode(errors="replace")[-240:])
        return json.loads(p.stdout)
    dry = run_tool()
    print(f"analysis eligible={dry['image_count']} kept={dry['preserved_user_images']}", flush=True)
    check(before == original_digest(), "analysis edited source")
    report = run_tool("--create-copy")
    check(report["thread_id"] != client.thread and report["image_count"] == PICTURES-1,
          "wrong copied identity or image count")
    for index, image in enumerate(images[:-1], 1):
        saved = Path(report["directory"], "images", f"{index:04}.png")
        check(saved.read_bytes() == base64.b64decode(image.split(",")[1]), "archive bytes changed")
    print(f"archived={report['image_count']} source={report['source_bytes']} copy={report['copy_bytes']}", flush=True)
    result = client.rpc("thread/resume", threadId=report["thread_id"], sandbox="read-only",
                        approvalPolicy="never")
    client.thread = result["thread"]["id"]
    check(client.thread == report["thread_id"], "did not reopen the copy")
    status, events = client.turn("turn/start", input=[dict(type="text", text=FOLLOWUP)])
    check(status == "completed" and ANSWER in events and upstream.calls == ["ordinary"],
          "copy could not continue")
    check(before == original_digest(), "original changed during copy/resume")


def exercise(client, upstream, images, current):
    case = upstream.case
    if case == COPY:
        return recover_copy(client, upstream, images)
    client.seed(images, case in ("user-images", PASTED))
    prompt = [dict(type="text", text=FOLLOWUP)]
    if case in ("legacy", "no-retry"):
        for method, params in (("turn/start", {"input": prompt}), ("thread/compact/start", {})):
            status, events = client.turn(method, **params)
            check(status == "failed" and "413" in events and ANSWER not in events,
                  f"{method} missing 413")
        check(not upstream.calls, "legacy Nginx let a large request through")
        return
    if case in ("manual", LARGE):
        status, rejected = client.turn("turn/start", input=[dict(type="text", text="FIRST_ATTEMPT_79")])
        check(status == "failed" and "413" in rejected and not upstream.calls,
              "manual baseline did not fail at ingress")
        status, _ = client.turn("thread/compact/start")
        check(status == "completed" and upstream.calls == ["compact"], "manual compaction failed")
    if case in ("automatic", PASTED):
        prompt.append(dict(type="image", url=current))
    status, events = client.turn("turn/start", input=prompt)
    if case == "user-images":
        # Codex retains recent user images. With these particular PNGs, the
        # ordinary post-checkpoint body still exceeds the ordinary limit.
        check(status == "failed" and "413" in events and ANSWER not in events,
              "expected post-compaction user-image limit")
        guided = "retained_images_too_large" in events or "Codex kept" in events
        status, events = client.turn("thread/compact/start")
        check(status == "failed" and "413" in events, "did not block repeated paid compaction")
        check(upstream.calls == ["compact"], "unexpected submission after user-image 413")
        check(guided, "missing retained-image recovery guidance")
        return
    check(status == "completed" and ANSWER in events, "missing model answer")
    start = "summary" if case == PASTED else "compact"
    check(upstream.calls == [start, "ordinary"], "incorrect submission count")
    if case in ("automatic", PASTED):
        status, events = client.turn("turn/start", input=[dict(type="text", text=AGAIN)])
        check(status == "completed" and SECOND_ANSWER in events, "missing second answer")
        check(upstream.calls == [start, "ordinary", "ordinary"], "extra compaction or replay")


def run(args):
    template = args.config.read_text() if args.config else TEMPLATE
    images = [screenshot(n) for n in range(PICTURES)]
    current = screenshot(PICTURES, size=256)
    failed = []
    with ThreadingHTTPServer(("127.0.0.1", args.upstream_port), Model) as upstream:
        hashes = [hashlib.sha256(image.encode()).digest() for image in images]
        upstream.current = hashlib.sha256(current.encode()).digest()
        threading.Thread(target=upstream.serve_forever, daemon=True).start()
        for case in ([args.scenario] if args.scenario else SCENARIOS):
            upstream.case, upstream.calls, upstream.failures = case, [], []
            upstream.checkpoint = None
            url = args.legacy if case in ("legacy", "no-retry", PASTED, COPY) else args.guarded
            history = images[:11] if case == PASTED else images
            upstream.hashes = hashes[:len(history)]
            if case == LARGE:
                # Roughly 99.4 MiB of actual image URLs without increasing
                # the number of injected tool calls or changing their order.
                url = args.guarded_v2
                history = [screenshot(n, size=1415) for n in range(PICTURES)]
                upstream.hashes = [hashlib.sha256(image.encode()).digest() for image in history]
            print(f"scenario={case} pictures={len(history)}", flush=True)
            before = args.ingress_log.stat().st_size
            try:
                profile = (Path(str(args.config) + ".pasted").read_text()
                           if case == PASTED and args.config else template)
                with app_server(profile, url, case) as client:
                    exercise(client, upstream, history, current)
                check(not upstream.failures, "model checks failed")
                logged = args.ingress_log.read_bytes()[before:]
                statuses = logged.count(b" 413 ")
                print(f"scenario={case} nginx_413={statuses}", flush=True)
                if case == "legacy":
                    check(statuses >= 2, "missing baseline failures")
                else:
                    expected = {"no-retry": 2, "manual": 1, "user-images": 2, COPY: 1, LARGE: 1}.get(case, 0)
                    check(statuses == expected, "unexpected client replay or missing 413")
                if case == LARGE:
                    # A proxy-level 413 would leave upstream_status empty.
                    blocked = re.search(rb"/responses 413 bytes=(\d+) forwarded=413", logged)
                    check(blocked and 99 * MIB < int(blocked[1]) < 100 * MIB,
                          "missing 99 MiB ordinary rejection from the outer gateway")
            except Exception as exc:
                print(f"{case} failure: {type(exc).__name__} {str(exc)[:240]}", flush=True)
                failed.append(case)
            finally:
                print(json.dumps(dict(case=case, calls=upstream.calls, failures=upstream.failures)), flush=True)
        upstream.shutdown()
    check(not failed, f"failed scenarios: {failed}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--legacy", required=True)
    parser.add_argument("--guarded", required=True)
    parser.add_argument("--guarded-v2", required=True)
    parser.add_argument("--upstream-port", type=int, required=True)
    parser.add_argument("--ingress-log", type=Path, required=True)
    parser.add_argument("--scenario", choices=SCENARIOS)
    parser.add_argument("--config", type=Path, default=os.environ.get("CODEX_CC_TEST_CONFIG"))
    run(parser.parse_args())
