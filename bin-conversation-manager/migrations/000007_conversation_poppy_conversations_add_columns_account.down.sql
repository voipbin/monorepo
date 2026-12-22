-- DOWN-LOSSY: drops the columns and their values
ALTER TABLE conversation_poppy_conversations DROP COLUMN account_phone_number, DROP COLUMN account_scope, ALGORITHM=INPLACE, LOCK=NONE
