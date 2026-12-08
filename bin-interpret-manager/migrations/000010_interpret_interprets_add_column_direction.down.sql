-- DOWN-LOSSY: dropping the column discards the stored direction of every session (in and both sessions fall back to out)
ALTER TABLE interpret_interprets DROP COLUMN direction, ALGORITHM=INPLACE, LOCK=NONE;
