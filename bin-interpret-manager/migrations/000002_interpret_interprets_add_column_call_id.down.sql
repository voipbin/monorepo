-- DOWN-LOSSY: dropping the column discards the stored session call ids
ALTER TABLE interpret_interprets DROP COLUMN call_id, ALGORITHM=INPLACE, LOCK=NONE;
