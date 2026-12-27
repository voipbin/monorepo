-- DOWN-LOSSY: the address of every email sign-in is lost
ALTER TABLE poppy_grants DROP COLUMN email, ALGORITHM=INPLACE, LOCK=NONE;
