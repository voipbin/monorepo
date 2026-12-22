ALTER TABLE conversation_poppy_conversations ADD INDEX idx_conversation_poppy_conversations_account (poppy_id, account_phone_number), ALGORITHM=INPLACE, LOCK=NONE
