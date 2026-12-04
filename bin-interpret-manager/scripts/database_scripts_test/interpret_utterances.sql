create table interpret_utterances(
  -- identity
  id            binary(16),
  customer_id   binary(16),

  interpret_id     binary(16),
  speaker_call_id  binary(16),
  listener_call_id binary(16),

  speaker_language  varchar(16),
  listener_language varchar(16),

  speech_text     text,
  translated_text text,

  tm_speech_start   datetime(6),
  tm_speech_end     datetime(6),
  tm_play_start_est datetime(6),
  latency_ms        integer default 0,

  tm_create datetime(6),
  tm_delete datetime(6),

  primary key(id)
);

create index idx_interpret_utterances_interpret_id_tm_create on interpret_utterances(interpret_id, tm_create);
create index idx_interpret_utterances_customer_id on interpret_utterances(customer_id);
