-- DOWN-LOSSY: the address of every email account is lost, its conversations stay closed to everyone
ALTER TABLE conversation_poppy_conversations DROP COLUMN account_email, ALGORITHM=INPLACE, LOCK=NONE
