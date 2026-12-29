ALTER TABLE ai_mcp_servers
  ADD COLUMN require_verified_visitor tinyint(1) NOT NULL DEFAULT 0,
  ALGORITHM=INPLACE, LOCK=NONE;
