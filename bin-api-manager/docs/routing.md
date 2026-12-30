# bin-api-manager Routing Table

All routes are served under the base URL `https://api.voipbin.net/v1.0`. Routes are generated from `bin-openapi-manager/openapi/openapi.yaml` via `oapi-codegen`. The generated router file is `gens/openapi_server/gen.go`. The tables below do not list every route; the OpenAPI spec is the full list.

Backend service column shows the `bin-*-manager` that handles each request via RabbitMQ RPC.

---

## Auth

Public endpoints, no authentication required. `/auth/*` has no `/v1.0` prefix: the base URL is `https://api.voipbin.net`.

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| POST | `/auth/login` | bin-agent-manager, bin-customer-manager | Agent login with username and password. Returns `username` and `token` (JWT, 7 days) and sets the `token` cookie |
| POST | `/auth/boot` | bin-direct-manager, bin-customer-manager, bin-webchat-manager | Exchange a direct hash for a direct token (4 hours). Not a login |
| POST | `/auth/signup` | bin-customer-manager | New account registration |
| GET | `/auth/email-verify` | local | Render the email verification page |
| POST | `/auth/email-verify` | bin-customer-manager | Email verification |
| POST | `/auth/email-verify-resend` | bin-customer-manager | Resend the signup verification email |
| POST | `/auth/password-forgot` | bin-agent-manager | Send password reset email |
| GET | `/auth/password-reset` | local | Render reset form |
| POST | `/auth/password-reset` | bin-agent-manager | Submit new password |

Authenticated endpoints on the same prefix. These are registered on the `authProtected` group, **not** the public `auth` group.

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| POST | `/auth/boot/refresh` | bin-direct-manager, bin-customer-manager | Reissue a direct token keeping its resource binding. **Requires the current direct token as `Bearer`.** The assignment is copied from that token and never read from the request body — that is the entire reason a caller cannot name a resource it does not hold. Do not move this to the public group. |
| DELETE | `/auth/unregister` | bin-customer-manager | Cancel the scheduled account deletion and recover the account (also allowed while frozen) |
| POST | `/auth/unregister` | bin-customer-manager, bin-agent-manager | Schedule account deletion (freeze). `immediate=true` deletes at once. Needs either `password` or `confirmation_phrase` (`DELETE`) |
| POST | `/auth/delegate` | bin-customer-manager | Issue a delegate token (8 hours) for one customer. ProjectSuperAdmin only |

---

## Customer

`/customer` (singular) is self-service for the authenticated user. `/customers` (plural) is admin-only.

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/customer` | bin-customer-manager | Get own customer profile |
| PUT | `/customer` | bin-customer-manager | Update own profile (webhook URL, metadata) |
| PUT | `/customer/billing_account_id` | bin-customer-manager | Set billing account |
| PUT | `/customer/metadata` | bin-customer-manager | Update metadata |
| GET | `/customers` | bin-customer-manager | Admin: list all customers |
| POST | `/customers` | bin-customer-manager | Admin: create customer |
| GET | `/customers/:id` | bin-customer-manager | Admin: get customer by ID |
| PUT | `/customers/:id` | bin-customer-manager | Admin: update customer |
| DELETE | `/customers/:id` | bin-customer-manager | Admin: delete customer |
| PUT | `/customers/:id/billing_account_id` | bin-customer-manager | Admin: set billing account |
| PUT | `/customers/:id/metadata` | bin-customer-manager | Admin: update metadata |
| POST | `/customers/:id/freeze` | bin-customer-manager | Admin: freeze account |
| POST | `/customers/:id/recover` | bin-customer-manager | Admin: recover frozen account |

---

## Agents

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/agents` | bin-agent-manager | List agents |
| POST | `/agents` | bin-agent-manager | Create agent |
| GET | `/agents/:id` | bin-agent-manager | Get agent |
| PUT | `/agents/:id` | bin-agent-manager | Update agent |
| DELETE | `/agents/:id` | bin-agent-manager | Delete agent |
| PUT | `/agents/:id/addresses` | bin-agent-manager | Set SIP/contact addresses |
| POST | `/agents/:id/direct-hash-regenerate` | bin-agent-manager | Regenerate direct access hash |
| PUT | `/agents/:id/password` | bin-agent-manager | Change password |
| PUT | `/agents/:id/permission` | bin-agent-manager | Update permissions |
| PUT | `/agents/:id/status` | bin-agent-manager | Set availability status |
| PUT | `/agents/:id/tag_ids` | bin-agent-manager | Update tags |
| GET | `/me` | bin-agent-manager | Get own agent profile |

---

## Extensions

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/extensions` | bin-registrar-manager | List extensions |
| POST | `/extensions` | bin-registrar-manager | Create extension |
| GET | `/extensions/:id` | bin-registrar-manager | Get extension |
| PUT | `/extensions/:id` | bin-registrar-manager | Update extension |
| DELETE | `/extensions/:id` | bin-registrar-manager | Delete extension |
| POST | `/extensions/:id/direct-hash-regenerate` | bin-registrar-manager | Regenerate direct hash |
| POST | `/extensions/:id/provisioning-token` | bin-registrar-manager | Issue a 10-minute SIP softphone provisioning token (QR code) |

---

## Poppy

Public endpoints — no authentication required, no `/v1.0` prefix. They are served on the Poppy host (`POPPY_PUBLIC_BASE_URL` of bin-poppy-manager, the API address when empty). `:poppy_id` is the Poppy id in the lowercase canonical form. The routes answer only for an active Poppy whose domains are verified; everything else gets the same `404`. The document route is the exception: it does not look at the domain check (see below). The five issuer routes below share one per-IP rate limit tier (`poppy_public`), the sign-in routes have their own (`poppy_sign_in`, same values); the six conversation routes have their own (`poppy_conversation`), and so does the document route (`poppy_documents`).

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/.well-known/oauth-authorization-server/poppies/:poppy_id` | bin-poppy-manager (public state) | RFC 8414 issuer metadata |
| GET | `/poppies/:poppy_id/jwks.json` | bin-poppy-manager (public state, keys) | The public signing keys of the issuer, newest first; an empty set when sign-in was never on |
| POST | `/poppies/:poppy_id/token` | bin-poppy-manager (public state, sign-in storage, signing) | `authorization_code`, device code and `refresh_token` grants with `private_key_jwt` client authentication; errors in the RFC 6749 form, `503` `temporarily_unavailable` with `Retry-After` for a failure that says nothing about the grant. A configuration that never had sign-in answers `invalid_grant` for `refresh_token` and `unsupported_grant_type` otherwise |
| POST | `/poppies/:poppy_id/revoke` | bin-poppy-manager (public state, sign-in storage) | RFC 7009 with client authentication; `200` with an empty body. A configuration that never had sign-in answers `200` without reading the body |
| GET | `/.well-known/oauth-protected-resource/poppies/:poppy_id/conversations` | — | Always `404` |
| GET | `/poppies/:poppy_id/domains/:domain/documents/:name` | bin-poppy-manager (public documents) | One document (`poppy.json` or `oauth-protected-resource`) for a proxy of the domain. Any active configuration with that domain; every refusal is the same `404` |
| GET, POST | `/poppies/:poppy_id/authorize` | bin-poppy-manager (public state, sign-in storage), bin-message-manager, bin-email-manager (redacted send) | Server-rendered pages of Direct Sign-In; flow state and limits in Redis |
| POST | `/poppies/:poppy_id/device_authorization` | bin-poppy-manager (sign-in storage) | RFC 8628 device authorization with `private_key_jwt` |
| GET, POST | `/poppies/:poppy_id/device` | bin-poppy-manager (sign-in storage), bin-message-manager, bin-email-manager (redacted send) | Verification pages of Device Sign-In |
| POST | `/poppies/:poppy_id/conversations` | bin-conversation-manager (via the public state) | Starts a conversation; `201`. Needs `Poppy-Session` and `Poppy-Version` headers |
| POST | `/poppies/:poppy_id/conversations/:id/messages` | bin-conversation-manager | Adds a message; `202` |
| GET | `/poppies/:poppy_id/conversations/:id/events` | bin-conversation-manager | Reads events from a `cursor`, optional `wait` (long poll, at most 25 s); `200` JSON, or server-sent events with `Accept: text/event-stream` (resume with `Last-Event-ID`) |
| POST | `/poppies/:poppy_id/conversations/:id/handoff` | bin-conversation-manager | Asks for a person; `202` |
| POST | `/poppies/:poppy_id/conversations/:id/handoff/cancel` | bin-conversation-manager | Withdraws the request; `202` |
| POST | `/poppies/:poppy_id/conversations/:id/close` | bin-conversation-manager | Closes the conversation; `202` |

The conversation routes answer errors as `{"error": "<code>"}` (protocol error codes) and sit behind the `Poppy-Session` check described in `pkg/poppysession`.

Authenticated (customer admin or manager):

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/poppies/:id/domains/:domain/documents` | bin-poppy-manager | Both documents of one domain as JSON |
| GET | `/poppies/:id/domains/:domain/documents/:name` | bin-poppy-manager | One document (`poppy.json` or `oauth-protected-resource`) as a file |

---

## Provisioning

Public endpoint — no authentication required. Redeems a token issued by `POST /extensions/:id/provisioning-token`.

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/provisioning/extension` | bin-registrar-manager | Serves Linphone remote-provisioning XML for a token. No `/v1.0` prefix. |

---

## Teams

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/teams` | bin-ai-manager | List teams |
| POST | `/teams` | bin-ai-manager | Create team |
| GET | `/teams/:id` | bin-ai-manager | Get team |
| PUT | `/teams/:id` | bin-ai-manager | Update team |
| DELETE | `/teams/:id` | bin-ai-manager | Delete team |
| POST | `/teams/:id/direct-hash-regenerate` | bin-ai-manager | Regenerate direct hash |

---

## Calls

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/calls` | bin-call-manager | List calls |
| POST | `/calls` | bin-call-manager | Create outbound call |
| GET | `/calls/:id` | bin-call-manager | Get call |
| DELETE | `/calls/:id` | bin-call-manager | Delete call record |
| POST | `/calls/:id/hangup` | bin-call-manager | Hang up call |
| POST | `/calls/:id/hold` | bin-call-manager | Place call on hold |
| DELETE | `/calls/:id/hold` | bin-call-manager | Remove hold |
| POST | `/calls/:id/mute` | bin-call-manager | Mute call |
| DELETE | `/calls/:id/mute` | bin-call-manager | Unmute call |
| POST | `/calls/:id/moh` | bin-call-manager | Play music on hold |
| DELETE | `/calls/:id/moh` | bin-call-manager | Stop music on hold |
| POST | `/calls/:id/silence` | bin-call-manager | Silence call |
| DELETE | `/calls/:id/silence` | bin-call-manager | Remove silence |
| POST | `/calls/:id/talk` | bin-call-manager | Inject TTS audio |
| POST | `/calls/:id/recording_start` | bin-call-manager | Start recording |
| POST | `/calls/:id/recording_stop` | bin-call-manager | Stop recording |
| GET | `/calls/:id/media_stream` | bin-call-manager | WebSocket media stream URL |

---

## Group Calls

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/groupcalls` | bin-call-manager | List group calls |
| POST | `/groupcalls` | bin-call-manager | Create group call |
| GET | `/groupcalls/:id` | bin-call-manager | Get group call |
| DELETE | `/groupcalls/:id` | bin-call-manager | Delete group call |
| POST | `/groupcalls/:id/hangup` | bin-call-manager | Hang up group call |

---

## Conferences

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/conferences` | bin-conference-manager | List conferences |
| POST | `/conferences` | bin-conference-manager | Create conference |
| GET | `/conferences/:id` | bin-conference-manager | Get conference |
| PUT | `/conferences/:id` | bin-conference-manager | Update conference |
| DELETE | `/conferences/:id` | bin-conference-manager | Delete conference |
| POST | `/conferences/:id/direct-hash-regenerate` | bin-conference-manager | Regenerate direct hash |
| POST | `/conferences/:id/recording_start` | bin-conference-manager | Start recording |
| POST | `/conferences/:id/recording_stop` | bin-conference-manager | Stop recording |
| POST | `/conferences/:id/transcribe_start` | bin-conference-manager | Start transcription |
| POST | `/conferences/:id/transcribe_stop` | bin-conference-manager | Stop transcription |
| GET | `/conferences/:id/media_stream` | bin-conference-manager | WebSocket media stream URL |
| GET | `/conferencecalls` | bin-conference-manager | List conference call participants |
| GET | `/conferencecalls/:id` | bin-conference-manager | Get conference call participant |
| DELETE | `/conferencecalls/:id` | bin-conference-manager | Remove participant |

---

## Queues

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/queues` | bin-queue-manager | List queues |
| POST | `/queues` | bin-queue-manager | Create queue |
| GET | `/queues/:id` | bin-queue-manager | Get queue |
| PUT | `/queues/:id` | bin-queue-manager | Update queue |
| DELETE | `/queues/:id` | bin-queue-manager | Delete queue |
| POST | `/queues/:id/direct-hash-regenerate` | bin-queue-manager | Regenerate direct hash |
| PUT | `/queues/:id/routing_method` | bin-queue-manager | Set routing method |
| PUT | `/queues/:id/tag_ids` | bin-queue-manager | Update tags |
| GET | `/queuecalls` | bin-queue-manager | List queued calls |
| GET | `/queuecalls/:id` | bin-queue-manager | Get queued call |
| POST | `/queuecalls/:id/kick` | bin-queue-manager | Kick call from queue |
| POST | `/queuecalls/reference_id/:id/kick` | bin-queue-manager | Kick by reference ID |

---

## Campaigns

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/campaigns` | bin-campaign-manager | List campaigns |
| POST | `/campaigns` | bin-campaign-manager | Create campaign |
| GET | `/campaigns/:id` | bin-campaign-manager | Get campaign |
| PUT | `/campaigns/:id` | bin-campaign-manager | Update campaign |
| DELETE | `/campaigns/:id` | bin-campaign-manager | Delete campaign |
| PUT | `/campaigns/:id/actions` | bin-campaign-manager | Set campaign actions |
| GET | `/campaigns/:id/campaigncalls` | bin-campaign-manager | List campaign calls |
| PUT | `/campaigns/:id/next_campaign_id` | bin-campaign-manager | Set next campaign |
| PUT | `/campaigns/:id/resource_info` | bin-campaign-manager | Update resource info |
| PUT | `/campaigns/:id/service_level` | bin-campaign-manager | Set service level |
| PUT | `/campaigns/:id/status` | bin-campaign-manager | Start/stop campaign |
| GET | `/campaigncalls` | bin-campaign-manager | List all campaign calls |
| GET | `/campaigncalls/:id` | bin-campaign-manager | Get campaign call |
| DELETE | `/campaigncalls/:id` | bin-campaign-manager | Delete campaign call |

---

## Flows

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/flows` | bin-flow-manager | List flows |
| POST | `/flows` | bin-flow-manager | Create flow |
| GET | `/flows/:id` | bin-flow-manager | Get flow |
| PUT | `/flows/:id` | bin-flow-manager | Update flow |
| DELETE | `/flows/:id` | bin-flow-manager | Delete flow |
| POST | `/flows/:id/direct-hash-regenerate` | bin-flow-manager | Regenerate direct hash |
| GET | `/activeflows` | bin-flow-manager | List active flow executions |
| POST | `/activeflows` | bin-flow-manager | Start flow execution |
| GET | `/activeflows/:id` | bin-flow-manager | Get active flow state |
| DELETE | `/activeflows/:id` | bin-flow-manager | Delete active flow record |
| POST | `/activeflows/:id/stop` | bin-flow-manager | Stop running flow |

---

## Billing

`/billing_account` (singular) = self-service. `/billing_accounts` (plural) = admin-only.

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/billing_account` | bin-billing-manager | Get own billing account |
| PUT | `/billing_account` | bin-billing-manager | Update own billing account |
| POST | `/billing_account/paddle_portal_session` | bin-billing-manager | Create Paddle billing portal session |
| PUT | `/billing_account/payment_info` | bin-billing-manager | Update payment info |
| GET | `/billing_accounts` | bin-billing-manager | Admin: list billing accounts |
| GET | `/billing_accounts/:id` | bin-billing-manager | Admin: get billing account |
| PUT | `/billing_accounts/:id` | bin-billing-manager | Admin: update billing account |
| POST | `/billing_accounts/:id/balance_add_force` | bin-billing-manager | Admin: force add balance |
| POST | `/billing_accounts/:id/balance_subtract_force` | bin-billing-manager | Admin: force subtract balance |
| PUT | `/billing_accounts/:id/payment_info` | bin-billing-manager | Admin: update payment info |
| GET | `/billings` | bin-billing-manager | List billing records |
| GET | `/billings/:billing-id` | bin-billing-manager | Get billing record |

---

## Numbers

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/numbers` | bin-number-manager | List phone numbers |
| POST | `/numbers` | bin-number-manager | Purchase phone number |
| POST | `/numbers/renew` | bin-number-manager | Renew number |
| GET | `/numbers/:id` | bin-number-manager | Get number |
| PUT | `/numbers/:id` | bin-number-manager | Update number |
| DELETE | `/numbers/:id` | bin-number-manager | Release number |
| PUT | `/numbers/:id/flow_ids` | bin-number-manager | Assign flows to number |
| PUT | `/numbers/:id/metadata` | bin-number-manager | Update metadata |
| GET | `/available_numbers` | bin-number-manager | List available numbers to purchase |
| GET | `/number_providers` | bin-number-manager | List number providers (ProjectSuperAdmin) |
| GET | `/number_providers/:provider_name` | bin-number-manager | Get number provider (ProjectSuperAdmin) |
| PUT | `/number_providers/:provider_name` | bin-number-manager | Update enabled, priority, config (ProjectSuperAdmin) |

---

## Messages

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/messages` | bin-message-manager | List messages |
| POST | `/messages` | bin-message-manager | Send message |
| GET | `/messages/:id` | bin-message-manager | Get message |
| DELETE | `/messages/:id` | bin-message-manager | Delete message |

---

## Emails

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/emails` | bin-email-manager | List emails |
| POST | `/emails` | bin-email-manager | Send email |
| GET | `/emails/:id` | bin-email-manager | Get email |
| DELETE | `/emails/:id` | bin-email-manager | Delete email |

---

## Contacts

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/contacts` | bin-contact-manager | List contacts |
| POST | `/contacts` | bin-contact-manager | Create contact |
| GET | `/contacts/lookup` | bin-contact-manager | Lookup contact by phone/email |
| GET | `/contacts/:id` | bin-contact-manager | Get contact |
| PUT | `/contacts/:id` | bin-contact-manager | Update contact |
| DELETE | `/contacts/:id` | bin-contact-manager | Delete contact |
| POST | `/contacts/:id/addresses` | bin-contact-manager | Add an address (phone number or email) to a contact |
| PUT | `/contacts/:id/addresses/:address_id` | bin-contact-manager | Update a contact address |
| DELETE | `/contacts/:id/addresses/:address_id` | bin-contact-manager | Remove a contact address |
| POST | `/contacts/:id/tags` | bin-contact-manager | Add tag to contact |
| DELETE | `/contacts/:id/tags/:tag_id` | bin-contact-manager | Remove tag from contact |

---

## Conversations

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/conversation_accounts` | bin-conversation-manager | List conversation accounts |
| POST | `/conversation_accounts` | bin-conversation-manager | Create conversation account |
| GET | `/conversation_accounts/:id` | bin-conversation-manager | Get conversation account |
| PUT | `/conversation_accounts/:id` | bin-conversation-manager | Update conversation account |
| DELETE | `/conversation_accounts/:id` | bin-conversation-manager | Delete conversation account |
| GET | `/conversations` | bin-conversation-manager | List conversations |
| GET | `/conversations/:id` | bin-conversation-manager | Get conversation |
| PUT | `/conversations/:id` | bin-conversation-manager | Update conversation |
| GET | `/conversations/:id/messages` | bin-conversation-manager | List conversation messages |
| POST | `/conversations/:id/messages` | bin-conversation-manager | Send message in conversation |
| POST | `/conversations/:id/unassign` | bin-conversation-manager | Unassign conversation |

---

## AI

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/ai_models` | bin-ai-manager | List the engine model catalog (not paginated). Logged-in users and accesskeys only; direct tokens are rejected |
| GET | `/ais` | bin-ai-manager | List AI agents |
| POST | `/ais` | bin-ai-manager | Create AI agent |
| GET | `/ais/:id` | bin-ai-manager | Get AI agent |
| PUT | `/ais/:id` | bin-ai-manager | Update AI agent |
| DELETE | `/ais/:id` | bin-ai-manager | Delete AI agent |
| POST | `/ais/:id/activate_insight` | bin-ai-manager | Make this Insight AI the customer's active one |
| POST | `/ais/:id/direct-hash-regenerate` | bin-ai-manager | Regenerate direct hash |
| POST | `/ai_builder/chat` | bin-ai-manager | One turn of the assistant builder conversation. Agent with customer admin or manager only. Not released, and no on/off setting: it answers wherever the platform key is configured. The server keeps no conversation |
| GET | `/ai_builder/status` | bin-ai-manager | Whether the assistant builder is available. 200 with `available=false` for a caller who may not use it. Cached in the process for 30 seconds (5 on failure) |
| POST | `/flow_builder/chat` | bin-ai-manager | One turn of the flow builder conversation. Agent with customer admin or manager only. The request carries the whole conversation, the current draft and the action types the editor supports; the reply carries the next message and a server-confirmed draft. Body cap 512 KiB. Availability is `GET /ai_builder/status` (the same platform key). Not released, and no on/off setting. The server keeps no conversation |
| GET | `/aicalls` | bin-ai-manager | List AI call sessions |
| POST | `/aicalls` | bin-ai-manager | Create AI call session |
| GET | `/aicalls/:id` | bin-ai-manager | Get AI call session |
| DELETE | `/aicalls/:id` | bin-ai-manager | Delete AI call session |
| GET | `/aicalls/:id/participants` | bin-ai-manager | List AI call participants |
| POST | `/aicalls/:id/terminate` | bin-ai-manager | Terminate AI call session |
| POST | `/aiaudits` | bin-ai-manager | Trigger AI audit |
| GET | `/aiaudits` | bin-ai-manager | List AI audits |
| GET | `/aiaudits/:id` | bin-ai-manager | Get AI audit |
| DELETE | `/aiaudits/:id` | bin-ai-manager | Delete AI audit |
| GET | `/aisummaries` | bin-ai-manager | List AI summaries |
| POST | `/aisummaries` | bin-ai-manager | Create AI summary |
| GET | `/aisummaries/:id` | bin-ai-manager | Get AI summary |
| DELETE | `/aisummaries/:id` | bin-ai-manager | Delete AI summary |
| GET | `/aimessages` | bin-ai-manager | List AI messages |
| POST | `/aimessages` | bin-ai-manager | Create AI message |
| GET | `/aimessages/:id` | bin-ai-manager | Get AI message |
| DELETE | `/aimessages/:id` | bin-ai-manager | Delete AI message |
| GET | `/aggregated-events` | bin-timeline-manager | List the timeline events of one activeflow (`activeflow_id` or `call_id`) |

---

## RAG (Retrieval-Augmented Generation)

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/rags` | bin-rag-manager | List RAG knowledge bases |
| POST | `/rags` | bin-rag-manager | Create RAG knowledge base |
| GET | `/rags/:id` | bin-rag-manager | Get RAG knowledge base |
| PUT | `/rags/:id` | bin-rag-manager | Update RAG knowledge base |
| DELETE | `/rags/:id` | bin-rag-manager | Delete RAG knowledge base |
| POST | `/rags/:id/sources` | bin-rag-manager | Add source document |
| DELETE | `/rags/:id/sources/:source_id` | bin-rag-manager | Remove source document |

---

## TTS / Speakings

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/speakings` | bin-tts-manager | List speaking sessions |
| POST | `/speakings` | bin-tts-manager | Create speaking session |
| GET | `/speakings/:id` | bin-tts-manager | Get speaking session |
| DELETE | `/speakings/:id` | bin-tts-manager | Delete speaking session |
| POST | `/speakings/:id/say` | bin-tts-manager | Speak text |
| POST | `/speakings/:id/flush` | bin-tts-manager | Flush TTS queue |
| POST | `/speakings/:id/stop` | bin-tts-manager | Stop speaking |

---

## Transcribe

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/transcribes` | bin-transcribe-manager | List transcription sessions |
| POST | `/transcribes` | bin-transcribe-manager | Create transcription session |
| GET | `/transcribes/:id` | bin-transcribe-manager | Get transcription session |
| DELETE | `/transcribes/:id` | bin-transcribe-manager | Delete transcription session |
| POST | `/transcribes/:id/stop` | bin-transcribe-manager | Stop transcription |
| GET | `/transcripts` | bin-transcribe-manager | List transcript records |

---

## Storage

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/storage_account` | bin-storage-manager | Get own storage account |
| GET | `/storage_accounts` | bin-storage-manager | Admin: list storage accounts |
| POST | `/storage_accounts` | bin-storage-manager | Admin: create storage account |
| GET | `/storage_accounts/:id` | bin-storage-manager | Admin: get storage account |
| DELETE | `/storage_accounts/:id` | bin-storage-manager | Admin: delete storage account |
| GET | `/storage_files` | bin-storage-manager | List files |
| POST | `/storage_files` | bin-storage-manager | Upload file metadata |
| GET | `/storage_files/:id` | bin-storage-manager | Get file metadata |
| GET | `/storage_files/:id/file` | bin-storage-manager | Download file content (GCS) |
| DELETE | `/storage_files/:id` | bin-storage-manager | Delete file |

---

## Tags

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/tags` | bin-tag-manager | List tags |
| POST | `/tags` | bin-tag-manager | Create tag |
| GET | `/tags/:id` | bin-tag-manager | Get tag |
| PUT | `/tags/:id` | bin-tag-manager | Update tag |
| DELETE | `/tags/:id` | bin-tag-manager | Delete tag |

---

## Timeline

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/timelines/:resource_type/:resource_id/events` | bin-timeline-manager | List timeline events for a resource |
| GET | `/timelines/calls/:call_id/pcap` | bin-timeline-manager | Download SIP PCAP capture |
| GET | `/timelines/calls/:call_id/sip-analysis` | bin-timeline-manager | Get SIP flow analysis |

---

## Recordings

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/recordings` | bin-call-manager | List recordings |
| GET | `/recordings/:id` | bin-call-manager | Get recording metadata |
| DELETE | `/recordings/:id` | bin-call-manager | Delete recording |
| GET | `/recordingfiles/:id` | bin-storage-manager | Download recording file content |

---

## Outdial

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/outdials` | bin-outdial-manager | List outdial lists |
| POST | `/outdials` | bin-outdial-manager | Create outdial list |
| GET | `/outdials/:id` | bin-outdial-manager | Get outdial list |
| PUT | `/outdials/:id` | bin-outdial-manager | Update outdial list |
| DELETE | `/outdials/:id` | bin-outdial-manager | Delete outdial list |
| PUT | `/outdials/:id/campaign_id` | bin-outdial-manager | Assign campaign |
| PUT | `/outdials/:id/data` | bin-outdial-manager | Update dial data |
| GET | `/outdials/:id/targets` | bin-outdial-manager | List dial targets |
| POST | `/outdials/:id/targets` | bin-outdial-manager | Add dial target |
| GET | `/outdials/:id/targets/:target_id` | bin-outdial-manager | Get dial target |
| DELETE | `/outdials/:id/targets/:target_id` | bin-outdial-manager | Delete dial target |
| GET | `/outplans` | bin-campaign-manager | List outbound plans |
| POST | `/outplans` | bin-campaign-manager | Create outbound plan |
| GET | `/outplans/:id` | bin-campaign-manager | Get outbound plan |
| PUT | `/outplans/:id` | bin-campaign-manager | Update outbound plan |
| DELETE | `/outplans/:id` | bin-campaign-manager | Delete outbound plan |
| PUT | `/outplans/:id/dial_info` | bin-campaign-manager | Update dial info |

---

## Outbound Config

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/outbound_config` | bin-call-manager | Get own outbound config |
| PUT | `/outbound_config` | bin-call-manager | Update own outbound config |
| GET | `/outbound_configs` | bin-call-manager | List outbound configs |
| POST | `/outbound_configs` | bin-call-manager | Create outbound config |
| GET | `/outbound_configs/:id` | bin-call-manager | Get outbound config |
| PUT | `/outbound_configs/:id` | bin-call-manager | Update outbound config |
| DELETE | `/outbound_configs/:id` | bin-call-manager | Delete outbound config |

---

## Providers (SIP Trunks)

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/providers` | bin-route-manager | List SIP providers |
| POST | `/providers` | bin-route-manager | Create SIP provider |
| POST | `/providers/setup` | bin-route-manager | Setup provider (provisioning) |
| GET | `/providers/:id` | bin-route-manager | Get provider |
| PUT | `/providers/:id` | bin-route-manager | Update provider |
| DELETE | `/providers/:id` | bin-route-manager | Delete provider |
| POST | `/providers/:id/diagnoses` | bin-route-manager | Start a provider diagnosis (202, async). ProjectSuperAdmin only, direct access refused. Body is optional; empty `scenarios` runs static, signal, inbound; `history` (counts of the calls of the last 24 hours) is only run when asked. The carrier can charge `invite_probe` and `real_call`; VoIPBin does not bill `real_call`. 409 `diagnosis_running`, 429 `rate_limit_invite_probe` / `rate_limit_real_call` |
| GET | `/providers/:id/diagnoses/latest` | bin-route-manager | Latest diagnosis report of the provider |
| GET | `/providers/:id/diagnoses/:diagnosis_id` | bin-route-manager | One diagnosis report (404 if it belongs to another provider) |
| GET | `/providers/:id/diagnoses/:diagnosis_id/steps/:step_id/pcap` | bin-timeline-manager | SIP packets of one report step as a pcap file (`application/vnd.tcpdump.pcap`). ProjectSuperAdmin only, direct access refused. SIP Call-IDs come from the stored report (`sip_call_ids`, `call_id`), never from the request; several Call-IDs are concatenated in order. 404 `PCAP_NOT_APPLICABLE` / `PCAP_NO_SIP_CALL_ID` / `PCAP_NO_PACKETS` (never an empty file), 409 `STEP_RUNNING`, 503 when timeline-manager fails |
| POST | `/providers/:id/diagnoses/:diagnosis_id/interpret` | bin-ai-manager | LLM helper explanation and suggestions. Sends only a reduced view (no header values, numbers, request URI; prefix and postfix as shapes). `available=false` with 200 when the platform key is missing |
| GET | `/provider_helper/status` | bin-ai-manager | Whether the provider diagnosis helper is available |
| GET | `/providercalls` | bin-route-manager | List provider calls |
| POST | `/providercalls` | bin-route-manager | Create provider call |
| GET | `/providercalls/:id` | bin-route-manager | Get provider call |
| DELETE | `/providercalls/:id` | bin-route-manager | Delete provider call |

---

## Route

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/routes` | bin-route-manager | List routing rules |
| POST | `/routes` | bin-route-manager | Create routing rule |
| GET | `/routes/:id` | bin-route-manager | Get routing rule |
| PUT | `/routes/:id` | bin-route-manager | Update routing rule |
| DELETE | `/routes/:id` | bin-route-manager | Delete routing rule |

---

## Trunks / Transfer

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/trunks` | bin-registrar-manager | List trunks |
| POST | `/trunks` | bin-registrar-manager | Create trunk |
| GET | `/trunks/:id` | bin-registrar-manager | Get trunk |
| PUT | `/trunks/:id` | bin-registrar-manager | Update trunk |
| DELETE | `/trunks/:id` | bin-registrar-manager | Delete trunk |
| POST | `/transfers` | bin-transfer-manager, bin-call-manager | Transfer call |

---

## Access Keys

Stored and managed by `bin-customer-manager`. Requires `PermissionCustomerAdmin`.

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/accesskeys` | bin-customer-manager | List access keys |
| POST | `/accesskeys` | bin-customer-manager | Create access key |
| GET | `/accesskeys/:id` | bin-customer-manager | Get access key |
| PUT | `/accesskeys/:id` | bin-customer-manager | Update access key |
| DELETE | `/accesskeys/:id` | bin-customer-manager | Delete access key |

---

## Service Agents (Agent-Scoped Proxy)

`/service_agents/*` routes are a scoped, agent-facing subset of the platform. Authentication uses agent JWT tokens. Resources are automatically scoped to the authenticated agent's customer.

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/service_agents/me` | bin-agent-manager | Get own agent profile |
| PUT | `/service_agents/me` | bin-agent-manager | Update own profile |
| PUT | `/service_agents/me/addresses` | bin-agent-manager | Update addresses |
| PUT | `/service_agents/me/password` | bin-agent-manager | Change password |
| PUT | `/service_agents/me/status` | bin-agent-manager | Set status |
| GET | `/service_agents/agents` | bin-agent-manager | List agents (scoped) |
| GET | `/service_agents/agents/:id` | bin-agent-manager | Get agent |
| GET | `/service_agents/calls` | bin-call-manager | List calls (scoped) |
| GET | `/service_agents/calls/:id` | bin-call-manager | Get call |
| GET | `/service_agents/calls/:id/queuecall` | bin-call-manager, bin-queue-manager | Get the queue of an owned call |
| POST | `/service_agents/calls/:id/participants` | bin-call-manager, bin-registrar-manager | Add a colleague extension to an owned two-party call |
| POST | `/service_agents/calls/:id/recording_start` | bin-call-manager | Start recording an owned, answered call |
| POST | `/service_agents/calls/:id/recording_stop` | bin-call-manager | Stop recording an owned call |
| POST | `/service_agents/aimessages/draft-decision` | bin-ai-manager | Approve or reject an SMS, email or call draft card of an Insight AI call |
| POST | `/service_agents/transfers` | bin-call-manager, bin-registrar-manager, bin-transfer-manager | Transfer an owned call to a colleague extension |
| GET | `/service_agents/contacts` | bin-contact-manager | List contacts (`starred=true`: the caller's starred contacts) |
| POST | `/service_agents/contacts` | bin-contact-manager | Create contact |
| GET | `/service_agents/contacts/lookup` | bin-contact-manager | Lookup contact |
| GET | `/service_agents/contacts/:id` | bin-contact-manager | Get contact |
| PUT | `/service_agents/contacts/:id` | bin-contact-manager | Update contact |
| DELETE | `/service_agents/contacts/:id` | bin-contact-manager | Delete contact |
| POST | `/service_agents/contacts/:id/addresses` | bin-contact-manager | Add an address (phone number or email) to a contact |
| PUT | `/service_agents/contacts/:id/addresses/:address_id` | bin-contact-manager | Update a contact address |
| DELETE | `/service_agents/contacts/:id/addresses/:address_id` | bin-contact-manager | Remove a contact address |
| POST | `/service_agents/contacts/:id/tags` | bin-contact-manager | Add tag |
| DELETE | `/service_agents/contacts/:id/tags/:tag_id` | bin-contact-manager | Remove tag |
| PUT | `/service_agents/contacts/:id/star` | bin-contact-manager | Star a contact (private to the agent) |
| DELETE | `/service_agents/contacts/:id/star` | bin-contact-manager | Remove the star |
| POST | `/service_agents/push_devices` | bin-push-manager | Register or refresh the calling agent's push device (agent only, no token in the response) |
| DELETE | `/service_agents/push_devices/:id` | bin-push-manager | Delete the calling agent's push device (404 for any other agent's, customer's or unknown device) |
| GET | `/service_agents/me/push_settings` | bin-push-manager | Push notification settings of the calling agent: kinds on or off and muted chats (agent only) |
| PUT | `/service_agents/me/push_settings` | bin-push-manager | Switch push notification kinds (400 `INVALID_KIND` for a kind that cannot be switched; not atomic, repeat the request after a 5xx) |
| PUT | `/service_agents/me/push_mutes/:chat_id` | bin-push-manager | Mute a chat for the calling agent (404 `CHAT_NOT_FOUND` for a chat of another customer or one that cannot be read) |
| DELETE | `/service_agents/me/push_mutes/:chat_id` | bin-push-manager | Unmute a chat for the calling agent (idempotent) |
| GET | `/service_agents/contact_stars` | bin-contact-manager | List the caller's stars |
| GET | `/service_agents/conversations` | bin-conversation-manager | List conversations |
| GET | `/service_agents/conversations/:id` | bin-conversation-manager | Get conversation |
| PUT | `/service_agents/conversations/:id` | bin-conversation-manager | Update conversation |
| GET | `/service_agents/conversations/:id/messages` | bin-conversation-manager | List messages |
| POST | `/service_agents/conversations/:id/messages` | bin-conversation-manager | Send message |
| POST | `/service_agents/conversations/:id/unassign` | bin-conversation-manager | Unassign conversation |
| GET | `/service_agents/customer` | bin-customer-manager | Get customer info |
| GET | `/service_agents/extensions` | bin-registrar-manager, bin-agent-manager | List extensions |
| GET | `/service_agents/extensions/:id` | bin-registrar-manager, bin-agent-manager | Get extension |
| GET | `/service_agents/files` | bin-storage-manager | List files |
| POST | `/service_agents/files` | bin-storage-manager | Upload file |
| GET | `/service_agents/files/:id` | bin-storage-manager | Get file metadata |
| GET | `/service_agents/files/:id/file` | bin-storage-manager | Download file |
| DELETE | `/service_agents/files/:id` | bin-storage-manager | Delete file |
| GET | `/service_agents/tags` | bin-tag-manager | List tags |
| GET | `/service_agents/tags/:id` | bin-tag-manager | Get tag |
| GET | `/service_agents/talk_channels` | bin-talk-manager | List talk channels |
| GET | `/service_agents/talk_chats` | bin-talk-manager | List talk chats |
| POST | `/service_agents/talk_chats` | bin-talk-manager | Create talk chat |
| GET | `/service_agents/talk_chats/:id` | bin-talk-manager | Get talk chat |
| PUT | `/service_agents/talk_chats/:id` | bin-talk-manager | Update talk chat |
| DELETE | `/service_agents/talk_chats/:id` | bin-talk-manager | Delete talk chat |
| POST | `/service_agents/talk_chats/:id/join` | bin-talk-manager | Join talk chat |
| GET | `/service_agents/talk_chats/:id/participants` | bin-talk-manager | List participants |
| POST | `/service_agents/talk_chats/:id/participants` | bin-talk-manager | Add participant |
| DELETE | `/service_agents/talk_chats/:id/participants/:participant_id` | bin-talk-manager | Remove participant |
| GET | `/service_agents/talk_mentions` | bin-talk-manager | List talk messages that mention the calling agent |
| GET | `/service_agents/talk_messages` | bin-talk-manager | List talk messages |
| POST | `/service_agents/talk_messages` | bin-talk-manager | Send talk message |
| GET | `/service_agents/talk_messages/:id` | bin-talk-manager | Get talk message |
| DELETE | `/service_agents/talk_messages/:id` | bin-talk-manager | Delete talk message |
| POST | `/service_agents/talk_messages/:id/reactions` | bin-talk-manager | Add reaction |
| GET | `/service_agents/talk_pins` | bin-talk-manager | List the pins of the calling agent |
| POST | `/service_agents/talk_pins` | bin-talk-manager | Pin a chat or a message |
| DELETE | `/service_agents/talk_pins/:id` | bin-talk-manager | Remove a pin |
| GET | `/service_agents/ws` | local (websockhandler) | Agent WebSocket endpoint |

---

## WebSocket

| HTTP Method | Path | Backend Service | Notes |
|------------|------|----------------|-------|
| GET | `/ws` | local (websockhandler) | Customer WebSocket endpoint — real-time event push |
