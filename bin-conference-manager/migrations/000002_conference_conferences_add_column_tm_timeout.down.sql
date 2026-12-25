-- DOWN-LOSSY: the stored timeout deadlines are lost
ALTER TABLE conference_conferences DROP COLUMN tm_timeout, ALGORITHM=INPLACE, LOCK=NONE;
