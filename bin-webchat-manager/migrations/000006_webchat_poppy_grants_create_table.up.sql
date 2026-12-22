CREATE TABLE IF NOT EXISTS webchat_poppy_grants (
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
  KEY idx_webchat_poppy_grants_tm_expire (tm_expire),
  KEY idx_webchat_poppy_grants_tm_revoke (tm_revoke)
);
