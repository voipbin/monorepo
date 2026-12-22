ALTER TABLE conversation_poppy_conversations ADD COLUMN account_phone_number varchar(16) NOT NULL DEFAULT '', ADD COLUMN account_scope text DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE
