-- DOWN-LOSSY: dropping the column discards the stored previous transcribe ids
ALTER TABLE interpret_interprets DROP COLUMN prev_transcribe_id, ALGORITHM=INPLACE, LOCK=NONE;
