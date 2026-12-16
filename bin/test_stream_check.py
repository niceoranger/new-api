import io
import json
import os
import socket
import ssl
import sys
import threading
import time
import unittest
from contextlib import redirect_stderr, redirect_stdout
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from unittest.mock import patch


# Load the tool by path so `python3 -I bin/test_stream_check.py` works from any directory.
sys.path.insert(0, str(Path(__file__).resolve().parent))
import stream_check  # noqa: E402


PROBE_KEY = "sk-" + "a" * 32
SAMPLE = dict(status=200, first_text_ms=1.0, max_gap_ms=None, done=True, error=None,
              elapsed_ms=1.0, interrupted=False)
TEXT_CHUNK = b'data: {"choices":[{"delta":{"content":"ok"}}]}\n\n'


class StreamCheckTest(unittest.TestCase):
    def run_against(self, handler, *args):
        """Run one in-process CLI round against a loopback server; returns its report."""
        out = io.StringIO()
        argv = ["stream_check.py", "--endpoint", "", *args]
        with patch.object(sys, "argv", argv), patch.object(os, "environ", {"RELAY_PROBE_KEY": PROBE_KEY}):
            with redirect_stdout(out), redirect_stderr(out):
                with HTTPServer(("127.0.0.1", 0), handler) as server:
                    argv[2] = f"http://127.0.0.1:{server.server_port}"
                    thread = threading.Thread(target=server.serve_forever, args=(0.01,))
                    thread.start()
                    try:
                        code = stream_check.main()
                    finally:
                        server.shutdown()
                        thread.join()
        self.assertNotIn(PROBE_KEY, out.getvalue())
        self.assertNotIn("private-text", out.getvalue())
        return code, json.loads(out.getvalue()), server

    def test_bounds_and_single_origin(self):
        self.assertEqual(stream_check.parse_endpoint("http://[::1]"), ("http", "::1", 80))
        self.assertEqual(stream_check.parse_endpoint("https://one.test/v1"), ("https", "one.test", 443))
        local = ["--endpoint", "http://127.0.0.1:8000"]
        invalid = [[], local * 2]
        for endpoint in (
            "https://API.wende-ai.cn.:443/v1", "https://www.wende-ai.cn", "http://example.test",
            "https://one.test,https://two.test", "https://user@one.test", "https://one.test/?key=x",
        ):
            invalid.append(["--endpoint", endpoint])
        for option, value in (("--requests", "21"), ("--requests", "0"), ("--concurrency", "2"),
                              ("--max-tokens", "129"), ("--max-tokens", "0"),
                              ("--repeat", str(stream_check.MAX_REPEAT + 1)), ("--repeat", "0"),
                              ("--timeout", "2100.5"), ("--timeout", "0"), ("--timeout", "nan"),
                              ("--timeout", "inf")):
            invalid.append(local + [option, value])
        argv = ["stream_check.py", "--model", "mock"]

        def run(args, key=PROBE_KEY):
            out = io.StringIO()
            with patch.object(sys, "argv", argv + args), patch.object(os, "environ", {"RELAY_PROBE_KEY": key}):
                with redirect_stdout(out), redirect_stderr(out):
                    return stream_check.main()

        with patch.object(stream_check, "probe", return_value=dict(SAMPLE)) as probe:
            for args in invalid:
                with self.subTest(args=args), self.assertRaises(SystemExit) as exc:
                    run(args)
                self.assertEqual(exc.exception.code, 2)
            for key in ("", "sk-" + "a" * 31, "sk-" + "a" * 65, "sk-" + "a" * 32 + "\n"):
                with self.subTest(key=key), self.assertRaises(SystemExit) as exc:
                    run(local, key=key)
                self.assertEqual(exc.exception.code, 2)
            self.assertEqual(probe.call_count, 0)
            for value in ("0.0001", "2100"):
                with self.subTest(value=value):
                    self.assertEqual(run(local + ["--timeout", value]), 0)
            self.assertEqual(probe.call_args.args[3], 2100.0)

    def test_text_timing_ignores_role_empty_and_usage_events(self):
        events = [("", json.dumps({"choices": [{"delta": d}]})) for d in (
            {"role": "assistant"}, {"content": ""}, {"content": "one"},
            {"content": "two"}, {"content": None}, {"content": "three"},
        )] + [("", '{"choices":[]}'), ("", "[DONE]")]
        sample = dict(done=False, error=None, max_gap_ms=None)
        with patch.object(stream_check, "sse_events", return_value=events):
            with patch.object(stream_check, "monotonic", side_effect=[1.25, 2.0, 2.125]):
                stream_check.measure_stream(None, 1, sample)
        self.assertEqual(sample["first_text_ms"], 250)
        self.assertEqual(sample["max_gap_ms"], 750)
        self.assertTrue(sample["done"])
        self.assertIsNone(sample["error"])

    def test_long_stream_max_gap(self):
        # A 1800s stream needs 61 events about 30s apart; advance a fake clock without sleeping.
        events = [("", json.dumps({"choices": [{"delta": {"content": "x"}}]}))] * 61 + [("", "[DONE]")]
        sample = dict(done=False, error=None, max_gap_ms=None)
        ticks = iter([1.0] + [1.0 + 30 * n for n in range(1, 62)])
        with patch.object(stream_check, "sse_events", return_value=events):
            with patch.object(stream_check, "monotonic", side_effect=lambda: next(ticks)):
                stream_check.measure_stream(None, 1, sample)
        self.assertTrue(sample["done"])
        self.assertIsNone(sample["error"])
        self.assertEqual(sample["first_text_ms"], 0)
        self.assertEqual(sample["max_gap_ms"], 30000)

    def test_local_chunked_round(self):
        text = 'data: {"choices":\r\ndata: [{"delta":{"content":"中private-text"}}]}\r\n\r\n'.encode()
        done = b"data: [DONE]\n\n"
        replies = [
            (200, b": PING\n\n" + text + done), (200, text + done[:-1]),
            (200, b"event: error\ndata: private-text\n\n"),
            (200, b'data: {"error":{"message":"private-text"}}\n\n' + done),
            (200, done), (307, b""), (429, b""),
        ]
        received = []

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                body = self.rfile.read(int(self.headers["Content-Length"]))
                code, payload = replies[len(received)]
                received.append((self.path, self.headers["Authorization"], body))
                self.send_response(code)
                self.send_header("Content-Type", "text/event-stream; charset=utf-8")
                self.send_header("Transfer-Encoding", "chunked")
                if code == 307:
                    self.send_header("Location", "/redirected")
                self.end_headers()
                # Delimit every byte separately, including inside the UTF-8 character.
                self.wfile.write(b"".join(b"1\r\n%c\r\n" % b for b in payload) + b"0\r\n\r\n")

            def log_message(self, *args):
                pass

        code, result, _ = self.run_against(Handler, "--requests", "7", "--carrier", "联通", "--region", "浙江")
        self.assertEqual(len(received), len(replies))
        for path, auth, body in received:
            self.assertEqual(path, "/v1/chat/completions")
            self.assertEqual(auth, f"Bearer {PROBE_KEY}")
            self.assertLessEqual(len(body), stream_check.MAX_CONTENT_BYTES + 4096)
            self.assertTrue(json.loads(body)["stream"])
            self.assertEqual(json.loads(body)["max_tokens"], 32)
        self.assertEqual(code, 1)
        self.assertEqual((result["carrier"], result["region"], result["repeat"]), ("联通", "浙江", 1))
        self.assertEqual((result["errors"], result["interruptions"]), (6, 2))
        samples = result["samples"]
        self.assertIsNotNone(samples[0]["first_text_ms"])
        self.assertTrue(samples[0]["done"])
        self.assertFalse(samples[1]["done"])
        self.assertTrue(samples[3]["done"])
        self.assertEqual([s["error"] for s in samples], [None, "missing_done", "sse_error", "sse_error",
                                                         "empty_stream", "http_status", "http_status"])

    def test_default_model_and_repeat(self):
        received = []

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                body = self.rfile.read(int(self.headers["Content-Length"]))
                received.append(json.loads(body))
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                self.wfile.write(TEXT_CHUNK + b"data: [DONE]\n\n")

            def log_message(self, *args):
                pass

        code, result, _ = self.run_against(Handler, "--repeat", "2")
        self.assertEqual(code, 0)
        self.assertEqual((result["repeat"], result["samples"][0]["error"]), (2, None))
        request = received[0]
        self.assertEqual(request["model"], "gpt-4o-mini")
        self.assertEqual(request["messages"], [{"role": "user", "content": stream_check.PROMPT * 2}])
        self.assertEqual((request["stream"], request["max_tokens"]), (True, 32))

    def test_final_chunk_before_deadline_is_read_at_once(self):
        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                self.rfile.read(int(self.headers["Content-Length"]))
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Transfer-Encoding", "chunked")
                self.end_headers()
                try:
                    for _ in range(20):
                        self.wfile.write(b"%x\r\n%s\r\n" % (len(TEXT_CHUNK), TEXT_CHUNK))
                        time.sleep(0.02)
                    final = b"data: [DONE]\n\n"
                    self.wfile.write(b"%x\r\n%s\r\n0\r\n\r\n" % (len(final), final))
                except OSError:
                    pass

            def log_message(self, *args):
                pass

        # The stream ends near 0.4s, far before the 2s total limit: it must not wait for the deadline.
        code, result, _ = self.run_against(Handler, "--timeout", "2")
        sample = result["samples"][0]
        self.assertEqual(code, 0)
        self.assertEqual((sample["error"], sample["done"], sample["interrupted"]), (None, True, False))
        self.assertGreaterEqual(sample["max_gap_ms"], 10)
        self.assertLess(sample["elapsed_ms"], 1500)

    def test_total_deadline_cuts_stream_and_closes_socket(self):
        received, closed = [], []
        keepalive = b": keepalive\n\n"

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                self.rfile.read(int(self.headers["Content-Length"]))
                received.append(self.path)
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Transfer-Encoding", "chunked")
                self.end_headers()
                # Keep sending bytes: the idle socket timeout never fires.
                try:
                    while True:
                        self.wfile.write(b"%x\r\n%s\r\n" % (len(keepalive), keepalive))
                        time.sleep(0.01)
                except OSError:
                    closed.append(True)

            def log_message(self, *args):
                pass

        code, result, _ = self.run_against(Handler, "--timeout", "0.2")
        sample = result["samples"][0]
        self.assertEqual(received, ["/v1/chat/completions"])
        self.assertEqual(code, 1)
        # The client's own deadline must be reported as a timeout, never as a missing [DONE].
        self.assertEqual((sample["error"], sample["done"], sample["interrupted"]), ("timeout", False, True))
        self.assertLess(sample["elapsed_ms"], 1500)
        self.assertEqual(closed, [True])

    def test_failure_classification(self):
        # The wall clock reads 0 at start, then `now` when the failure is classified and finished.
        def cut_by_eof(response, started, sample):
            sample["error"] = "missing_done"

        cases = [  # (scheme, stream outcome, seconds at failure, expected error)
            ("http", cut_by_eof, 5, "timeout"),
            ("http", cut_by_eof, 1, "missing_done"),
            ("https", ssl.SSLError("eof"), 5, "timeout"),
            ("https", ssl.SSLError("eof"), 1, "tls"),
            ("http", socket.timeout(), 1, "idle_timeout"),
            ("http", OSError("reset"), 5, "timeout"),
            ("http", OSError("reset"), 1, "transport"),
        ]
        for scheme, outcome, now, expected in cases:
            with self.subTest(expected=expected, outcome=outcome):
                name = "HTTPSConnection" if scheme == "https" else "HTTPConnection"
                with patch.object(stream_check.http.client, name) as factory:
                    response = factory.return_value.getresponse.return_value.__enter__.return_value
                    response.status = 200
                    response.headers.get_content_type.return_value = "text/event-stream"
                    with patch.object(stream_check, "measure_stream", side_effect=outcome):
                        with patch.object(stream_check, "monotonic", side_effect=[0.0, 0.0, now, now]):
                            result = stream_check.probe((scheme, "127.0.0.1", 443), b"{}", {}, 3)
                self.assertEqual(result["error"], expected)
                self.assertTrue(result["interrupted"])


if __name__ == "__main__":
    unittest.main()
