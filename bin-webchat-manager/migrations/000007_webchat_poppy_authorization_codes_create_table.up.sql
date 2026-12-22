CREATE TABLE IF NOT EXISTS webchat_poppy_authorization_codes (
  code_hash binary(32) NOT NULL,
  grant_id binary(16) NOT NULL,
  redirect_uri varchar(2048) NOT NULL,
  code_challenge varchar(64) NOT NULL,
  tm_create datetime(6) NOT NULL,
  tm_expire datetime(6) NOT NULL,
  tm_used datetime(6) DEFAULT NULL,
  PRIMARY KEY (code_hash),
  KEY idx_webchat_poppy_authorization_codes_grant_id (grant_id)
);
