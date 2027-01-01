# voip-asterisk-proxy — Dependencies

## Monorepo service dependencies

| Module | Purpose |
|--------|---------|
| `monorepo/bin-common-handler` | Shared infrastructure: `sockhandler` (RabbitMQ), `notifyhandler` (event publish), `requesthandler` (RPC), common models |

The proxy code imports only `bin-common-handler` directly. The other modules in `go.mod` (`replace` lines and `// indirect` requires) are there because packages of `bin-common-handler` import their types.

## External infrastructure dependencies

| Dependency | Purpose | Required |
|------------|---------|----------|
| **Asterisk PBX** | ARI (HTTP and WebSocket on port 8088) and AMI (TCP on port 5038) | Yes — service has no purpose without Asterisk |
| **RabbitMQ** | Event publishing and RPC request consumption | Yes |
| **Redis** | Store the Asterisk internal IP address (looked up by upstream services) | Soft — failure breaks conference joins, WebSocket media and the Asterisk ID lookup of `bin-sentinel-manager` (Docker backend), which read the address, but does not crash the proxy |
| **Google Cloud Storage** | Store call recordings uploaded via `/proxy/recording_file_move` | Only if recording upload is used |
| **Kubernetes API** | Patch pod annotations with `asterisk-id` | Only if `KUBERNETES_DISABLED=false` (default) |

## Key third-party libraries

| Library | Purpose |
|---------|---------|
| `github.com/gorilla/websocket` | ARI WebSocket connection |
| `github.com/ivahaev/amigo` | AMI TCP client |
| `cloud.google.com/go/storage` | GCS recording upload |
| `github.com/go-redis/redis/v8` | Redis client |
| `github.com/spf13/viper` + `pflag` | Configuration management |
| `github.com/sirupsen/logrus` | Structured logging |
| `github.com/prometheus/client_golang` | Prometheus metrics |
