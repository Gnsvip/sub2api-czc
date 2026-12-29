"""Offline recovery of one closed, standalone Codex JSONL rollout (Python 3.10+).

Default: inspect only. --create-copy makes a separate thread and numbered
images next to the source. The copied thread can no longer see archived images
unless you manually reattach them. Run only on your own trusted local rollouts.
No API calls, SQLite edits, content logging, or automatic Codex invocation.
"""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys
import time
import uuid


MIB = 1 << 20
NAME = re.compile(r"rollout-(\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d)-([\da-f-]{36})\.jsonl", re.ASCII)
EVENTS = {
    "task_started", "turn_started", "task_complete", "turn_complete", "turn_aborted",
    "user_message", "agent_message", "agent_reasoning", "agent_reasoning_raw_content",
    "token_count", "error", "warning", "stream_error", "model_reroute",
    "item_started", "item_completed", "thread_name_updated", "session_configured", "thread_settings_applied",
}
OTHER_ITEMS = {
    "reasoning", "web_search_call", "function_call", "function_call_output",
    "custom_tool_call", "custom_tool_call_output", "local_shell_call", "additional_tools",
}
FORMATS = {"png": b"\x89PNG\r\n\x1a\n", "jpeg": b"\xff\xd8\xff",
           "gif": b"GIF8", "webp": b"RIFF"}


class Unsupported(ValueError):
    pass


def ensure(condition, message):
    if not condition:
        raise Unsupported(message)


def unique_object(pairs):
    item = dict(pairs)
    ensure(len(pairs) == len(item), "duplicate JSON key")
    return item


def not_number(_):
    raise Unsupported("invalid JSON number")


def check_path(path):
    ensure(path.is_absolute() and ".." not in path.parts and not str(path).startswith(("//", "\\\\")),
           "specify one absolute local path without parent traversal")
    if os.name == "nt":
        ensure(all(":" not in p for p in path.parts[1:]), "alternate streams unsupported")
    name = NAME.fullmatch(path.name)
    ensure(name and str(uuid.UUID(name[2])) == name[2], "expected a standalone rollout filename")
    time.strptime(name[1], "%Y-%m-%dT%H-%M-%S")
    for p in (*reversed(path.parents), path):
        info = p.lstat()
        ensure(not stat.S_ISLNK(info.st_mode) and
               not getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT,
               "links and reparse points unsupported")
    ensure(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and 0 < info.st_size <= 512 * MIB,
           "expected one regular single-link rollout up to 512 MiB")
    if os.name == "posix":
        parent = path.parent.stat()
        ensure(info.st_uid == parent.st_uid == os.geteuid() and not parent.st_mode & 0o022,
               "rollout and parent must be yours in a non-shared directory")
    return info


def check_source(path, handle, original):
    current = os.fstat(handle.fileno())
    ensure(os.path.samestat(current, original) and os.path.samestat(path.lstat(), original)
           and current.st_size == original.st_size and current.st_mtime_ns == original.st_mtime_ns,
           "rollout changed, close the session first")


def records(handle, digest):
    handle.seek(0)
    for number in range(1, 500_001):
        raw = handle.readline(96 * MIB + 1)
        if not raw:
            return
        ensure(len(raw) <= 96 * MIB and raw.endswith(b"\n"), "oversized or unfinished record")
        digest.update(raw)
        row = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_object, parse_constant=not_number)
        ensure(isinstance(row, dict) and isinstance(row.get("timestamp"), str)
               and isinstance(row.get("payload"), dict), "unknown rollout record")
        yield number, raw, row, row["payload"]
    raise Unsupported("too many rollout records")


def inline_parts(item):
    if item.get("type") != "message" or item.get("role") != "user":
        return
    parts = item.get("content")
    ensure(isinstance(parts, list), "unsupported user message")
    for index, part in enumerate(parts):
        ensure(isinstance(part, dict) and part.get("type") in ("input_text", "input_image"),
               "unsupported user message part")
        if part["type"] == "input_image":
            ensure(part.keys() <= {"type", "image_url", "detail"} and isinstance(part.get("image_url"), str),
                   "unsupported user image reference")
            yield index, part


def unpack(part):
    value = part["image_url"]
    header, sep, payload = value.partition(",")
    kind = header.removeprefix("data:image/").removesuffix(";base64")
    ensure(sep and kind in FORMATS and header == f"data:image/{kind};base64" and len(payload) <= 32 * MIB,
           "expected a PNG, JPEG, GIF or WebP data URL")
    data = base64.b64decode(payload, validate=True)
    ensure(data.startswith(FORMATS[kind]) and (kind != "webp" or data[8:12] == b"WEBP"),
           "image type mismatch")
    return kind, data


def inspect(handle, expected_id):
    digest = hashlib.sha256()
    total = previous = turn_start = turn_before = boundary = 0
    pending = {}
    for number, _, row, item in records(handle, digest):
        kind = row.get("type")
        if number == 1:
            ensure(kind == "session_meta" and item.get("id") == expected_id and
                   item.get("session_id", expected_id) == expected_id, "invalid root thread identity")
            ensure(not any(item.get(k) is not None for k in (
                "history_base", "forked_from_id", "forked_from_ordinal_exclusive",
                "parent_thread_id", "subagent_history_start_ordinal")) and not item.get("attached_thread"),
                "forked or dependent history unsupported")
        elif kind == "event_msg":
            event = item.get("type")
            ensure(event in EVENTS, "unknown, compacted or reverted event")
            if event in ("task_started", "turn_started"):
                turn_start, turn_before = number, total
            elif event in ("task_complete", "turn_complete", "turn_aborted"):
                turn_start = 0
        elif kind == "response_item":
            name = item.get("type")
            ensure(name in OTHER_ITEMS | {"message"}, "unsupported response history")
            if name in ("function_call", "custom_tool_call", "function_call_output", "custom_tool_call_output"):
                call = item.get("call_id")
                ensure(isinstance(call, str) and 0 < len(call) <= 512, "invalid tool call identity")
                if name.endswith("_output"):
                    ensure(pending.pop(call, None) == name, "unmatched tool output")
                else:
                    ensure(call not in pending and len(pending) < 1024, "ambiguous tool call")
                    pending[call] = name + "_output"
            parts = list(inline_parts(item))
            if parts:
                boundary, previous = (turn_start, turn_before) if turn_start else (number, total)
                for _, part in parts:
                    unpack(part)
                    total += 1
                    ensure(total <= 9999, "too many images")
        else:
            ensure(kind in ("turn_context", "token_usage_record", "world_state", "security_risk_score"),
                   "unsupported, compacted or dependent history")
    ensure(not pending, "unfinished tool call")
    return boundary, previous, total - previous, digest.digest()


def private_file(path):
    return os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0),
                             0o600), "wb")


def encode(value):
    return (json.dumps(value, ensure_ascii=False, allow_nan=False, separators=(",", ":")) + "\n").encode()


def new_id():
    # UUIDv7 for older Python versions without uuid.uuid7().
    stamp = (time.time_ns() // 1_000_000).to_bytes(6, "big")
    bits = bytearray(stamp + os.urandom(10))
    bits[6] = (bits[6] & 15) | 0x70
    bits[8] = (bits[8] & 63) | 0x80
    return str(uuid.UUID(bytes=bytes(bits)))


def create_copy(path, original, handle, boundary, count, expected):
    ensure(count, "no eligible user screenshots before the last image turn")
    ensure(os.name == "posix" or (os.name == "nt" and sys.version_info >= (3, 13)),
           "private directory creation requires POSIX or Python 3.13+ on Windows")
    thread = new_id()
    root = path.parent / ("codex-rescue-" + thread)
    root.mkdir(mode=0o700)
    images = root / "images"
    pending = root / "copy.partial"
    target = root / f"rollout-{NAME.fullmatch(path.name)[1]}-{thread}.jsonl"
    created = []
    manifest = []
    digest = hashlib.sha256()

    def output(file):
        writer = private_file(file)
        created.append(file)
        return writer

    try:
        images.mkdir(mode=0o700)
        with output(pending) as writer:
            for number, raw, row, item in records(handle, digest):
                changed = False
                if number == 1:
                    item["id"] = item["session_id"] = thread
                    if item.get("context_window") is not None:
                        item["context_window"]["window_id"] = new_id()
                    changed = True
                elif number < boundary and row["type"] == "response_item":
                    for index, part in inline_parts(item):
                        kind, data = unpack(part)
                        seq = f"{len(manifest) + 1:04d}"
                        filename = f"{seq}.{kind}"
                        with output(images / filename) as picture:
                            picture.write(data)
                        manifest.append(dict(file=filename, line=number, part=index, bytes=len(data),
                                             detail=part.get("detail"), sha256=hashlib.sha256(data).hexdigest()))
                        item["content"][index] = dict(type="input_text",
                            text=f"[Local screenshot #{seq} - archived separately]")
                        changed = True
                writer.write(encode(row) if changed else raw)
        check_source(path, handle, original)
        ensure(digest.digest() == expected and len(manifest) == count, "rollout changed during copy")
        with output(root / "images.json") as index:
            index.write(encode(manifest))
        size = pending.stat().st_size
        # Publish only a finished rollout. A hard link never replaces an existing path.
        os.link(pending, target)
        created.append(target)
        pending.unlink()
        return dict(rollout=str(target), directory=str(root), thread_id=thread, copy_bytes=size)
    except BaseException:
        for file in reversed(created):
            file.unlink(missing_ok=True)
        if images.exists():
            images.rmdir()
        root.rmdir()
        raise


def recover(path, create=False):
    original = check_path(path)
    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_BINARY", 0) | getattr(os, "O_NONBLOCK", 0)
    with os.fdopen(os.open(path, flags), "rb") as handle:
        check_source(path, handle, original)
        boundary, count, kept, digest = inspect(handle, NAME.fullmatch(path.name)[2])
        check_source(path, handle, original)
        report = dict(image_count=count, preserved_user_images=kept, source_bytes=original.st_size,
                      created=create)
        if create:
            report.update(create_copy(path, original, handle, boundary, count, digest))
        return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("rollout", type=Path)
    parser.add_argument("--create-copy", action="store_true",
                        help="Archive older user images locally. The model will see text markers in their place.")
    args = parser.parse_args()
    try:
        print(json.dumps(recover(args.rollout, args.create_copy)))
    except (OSError, ValueError, TypeError, KeyError, RecursionError, OverflowError) as error:
        print(str(error) if isinstance(error, Unsupported) else "unsupported rollout or filesystem error",
              file=sys.stderr)
        sys.exit(2)
