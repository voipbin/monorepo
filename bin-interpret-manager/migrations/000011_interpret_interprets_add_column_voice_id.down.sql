-- DOWN-LOSSY: dropping the column discards the stored voice ids that the session call hears
ALTER TABLE interpret_interprets DROP COLUMN voice_id, ALGORITHM=INPLACE, LOCK=NONE;
