# Service Dependency Graph

> **Purpose:** Visualize service dependencies, communication patterns, and impact analysis for the VoIPbin monorepo.

## Overview

The monorepo's services are organized into layers:
- **Core Services** - Depended on by many services
- **Utility Services** - Medium dependency count
- **Leaf Services** - Few or no dependents

## Dependency Diagram

```mermaid
graph TD
    subgraph Core["Core Services (Hub)"]
        CH[bin-common-handler]
        CALL[bin-call-manager]
        FLOW[bin-flow-manager]
        CUST[bin-customer-manager]
    end

    subgraph Telephony["Telephony Layer"]
        CONF[bin-conference-manager]
        TRANS[bin-transfer-manager]
        REC[bin-registrar-manager]
        TTS[bin-tts-manager]
        TRANSCR[bin-transcribe-manager]
        PIPE[bin-pipecat-manager]
    end

    subgraph Business["Business Logic Layer"]
        AGENT[bin-agent-manager]
        BILL[bin-billing-manager]
        CAMP[bin-campaign-manager]
        QUEUE[bin-queue-manager]
        OUTDIAL[bin-outdial-manager]
    end

    subgraph Messaging["Messaging Layer"]
        MSG[bin-message-manager]
        EMAIL[bin-email-manager]
        TALK[bin-talk-manager]
        CONV[bin-conversation-manager]
    end

    subgraph Integration["Integration Layer"]
        HOOK[bin-hook-manager]
        WEBHOOK[bin-webhook-manager]
        STORE[bin-storage-manager]
        NUM[bin-number-manager]
    end

    subgraph Gateway["Gateway & Utilities"]
        API[bin-api-manager]
        TAG[bin-tag-manager]
        PUSH[bin-push-manager]
        POPPY[bin-poppy-manager]
        SENT[bin-sentinel-manager]
        TALK[bin-talk-manager]
        AI[bin-ai-manager]
        SCHED[bin-schedule-manager]
    end

    subgraph External["External Systems"]
        AST[voip-asterisk-proxy]
    end

    %% Core dependencies
    CH --> CALL
    CH --> FLOW
    CH --> CUST

    %% Telephony dependencies
    CALL --> CONF
    CALL --> TRANS
    CALL --> TRANSCR
    CALL --> PIPE
    FLOW --> TTS

    %% Business dependencies
    CUST --> AGENT
    CUST --> BILL
    CUST --> PUSH
    AGENT --> PUSH
    REC --> AGENT
    CALL --> CAMP
    FLOW --> CAMP
    CALL --> QUEUE
    AGENT --> QUEUE

    %% Messaging dependencies
    MSG --> CONV
    HOOK --> EMAIL
    HOOK --> MSG

    %% Integration dependencies
    STORE --> EMAIL
    STORE --> TRANSCR
    NUM --> MSG
    NUM --> BILL

    %% AI dependencies
    CALL --> AI
    FLOW --> AI
    PIPE --> AI

    %% Gateway calls everything
    API -.-> CALL
    API -.-> FLOW
    API -.-> CUST
    API -.-> AGENT
    API -.-> BILL
    API -.-> PUSH

    %% Scheduler dispatch (DB-driven RPC targets; seeded schedules)
    SCHED --> NUM
    SCHED --> BILL
    SCHED --> AI
    SCHED --> CUST
    SCHED --> CAMP
    SCHED --> SCHED

    %% Asterisk events
    AST ==> CALL
```

## Service Classification

### Core Services (Hub Dependencies)

| Service | Description |
|---------|-------------|
| `bin-common-handler` | Shared library - handlers, models, utilities |
| `bin-call-manager` | Telephony core - call lifecycle, recordings |
| `bin-flow-manager` | Workflow orchestration - IVR flows, actions |
| `bin-customer-manager` | Tenant management - accounts, access keys |

### Utility Services (Medium Dependencies)

| Service | Description |
|---------|-------------|
| `bin-agent-manager` | Agent presence, permissions |
| `bin-conference-manager` | Audio conferencing |
| `bin-billing-manager` | Balance tracking, subscriptions |
| `bin-storage-manager` | File storage (GCP) |

### Leaf Services (Few or No Dependents)

| Service | Type | Description |
|---------|------|-------------|
| `bin-api-manager` | Gateway | REST API gateway (calls 15+ services) |
| `bin-poppy-manager` | Integration | Personal Agent Protocol (Poppy) configurations and sign-in; subscribes to and publishes no events |
| `bin-push-manager` | Notification | FCM push to agent devices; subscribes to agent, customer, talk, conversation and contact events, publishes no events |
| `bin-sentinel-manager` | Monitoring | Container lifecycle events |
| `bin-openapi-manager` | Tooling | OpenAPI spec (not a runtime service) |
| `bin-schedule-manager` | Scheduler | Platform cron dispatch engine (seeded targets: number, billing, ai, customer and campaign managers, and its own housekeeping and backup) |
| `voip-asterisk-proxy` | Proxy | Asterisk ARI bridge |

## Communication Patterns

### RPC Calls (Request/Response)

Services call each other via `requestHandler.ServiceV1*` methods:

```
bin-api-manager ──RPC──> bin-call-manager ──RPC──> bin-conference-manager
                         bin-flow-manager ──RPC──> bin-webhook-manager
                         bin-customer-manager
```

**High-Traffic RPC Paths:**
- `api-manager` → `call-manager` (call creation)
- `flow-manager` → `call-manager` (call actions)
- `call-manager` → `billing-manager` (balance check)

### Event Subscriptions (Pub/Sub)

Services subscribe to events via RabbitMQ (`timeline-manager` receives every event and is not listed):

| Publisher | Event | Subscribers |
|-----------|-------|-------------|
| `call-manager` | `call_hangup` | ai, billing, campaign, interpret, queue, transcribe, transfer, tts |
| `call-manager` | `confbridge_joined` | ai, conference, interpret, queue |
| `customer-manager` | `customer_deleted` | agent, billing, call, contact, direct, flow, interpret, number, push, queue, registrar, schedule, storage, tag, transcribe |
| `agent-manager` | `agent_deleted` | push |
| `flow-manager` | `activeflow_deleted` | campaign, webhook |
| `flow-manager` | `activeflow_updated` | campaign, call, webhook |
| `message-manager` | `message_created` | billing, conversation |

### Event Flow Diagram

```
asterisk-proxy                call-manager              flow-manager
     │                             │                          │
     │ asterisk.all.event          │                          │
     └────────────────────────────>│                          │
                                   │ activeflow stop (RPC)    │
                                   ├─────────────────────────>│
                                   │                          │
                                   │ call_hangup              │ activeflow_updated
                                   v                          v
                    billing-manager, campaign-manager,   call-manager, campaign-manager,
                    queue-manager and others             webhook-manager
```

## Impact Analysis

### If bin-common-handler Changes

**Impact: ALL SERVICES**

```bash
# Must update and test every Go module
ls bin-*/go.mod voip-*/go.mod | xargs -n1 dirname | xargs -I {} bash -c "cd '{}' && go mod tidy && go mod vendor && go test ./..."
```

### If bin-call-manager Changes

**Impact: the services below**

| Service | Impact Type |
|---------|-------------|
| agent-manager | Events |
| ai-manager | RPC + Events |
| api-manager | RPC |
| billing-manager | Events |
| campaign-manager | RPC + Events |
| conference-manager | RPC + Events |
| flow-manager | RPC |
| interpret-manager | RPC + Events |
| message-manager | RPC |
| pipecat-manager | RPC |
| queue-manager | RPC + Events |
| route-manager | RPC |
| timeline-manager | RPC + Events |
| transcribe-manager | RPC + Events |
| transfer-manager | RPC + Events |
| tts-manager | RPC + Events |

### If bin-customer-manager Changes

**Impact: most services + cascading deletions**

The services listed for `customer_deleted` in [Event Subscriptions](#event-subscriptions-pubsub) clean up their data.

## Dependency Rules

### Allowed Dependencies

1. **Any service → bin-common-handler** (universal)
2. **Leaf services → Core services** (api-manager → call-manager)
3. **Same-layer peers** (call-manager ↔ flow-manager via RPC)

### Prohibited Dependencies

1. **Core → Leaf** (call-manager should NOT import api-manager)
2. **Circular package imports** (Go compiler prevents this)
3. **Direct database access across services** (use RPC)

## Adding New Dependencies

When adding a dependency between services:

1. **Update go.mod** - Add replace directive
2. **Update go.sum** - Run `go mod tidy`
3. **Vendor** - Run `go mod vendor`
4. **Document** - Update this file if significant
5. **Test** - Run verification workflow

```bash
# In the dependent service
cd bin-new-service
echo 'replace monorepo/bin-target-service => ../bin-target-service' >> go.mod
go mod tidy
go mod vendor
```

## Queue Reference

For queue naming, see [RabbitMQ Queues Reference](../reference/rabbitmq-queues-reference.md).

## See Also

- [Architecture Deep Dive](architecture-deep-dive.md) - Service categories
- [RabbitMQ Queues Reference](../reference/rabbitmq-queues-reference.md) - Queue naming
- [Common Workflows](../workflows/common-workflows.md) - Adding services
