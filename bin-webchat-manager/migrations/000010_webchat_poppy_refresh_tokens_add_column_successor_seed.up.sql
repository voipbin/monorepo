ALTER TABLE webchat_poppy_refresh_tokens
  ADD COLUMN successor_seed binary(32) DEFAULT NULL,
  ALGORITHM=INPLACE, LOCK=NONE;
