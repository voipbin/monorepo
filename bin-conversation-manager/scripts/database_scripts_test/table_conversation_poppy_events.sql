create table conversation_poppy_events(
  conversation_id binary(16),
  seq             bigint,
  id              varbinary(64),
  type            varchar(32),
  body            json,
  tm_create       datetime(6),

  primary key(conversation_id, seq)
);

create unique index uq_conversation_poppy_events_id on conversation_poppy_events(id);
