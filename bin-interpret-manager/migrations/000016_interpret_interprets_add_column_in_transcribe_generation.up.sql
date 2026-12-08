ALTER TABLE interpret_interprets ADD COLUMN in_transcribe_generation int NOT NULL DEFAULT 0, ALGORITHM=INPLACE, LOCK=NONE;
