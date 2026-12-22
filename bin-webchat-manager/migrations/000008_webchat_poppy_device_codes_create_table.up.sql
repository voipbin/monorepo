CREATE TABLE IF NOT EXISTS webchat_poppy_device_codes (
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
  UNIQUE KEY idx_webchat_poppy_device_codes_user_code (poppy_id, user_code_hash),
  KEY idx_webchat_poppy_device_codes_grant_id (grant_id),
  KEY idx_webchat_poppy_device_codes_tm_expire (tm_expire)
);
