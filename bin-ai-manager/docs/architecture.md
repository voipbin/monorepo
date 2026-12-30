# bin-ai-manager Architecture

## Component Overview

`bin-ai-manager` manages AI-powered voice and text conversations. It orchestrates AI call sessions, stores the messages, and coordinates real-time audio processing with `bin-pipecat-manager`.

```
cmd/ai-manager/main.go
    ├── pkg/dbhandler          (MySQL + Redis cache)
    ├── pkg/cachehandler       (Redis operations)
    ├── pkg/listenhandler      (RabbitMQ RPC request router)
    ├── pkg/subscribehandler   (event consumer)
    ├── pkg/aihandler          (AI config CRUD)
    ├── pkg/aicallhandler      (conversation session lifecycle)
    ├── pkg/messagehandler     (message storage, events of the pipecat session)
    ├── pkg/summaryhandler     (async LLM summaries)
    ├── pkg/toolhandler        (LLM function-call definitions)
    ├── pkg/engine_openai_handler    (OpenAI compatible API: summaries, analysis, Builder)
    └── pkg/engine_dialogflow_handler (Dialogflow CX/ES integration)
```

**Supporting binaries:**
- `cmd/ai-control/` — CLI tool for direct DB/cache operations (connects to RabbitMQ at start); `migrate` command for the schema migrations
- `migrations/` — embedded golang-migrate SQL files (service-owned schema of the thirteen `ai_*` tables, including `ai_configs` and `ai_config_histories`, which the code no longer reads or writes); `cmd/ai-manager` applies them right after the database connection, before the cache and RabbitMQ

## Layer Responsibilities

| Layer | Package(s) | Responsibility |
|-------|-----------|----------------|
| Transport | `pkg/listenhandler` | Receives RPC requests from `bin-manager.ai-manager.request`, routes by URI regex |
| Transport | `pkg/subscribehandler` | Consumes call/pipecat events via pattern bindings on the global topic exchange `bin-manager.event` (VOIP-1406) — the sole intake mechanism since VOIP-1407 removed the old per-service fanout subscriptions |
| Transport | `notifyhandler` (via bin-common-handler) | Publishes events to the global topic exchange `bin-manager.event`; as of VOIP-1407 this is the sole publish path (the fanout exchange `bin-manager.ai-manager.event` is no longer published to) |
| Domain | `pkg/aihandler` | AI configuration CRUD (engine model, TTS/STT settings, tool list) |
| Domain | `pkg/aicallhandler` | AIcall session lifecycle: initiating → progressing → terminating → terminated |
| Domain | `pkg/messagehandler` | Message storage, processing of the transcripts and answers of the pipecat session |
| Domain | `pkg/summaryhandler` | Async summary generation via LLM |
| Domain | `pkg/toolhandler` | LLM tool definitions; dispatches tool calls to downstream managers |
| Engine | `pkg/engine_openai_handler` | OpenAI compatible Chat Completions API (the summary and analysis base URLs, Gemini by default) |
| Engine | `pkg/engine_dialogflow_handler` | Google Dialogflow CX/ES. Constructed at start, but no code calls it |
| Config | `internal/aiconfig`, `internal/configkeys` | The platform LLM keys (`OPENAI_API_KEY`, `GOOGLE_API_KEY`) and the MCP OAuth app of each vendor (`<VENDOR>_MCP_OAUTH_CLIENT_ID` and `_CLIENT_SECRET`) are read from environment variables through `pkg/envsecret` of bin-common-handler; a variable that is not set, is empty or is an unresolved placeholder is not configured. `aiconfig.KeyForBaseURL` and `GeminiKey` return a function that reads the variable when it is called (nothing is cached); the engines, the Gemini handlers and the Builder availability check call it per request. `aiconfig.MCPOAuthClient` resolves the pair of a vendor for `pkg/mcpoauthhandler` (through the `CredentialsFunc` wired in `cmd/ai-manager`) at the time of use; `aiconfig.LogStates` logs the state of each variable at start. Nothing is stored in the database and no admin API writes these values |
| Data | `pkg/dbhandler` | MySQL CRUD via Squirrel SQL builder |
| Data | `pkg/cachehandler` | Redis cache for AI/AIcall lookups |

## Request Routing

ListenHandler (`pkg/listenhandler/`) routes by regex URI pattern over the shared queue `bin-manager.ai-manager.request`.

| Pattern | Purpose |
|---------|---------|
| `GET /v1/ai_models` | List the curated engine model catalog (customer-facing `ModelInfo` view, not paginated; Route and upstream slug are never exposed) |
| `GET /v1/ais?` | List AI configurations (paginated) |
| `GET/PUT/DELETE /v1/ais/<uuid>` | Get / update / delete AI config |
| `POST /v1/ais` | Create AI configuration |
| `POST /v1/ais/<uuid>/activate_insight` | Make this Insight AI the customer's active one |
| `POST /v1/ais/<uuid>/direct-hash-regenerate` | Regenerate AI secret hash |
| `GET /v1/aicalls?` | List AI call sessions (paginated) |
| `GET/DELETE /v1/aicalls/<uuid>` | Get / delete AI call session |
| `GET /v1/aicalls/<uuid>?skip_cache=true` | Get AI call session, bypassing the Redis snapshot cache (database-authoritative read) |
| `POST /v1/aicalls` | Start AI call session |
| `POST /v1/aicalls/<uuid>/terminate` | Terminate AI call |
| `POST /v1/aicalls/<uuid>/listen` | Start Insight AI realtime call listening (`ProcessListen`); steps 1-6 run synchronously, steps 7-8 detached. Public path is `POST /service_agents/aicalls/{id}/listen` |
| `POST /v1/aicalls/<uuid>/tool_execute` | Execute LLM tool (called by pipecat-manager) |
| `GET /v1/aicalls/<uuid>/tools/mcp` | List the AIcall's MCP-derived tools only (never built-ins) for pipecat to advertise to the LLM (`ResolveMcpTools`). Empty for team AIcalls, or when `mcp_tool_exposure_enabled` is false. Also refreshes `mcp_tool_map` in the AIcall metadata (called by pipecat-manager at session start) |
| `GET /v1/aicalls/<uuid>/participants(\?|$)` | List participants of an AI call (paginated) |
| `GET /v1/ais/<uuid>/participants(\?|$)` | List AI calls an AI agent participated in (paginated) |
| `GET /v1/messages?` | List messages |
| `POST /v1/messages` | Create a message and send it to the AI call session |
| `GET/DELETE /v1/messages/<uuid>` | Get / soft delete message. A deleted message is not found by either; no event is published for the delete |
| `POST /v1/messages/draft-decision` | Approve or reject an SMS, email or call draft card of an Insight AIcall without an LLM turn (`DraftDecision`). Public path is `POST /service_agents/aimessages/draft-decision` |
| `POST /v1/services/type/aicall` | Create AI call service (used by flow-manager) |
| `POST /v1/services/type/summary` | Create summary service |
| `POST /v1/services/type/task` | Create task service |
| `POST /v1/services/type/analysis` | Run an analysis with the analysis engine |
| `GET /v1/summaries?` | List summaries |
| `POST /v1/summaries` | Create summary |
| `GET/DELETE /v1/summaries/<uuid>` | Get / delete summary |
| `POST /v1/summaries/<uuid>/regenerate` | Generate the summary again |
| `GET /v1/tools` | List available LLM tools |
| `GET /v1/teams?` | List AI teams |
| `POST /v1/teams` | Create AI team |
| `GET/PUT/DELETE /v1/teams/<uuid>` | Get / update / delete AI team |
| `POST /v1/teams/<uuid>/direct-hash-regenerate` | Regenerate team secret hash |
| `GET /v1/ais/<uuid>/prompt_histories` | List prompt history for an AI |
| `GET /v1/ais/<uuid>/prompt_histories/<uuid>` | Get single AI prompt history entry |
| `GET /v1/aiaudits?` | List AI audit records (paginated) |
| `POST /v1/aiaudits` | Create AI audit records for an AIcall |
| `GET /v1/aiaudits/<uuid>` | Get a single AI audit record |
| `DELETE /v1/aiaudits/<uuid>` | Soft-delete an AI audit record |
| `GET /v1/aipromptproposals?` | List AI prompt improvement proposals (paginated) |
| `POST /v1/aipromptproposals` | Create an AI prompt improvement proposal from a set of audits |
| `GET /v1/aipromptproposals/<uuid>` | Get a single AI prompt improvement proposal |
| `POST /v1/aipromptproposals/<uuid>/accept` | Accept a proposal and apply it to the AI's `init_prompt` |
| `POST /v1/aipromptproposals/<uuid>/reject` | Reject a proposal without applying it |
| `POST /v1/aipromptproposals/expire` | Sweep endpoint: expire completed proposals whose basis prompt has drifted (invoked by schedule-manager cron, replaces the old in-process ticker) |
| `DELETE /v1/aipromptproposals/<uuid>` | Soft-delete an AI prompt improvement proposal |
| `GET /v1/provider_helper/status` | Whether the provider helper can be used (the analysis engine key is set). Routed before the request log entry exists (the body of the interpret route is a diagnosis report) |
| `POST /v1/provider_helper/interpret` | Interpret an allowlisted provider diagnosis report (VOIP-1746): one model call, answer checked per field (`pkg/providerhelperhandler`). Never logs the body; errors carry reason codes only |

## Event Subscriptions

SubscribeHandler (`pkg/subscribehandler/`) consumes from the queue `bin-manager.ai-manager.subscribe`. Since VOIP-1406 the queue is bound to the **global topic exchange `bin-manager.event`** with one pattern per dispatched (publisher, event-type) pair — 14 patterns total, pinned byte-for-byte by the binding golden test (`pkg/subscribehandler/binding_golden_test.go`). Since VOIP-1407 this topic-pattern binding is the **sole intake mechanism**:

| Pattern | Purpose |
|---------|---------|
| `call-manager.confbridge.*.joined` / `call-manager.confbridge.*.leaved` | Confbridge join/leave — drives AIcall state transitions |
| `call-manager.call.*.hangup` | Call hangup — terminates the AIcall |
| `call-manager.dtmf.*.received` | DTMF input during an AIcall. A key that belongs to a verification (`verification` field) is not passed to the AI; only the outcome is |
| `pipecat-manager.message.*.user_transcription` / `.bot_llm` / `.bot_llm_intermediate` | Realtime conversation messages |
| `pipecat-manager.pipecatcall.*.initialized` / `.terminated` | Pipecat session lifecycle. `.terminated` also ends a voice aicall (`aicallhandler.EventPMPipecatcallTerminated`, VOIP-1758): a voice aicall whose current pipecatcall ended on its own is terminated like a normal end and the flow moves on; the termination claim of `ProcessTerminate` makes the event that follows a normal end or a hangup a no-op. `.terminated` is also the backstop (`messagehandler.EventPMPipecatcallTerminated`): a conversation turn without a delivered reply gets a fixed reply; a contact_case turn that ended with the user message unanswered gets a `timeout` pipeline_error notice (VOIP-1633) |
| `pipecat-manager.team.*.member_switched` | AI team member switch |
| `pipecat-manager.pipeline.*.error` | Pipeline error reported by the pipecat runner (VOIP-1542). Recorded as a `role=notification` message with `content.type=pipeline_error` on the owning aicall (`messagehandler.EventPMPipelineError`); excluded from the conversing AI's prompt context. Events from a foreign pipecatcall (Insight listen turns) are deduplicated per aicall and category within 10 minutes |
| `conference-manager.conference.*.deleted` | Conference terminated — finalizes a conference-type AI summary |
| `transcribe-manager.transcript.*.created` | Insight AI realtime listen intake. Deliberately the cheapest handler in this service: it fires for **every** final STT result on the platform (flow-driven, summary-driven, customer-started), not only for calls being listened to, so it does one Redis `SMEMBERS` and nothing else — no DB query, no RPC, no LLM. An empty resolver set means "not a session we started" and is the overwhelmingly common outcome |
| `conversation-manager.conversation.*.message_created` | Insight AI conversation listen intake (VOIP-1470) — `aicallHandler.EventCVMessageCreated`. Fires for **every** conversation message platform-wide (all channels, both directions); the per-event floor is one unmarshal + one Redis `SMEMBERS` on `ai:listen:conversation:<conversation_id>`, and >99% end there as `dropped_unknown` |

The `conference-manager.conference.*.deleted` pattern was added by VOIP-1422: `summary.ReferenceTypeConference` is a real, publicly-reachable feature (`AISummaryCreate` → `startReferenceTypeConference`) with no other way to auto-finalize when the conference ends, so leaving this unbound meant conference-type summaries stayed stuck at `StatusProgressing` indefinitely. This is deliberately `conference_deleted`, not `conference_updated`: `conference_updated` is never published with `Status == StatusTerminated` in `bin-conference-manager`. `summaryHandler.EventCMConferenceUpdated` (name unchanged from before this pattern's correction, despite now being reached via `conference_deleted`) deliberately does **not** gate on the conference payload's `Status` field at all — `bin-conference-manager` has two `conference_deleted` publish sites (`Destroy()`, the auto-cleanup path when the last participant leaves, and `Delete()`, the customer-facing `DELETE /conferences/{id}` API) and they disagree on `Status` at publish time (`Terminated` vs `Terminating`, since `Delete()`'s own `ConferenceDelete()` DB call never touches the status column). The event type itself is treated as the terminal signal, matching the pattern already used by `EventCMCallHangup` just above it in the same file.

Those same two publish sites also mean `conference_deleted` can be delivered **twice** for one conference: `Delete()` kicks every conferencecall asynchronously and publishes immediately (without waiting for the kicks to land), and once each kicked participant actually leaves, `RemoveConferencecallID` sees the conference still `StatusTerminating` with zero conferencecalls left and calls `Destroy()`, which publishes again. Neither `ContentProcess` nor its downstream (the OpenAI call, the `summary_updated` webhook, on-end-flow execution) is idempotent on its own, so this needs two layers of defense: `EventCMConferenceUpdated` checks `sm.Status == summary.StatusDone` (the *summary's* processing state, not the conference's) before calling `ContentProcess`, but that check is a read-then-branch on its own unserialized goroutine — since dispatch has no serialization and `ContentProcess`'s OpenAI round-trip can run for seconds, both deliveries can pass this check before either write lands. The actual correctness guarantee is downstream, at the DB layer: `UpdateStatusDone` (`pkg/summaryhandler/db.go`) calls `dbhandler.SummaryUpdateStatusDoneIfNotDone`, a conditional `UPDATE ... WHERE id = ? AND status != 'done'` checked via `RowsAffected` — whichever delivery's write reaches the DB first wins the row unconditionally, and the loser gets `ErrSummaryAlreadyDone` and skips `startOnEndFlow` and the webhook (`content.go`'s `contentProcessReferenceTypeCall`/`contentProcessReferenceTypeConference` both check for this sentinel). The in-process `sm.Status` check exists purely to skip the expensive conference/transcript/OpenAI round-trip in the common case where the second delivery arrives well after the first already finished; the DB check would catch a duplicate either way.

The old per-service fanout subscriptions (`QueueSubscribe` to `bin-manager.call-manager.event`, `bin-manager.transcribe-manager.event`, `bin-manager.tts-manager.event`, `bin-manager.pipecat-manager.event`) and the fanout-unbind step that used to follow a successful topic bind have been **removed from `Run()` entirely (VOIP-1407)**. The transcribe and tts legs were dead binds (zero dispatch cases) even before removal. A topic-pattern bind failure now returns a fatal error from `Run()` immediately; there is no fanout fallback left to degrade to.

## Events Published

Exchange: the global topic exchange `bin-manager.event`, routing key `ai-manager.<resource>.<subscription-id>.<action>`.

`cmd/ai-manager` and both NotifyHandler instances inside `cmd/ai-control` construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`. **As of VOIP-1407, this is the sole publish path** — the previous per-service fanout exchange `bin-manager.ai-manager.event` is no longer published to, and (per the operational runbook in `docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. This service's publish-side behavior change comes entirely from `bin-common-handler/pkg/notifyhandler`'s shared library update (its own consumer-side subscribehandler code also changed separately for VOIP-1407, see the Event Subscriptions section above). All three construction sites must stay in lockstep on this option — enabling it in only some would leave consumers with gaps depending on which process published. A topic publish failure is logged (`Could not publish the call event`); the caller gets no error, because `PublishEvent` returns nothing. See [docs/domain.md](domain.md) for the per-event routing keys and the monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` for the schema.

| Event type | Trigger |
|-----------|---------|
| `ai.EventTypeCreated` | AI configuration created |
| `ai.EventTypeUpdated` | AI configuration updated |
| `ai.EventTypeDeleted` | AI configuration deleted |
| `aicall.EventTypeStatusInitializing` | AIcall session created |
| `aicall.EventTypeStatusProgressing` | AIcall started processing |
| `aicall.EventTypeStatusPausing` | AIcall paused |
| `aicall.EventTypeStatusResuming` | AIcall resumed |
| `aicall.EventTypeStatusTerminating` | AIcall termination started |
| `aicall.EventTypeStatusTerminated` | AIcall terminated |
| `message.EventTypeMessageCreated` | New message added to conversation |
| `message.EventTypeMessageIntermediate` | Streaming/intermediate message fragment |
| `summary.EventTypeCreated` | Summary created |
| `summary.EventTypeUpdated` | Summary updated |
| `summary.EventTypeDeleted` | Summary deleted |
| `team.EventTypeCreated` | AI team created |
| `team.EventTypeUpdated` | AI team updated |
| `team.EventTypeDeleted` | AI team deleted |

## AI Manager ↔ Pipecat Manager Relationship

`bin-ai-manager` owns orchestration and persistence; `bin-pipecat-manager` owns real-time audio processing.

```
Flow Manager
    │ POST /v1/aicalls (RabbitMQ RPC)
    ▼
AI Manager (Go) ──RabbitMQ──► Pipecat Manager (Python)
    │                               │
    │ tool_execute RPC ◄─HTTP──────┘
    │
    ▼
call-manager / message-manager / email-manager (tool dispatch)
```

Follow-up RPCs to pipecat-manager (tool results, stop) target the **per-pod queue** (`bin-manager.pipecat-manager.request.<POD_IP>`) using `pipecatcall.HostID`. See [docs/patterns/per-pod-queues.md](../../docs/patterns/per-pod-queues.md).
