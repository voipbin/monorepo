-- DOWN-LOSSY: dropping the column discards the stored transcribe ids
ALTER TABLE interpret_interprets DROP COLUMN transcribe_id, ALGORITHM=INPLACE, LOCK=NONE;
