ALTER TABLE conversation_poppy_conversations ADD COLUMN account_email varbinary(255) NOT NULL DEFAULT '', ALGORITHM=INPLACE, LOCK=NONE
