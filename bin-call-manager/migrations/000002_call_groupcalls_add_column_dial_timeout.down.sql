-- DOWN-LOSSY: dropping the column discards the stored dial timeout overrides
ALTER TABLE call_groupcalls DROP COLUMN dial_timeout, ALGORITHM=INPLACE, LOCK=NONE;
