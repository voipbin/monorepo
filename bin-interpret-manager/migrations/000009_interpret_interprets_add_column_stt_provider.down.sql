-- DOWN-LOSSY: dropping the column discards the stored STT provider choices
ALTER TABLE interpret_interprets DROP COLUMN stt_provider, ALGORITHM=INPLACE, LOCK=NONE;
