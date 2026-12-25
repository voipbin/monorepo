ALTER TABLE conference_conferences ADD COLUMN tm_timeout datetime(6) DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE;
