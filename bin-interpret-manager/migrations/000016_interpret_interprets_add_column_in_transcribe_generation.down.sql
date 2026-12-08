-- DOWN-LOSSY: dropping the column discards the stored in flow transcribe generations
ALTER TABLE interpret_interprets DROP COLUMN in_transcribe_generation, ALGORITHM=INPLACE, LOCK=NONE;
