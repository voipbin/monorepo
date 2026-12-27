ALTER TABLE poppy_poppies ADD COLUMN sign_in_email_enabled tinyint(1) NOT NULL DEFAULT 0, ALGORITHM=INPLACE, LOCK=NONE;
