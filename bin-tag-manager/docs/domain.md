# bin-tag-manager Domain

## Domain Entities

### Tag
A customer-scoped label with a `name` and optional `detail`. Tags provide a cross-resource categorization mechanism used by:
- `bin-contact-manager` — tag contacts for segmentation
- `bin-queue-manager` — tag queues for routing logic
- `bin-agent-manager` — tag agents

Fields:
- `id` — UUID, primary key
- `customer_id` — owning customer UUID
- `name` — tag name (not checked for uniqueness)
- `detail` — optional description
- `tm_create` — creation timestamp
- `tm_update` — last update timestamp
- `tm_delete` — soft-delete sentinel (NULL = active)

## Key Business Rules

- **Customer isolation.** Tags are strictly scoped by `customer_id`. A tag from one customer is never visible to another.
- **Names are not unique.** Two tags of the same customer can share the same `name`; the index on `name` is not unique.
- **Soft deletes.** Tags are never physically removed by the DELETE endpoint; `tm_delete` is set to the current time. The cascading customer delete uses the same soft delete.
- **Cascading deletes on customer removal.** When `bin-customer-manager` publishes `customer_deleted`, all tags belonging to that customer are deleted and `tag_deleted` events are emitted for each.
- **Event-driven consumers.** Services that embed tag data in their own records should subscribe to `bin-manager.event` and update or invalidate their local copies when `tag_updated` or `tag_deleted` is received.
- **Cache refresh on every mutation.** Create, update, and delete operations write the current tag to its Redis key. Tag lists are not cached.
