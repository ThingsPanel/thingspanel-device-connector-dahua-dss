#!/usr/bin/env python3
"""Loopback-only Dahua DSS HTTP fixture for connector integration tests.

Only the endpoints corroborated by borlafu/dahua-dss-client are presented as
DSS-shaped. Tree field names and /__lab/* controls are experimental fixture
choices, not a vendor specification. No video is stored, proxied or transcoded.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import secrets
import ssl
import threading
import time
from collections import Counter, deque
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

REALM = os.environ.get("MOCK_DSS_REALM", "mock-dss-lab")
USERNAME = os.environ.get("MOCK_DSS_USERNAME", "lab-user")
PASSWORD = os.environ.get("MOCK_DSS_PASSWORD", "lab-password")
# Caller-owned synthetic media origin. This server never fetches it.
VIDEO_ORIGIN = os.environ.get("MOCK_DSS_VIDEO_ORIGIN", "http://127.0.0.1:19090/synthetic")

# Intentionally independent, opaque IDs: both contain '$' because that character
# is valid test coverage and must not be used to infer parent/child identity.
ROOT_ORG = "LAB$ORG$ROOT-7"
CHILD_ORG = "LAB$ORG$CHILD-2"
DEVICE_A = "LAB$DEV$NVR-31"
DEVICE_B = "LAB$DEV$IPC-84"
CHANNEL_A = "LAB$CH$0007$A"
CHANNEL_B = "LAB$CH$0092$B"

LOCK = threading.RLock()
SESSIONS: dict[str, dict] = {}
CHALLENGES: dict[str, tuple[str, float]] = {}
EVENTS: deque[dict] = deque(maxlen=1000)
AUDIT = Counter()
STATE = {"online": True, "error": None, "event_seq": 0}


def jmd5(s: str) -> str:
    return hashlib.md5(s.encode("utf-8")).hexdigest()


def signature(username: str, password: str, realm: str, random_key: str) -> str:
    # Exact algorithm implemented by the referenced public client.
    p = jmd5(password)
    u = jmd5(username + p)
    v = jmd5(u)
    w = jmd5(username + ":" + realm + ":" + v)
    return jmd5(w + ":" + random_key)


def tree() -> list[dict]:
    # Device/member names match the cited public client's cli.py. The root
    # organizations list is an explicitly lab-only extension for hierarchy tests.
    status = "1" if STATE["online"] else "0"
    return [
        {"code": DEVICE_A, "name": "Synthetic NVR", "orgCode": CHILD_ORG, "status": status,
         "units": [{"channels": [{"channelCode": CHANNEL_A, "channelName": "Synthetic camera A", "status": status}]}]},
        {"code": DEVICE_B, "name": "Synthetic IPC", "orgCode": ROOT_ORG, "status": status,
         "units": [{"channels": [{"channelCode": CHANNEL_B, "channelName": "Synthetic camera B", "status": status}]}]},
    ]


def organizations() -> list[dict]:
    # This extension is not established by the referenced public source.
    return [
        {"code": ROOT_ORG, "parentCode": "", "name": "Lab HQ"},
        {"code": CHILD_ORG, "parentCode": ROOT_ORG, "name": "Lab Floor 2"},
    ]


class Server(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True


class Handler(BaseHTTPRequestHandler):
    server_version = "DSS-Lab-Fixture/0.1"
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        # Avoid accidental credential/token disclosure via request payloads.
        print("%s [%s] %s" % (self.address_string(), self.log_date_time_string(), fmt % args), flush=True)

    def _body(self) -> dict:
        n = int(self.headers.get("Content-Length", "0") or 0)
        raw = self.rfile.read(min(n, 1_000_000)) if n else b"{}"
        try:
            value = json.loads(raw)
            return value if isinstance(value, dict) else {}
        except (ValueError, UnicodeDecodeError):
            return {}

    def _send(self, status: int, obj: dict, headers: dict | None = None):
        data = json.dumps(obj, separators=(",", ":")).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json;charset=UTF-8")
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Connection", "close")
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(data)
        self.close_connection = True

    def _count(self, key):
        with LOCK:
            AUDIT[key] += 1

    def _session(self):
        token = self.headers.get("X-Subject-Token", "")
        with LOCK:
            sess = SESSIONS.get(token)
            if not sess or sess["expires"] <= time.time():
                if sess:
                    SESSIONS.pop(token, None)
                return None
            return sess

    def do_GET(self):
        parsed = urlparse(self.path)
        path = parsed.path
        if path == "/__lab/health":
            with LOCK:
                return self._send(200, {"ok": True, "fixture": "mock-dss-lab", "state": dict(STATE),
                                        "activeSessions": sum(s["expires"] > time.time() for s in SESSIONS.values()),
                                        "audit": dict(AUDIT)})
        if path == "/__lab/events":
            # Lab-only long poll. No source evidence that this path exists in DSS.
            if not self._session():
                return self._send(401, {"code": 1003, "message": "session expired or missing", "labOnly": True})
            after = int(parse_qs(parsed.query).get("after", ["0"])[0])
            deadline = time.monotonic() + 2
            events = []
            while time.monotonic() < deadline:
                if not self._session():
                    return self._send(401, {"code": 1003, "message": "session expired or missing", "labOnly": True})
                with LOCK:
                    events = [e for e in EVENTS if e["seq"] > after]
                if events:
                    break
                time.sleep(0.1)
            self._count("lab_events_poll")
            return self._send(200, {"events": events, "next": events[-1]["seq"] if events else after,
                                    "labOnly": True})
        self._send(404, {"code": 404, "message": "not found"})

    def do_POST(self):
        path = urlparse(self.path).path
        body = self._body()
        if path == "/__lab/control":
            if self.client_address[0] not in ("127.0.0.1", "::1"):
                return self._send(403, {"error": "loopback only"})
            action = body.get("action")
            with LOCK:
                if action in ("online", "offline"):
                    STATE["online"] = action == "online"
                    event = {"seq": STATE["event_seq"] + 1, "type": "device_status", "online": STATE["online"],
                             "source": "lab-only"}
                    STATE["event_seq"] = event["seq"]
                    EVENTS.append(event)
                elif action == "expire_sessions":
                    for sess in SESSIONS.values():
                        sess["expires"] = 0
                elif action == "error":
                    STATE["error"] = str(body.get("value", "injected error"))[:120]
                elif action == "clear_error":
                    STATE["error"] = None
                elif action == "event":
                    STATE["event_seq"] += 1
                    occurred_at = str(body.get("occurredAt", time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())))[:64]
                    EVENTS.append({"seq": STATE["event_seq"], "type": str(body.get("type", "alarm"))[:60],
                                   "phase": str(body.get("phase", "start"))[:40],
                                   "channelId": str(body.get("channelId", CHANNEL_A))[:120],
                                   "eventId": str(body.get("eventId", "lab-event-1"))[:120],
                                   "occurredAt": occurred_at, "source": "lab-only"})
                elif action != "status":
                    return self._send(400, {"error": "unknown action"})
                return self._send(200, {"ok": True, "state": dict(STATE)})
        if path == "/brms/api/v1.0/accounts/authorize":
            self._count("authorize")
            # First request receives challenge (as implemented by reference OSS).
            if "signature" not in body:
                if body.get("userName") != USERNAME:
                    return self._send(401, {"code": 1001, "message": "unknown user"})
                key = secrets.token_hex(16)
                CHALLENGES[USERNAME] = (key, time.time() + 30)
                return self._send(401, {"realm": REALM, "randomKey": key})
            key, expires = CHALLENGES.get(body.get("userName", ""), ("", 0))
            expected = signature(USERNAME, PASSWORD, REALM, key)
            if (body.get("userName") != USERNAME or body.get("randomKey") != key or
                    time.time() > expires or not secrets.compare_digest(str(body.get("signature", "")), expected)):
                return self._send(401, {"code": 1002, "message": "invalid signature"})
            token = secrets.token_urlsafe(24)
            with LOCK:
                SESSIONS[token] = {"expires": time.time() + 3600, "username": USERNAME}
            return self._send(200, {"code": 1000, "token": token, "duration": 3600})
        if path == "/brms/api/v1.0/accounts/unauthorize":
            self._count("logout")
            token = self.headers.get("X-Subject-Token", "")
            with LOCK:
                SESSIONS.pop(token, None)
            return self._send(200, {"code": 1000})
        if path.startswith("/__lab/"):
            return self._send(404, {"error": "unknown lab path"})
        sess = self._session()
        if not sess:
            return self._send(401, {"code": 1003, "message": "session expired or missing"})
        if STATE["error"]:
            msg = STATE["error"]
            return self._send(503, {"code": 1503, "message": msg})
        if path == "/brms/api/v1.0/tree/devices":
            self._count("device_tree")
            # Basic filtering validates the public client's request shape.
            if body.get("categories") != ["1"] or body.get("containVirtualDevice") != "1" or body.get("resourceTypes") != []:
                return self._send(400, {"code": 1400, "message": "unexpected tree request"})
            return self._send(200, {"code": 1000, "data": {"devices": tree(), "organizations": organizations()}})
        if path == "/brms/api/v1.0/MTS/Video/StartVideo":
            self._count("start_video")
            data = body.get("data") or {}
            cid = data.get("channelId")
            if cid not in (CHANNEL_A, CHANNEL_B):
                return self._send(200, {"code": 1404, "message": "channel not found"})
            if not STATE["online"]:
                return self._send(200, {"code": 1409, "message": "channel offline"})
            if data.get("streamType") not in ("1", "2") or data.get("dataType") != "1":
                return self._send(400, {"code": 1400, "message": "unexpected preview request"})
            # Origin is caller-provided synthetic media, no proxying or persistence.
            return self._send(200, {"code": 1000, "data": {"url": VIDEO_ORIGIN.rstrip("/") + "/" + cid + ".m3u8",
                                                              "token": "fixture-preview-token"}})
        self._send(404, {"code": 404, "message": "not found"})


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--host", default="127.0.0.1", help="must remain loopback")
    ap.add_argument("--port", type=int, default=0, help="0 chooses an ephemeral port")
    ap.add_argument("--cert", help="optional TLS certificate path; use with --key")
    ap.add_argument("--key", help="optional TLS private key path; keep outside Git")
    args = ap.parse_args()
    if args.host not in ("127.0.0.1", "::1", "localhost"):
        ap.error("this lab fixture only binds loopback")
    if bool(args.cert) != bool(args.key):
        ap.error("--cert and --key must be supplied together")
    server = Server((args.host, args.port), Handler)
    if args.cert:
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(args.cert, args.key)
        server.socket = ctx.wrap_socket(server.socket, server_side=True)
    scheme = "https" if args.cert else "http"
    print(f"mock DSS fixture listening at {scheme}://{args.host}:{server.server_port}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()

if __name__ == "__main__":
    main()
