ALTER TABLE webchat_poppy_grants
  DROP INDEX idx_webchat_poppy_grants_poppy_id_tm_revoke,
  ALGORITHM=INPLACE, LOCK=NONE;
