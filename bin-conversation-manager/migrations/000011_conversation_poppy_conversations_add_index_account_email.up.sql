ALTER TABLE conversation_poppy_conversations ADD INDEX idx_conversation_poppy_conversations_account_email (poppy_id, account_email), ALGORITHM=INPLACE, LOCK=NONE
