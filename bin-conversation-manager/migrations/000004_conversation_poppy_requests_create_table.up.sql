CREATE TABLE IF NOT EXISTS conversation_poppy_requests (
  owner_hash varbinary(64) NOT NULL,
  request_id varbinary(256) NOT NULL,
  request_hash varbinary(128) NOT NULL,
  conversation_id binary(16) NOT NULL,
  tm_create datetime(6) NOT NULL,
  PRIMARY KEY (owner_hash, request_id)
)
