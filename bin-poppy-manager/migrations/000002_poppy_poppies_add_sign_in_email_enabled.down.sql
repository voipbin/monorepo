-- DOWN-LOSSY: the email sign-in setting of every configuration is lost
ALTER TABLE poppy_poppies DROP COLUMN sign_in_email_enabled, ALGORITHM=INPLACE, LOCK=NONE;
