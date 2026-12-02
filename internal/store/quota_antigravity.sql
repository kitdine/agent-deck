ALTER TABLE quota_windows_v2 ADD COLUMN used_percent_known INTEGER NOT NULL DEFAULT 1
    CHECK (used_percent_known IN (0,1) AND
           (used_percent_known=1 OR (client='antigravity' AND used_percent=0)));
ALTER TABLE quota_windows_v2 ADD COLUMN remaining_amount INTEGER
    CHECK (remaining_amount IS NULL OR
           (client='antigravity' AND typeof(remaining_amount)='integer' AND remaining_amount>=0));
ALTER TABLE quota_windows_v2 ADD COLUMN pool_key TEXT
    CHECK (pool_key IS NULL OR (client='antigravity' AND length(pool_key)>0));
ALTER TABLE quota_windows_v2 ADD COLUMN precision_pp REAL
    CHECK (precision_pp IS NULL OR (client='antigravity' AND precision_pp>0 AND precision_pp<=100));
ALTER TABLE quota_windows_v2 ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0
    CHECK (disabled IN (0,1) AND (disabled=0 OR client='antigravity'));
ALTER TABLE quota_envelopes_v2 ADD COLUMN credits_observed_at TEXT NOT NULL DEFAULT ''
    CHECK (credits_observed_at='' OR client='antigravity');
ALTER TABLE quota_envelopes_v2 ADD COLUMN credits_account_evidence INTEGER NOT NULL DEFAULT 0
    CHECK (credits_account_evidence IN (0,1) AND
           (credits_account_evidence=0 OR (client='antigravity' AND credits_observed_at<>'')));

CREATE TABLE quota_antigravity_samples (
    slot TEXT PRIMARY KEY NOT NULL CHECK (slot IN ('active','latest')),
    sample_id TEXT NOT NULL UNIQUE CHECK (sample_id<>''),
    session_id TEXT NOT NULL CHECK (session_id<>''),
    status TEXT NOT NULL,
    context_generation INTEGER NOT NULL CHECK (context_generation>=0),
    endpoint_token TEXT NOT NULL UNIQUE CHECK (endpoint_token<>''),
    registered_at TEXT NOT NULL CHECK (registered_at<>''),
    registered_boot TEXT NOT NULL DEFAULT '',
    registered_mono INTEGER NOT NULL CHECK (registered_mono>=0),
    started_at TEXT,
    finished_at TEXT,
    start_json TEXT,
    finish_json TEXT,
    CHECK (
        (slot='active' AND status='pending_start' AND started_at IS NULL AND start_json IS NULL
            AND finished_at IS NULL AND finish_json IS NULL)
        OR (slot='active' AND status IN ('active','pending_finish') AND started_at IS NOT NULL
            AND start_json IS NOT NULL AND finished_at IS NULL AND finish_json IS NULL)
        OR (slot='latest' AND status='complete' AND started_at IS NOT NULL AND start_json IS NOT NULL
            AND finished_at IS NOT NULL AND finish_json IS NOT NULL)
    )
);

CREATE TRIGGER quota_antigravity_samples_on_session_delete AFTER DELETE ON usage_sessions
WHEN OLD.client='antigravity'
BEGIN
    DELETE FROM quota_antigravity_samples WHERE session_id=OLD.session_id;
END;
