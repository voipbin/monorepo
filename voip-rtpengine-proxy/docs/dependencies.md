# voip-rtpengine-proxy — Dependencies

## Monorepo dependencies

| Module | Local path | Used for |
|--------|-----------|----------|
| `monorepo/bin-common-handler` | `../bin-common-handler` | `sockhandler` (RabbitMQ RPC), `sock` models |

`bin-common-handler` is the only monorepo module in the `require` blocks of `go.mod`. The `replace` lines there also name modules that this service does not require.

## External dependencies

| Package | Purpose |
|---------|---------|
| `github.com/sirupsen/logrus` | Structured logging |
| `github.com/joonix/log` | Fluentd-compatible JSON log formatter |
| `github.com/spf13/pflag` | CLI flag parsing |
| `github.com/spf13/viper` | Configuration binding (flags + env vars) |
| `github.com/prometheus/client_golang` | Prometheus metrics HTTP server |
| `github.com/go-redis/redis/v8` | Redis client for proxy address registration |
| `github.com/zeebo/bencode` | Bencode encode/decode for RTPEngine NG protocol |
| `cloud.google.com/go/storage` | GCS client for pcap uploads |
| `github.com/fsnotify/fsnotify` | File system notifications for the pcap watcher |
| `go.uber.org/mock` | Mock generation (test only) |
| `github.com/google/uuid` | UUIDs in tests (test only) |
| `google.golang.org/api` | GCS client options in tests (test only) |

## Infrastructure dependencies

| Dependency | Default address | Purpose |
|-----------|----------------|---------|
| RabbitMQ | `amqp://guest:guest@localhost:5672` | Message bus for RPC request/response |
| Redis | `localhost:6379` (db 1) | Proxy address registration |
| RTPEngine daemon | `127.0.0.1:22222` (UDP) | Co-located media proxy; receives NG protocol commands |
| GCS bucket | (optional) | pcap recording upload; disabled if `GCP_BUCKET_NAME_MEDIA` is unset |
