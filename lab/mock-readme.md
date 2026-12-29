# DSS HTTP lab fixture

This service is an isolated, loopback-only fixture for client integration tests. It does not establish real DSS compatibility or replace a vendor system. The fixture does not proxy, transcode, or store video. Its preview response points to a caller-provided synthetic HLS origin (`MOCK_DSS_VIDEO_ORIGIN`); that origin must be operated separately.

## Evidence and boundaries

The DSS-shaped routes and request fields below follow the public MIT project [`borlafu/dahua-dss-client`](https://github.com/borlafu/dahua-dss-client), commit `e0102945ca54bf6320900f5b3001d1fe3debf840`, specifically `dahua_dss/client.py` and `models.py`:

- `POST /brms/api/v1.0/accounts/authorize`: first request `{"userName":"…"}` returns HTTP 401 with `realm` and `randomKey`; second request includes `userName`, `randomKey`, and `signature`. Signature is the source's nested MD5 formula. Success includes `token`; subsequent requests send it as `X-Subject-Token`.
- `POST /brms/api/v1.0/tree/devices`: expected body is `{"categories":["1"],"containVirtualDevice":"1","resourceTypes":[]}`. The source reads `data.devices`.
- `POST /brms/api/v1.0/MTS/Video/StartVideo`: expected body is `{"data":{"streamType":"1","channelId":"…","dataType":"1"}}`; success is `code:1000` with `data.url` and `data.token`. The cited client appends `?token=` to the URL.
- `POST /brms/api/v1.0/accounts/unauthorize`: empty JSON body; auth token header is used by the client.

The cited source does **not** establish a refresh endpoint, session duration semantics, complete organization hierarchy, or an event subscription API. The independent public client CLI does expose device `code`, `name`, `orgCode`, `status`, and `units[].channels[]` fields `channelCode`, `channelName`, and `status`, represented here with string status values `1` and `0`. The `data.organizations` hierarchy is a lab-only extension. The fixture uses a one-hour session and `GET /__lab/events` long polling solely for exercising the connector. Those choices are labeled lab-only and are not claims about DSS. Do not send these assumptions to a real DSS deployment without version-matched vendor documentation and authorization.

Fixture IDs are opaque and deliberately include `$`: orgs `LAB$ORG$ROOT-7`, `LAB$ORG$CHILD-2`; channels `LAB$CH$0007$A`, `LAB$CH$0092$B`. They are independent namespaces and contain no real customer data. Default lab credentials are `lab-user` / `lab-password`; set `MOCK_DSS_USERNAME` and `MOCK_DSS_PASSWORD` to override. Do not reuse real credentials.

## Run

```sh
python3 lab/mock_dss.py
```

Port `0` (default) binds a random available port and prints it. To choose a port, pass `--port 18765`. The server refuses non-loopback bind addresses. HTTPS can be enabled by passing `--cert PATH --key PATH`; store private keys outside the repository, preferably under `/Volumes/KIOXIA/private/`. No TLS files are included.

## Lab-only controls

These paths are not DSS protocol:

```sh
curl -s http://127.0.0.1:PORT/__lab/health
curl -s -X POST http://127.0.0.1:PORT/__lab/control -H 'Content-Type: application/json' -d '{"action":"offline"}'
curl -s -X POST http://127.0.0.1:PORT/__lab/control -H 'Content-Type: application/json' -d '{"action":"online"}'
curl -s -X POST http://127.0.0.1:PORT/__lab/control -H 'Content-Type: application/json' -d '{"action":"expire_sessions"}'
curl -s -X POST http://127.0.0.1:PORT/__lab/control -H 'Content-Type: application/json' -d '{"action":"event","eventId":"alarm-demo-1","channelId":"LAB$CH$0007$A"}'
curl -s -X POST http://127.0.0.1:PORT/__lab/control -H 'Content-Type: application/json' -d '{"action":"error","value":"injected upstream failure"}'
```

`GET /__lab/events?after=0` requires a valid `X-Subject-Token`, waits up to 2 seconds, and returns `{events:[...],next:n,labOnly:true}`. Each injected event includes `seq`, `type`, `phase`, `channelId`, `eventId`, `occurredAt`, and `source:"lab-only"`. The event control action accepts optional `eventId`, `channelId`, `type`, `phase`, and `occurredAt` fields. `phase` defaults to `start` and `occurredAt` defaults to current UTC RFC3339 time. `action=clear_error` clears an injected 503. Health returns counters and active session count, never tokens, signatures, or passwords. Event data is synthetic and contains no real person/audio.

## Verification

Run the stdlib-only smoke test:

```sh
python3 lab/mock-selftest.py
```

It starts the server on loopback/ephemeral port and independently exercises challenge/signature auth, bad credentials, tree request, preview success and errors, online/offline state, event control, expiry, and logout. It validates only this fixture's contract. It does not prove interoperability with a real DSS version, ThingsPanel installation, vendor authorization, or actual HLS playback.
