-- DOWN-LOSSY: dropping the column discards the seeds of rotated refresh tokens.
ALTER TABLE webchat_poppy_refresh_tokens
  DROP COLUMN successor_seed,
  ALGORITHM=INPLACE, LOCK=NONE;
