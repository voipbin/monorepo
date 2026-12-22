ALTER TABLE webchat_poppies
  ADD COLUMN sign_in_enabled tinyint(1) DEFAULT NULL,
  ADD COLUMN sign_in_source_number varchar(32) DEFAULT NULL,
  ADD COLUMN sign_in_scopes json DEFAULT NULL,
  ADD COLUMN sign_in_daily_send_limit int DEFAULT NULL,
  ALGORITHM=INPLACE, LOCK=NONE;
