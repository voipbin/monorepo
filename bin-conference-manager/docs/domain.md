# Domain: bin-conference-manager

## Domain Entities

### Conference

The top-level resource representing a multi-party audio conference session. A conference coordinates one or more participants (conferencecalls) and manages the shared audio bridge (confbridge) in call-manager.

Key fields: `customer_id`, `name`, `type`, `status`, `confbridge_id` (reference to call-manager confbridge), `recording_id`, `transcribe_id`, `pre_flow_id`, `post_flow_id`, `timeout`, `tm_timeout` (deadline of the timeout), `direct_hash`.

Types: `conference` (standard multi-party, persists until its `timeout`, a stop or a delete), `connect` (call-manager ends the confbridge when one participant remains), `queue` (not used by queue-manager, which creates its own confbridge).

Statuses: `starting`, `progressing`, `terminating`, `terminated`. A new conference is `progressing` at once.

### Conferencecall

A single participant within a conference — typically a call from call-manager that has joined the conference's confbridge. The conferencecall entity tracks the participant's state within the conference.

Key fields: `conference_id`, `reference_id` (call UUID), `reference_type` (e.g., `call`), `status`.

Statuses: `joining`, `joined`, `leaving`, `leaved`.

## Key Business Rules

1. **Conference type governs termination behavior**: A `conference`-type conference persists, also without participants, until its `timeout`, a `/stop` request or a delete. For a `connect`-type conference call-manager ends the confbridge when only one participant remains; the status of the conference does not change by that.

2. **Confbridge in call-manager is the audio layer**: This service manages the metadata (conference entity, participant list, recording state); the actual audio mixing happens in call-manager's confbridge. The `confbridge_id` field links the two.

3. **Recording and transcription are mutually coordinated**: Starting a recording creates a recording resource in call-manager and stores the `recording_id` on the conference. Transcription similarly stores a `transcribe_id`. This service sends no stop request for either when the conference stops; transcribe-manager stops the transcribes on the `confbridge_terminated` event.

4. **Only the pre flow is executed**: If `pre_flow_id` is set, the call of a participant runs that flow before it joins the confbridge. `post_flow_id` is stored and returned only; nothing runs it.

5. **Participant events are event-driven, not polled**: This service subscribes to call-manager events (confbridge join/leave) to update conferencecall status. It does not poll call-manager for participant state.

6. **Health checks prevent orphaned conferencecalls**: The service sends itself a delayed `health-check` request for every conferencecall (every 5 seconds). When the checks fail repeatedly (for example the call or the conference is not `progressing` anymore), the conferencecall is terminated.

7. **Timeout removal follows the stored deadline**: `tm_timeout` is set when the timeout is set or changed. The delayed request carries that deadline and deletes only when it still equals the stored one and has passed; a wait longer than 24 days is scheduled again. A `DELETE` published by another service acts at once.

8. **Events published on conference state changes**: Conference created, updated, and deleted events are published to `bin-manager.event` for downstream consumers (e.g., webhook-manager for customer notifications). See [Published Events](#published-events) below.

## Published Events

Every event below is published only to the global topic exchange `bin-manager.event`, with the routing key `conference-manager.<resource>.<conference-id>.<action>`. The third key segment is the *subscription address*: it is always the conference-id, across both resource namespaces, so one conference session (including every participant's events) is followed with `conference-manager.conference.<id>.#` and `conference-manager.conferencecall.<id>.#`.

| Event | Data | Topic routing key |
|---|---|---|
| `conference_created` | `conference.Conference` | `conference-manager.conference.<conference-id>.created` |
| `conference_updated` | `conference.Conference` | `conference-manager.conference.<conference-id>.updated` |
| `conference_deleted` | `conference.Conference` | `conference-manager.conference.<conference-id>.deleted` |
| `conferencecall_joining` | `conferencecall.Conferencecall` | `conference-manager.conferencecall.<conference-id>.joining` |
| `conferencecall_joined` | `conferencecall.Conferencecall` | `conference-manager.conferencecall.<conference-id>.joined` |
| `conferencecall_leaving` | `conferencecall.Conferencecall` | `conference-manager.conferencecall.<conference-id>.leaving` |
| `conferencecall_leaved` | `conferencecall.Conferencecall` | `conference-manager.conferencecall.<conference-id>.leaved` |

`Conferencecall` implements `eventtopic.SubscriptionIdentifier` (pointer receiver) returning `ConferenceID`: its own id is stable but is not a subscription axis — it first becomes known inside its own joining event, and every real consumption pattern follows a conference session rather than an individual participant. `Conference` needs no override — its own id already is the subscription address.

## State Machines

### Conference Lifecycle

```mermaid
stateDiagram-v2
    [*] --> progressing : conference created
    progressing --> terminating : stop, delete or timeout
    terminating --> terminated : last participant left
    terminated --> [*]
```

### Conferencecall Lifecycle

```mermaid
stateDiagram-v2
    [*] --> joining : conferencecall created
    joining --> joined : participant joined confbridge (call-manager event)
    joining --> leaving : kick requested OR conference terminating
    joined --> leaving : kick requested OR conference terminating
    joined --> leaved : participant left confbridge (call-manager event)
    leaving --> leaved : participant left confbridge (call-manager event)
    leaved --> [*]
```
