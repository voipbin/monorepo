-- DOWN-LOSSY: dropping the column discards the stored speaking pod ids
ALTER TABLE interpret_interprets DROP COLUMN speaking_pod_id, ALGORITHM=INPLACE, LOCK=NONE;
