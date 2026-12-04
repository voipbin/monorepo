-- DOWN-LOSSY: dropping the column discards the stored session languages
ALTER TABLE interpret_interprets DROP COLUMN language, ALGORITHM=INPLACE, LOCK=NONE;
