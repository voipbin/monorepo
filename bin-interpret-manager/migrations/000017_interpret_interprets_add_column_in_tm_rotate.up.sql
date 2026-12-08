ALTER TABLE interpret_interprets ADD COLUMN in_tm_rotate datetime(6) DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE;
