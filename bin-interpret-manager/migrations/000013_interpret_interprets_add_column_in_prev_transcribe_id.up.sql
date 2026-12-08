ALTER TABLE interpret_interprets ADD COLUMN in_prev_transcribe_id binary(16) DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE;
