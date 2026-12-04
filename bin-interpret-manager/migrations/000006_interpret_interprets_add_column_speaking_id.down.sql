-- DOWN-LOSSY: dropping the column discards the stored speaking ids
ALTER TABLE interpret_interprets DROP COLUMN speaking_id, ALGORITHM=INPLACE, LOCK=NONE;
