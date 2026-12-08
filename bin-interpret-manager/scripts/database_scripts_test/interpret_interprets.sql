create table interpret_interprets(
  -- identity
  id            binary(16),
  customer_id   binary(16),

  -- relations
  activeflow_id binary(16),
  confbridge_id binary(16),
  origin_call_id binary(16),
  call_id       binary(16),
  peer_call_id  binary(16),

  -- settings
  origin_language varchar(16),
  language        varchar(16),
  peer_language   varchar(16),
  keep_original_audio integer default 0,
  attenuation_db  integer default 0,
  provider        varchar(32),
  stt_provider    varchar(16),
  origin_voice_id varchar(255),
  peer_voice_id   varchar(255),
  voice_id        varchar(128) not null default '',
  direction       varchar(8) not null default 'out',

  -- state
  status        varchar(16),
  end_reason    varchar(32),
  error_message text,

  -- internal media sessions
  transcribe_id        binary(16),
  prev_transcribe_id   binary(16),
  speaking_id          binary(16),
  speaking_pod_id      varchar(255),
  origin_transcribe_id binary(16),
  peer_transcribe_id   binary(16),
  origin_speaking_id   binary(16),
  peer_speaking_id     binary(16),
  origin_speaking_pod_id varchar(255),
  peer_speaking_pod_id   varchar(255),
  in_transcribe_id       binary(16),
  in_prev_transcribe_id  binary(16),
  in_speaking_id         binary(16),
  in_speaking_pod_id     varchar(255),

  -- rotation
  transcribe_generation integer default 0,
  tm_rotate datetime(6),
  in_transcribe_generation integer default 0,
  in_tm_rotate datetime(6),
  origin_prev_transcribe_id binary(16),
  peer_prev_transcribe_id   binary(16),

  -- usage
  utterance_count     integer default 0,
  translate_in_chars  integer default 0,
  translate_out_chars integer default 0,
  tts_chars           integer default 0,

  tm_start  datetime(6),
  tm_end    datetime(6),
  tm_create datetime(6),
  tm_update datetime(6),
  tm_delete datetime(6),

  primary key(id)
);

create index idx_interpret_interprets_customer_id_tm_create on interpret_interprets(customer_id, tm_create);
create index idx_interpret_interprets_call_id on interpret_interprets(call_id);
create index idx_interpret_interprets_origin_call_id on interpret_interprets(origin_call_id);
create index idx_interpret_interprets_peer_call_id on interpret_interprets(peer_call_id);
create index idx_interpret_interprets_confbridge_id on interpret_interprets(confbridge_id);
create index idx_interpret_interprets_status_tm_update on interpret_interprets(status, tm_update);
