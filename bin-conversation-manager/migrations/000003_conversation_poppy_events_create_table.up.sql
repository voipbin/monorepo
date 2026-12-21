CREATE TABLE IF NOT EXISTS conversation_poppy_events (
  conversation_id binary(16) NOT NULL,
  seq bigint NOT NULL,
  id varbinary(64) NOT NULL,
  type varchar(32) NOT NULL,
  body json NOT NULL,
  tm_create datetime(6) NOT NULL,
  PRIMARY KEY (conversation_id, seq),
  UNIQUE KEY uq_conversation_poppy_events_id (id)
)
