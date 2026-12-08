ALTER TABLE interpret_interprets ADD COLUMN direction varchar(8) NOT NULL DEFAULT 'out', ALGORITHM=INPLACE, LOCK=NONE;
