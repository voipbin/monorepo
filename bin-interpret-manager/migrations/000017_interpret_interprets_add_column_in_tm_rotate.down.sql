-- DOWN-LOSSY: dropping the column discards the stored in flow rotation times
ALTER TABLE interpret_interprets DROP COLUMN in_tm_rotate, ALGORITHM=INPLACE, LOCK=NONE;
