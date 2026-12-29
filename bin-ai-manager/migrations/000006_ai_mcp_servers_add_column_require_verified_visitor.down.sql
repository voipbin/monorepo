-- DOWN-LOSSY: dropping the column discards which mcp servers are for verified visitors only
ALTER TABLE ai_mcp_servers DROP COLUMN require_verified_visitor, ALGORITHM=INPLACE, LOCK=NONE;
