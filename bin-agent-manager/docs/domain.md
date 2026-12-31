# Domain: bin-agent-manager

## Domain Entities

### Agent

A person (call center operator) who handles inbound and outbound calls through the VoIPbin platform. Agents belong to a customer account, have a set of contact addresses, configurable permissions, and a real-time status reflecting their availability.

Key fields: `customer_id`, `name`, `addresses` (contact addresses, for example an extension, SIP or tel address), `status`, `ring_method`, `permission`, `tag_ids`, `direct_hash`.

Statuses: `available`, `away`, `busy`, `offline`.

Ring methods: `ringall` (all addresses called simultaneously), `linear` (addresses tried in order, at most the first 10, by call-manager). Both can be set on create and on update.

### Permission

A bitfield system organizing access rights at two levels:

- **Project-level** (`permission_project`): Platform-wide flags, e.g., super-admin access.
- **Customer-level** (`permission_customer`): Account-scoped flags — agent (base access), admin (account management), manager (reporting and config).

Permissions are stored as integer bitmasks and checked bitwise.

## Key Business Rules

1. **`busy` is event-driven**: Agent status changes to `busy`, whatever it was before, when a call placed to the agent (destination type `agent`) is answered (driven by call-manager `groupcall_progressing`). Nothing sets it back when the call ends: the agent or the client application sets `available` again. This service subscribes to call-manager events to set `busy`. Only the agent who may have answered becomes busy: the destination of a single destination groupcall, or the current destination of a `linear` groupcall answered through a nested groupcall. In a `ring_all` groupcall with several destinations each agent has a nested groupcall, whose own event marks that agent. During dial (before answer) the agent is excluded from re-selection by the method B reservation fields (`reserve_reference_id`), not by a status change.

2. **Password reset uses a configured base URL**: The `password_reset_base_url` config flag is the base of the link in the email. The default is `https://api.voipbin.net`. Set it when the API has another public URL; a wrong value puts a wrong link in the email.

3. **Addresses are contact addresses**: Each agent can have multiple addresses (extension, SIP or tel). The `get_by_customer_id_address` endpoint finds the agent of an address by its type and target — used by call-manager when a call arrives at a known address.

4. **Tag IDs enable queue routing**: Agents are tagged; queues filter available agents by matching tag IDs. Updating an agent's `tag_ids` immediately affects which queues can route to them.

5. **Customer deletion cascades to agents**: This service subscribes to `customer-manager` events. When a customer is deleted, all associated agents are cleaned up.

6. **Webhook events are received but not handled**: The subscribe queue is also bound to `bin-manager.webhook-manager.event.topic`, but no handler uses these events.

7. **Events published on agent state changes**: Agent created, deleted, updated, and status-updated events are published to `bin-manager.event` for downstream consumers (e.g., queue-manager for agent availability tracking).

## State Machines

### Agent Status Lifecycle

```mermaid
stateDiagram-v2
    [*] --> offline : agent created
    offline --> available : agent sets available
    available --> busy : call to the agent answered
    away --> busy : call to the agent answered
    offline --> busy : call to the agent answered
    busy --> available : agent sets available
    available --> away : agent sets away
    away --> available : agent sets available
    busy --> offline : agent sets offline
    available --> offline : agent sets offline
```
