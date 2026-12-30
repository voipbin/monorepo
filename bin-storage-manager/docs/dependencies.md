# bin-storage-manager Dependencies

## Upstream Services

This service makes no RPC call to another service.

| Service | Purpose |
|---------|---------|
| `bin-customer-manager` | Source of `customer_created` and `customer_deleted` events |

## Events Subscribed

| Queue | Event | Handler |
|-------|-------|---------|
| `bin-manager.storage-manager.subscribe` (bound to exchange `bin-manager.event`) | `customer_created` | Create the storage account of the customer |
| same queue | `customer_deleted` | Cascading delete of all accounts and files for the customer |

## Infrastructure Dependencies

| Dependency | Use |
|-----------|-----|
| RabbitMQ | RPC request queue (`bin-manager.storage-manager.request`) and event subscription |
| MySQL | Durable storage for file and account records |
| Redis | Cache for file and account lookups; refreshed on mutation, removed on file delete |
| GCS bucket (`gcp_bucket_name_media`) | Persistent storage for recordings and uploaded files |
| GCS bucket (`gcp_bucket_name_tmp`) | Transient storage for on-demand zip archives |
| Google service account JSON key (`GOOGLE_APPLICATION_CREDENTIALS`) | Local blob signing for GCS V4 signed URLs (no in-cluster metadata-server / IAM Credentials API fallback). Optional: absence degrades the signing paths instead of blocking startup |

## Monorepo Module Dependencies

Key local imports:
- `monorepo/bin-common-handler` — sockhandler, requesthandler, notifyhandler, databasehandler
- `monorepo/bin-customer-manager` — customer event models used by SubscribeHandler

All other `bin-*` replace directives in `go.mod` allow cross-service type sharing without creating import cycles.

## Reverse Dependencies

Many services call `bin-storage-manager` to store or retrieve files:
- `bin-api-manager`: storage files, accounts, recording files and peaks
- `bin-call-manager`: registers the recording files after a recording ends, lists and deletes them
- `bin-email-manager`, `bin-message-manager`: attachments
- `bin-rag-manager`: looks up source documents for embedding
- `bin-transcribe-manager`: lists the files of a recording for transcription
