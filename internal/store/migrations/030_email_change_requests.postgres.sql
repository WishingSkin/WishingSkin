CREATE TABLE IF NOT EXISTS email_change_requests (
    user_id BIGINT NOT NULL PRIMARY KEY,
    new_email VARCHAR(254) COLLATE "C" NOT NULL,
    new_email_key VARCHAR(254) COLLATE "C" NOT NULL,
    token_hash CHAR(64) COLLATE "C" NOT NULL UNIQUE,
    expires_at BIGINT NOT NULL,
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS email_change_requests_expiry_idx ON email_change_requests(expires_at);
