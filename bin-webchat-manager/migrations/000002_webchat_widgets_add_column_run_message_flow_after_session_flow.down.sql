-- DOWN-LOSSY: dropping the column discards the stored option values
ALTER TABLE webchat_widgets DROP COLUMN run_message_flow_after_session_flow, ALGORITHM=INPLACE, LOCK=NONE;
