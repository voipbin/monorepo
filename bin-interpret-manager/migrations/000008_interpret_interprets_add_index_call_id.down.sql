-- DOWN-LOSSY: dropping the index removes the call_id lookup path until the up file is applied again
ALTER TABLE interpret_interprets DROP INDEX idx_interpret_interprets_call_id, ALGORITHM=INPLACE, LOCK=NONE;
