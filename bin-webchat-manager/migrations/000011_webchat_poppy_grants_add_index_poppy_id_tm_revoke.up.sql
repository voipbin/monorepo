ALTER TABLE webchat_poppy_grants
  ADD INDEX idx_webchat_poppy_grants_poppy_id_tm_revoke (poppy_id, tm_revoke),
  ALGORITHM=INPLACE, LOCK=NONE;
