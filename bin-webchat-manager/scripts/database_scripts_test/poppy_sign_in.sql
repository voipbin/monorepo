create table webchat_poppy_keys(
  id binary(16),
  poppy_id binary(16),
  kid varchar(64),
  public_jwk json,
  private_key_ciphertext varbinary(4096),
  encryption_key_version int,
  tm_create datetime(6),
  PRIMARY KEY (id)
);
create index idx_webchat_poppy_keys_poppy_id_tm_create on webchat_poppy_keys(poppy_id, tm_create);

create table webchat_poppy_grants(
  id binary(16),
  customer_id binary(16),
  poppy_id binary(16),
  client_id varchar(512),
  phone_number varchar(32),
  scopes json,
  tm_create datetime(6),
  tm_update datetime(6),
  tm_expire datetime(6),
  tm_revoke datetime(6),
  PRIMARY KEY (id)
);
create index idx_webchat_poppy_grants_tm_expire on webchat_poppy_grants(tm_expire);
create index idx_webchat_poppy_grants_tm_revoke on webchat_poppy_grants(tm_revoke);
create index idx_webchat_poppy_grants_poppy_id_tm_revoke on webchat_poppy_grants(poppy_id, tm_revoke);

create table webchat_poppy_authorization_codes(
  code_hash binary(32),
  grant_id binary(16),
  redirect_uri varchar(2048),
  code_challenge varchar(64),
  tm_create datetime(6),
  tm_expire datetime(6),
  tm_used datetime(6),
  PRIMARY KEY (code_hash)
);
create index idx_webchat_poppy_authorization_codes_grant_id on webchat_poppy_authorization_codes(grant_id);

create table webchat_poppy_device_codes(
  device_code_hash binary(32),
  poppy_id binary(16),
  user_code_hash binary(32),
  client_id varchar(512),
  scopes json,
  status varchar(16),
  grant_id binary(16),
  tm_last_poll datetime(6),
  tm_create datetime(6),
  tm_expire datetime(6),
  PRIMARY KEY (device_code_hash)
);
create unique index idx_webchat_poppy_device_codes_user_code on webchat_poppy_device_codes(poppy_id, user_code_hash);
create index idx_webchat_poppy_device_codes_grant_id on webchat_poppy_device_codes(grant_id);
create index idx_webchat_poppy_device_codes_tm_expire on webchat_poppy_device_codes(tm_expire);

create table webchat_poppy_refresh_tokens(
  token_hash binary(32),
  grant_id binary(16),
  tm_create datetime(6),
  tm_expire datetime(6),
  tm_used datetime(6),
  successor_seed binary(32),
  PRIMARY KEY (token_hash)
);
create index idx_webchat_poppy_refresh_tokens_grant_id on webchat_poppy_refresh_tokens(grant_id);
