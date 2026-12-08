-- DOWN-LOSSY: dropping the column discards the stored in flow transcribe ids
ALTER TABLE interpret_interprets DROP COLUMN in_transcribe_id, ALGORITHM=INPLACE, LOCK=NONE;
