# bin-transfer-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| Transfer stuck in block state | `attendedUnblock` / `blindUnblock` not called | Check call-manager event delivery; there is no cancel request, see "Force rollback" below |
| Parties stuck on hold after failed transfer | `attendedUnblock` not executed on rollback | Release the held parties (see "Force rollback" below); verify `groupcall_hangup` event was received |
| Confbridge survives transferer hangup (blind) | Expected until the transferee answers or the groupcall ends | Verify that `groupcall_progressing` (clears `FlagNoAutoLeave`) or `groupcall_hangup` without an answer (terminates the confbridge) was handled |
| Transfer not found by groupcall ID | Redis cache miss | Check Redis connectivity; cache is populated at execute phase |
| `groupcall_progressing` not bridging parties | Event not received or wrong groupcall ID | Check that queue `bin-manager.transfer-manager.subscribe` is bound to exchange `bin-manager.event` and consumed |
| RPC timeout on transfer start | `bin-call-manager` unavailable | Check call-manager health and RabbitMQ queue depth |

## Debugging Guide

**Check active transfers:**
```bash
docker exec bin-transfer-manager-transfer-manager-1 /app/bin/transfer-control transfer get-by-call --call-id <uuid>
docker exec bin-transfer-manager-transfer-manager-1 /app/bin/transfer-control transfer get-by-groupcall --groupcall-id <uuid>
```

**Check subscribe queue depth:**
```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages | grep transfer-manager
```

**Check service logs for state transitions:**
```bash
docker compose -p bin-transfer-manager logs --tail=200 transfer-manager | grep -E "ERROR|attended|blind|unblock"
```

**Verify Redis cache entries:**
```bash
docker exec <redis-container> redis-cli -n 1 --scan --pattern "transfer:*"
```

**Force rollback a stuck transfer:**
```bash
# Every /v1/ path below is a RabbitMQ RPC request to call-manager, not an HTTP request: publish
# {"uri":"/v1/...","method":"<the verb written before the path: GET, POST or DELETE>","data":{...}}
# to the queue bin-manager.call-manager.request and set reply_to to receive the response.
#
# There is no cancel command. Read type, groupcall_id, transferee_call_id and confbridge_id
# with the command below, then status and answer_call_id with GET /v1/groupcalls/<groupcall-id>
# on call-manager. An answer does not change status (it stays progressing): check answer_call_id.
# HANGUP is POST /v1/groupcalls/<groupcall-id>/hangup. RELEASE is, for every call in
# channel_call_ids of GET /v1/confbridges/<confbridge-id> except the transferer call,
# DELETE /v1/calls/<call-id>/moh and DELETE /v1/calls/<call-id>/mute with {"direction":"in"}.
#
# Ringing (status is not hangup, answer_call_id is all zero): HANGUP cancels the calls to the
#   target. Its groupcall_hangup event then releases the held parties (attended) or ends the
#   confbridge for everyone left in it (blind).
# Answered (status is not hangup, answer_call_id is set): HANGUP also hangs up the answered call
#   of the target, and a confbridge of type connect ends when that leaves one party in it
#   (blind: only when no_auto_leave is already removed). To keep the conversation, do not send it.
#   Attended: RELEASE. HANGUP releases the held parties only while transferee_call_id is all zero.
#   Blind: DELETE /v1/confbridges/<confbridge-id>/flags with {"flag":"no_auto_leave"}, then
#   POST /v1/confbridges/<confbridge-id>/answer. HANGUP also ends the confbridge while
#   transferee_call_id is all zero.
# Ended (status is hangup): HANGUP sends no new event and releases nothing.
#   Attended: RELEASE. Blind, answer_call_id is all zero and the confbridge is still up:
#   POST /v1/confbridges/<confbridge-id>/terminate (everyone left leaves it: a call with a next
#   flow action continues there, any other call is hung up). A call can stay up when its next
#   action can not be read from flow-manager: check it with GET /v1/calls/<call-id> and end it
#   with POST /v1/calls/<call-id>/hangup.
#   Blind, answer_call_id is set: the parties left may still be talking. Remove no_auto_leave
#   as above, and terminate only a confbridge of type connect with one party left in
#   channel_call_ids. One of type conference stays up by design.
docker exec bin-transfer-manager-transfer-manager-1 /app/bin/transfer-control transfer get-by-call --call-id <transferer-call-uuid>
```

## Deployment

bin-transfer-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-transfer-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-transfer-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag / Env Var | Description | Default |
|----------------|-------------|---------|
| `database_dsn` / `DATABASE_DSN` | MySQL connection string | required |
| `rabbitmq_address` / `RABBITMQ_ADDRESS` | RabbitMQ server URL | required |
| `redis_address` / `REDIS_ADDRESS` | Redis server address | required |
| `redis_password` / `REDIS_PASSWORD` | Redis authentication | optional |
| `redis_database` / `REDIS_DATABASE` | Redis DB index | optional |
| `prometheus_endpoint` / `PROMETHEUS_ENDPOINT` | Metrics HTTP path | none, metrics are off when empty (Komodo sets `/metrics`) |
| `prometheus_listen_address` / `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | none, metrics are off when empty (Komodo sets `:2112`) |

## Prometheus Metrics

Metrics exposed at `PROMETHEUS_LISTEN_ADDRESS` (`:2112/metrics` in the compose file):

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `transfer_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing duration |
| `conference_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Event subscription processing duration |
