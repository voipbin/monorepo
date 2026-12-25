ALTER TABLE campaign_campaigncalls ADD INDEX idx_campaign_campaigncalls_status_tm_create (status, tm_create), ALGORITHM=INPLACE, LOCK=NONE;
