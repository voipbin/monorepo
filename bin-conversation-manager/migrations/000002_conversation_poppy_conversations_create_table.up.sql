CREATE TABLE IF NOT EXISTS conversation_poppy_conversations (
  conversation_id binary(16) NOT NULL,
  customer_id binary(16) NOT NULL,
  poppy_id binary(16) NOT NULL,
  client_id varchar(1024) NOT NULL,
  user_id varchar(256) NOT NULL,
  parent_conversation_id binary(16) NOT NULL,
  open_direct_id binary(16) NOT NULL,
  handoff varchar(16) NOT NULL,
  responder varchar(16) NOT NULL,
  closed tinyint(1) NOT NULL,
  pending_requests int NOT NULL,
  tm_pending datetime(6) DEFAULT NULL,
  event_seq bigint NOT NULL,
  tm_create datetime(6) DEFAULT NULL,
  tm_update datetime(6) DEFAULT NULL,
  PRIMARY KEY (conversation_id)
)
