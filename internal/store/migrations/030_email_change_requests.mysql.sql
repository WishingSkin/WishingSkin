CREATE TABLE IF NOT EXISTS email_change_requests (
    user_id BIGINT NOT NULL PRIMARY KEY,
    new_email VARCHAR(254) NOT NULL,
    new_email_key VARCHAR(254) NOT NULL,
    token_hash CHAR(64) NOT NULL UNIQUE,
    expires_at BIGINT NOT NULL,
    INDEX email_change_requests_expiry_idx(expires_at),
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
