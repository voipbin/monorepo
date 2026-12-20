ALTER TABLE webchat_widgets ADD COLUMN run_message_flow_after_session_flow tinyint(1) NOT NULL DEFAULT 0, ALGORITHM=INPLACE, LOCK=NONE;
