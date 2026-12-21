create table conversation_poppy_requests(
  owner_hash      varbinary(64),
  request_id      varbinary(256),
  request_hash    varbinary(128),
  conversation_id binary(16),
  tm_create       datetime(6),

  primary key(owner_hash, request_id)
);
