CREATE TABLE IF NOT EXISTS user_passkeys (
    credential_id VARCHAR(512) NOT NULL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    name VARCHAR(120) NOT NULL DEFAULT '',
    public_key_cose TEXT NOT NULL,
    alg INTEGER NOT NULL,
    sign_count BIGINT NOT NULL DEFAULT 0,
    transports VARCHAR(255) NOT NULL DEFAULT '',
    backup_eligible BOOLEAN NOT NULL DEFAULT FALSE,
    backup_state BOOLEAN NOT NULL DEFAULT FALSE,
    created_at BIGINT NOT NULL DEFAULT 0,
    last_used_at BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;

CREATE INDEX user_passkeys_user_idx ON user_passkeys(user_id);

CREATE TABLE IF NOT EXISTS user_security_preferences (
    user_id BIGINT NOT NULL PRIMARY KEY,
    two_factor_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    preferred_second_factor VARCHAR(16) NOT NULL DEFAULT 'totp',
    security_onboarding_dismissed BOOLEAN NOT NULL DEFAULT FALSE,
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS auth_challenges (
    challenge_hash CHAR(64) NOT NULL PRIMARY KEY,
    purpose VARCHAR(32) NOT NULL,
    user_id BIGINT NOT NULL DEFAULT 0,
    payload_json TEXT NOT NULL,
    expires_at BIGINT NOT NULL
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;

CREATE INDEX auth_challenges_expiry_idx ON auth_challenges(expires_at);

ALTER TABLE web_sessions ADD COLUMN created_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE web_sessions ADD COLUMN last_seen_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE web_sessions ADD COLUMN ip_address VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE web_sessions ADD COLUMN user_agent VARCHAR(255) NOT NULL DEFAULT '';
ALTER TABLE web_sessions ADD COLUMN login_method VARCHAR(24) NOT NULL DEFAULT 'password';

ALTER TABLE game_tokens ADD COLUMN created_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE game_tokens ADD COLUMN last_used_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE game_tokens ADD COLUMN ip_address VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE game_tokens ADD COLUMN user_agent VARCHAR(255) NOT NULL DEFAULT '';

ALTER TABLE email_change_requests ADD COLUMN stage VARCHAR(16) NOT NULL DEFAULT 'verify_new';
ALTER TABLE email_change_requests ADD COLUMN old_verify_hash CHAR(64) NOT NULL DEFAULT '';
ALTER TABLE email_change_requests ADD COLUMN old_verify_expires_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE email_change_requests ADD COLUMN old_verified_via VARCHAR(16) NOT NULL DEFAULT '';

CREATE INDEX texture_records_file_hash_idx ON texture_records(file_hash);
CREATE INDEX characters_skin_hash_idx ON characters(skin_hash);
CREATE INDEX characters_cape_hash_idx ON characters(cape_hash);
CREATE INDEX web_sessions_user_expires_idx ON web_sessions(user_id, expires_at);
CREATE INDEX web_sessions_expires_idx ON web_sessions(expires_at);
CREATE INDEX game_tokens_user_expires_idx ON game_tokens(user_id, expires_at);
CREATE INDEX game_tokens_expires_idx ON game_tokens(expires_at);
CREATE INDEX admin_events_created_id_idx ON admin_events(created_at, event_id);
CREATE INDEX texture_metadata_review_state_idx ON texture_metadata(review_state);
CREATE INDEX reports_status_idx ON reports(status);
CREATE INDEX point_entries_user_created_idx ON point_entries(user_id, created_at, entry_id);
CREATE INDEX webhook_deliveries_sub_idx ON webhook_deliveries(subscription_id);
CREATE INDEX webhook_deliveries_created_idx ON webhook_deliveries(created_at);
