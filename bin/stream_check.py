#!/usr/bin/env python3
"""Measure one bounded round of OpenAI chat streams using RELAY_PROBE_KEY."""

import argparse
import http.client
import io
import ipaddress
import json
import os
import re
import socket
import ssl
from concurrent.futures import ThreadPoolExecutor
from contextlib import suppress
from threading import Timer
from time import monotonic


CHAT_PATH = "/v1/chat/completions"
PROMPT = "Count from 1 to 12, separated by spaces."
MAX_CONTENT_BYTES = 1024 * 1024
MAX_REPEAT = MAX_CONTENT_BYTES // len(PROMPT.encode())
IDLE_TIMEOUT = 45


def parse_endpoint(value):
    match = re.fullmatch(
        r"(https?)://([a-z0-9.-]+|\[[0-9a-f:]+\])(?::([0-9]{1,5}))?"
        r"(?:/v1(?:/chat/completions)?)?/?", value, re.ASCII | re.IGNORECASE
    )
    if not match:
        raise argparse.ArgumentTypeError("specify one test origin or chat completions URL")
    scheme, host, port = match.groups()
    scheme, host = scheme.lower(), host.lower().rstrip(".")
    if host in {"api.wende-ai.cn", "www.wende-ai.cn"}:
        raise argparse.ArgumentTypeError("production hosts are forbidden")
    if not host or ".." in host or (port and not 1 <= int(port) <= 65535):
        raise argparse.ArgumentTypeError("invalid host or port")
    if host.startswith("["):
        try:
            host = str(ipaddress.IPv6Address(host[1:-1]))
        except ValueError:
            raise argparse.ArgumentTypeError("invalid IPv6 address") from None
    if scheme == "http":
        if host == "localhost":
            host = "127.0.0.1"
        try:
            local = ipaddress.ip_address(host).is_loopback
        except ValueError:
            local = False
        if not local:
            raise argparse.ArgumentTypeError("HTTPS is required outside loopback")
    return scheme, host, int(port) if port else (443 if scheme == "https" else 80)


def sse_events(response):
    # Universal newlines and incremental UTF-8 decoding handle split HTTP chunks.
    remaining = 4 * MAX_CONTENT_BYTES
    name, data = "", []
    with io.TextIOWrapper(response, encoding="utf-8-sig") as stream:
        while line := stream.readline(remaining + 1):
            remaining -= len(line)
            if remaining < 0:
                raise ValueError("stream too large")
            if line == "\n":
                if data or name == "error":
                    yield name, "\n".join(data)
                name, data = "", []
                continue
            field, _, value = line.rstrip("\n").partition(":")
            if field == "data":
                data.append(value.removeprefix(" "))
            elif field == "event":
                name = value.strip()
    # EOF cannot dispatch an unterminated event, even one containing [DONE].


def measure_stream(response, started, sample):
    last_text = None
    for name, data in sse_events(response):
        if name == "error":
            sample["error"] = "sse_error"
            continue
        if data == "[DONE]":
            sample["done"] = True
            break
        if not data:
            continue
        chunk = json.loads(data)
        if not isinstance(chunk, dict):
            raise ValueError("invalid chunk")
        if chunk.get("error") is not None or chunk.get("type") == "error":
            sample["error"] = "sse_error"
            continue
        choices = chunk.get("choices")
        if not choices:
            continue
        if not isinstance(choices, list) or not isinstance(choices[0], dict):
            raise ValueError("invalid choices")
        delta = choices[0].get("delta")
        text = delta.get("content") if isinstance(delta, dict) else None
        if not isinstance(text, str) or not text:
            continue
        now = monotonic()
        if last_text is None:
            sample["first_text_ms"] = round((now - started) * 1000, 3)
        else:
            gap = round((now - last_text) * 1000, 3)
            sample["max_gap_ms"] = max(sample["max_gap_ms"] or 0, gap)
        last_text = now
    if not sample["error"]:
        if not sample["done"]:
            sample["error"] = "missing_done"
        elif last_text is None:
            sample["error"] = "empty_stream"


def expire_request(sock):
    # Interrupt blocked reads even if the server keeps sending partial lines.
    with suppress(OSError):
        sock.shutdown(socket.SHUT_RDWR)


def probe(endpoint, body, headers, timeout):
    scheme, host, port = endpoint
    sample = dict(status=None, first_text_ms=None, max_gap_ms=None, done=False, error=None)
    streaming = connected = False
    started = monotonic()
    conn = timer = None
    idle = min(timeout, IDLE_TIMEOUT)
    try:
        # http.client sends one POST directly, without redirect or retry handlers.
        if scheme == "https":
            conn = http.client.HTTPSConnection(host, port, timeout=idle, context=ssl.create_default_context())
        else:
            conn = http.client.HTTPConnection(host, port, timeout=idle)
        conn.connect()
        connected = True
        remaining = started + timeout - monotonic()
        if remaining <= 0:
            raise TimeoutError
        timer = Timer(remaining, expire_request, args=(conn.sock,))
        timer.start()
        conn.request("POST", CHAT_PATH, body=body, headers=headers)
        with conn.getresponse() as response:
            sample["status"] = response.status
            if response.status != 200:
                sample["error"] = "http_status"
            elif response.headers.get_content_type() != "text/event-stream":
                sample["error"] = "not_sse"
            else:
                streaming = True
                measure_stream(response, started, sample)
    except ssl.SSLError:
        sample["error"] = "tls"
    except (TimeoutError, socket.timeout):
        sample["error"] = "idle_timeout" if connected else "connect_timeout"
    except (OSError, http.client.HTTPException):
        sample["error"] = "transport"
    except (ValueError, RecursionError):
        sample["error"] = "invalid_stream"
    finally:
        if timer:
            timer.cancel()
        if conn:
            conn.close()
    # Our own deadline surfaces as EOF, a reset or a TLS error depending on platform and scheme.
    if sample["error"] in ("missing_done", "transport", "tls") and monotonic() >= started + timeout:
        sample["error"] = "timeout"
    sample["elapsed_ms"] = round((monotonic() - started) * 1000, 3)
    sample["interrupted"] = streaming and not sample["done"]
    return sample


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, allow_abbrev=False,
        epilog="First text and gaps use nonempty delta.content only. A missing [DONE] interrupts an accepted SSE stream.",
    )
    parser.add_argument("--endpoint", required=True, action="append", type=parse_endpoint,
                        help="single HTTPS test origin (HTTP allowed on loopback only)")
    parser.add_argument("--model", default="gpt-4o-mini")
    parser.add_argument("--carrier", choices=("电信", "联通", "移动"))
    parser.add_argument("--region")
    parser.add_argument("--requests", type=int, default=1, help="requests in this round (1–20, default 1)")
    parser.add_argument("--concurrency", type=int, default=1, help="workers (1 to --requests, default 1)")
    parser.add_argument("--max-tokens", type=int, default=32, help="output token cap (1–128, default 32)")
    parser.add_argument("--repeat", type=int, default=1,
                        help=f"prompt repetitions; content is capped at {MAX_CONTENT_BYTES} bytes (default 1)")
    parser.add_argument("--timeout", type=float, default=30,
                        help="total seconds per request, at most 2100; use 1900 for a 1800s stream")
    args = parser.parse_args()
    if len(args.endpoint) != 1:
        parser.error("exactly one --endpoint is required")
    if not 1 <= args.concurrency <= args.requests <= 20:
        parser.error("expected 1 <= concurrency <= requests <= 20")
    if not 1 <= args.max_tokens <= 128:
        parser.error("max-tokens must be between 1 and 128")
    if not 1 <= args.repeat <= MAX_REPEAT:
        parser.error(f"repeat must be between 1 and {MAX_REPEAT}")
    if not 0 < args.timeout <= 2100 or args.timeout != args.timeout:
        parser.error("timeout must be greater than 0 and at most 2100 seconds")
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._:/+-]{0,127}", args.model):
        parser.error("invalid model name")
    if args.region is not None and not re.fullmatch(r"[\w .-]{1,48}", args.region):
        parser.error("invalid region label")
    content = PROMPT * args.repeat
    body = json.dumps({
        "model": args.model, "stream": True, "max_tokens": args.max_tokens,
        "messages": [{"role": "user", "content": content}],
    }, ensure_ascii=False).encode()
    if len(content.encode()) > MAX_CONTENT_BYTES or len(body) > MAX_CONTENT_BYTES + 4096:
        parser.error("request exceeds the 1 MiB content limit")
    key = os.environ.get("RELAY_PROBE_KEY", "")
    if not re.fullmatch(r"sk-[a-zA-Z0-9]{32,64}", key):
        parser.error("set RELAY_PROBE_KEY to sk- followed by 32-64 letters or digits")
    headers = {"Authorization": f"Bearer {key}", "Content-Type": "application/json", "Accept": "text/event-stream"}
    with ThreadPoolExecutor(max_workers=args.concurrency) as pool:
        jobs = [pool.submit(probe, args.endpoint[0], body, headers, args.timeout) for _ in range(args.requests)]
        samples = [job.result() for job in jobs]
    errors = sum(s["error"] is not None for s in samples)
    print(json.dumps({
        "carrier": args.carrier, "region": args.region, "requests": args.requests,
        "concurrency": args.concurrency, "repeat": args.repeat, "errors": errors,
        "interruptions": sum(s["interrupted"] for s in samples), "samples": samples,
    }, ensure_ascii=False))
    return int(errors > 0)


if __name__ == "__main__":
    raise SystemExit(main())
