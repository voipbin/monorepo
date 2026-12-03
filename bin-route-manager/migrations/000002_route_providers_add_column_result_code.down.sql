-- DOWN-LOSSY: dropping the column discards the stored last probe result codes
ALTER TABLE route_providers DROP COLUMN result_code, ALGORITHM=INPLACE, LOCK=NONE;
