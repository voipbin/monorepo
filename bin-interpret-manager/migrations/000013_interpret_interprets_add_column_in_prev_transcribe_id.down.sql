-- DOWN-LOSSY: dropping the column discards the stored in flow previous transcribe ids
ALTER TABLE interpret_interprets DROP COLUMN in_prev_transcribe_id, ALGORITHM=INPLACE, LOCK=NONE;
