-- DOWN-LOSSY: drops the column and its values
ALTER TABLE conversation_poppy_conversations DROP COLUMN tm_handoff, ALGORITHM=INPLACE, LOCK=NONE
