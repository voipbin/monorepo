-- DOWN-LOSSY: dropping the column discards the stored in flow speaking pod ids
ALTER TABLE interpret_interprets DROP COLUMN in_speaking_pod_id, ALGORITHM=INPLACE, LOCK=NONE;
