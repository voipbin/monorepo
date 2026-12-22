-- DOWN-LOSSY: dropping the columns discards the stored sign-in settings.
ALTER TABLE webchat_poppies
  DROP COLUMN sign_in_enabled,
  DROP COLUMN sign_in_source_number,
  DROP COLUMN sign_in_scopes,
  DROP COLUMN sign_in_daily_send_limit,
  ALGORITHM=INPLACE, LOCK=NONE;
