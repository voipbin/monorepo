# hook-manager
The hook-manager handles webhook message from the outside of the voipbin.

# Usage
```
Usage:
  hook-manager [flags]

Flags:
      --database_dsn string                Data Source Name for database connection
      --prometheus_endpoint string         URL for the Prometheus metrics endpoint (default "/metrics")
      --prometheus_listen_address string   Address for Prometheus to listen on (default ":2112")
      --rabbitmq_address string            Address of the RabbitMQ server
      --ssl_cert_base64 string             Base64-encoded cert
      --ssl_privkey_base64 string          Base64-encoded private key
```
The `hook-manager` flags are listed but have no effect: the configuration is read before the command line is parsed. Set the environment variables with the same names in upper case, for example `DATABASE_DSN`.

# SSL
The app needs the base64 encrypted ssl certificate to enable the SSL connection.
To generate base64 encoded certificates, you need to run this command.
```
$ cat <your cert file> | base64 -w 0
```

# List of endpoints

* https://hook.voipbin.net/v1.0/emails : email-manager
* https://hook.voipbin.net/v1.0/messages : message-manager
* https://hook.voipbin.net/v1.0/conversation : conversation-manager
* https://hook.voipbin.net/v1.0/billing/paddle : billing-manager

<!-- Updated dependencies: 2026-03-30 -->

# Deploy

Komodo-managed (VOIP-1353), same mechanism as the other `bin-*-manager` services
(see bin-call-manager for the original pattern). `bin-hook-manager-build` pushes
the image, then `bin-hook-manager-deploy` renders the tag into
`komodo/docker-compose.yml` and deploys via `.circleci/scripts/komodo-api-deploy.sh`,
with no approval step (the deploy job runs on main only).

Unlike every other `bin-*-manager` service, this one has no RabbitMQ
competing-consumer safety net — `hook.voipbin.net`'s public traffic is routed by
`monorepo-etc/infra-caddy`'s Caddyfile, which resolves the Compose service name
(`hook-manager`) via a `dynamic a` upstream and round-robins across replicas.
Runs as 2 replicas (P12); Caddy's load-balancing across them is the closest
thing this service has to redundancy. See
[docs/operations.md](docs/operations.md#deployment-komodo) for details.
