# bin-transfer-manager Domain

## Domain Entities

### Transfer

A transfer operation record. Stored in Redis only, for 24 hours.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning tenant |
| `type` | enum | `attended` or `blind` |
| `transferer_call_id` | UUID | Call ID of the party initiating the transfer |
| `transferee_addresses` | JSON | Destination addresses to dial |
| `transferee_call_id` | UUID | Call ID of the transferee |
| `groupcall_id` | UUID | Groupcall created to reach the transferee |
| `confbridge_id` | UUID | Confbridge of the transferer call |
| `tm_create` | timestamp | Creation time |
| `tm_update` | timestamp | Last update time |
| `tm_delete` | timestamp | Always null: a transfer is not deleted |

## Key Business Rules

### Keeping the other party

When the transferer started the conversation, the other party is chained to the transferer's call and would be hung up with it. Before the transferer can end, this service records a transfer mark on the transferer's call in `bin-call-manager` (type, confbridge, flow of the transfer), and `bin-call-manager` keeps the answered parties of a `connect` confbridge when that call ends (attended: only when the transferee has joined). In a `connect` confbridge the call to the transferee gets the original other party as its master call, so the two end together. A failure to record the mark is logged and the transfer goes on.

The transfer record is written, with a groupcall ID chosen in advance, before the groupcall is created (and, for a blind transfer, before the transferer is hung up), so every event of the transfer finds it.

A transferer which entered a queue directly is a limit: the queue ends the conversation when the transferer leaves.

### Attended Transfer State Machine

1. **Block** (`attendedBlock`): Places existing bridge participants on hold (Music on Hold + muted input). The transferer remains connected.
2. **Execute** (`attendedExecute`): Records the transfer, then creates a new groupcall to the transferee's addresses. Transferer speaks privately to transferee.
3. **Transferee answers**: the transferee joins the confbridge and speaks with the transferer. The transferee call is recorded when the transferer hangs up.
4. **Complete or retrieve**: Transferer completes by hanging up their leg (`attendedUnblock` releases the others), or the transferee leaves first and the others are released.
5. **Rollback**: On a failure to start, the previous record and mark are restored and `attendedUnblock` removes MOH and mute.

### Blind Transfer State Machine

A blind transfer of a `connect` confbridge with nobody but the transferer is refused (`TRANSFER_NO_PARTY`).

1. **Block** (`blindBlock`): Sets `FlagNoAutoLeave` on the confbridge so it survives the transferer's hangup.
2. **Execute** (`blindExecute`): Records the transfer, hangs up the transferer's call, then creates a groupcall to the transferee. Once the hangup is accepted, an earlier attended transfer of the same call is ended: its unanswered groupcall is hung up and hold and mute are removed.
3. **Transferee answers**: `subscribehandler` receives `groupcall_progressing` → removes the flag and answers the confbridge.
4. **Transferee does not answer**: on `groupcall_hangup` the confbridge is terminated.
5. **Rollback** (`blindRollback`): On a failure to start, removes the flag, restores the previous record and mark when the transferer was not hung up, and terminates a `connect` confbridge when at most one party is left.

### Event-Driven State Transitions

The transfer state machine is driven entirely by call-manager events, not by synchronous RPC responses:

| Event | Action |
|-------|--------|
| `groupcall_progressing` | Blind: removes `FlagNoAutoLeave`, records the transferee call and answers the confbridge. Attended: nothing |
| `groupcall_hangup` | While no transferee call is recorded: terminates the confbridge (blind) or releases the held parties (attended). Otherwise nothing |
| `call_hangup` | Transferer hung up. Attended: answered, records the transferee call and releases the held parties; not answered, terminates the confbridge. Blind: nothing |

### Soft Deletes

None. `tm_delete` is always null; the record expires in Redis after 24 hours.

### Events Published

None. This service publishes no events.
