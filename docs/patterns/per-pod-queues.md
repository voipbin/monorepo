# Per-pod RabbitMQ Queues

Some services need to route RPCs to a *specific* replica that owns in-memory state (e.g., a streaming session, an audio bridge). VoIPbin handles this with per-pod queues alongside the standard shared per-service queue.

## Naming convention

```
<service>.request                       — shared queue, any consumer wins
<service>.request.<host_id>             — per-pod queue, owned by exactly one replica
```

Example from `bin-pipecat-manager`:
- `bin-manager.pipecat-manager.request` — call creation, lookup, etc.
- `bin-manager.pipecat-manager.request.<POD_IP>` — message-send, terminate, ping

## Declaration

Per-pod queues MUST be declared as **volatile** (auto-delete when the last consumer disconnects). The volatility is what guarantees the queue disappears when its owning replica dies, so a publisher can detect death by RPC timeout.

```go
sockHandler.QueueCreate(queue, "volatile")
```

Shared queues use `"normal"` (durable) declaration.

## Identity source

`HostID` is set at process startup. `bin-pipecat-manager` reads `POD_IP`, which its compose file sets to the Compose service name of each replica:

```yaml
environment:
  - POD_IP=pipecat-manager-1
```

`bin-tts-manager` uses the container `HOSTNAME`, and `bin-transcribe-manager` a random UUID per process start.

Then in `cmd/<service>/main.go`:

```go
listenIP := os.Getenv("POD_IP")
if listenIP == "" {
    return fmt.Errorf("could not get the listen ip address")
}
listenQueue := fmt.Sprintf("%s.%s", commonoutline.QueueName<Service>Request, listenIP)
```

Persist this `HostID` on the resource (e.g., `pipecatcall.HostID`) so the consumer service can route follow-up RPCs to the right replica.

## Limitations

- **Identity reuse after a restart.** A restarted pipecat replica keeps its `POD_IP` value, so a stored `HostID` resolves to the new process, which does not hold the session. Pair this pattern with [per-pod-liveness-preflight.md](per-pod-liveness-preflight.md) to detect a replica that is down quickly, but be aware that a restarted replica passes the echo check. An identity that is new at every start (such as a random UUID) avoids this.
- **No load balancing.** A per-pod queue routes to one replica by definition; if that replica is busy or backlogged, the request waits. Use the shared queue for stateless calls and reserve per-pod for genuine session affinity.
- **No persistence.** Volatile queues lose messages if the replica dies before consuming them. Acceptable for the use case (the session is also gone), but don't use this pattern for important non-session work.

## When to use

Use per-pod queues when **all** of these are true:
1. Some operation must reach a specific replica that holds in-memory state.
2. That state cannot be reconstructed cheaply on another replica.
3. You have a way to handle replica death (typically the liveness preflight pattern + caller error surfacing).

If the state is reconstructable from DB or shared cache, use the shared queue and let any replica handle the request.

## Reference implementations

- `bin-pipecat-manager/cmd/pipecat-manager/main.go:124-127` (POD_IP read into `listenIP`) and `:183` (per-pod queue construction `<QueueNamePipecatRequest>.<host_id>`)
- `bin-pipecat-manager/pkg/listenhandler/main.go` (volatile per-pod queue declaration)
- `bin-common-handler/pkg/requesthandler/pipecat_message.go` (per-pod RPC routing)
