CREATE TABLE IF NOT EXISTS webchat_poppy_keys (
  id binary(16) NOT NULL,
  poppy_id binary(16) NOT NULL,
  kid varchar(64) NOT NULL,
  public_jwk json NOT NULL,
  private_key_ciphertext varbinary(4096) NOT NULL,
  encryption_key_version int NOT NULL,
  tm_create datetime(6) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_webchat_poppy_keys_poppy_id_tm_create (poppy_id, tm_create)
);
