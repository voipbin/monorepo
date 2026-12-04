ALTER TABLE interpret_interprets ADD INDEX idx_interpret_interprets_call_id (call_id), ALGORITHM=INPLACE, LOCK=NONE;
