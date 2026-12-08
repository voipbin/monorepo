-- DOWN-LOSSY: dropping the column discards the stored in flow speaking ids
ALTER TABLE interpret_interprets DROP COLUMN in_speaking_id, ALGORITHM=INPLACE, LOCK=NONE;
