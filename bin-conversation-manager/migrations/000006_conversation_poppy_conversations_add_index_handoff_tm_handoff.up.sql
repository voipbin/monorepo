ALTER TABLE conversation_poppy_conversations ADD INDEX idx_conversation_poppy_conversations_handoff (handoff, tm_handoff), ALGORITHM=INPLACE, LOCK=NONE
