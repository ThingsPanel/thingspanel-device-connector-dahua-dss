#!/usr/bin/env python3
"""Independent stdlib smoke test for mock_dss.py; no connector code imported."""
import hashlib
import http.client
import json
import os
import subprocess
import sys
import time
from urllib.parse import urlsplit

SCRIPT = os.path.join(os.path.dirname(__file__), "mock_dss.py")
proc = subprocess.Popen([sys.executable, SCRIPT], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
try:
    line = proc.stdout.readline().strip()
    if not line.startswith("mock DSS fixture listening at http://127.0.0.1:"):
        raise AssertionError("unexpected startup: " + line)
    port = int(line.rsplit(":", 1)[1])

    def req(method, path, body=None, token=None):
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
        headers = {"Content-Type": "application/json"}
        if token:
            headers["X-Subject-Token"] = token
        data = json.dumps(body if body is not None else {}).encode()
        conn.request(method, path, body=data, headers=headers)
        res = conn.getresponse()
        obj = json.loads(res.read())
        status = res.status
        conn.close()
        return status, obj

    st, challenge = req("POST", "/brms/api/v1.0/accounts/authorize", {"userName": "lab-user"})
    assert st == 401 and set(("realm", "randomKey")) <= set(challenge)
    md5 = lambda s: hashlib.md5(s.encode()).hexdigest()
    p = md5("lab-password")
    u = md5("lab-user" + p)
    v = md5(u)
    w = md5("lab-user:" + challenge["realm"] + ":" + v)
    sig = md5(w + ":" + challenge["randomKey"])
    st, auth = req("POST", "/brms/api/v1.0/accounts/authorize", {"userName": "lab-user", "randomKey": challenge["randomKey"], "signature": sig})
    assert st == 200 and auth["code"] == 1000 and auth.get("token")
    token = auth["token"]
    st, tree = req("POST", "/brms/api/v1.0/tree/devices", {"categories": ["1"], "containVirtualDevice": "1", "resourceTypes": []}, token)
    assert st == 200 and len(tree["data"]["devices"]) == 2
    st, preview = req("POST", "/brms/api/v1.0/MTS/Video/StartVideo", {"data": {"streamType": "1", "channelId": "LAB$CH$0007$A", "dataType": "1"}}, token)
    assert st == 200 and preview["code"] == 1000 and preview["data"]["url"].endswith(".m3u8")
    st, bad = req("POST", "/brms/api/v1.0/MTS/Video/StartVideo", {"data": {"streamType": "1", "channelId": "missing", "dataType": "1"}}, token)
    assert st == 200 and bad["code"] != 1000
    req("POST", "/__lab/control", {"action": "offline"})
    st, offline = req("POST", "/brms/api/v1.0/MTS/Video/StartVideo", {"data": {"streamType": "1", "channelId": "LAB$CH$0007$A", "dataType": "1"}}, token)
    assert st == 200 and offline["code"] == 1409
    req("POST", "/__lab/control", {"action": "event", "eventId": "selftest-1"})
    st, events = req("GET", "/__lab/events?after=0", token=token)
    assert st == 200 and events["events"] and events["labOnly"]
    alarm = next(e for e in events["events"] if e.get("type") == "alarm")
    assert alarm["occurredAt"] and alarm["phase"] == "start"
    req("POST", "/__lab/control", {"action": "online"})
    req("POST", "/__lab/control", {"action": "expire_sessions"})
    st, expired = req("POST", "/brms/api/v1.0/tree/devices", {"categories": ["1"], "containVirtualDevice": "1", "resourceTypes": []}, token)
    assert st == 401
    # Re-authentication after expiry is tested; no vendor refresh endpoint is inferred.
    st, challenge2 = req("POST", "/brms/api/v1.0/accounts/authorize", {"userName": "lab-user"})
    assert st == 401
    p2 = md5("lab-password")
    u2 = md5("lab-user" + p2)
    v2 = md5(u2)
    w2 = md5("lab-user:" + challenge2["realm"] + ":" + v2)
    sig2 = md5(w2 + ":" + challenge2["randomKey"])
    st, auth2 = req("POST", "/brms/api/v1.0/accounts/authorize", {"userName": "lab-user", "randomKey": challenge2["randomKey"], "signature": sig2})
    assert st == 200 and auth2.get("token")
    st, logged_out = req("POST", "/brms/api/v1.0/accounts/unauthorize", {}, auth2["token"])
    assert st == 200 and logged_out["code"] == 1000
    st, after_logout = req("POST", "/brms/api/v1.0/tree/devices", {"categories": ["1"], "containVirtualDevice": "1", "resourceTypes": []}, auth2["token"])
    assert st == 401
    print("PASS: challenge auth, tree, preview, offline/error, lab events, expiry/reauth, logout")
finally:
    proc.terminate()
    try:
        proc.wait(timeout=3)
    except subprocess.TimeoutExpired:
        proc.kill()
