# voip-rtpengine-proxy

RTPEngine NG protocol proxy. Bridges call-manager RabbitMQ commands to RTPEngine's
native NG protocol (bencode/UDP).

## Queues

- Permanent: `rtpengine.proxy.request`
- Volatile: `rtpengine.<proxyID>.request` (proxyID = VM internal IP, e.g. `10.0.0.12`)

## Command format

POST `/v1/commands` with any RTPEngine NG command as JSON. `type` is required (`ng` for these commands):

```json
{"type":"ng","command":"query","call-id":"abc123","from-tag":"xyz"}
```

## Environment variables

See `cmd/rtpengine-proxy/init.go` for the full list with defaults.
