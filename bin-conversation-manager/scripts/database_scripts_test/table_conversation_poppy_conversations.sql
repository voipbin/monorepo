create table conversation_poppy_conversations(
  conversation_id        binary(16),
  customer_id            binary(16),
  poppy_id               binary(16),
  client_id              varchar(1024),
  user_id                varchar(256),
  parent_conversation_id binary(16),
  open_direct_id         binary(16),
  handoff                varchar(16),
  responder              varchar(16),
  closed                 tinyint(1),
  pending_requests       int,
  tm_pending             datetime(6),
  event_seq              bigint,
  tm_create              datetime(6),
  tm_update              datetime(6),
  tm_handoff             datetime(6),
  account_phone_number   varchar(16) not null default '',
  account_scope          text,
  account_email          varbinary(255) not null default '',

  primary key(conversation_id)
);
