ALTER TABLE users ADD COLUMN created_at BIGINT NOT NULL DEFAULT 0;
CREATE INDEX users_created_idx ON users(created_at);
CREATE INDEX texture_records_owner_public_idx ON texture_records(owner_id, is_public, deleted, created_at);

CREATE TABLE IF NOT EXISTS character_outfits (
    outfit_id CHAR(32) NOT NULL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    name VARCHAR(80) NOT NULL,
    skin_record_id VARCHAR(32) NOT NULL DEFAULT '',
    skin_model VARCHAR(16) NOT NULL DEFAULT '',
    cape_record_id VARCHAR(32) NOT NULL DEFAULT '',
    created_at BIGINT NOT NULL DEFAULT 0,
    updated_at BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;

CREATE INDEX character_outfits_user_idx ON character_outfits(user_id, updated_at);

CREATE TABLE IF NOT EXISTS texture_collections (
    collection_id CHAR(32) NOT NULL PRIMARY KEY,
    slug VARCHAR(64) NOT NULL UNIQUE,
    title VARCHAR(120) NOT NULL,
    description VARCHAR(500) NOT NULL DEFAULT '',
    cover_record_id VARCHAR(32) NOT NULL DEFAULT '',
    created_by BIGINT NULL,
    is_featured BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at BIGINT NOT NULL DEFAULT 0,
    updated_at BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY(created_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;

CREATE INDEX texture_collections_featured_idx ON texture_collections(is_featured, sort_order, created_at);

CREATE TABLE IF NOT EXISTS texture_collection_items (
    collection_id CHAR(32) NOT NULL,
    record_id CHAR(32) NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    added_at BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY(collection_id, record_id),
    FOREIGN KEY(collection_id) REFERENCES texture_collections(collection_id) ON DELETE CASCADE,
    FOREIGN KEY(record_id) REFERENCES texture_records(record_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;

CREATE INDEX texture_collection_items_record_idx ON texture_collection_items(record_id);

CREATE TABLE IF NOT EXISTS custom_theme_packs (
    pack_id VARCHAR(64) NOT NULL PRIMARY KEY,
    version VARCHAR(32) NOT NULL,
    name_zh VARCHAR(120) NOT NULL,
    name_en VARCHAR(120) NOT NULL,
    dark_only BOOLEAN NOT NULL DEFAULT FALSE,
    manifest_json MEDIUMTEXT NOT NULL,
    assets_version VARCHAR(32) NOT NULL DEFAULT '',
    source_plugin_id VARCHAR(64) NOT NULL DEFAULT '',
    created_at BIGINT NOT NULL DEFAULT 0,
    updated_at BIGINT NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS custom_theme_pack_assets (
    pack_id VARCHAR(64) NOT NULL,
    asset_key VARCHAR(64) NOT NULL,
    content_type VARCHAR(32) NOT NULL,
    data_base64 MEDIUMTEXT NOT NULL,
    PRIMARY KEY(pack_id, asset_key),
    FOREIGN KEY(pack_id) REFERENCES custom_theme_packs(pack_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;
