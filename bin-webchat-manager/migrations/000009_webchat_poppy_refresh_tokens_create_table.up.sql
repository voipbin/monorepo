CREATE TABLE IF NOT EXISTS webchat_poppy_refresh_tokens (
  token_hash binary(32) NOT NULL,
  grant_id binary(16) NOT NULL,
  tm_create datetime(6) NOT NULL,
  tm_expire datetime(6) NOT NULL,
  tm_used datetime(6) DEFAULT NULL,
  PRIMARY KEY (token_hash),
  KEY idx_webchat_poppy_refresh_tokens_grant_id (grant_id)
);
