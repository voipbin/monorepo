-- Baseline of the tables owned by bin-poppy-manager.
-- The tables hold the final shape of the webchat_popp* tables of bin-webchat-manager under new names, and
-- poppy_data_imports, which records that their rows were copied once.
-- No table options are given on purpose: the database defaults are inherited, as the old tables did.
CREATE TABLE IF NOT EXISTS poppy_poppies (
  id binary(16) NOT NULL,
  customer_id binary(16) NOT NULL,
  name varchar(255) DEFAULT NULL,
  slug varchar(63) NOT NULL,
  status varchar(16) NOT NULL,
  organization_name varchar(255) DEFAULT NULL,
  agent_description varchar(1024) DEFAULT NULL,
  domains json DEFAULT NULL,
  session_flow_id binary(16) DEFAULT NULL,
  message_flow_id binary(16) DEFAULT NULL,
  domain_status varchar(16) NOT NULL,
  tm_domain_check datetime(6) DEFAULT NULL,
  blocked_client_ids json DEFAULT NULL,
  tm_create datetime(6) DEFAULT NULL,
  tm_update datetime(6) DEFAULT NULL,
  tm_delete datetime(6) DEFAULT NULL,
  sign_in_enabled tinyint(1) DEFAULT NULL,
  sign_in_source_number varchar(32) DEFAULT NULL,
  sign_in_scopes json DEFAULT NULL,
  sign_in_daily_send_limit int DEFAULT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY idx_poppy_poppies_slug (slug),
  KEY idx_poppy_poppies_customer_id_tm_create (customer_id, tm_create),
  KEY idx_poppy_poppies_customer_id_tm_delete (customer_id, tm_delete)
);

CREATE TABLE IF NOT EXISTS poppy_keys (
  id binary(16) NOT NULL,
  poppy_id binary(16) NOT NULL,
  kid varchar(64) NOT NULL,
  public_jwk json NOT NULL,
  private_key_ciphertext varbinary(4096) NOT NULL,
  encryption_key_version int NOT NULL,
  tm_create datetime(6) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_poppy_keys_poppy_id_tm_create (poppy_id, tm_create)
);

CREATE TABLE IF NOT EXISTS poppy_grants (
  id binary(16) NOT NULL,
  customer_id binary(16) NOT NULL,
  poppy_id binary(16) NOT NULL,
  client_id varchar(512) NOT NULL,
  phone_number varchar(32) NOT NULL,
  scopes json NOT NULL,
  tm_create datetime(6) NOT NULL,
  tm_update datetime(6) DEFAULT NULL,
  tm_expire datetime(6) NOT NULL,
  tm_revoke datetime(6) DEFAULT NULL,
  PRIMARY KEY (id),
  KEY idx_poppy_grants_tm_expire (tm_expire),
  KEY idx_poppy_grants_tm_revoke (tm_revoke),
  KEY idx_poppy_grants_poppy_id_tm_revoke (poppy_id, tm_revoke)
);

CREATE TABLE IF NOT EXISTS poppy_authorization_codes (
  code_hash binary(32) NOT NULL,
  grant_id binary(16) NOT NULL,
  redirect_uri varchar(2048) NOT NULL,
  code_challenge varchar(64) NOT NULL,
  tm_create datetime(6) NOT NULL,
  tm_expire datetime(6) NOT NULL,
  tm_used datetime(6) DEFAULT NULL,
  PRIMARY KEY (code_hash),
  KEY idx_poppy_authorization_codes_grant_id (grant_id)
);

CREATE TABLE IF NOT EXISTS poppy_device_codes (
  device_code_hash binary(32) NOT NULL,
  poppy_id binary(16) NOT NULL,
  user_code_hash binary(32) NOT NULL,
  client_id varchar(512) NOT NULL,
  scopes json NOT NULL,
  status varchar(16) NOT NULL,
  grant_id binary(16) DEFAULT NULL,
  tm_last_poll datetime(6) DEFAULT NULL,
  tm_create datetime(6) NOT NULL,
  tm_expire datetime(6) NOT NULL,
  PRIMARY KEY (device_code_hash),
  UNIQUE KEY idx_poppy_device_codes_user_code (poppy_id, user_code_hash),
  KEY idx_poppy_device_codes_grant_id (grant_id),
  KEY idx_poppy_device_codes_tm_expire (tm_expire)
);

CREATE TABLE IF NOT EXISTS poppy_refresh_tokens (
  token_hash binary(32) NOT NULL,
  grant_id binary(16) NOT NULL,
  tm_create datetime(6) NOT NULL,
  tm_expire datetime(6) NOT NULL,
  tm_used datetime(6) DEFAULT NULL,
  successor_seed binary(32) DEFAULT NULL,
  PRIMARY KEY (token_hash),
  KEY idx_poppy_refresh_tokens_grant_id (grant_id)
);

CREATE TABLE IF NOT EXISTS poppy_data_imports (
  name varchar(32) NOT NULL,
  tm_complete datetime(6) NOT NULL,
  PRIMARY KEY (name)
);
