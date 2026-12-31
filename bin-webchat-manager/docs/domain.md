# bin-webchat-manager Domain

## Domain Entities

### Widget
A customer's website chat widget configuration (`webchat_widgets`): name, status, direct hash, the two flows (`session_flow_id` once per session, `message_flow_id` on every inbound message, except while the conversation is assigned to an agent), idle timeout and theme. See `models/widget`.

### Session
One visitor conversation on a widget (`webchat_sessions`), with page URL, referrer, peer and local address. See `models/session`.

### Message
One inbound or outbound message of a session (`webchat_messages`). See `models/message`.
