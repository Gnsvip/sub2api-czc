"""Synthetic, offline safety checks for the screenshot-copy utility."""
import base64
import json
import os
from pathlib import Path
import stat
import tempfile
import unittest
import uuid

import codex_screenshot_copy as tool


PNG = ("data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwC"
       "AAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")


def message(text):
    return dict(type="message", role="user", content=[
        dict(type="input_text", text=text), dict(type="input_image", image_url=PNG, detail="high")])


def line(kind, **payload):
    return dict(type=kind, timestamp="2026-12-21T00:00:00Z", payload=payload)


class ScreenshotCopyTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.directory = Path(work.name).resolve()
        self.thread = str(uuid.uuid4())
        self.path = self.directory / f"rollout-2026-12-21T00-00-00-{self.thread}.jsonl"
        self.rows = [
            line("session_meta", id=self.thread, session_id=self.thread, account_scoped=True,
                 creator_account_id="account", cwd=str(self.directory)),
            line("response_item", **message("older")),
            line("response_item", type="function_call", call_id="abc", name="view", arguments="{}"),
            line("response_item", type="function_call_output", call_id="abc",
                 output=[dict(type="input_image", image_url=PNG)]),
            line("event_msg", type="task_started"),
            line("response_item", **message("latest A")),
            line("response_item", **message("latest B")),
            line("event_msg", type="turn_aborted"),
            line("response_item", type="message", role="user",
                 content=[dict(type="input_text", text="failed followup")]),
        ]
        self.write()

    def write(self):
        self.source = b"".join(map(tool.encode, self.rows))
        self.path.write_bytes(self.source)

    def test_analysis_then_reversible_copy(self):
        dry = tool.recover(self.path)
        self.assertEqual(dry["image_count"], 1)
        self.assertEqual(dry["preserved_user_images"], 2)
        self.assertEqual(list(self.directory.iterdir()), [self.path])
        report = tool.recover(self.path, True)
        self.assertEqual(self.path.read_bytes(), self.source)
        copy = Path(report["rollout"])
        self.assertNotEqual(self.thread, report["thread_id"])
        data = [json.loads(row) for row in copy.read_bytes().splitlines()]
        self.assertEqual(data[0]["payload"]["session_id"], report["thread_id"])
        self.assertEqual(data[0]["payload"]["id"], report["thread_id"])
        self.assertEqual(data[0]["payload"]["creator_account_id"], "account")
        self.assertEqual(data[2:], self.rows[2:])
        self.assertEqual(data[1]["payload"]["content"][1],
                         dict(type="input_text", text="[Local screenshot #0001 - archived separately]"))
        self.assertNotIn(str(self.directory), data[1]["payload"]["content"][1]["text"])
        picture = copy.parent / "images" / "0001.png"
        self.assertEqual(picture.read_bytes(), base64.b64decode(PNG.split(",")[1]))
        index = json.loads((copy.parent / "images.json").read_bytes())
        self.assertEqual((index[0]["line"], index[0]["part"], index[0]["detail"]), (2, 1, "high"))
        if os.name == "posix":
            self.assertEqual(stat.S_IMODE(copy.parent.stat().st_mode), 0o700)
            for file in (copy, picture):
                self.assertEqual(stat.S_IMODE(file.stat().st_mode), 0o600)
        later = tool.recover(self.path, True)
        self.assertNotEqual(report["thread_id"], later["thread_id"])
        self.assertTrue(copy.exists())

    def test_invalid_or_dependent_history(self):
        for extra in (line("compacted"), line("event_msg", type="thread_rolled_back"),
                      line("event_msg", type="unknown"), line("response_item", type="compaction"),
                      line("session_meta", id=self.thread), self.rows[2], self.rows[3]):
            with self.subTest(kind=extra["type"]):
                self.path.write_bytes(self.source + tool.encode(extra))
                with self.assertRaises(tool.Unsupported):
                    tool.recover(self.path, True)
        for raw in (self.source.rstrip(), self.source + b'{"type":"duplicate","type":"bad"}\n',
                    self.source.replace(b"image/png", b"image/../a"),
                    self.source.replace(b"iVBORw0", b"%VBORw0")):
            self.path.write_bytes(raw)
            with self.assertRaises(ValueError):
                tool.recover(self.path, True)
            self.assertEqual(self.path.read_bytes(), raw)
        self.assertEqual(list(self.directory.iterdir()), [self.path])

    def test_refuse_single_image_turn_and_forks(self):
        self.rows.pop(1)
        self.write()
        self.assertEqual(tool.recover(self.path)["image_count"], 0)
        with self.assertRaises(tool.Unsupported):
            tool.recover(self.path, True)
        self.rows[0]["payload"]["history_base"] = {"thread_id": str(uuid.uuid4())}
        self.write()
        with self.assertRaises(tool.Unsupported):
            tool.recover(self.path)
        self.assertEqual(list(self.directory.iterdir()), [self.path])

    @unittest.skipUnless(os.name == "posix", "requires local link support")
    def test_refuse_path_traversal_and_links(self):
        alias = self.directory / "sessions"
        alias.symlink_to(self.directory, target_is_directory=True)
        with self.assertRaises(tool.Unsupported):
            tool.recover(alias / self.path.name, True)
        with self.assertRaises(tool.Unsupported):
            tool.recover(self.directory / ".." / self.directory.name / self.path.name, True)
        os.link(self.path, self.directory / "other")
        with self.assertRaises(tool.Unsupported):
            tool.recover(self.path, True)
        self.assertEqual(self.path.read_bytes(), self.source)


if __name__ == "__main__":
    unittest.main()
