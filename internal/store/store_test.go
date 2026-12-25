package store

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

func TestBind(t *testing.T) {
	for _, test := range []struct {
		name, dialect, query, want string
	}{
		{"mysql", "mysql", "SELECT ? + ?", "SELECT ? + ?"},
		{"postgres", "postgres", "SELECT ? + ?", "SELECT $1 + $2"},
		{"no parameters", "postgres", "SELECT 1", "SELECT 1"},
		{"unicode", "postgres", "SELECT 名称 FROM users WHERE id = ?", "SELECT 名称 FROM users WHERE id = $1"},
		{"many parameters", "postgres", "SELECT ?,?,?,?,?,?,?,?,?,?,?,?", "SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := &Store{Dialect: test.dialect}
			if got := s.Bind(test.query); got != test.want {
				t.Fatalf("Bind() = %q, want %q", got, test.want)
			}
			if got := s.Bind(test.query); got != test.want {
				t.Fatalf("placeholder counter did not reset: %q", got)
			}
		})
	}
}

func TestOpenRejectsUnsupportedDialect(t *testing.T) {
	if _, err := Open(context.Background(), "sqlite", ""); err == nil {
		t.Fatal("expected unsupported dialect error")
	}
}

func TestEmbeddedSchemasAgree(t *testing.T) {
	for _, migration := range schemaMigrations {
		t.Run(migration, func(t *testing.T) { assertEmbeddedSchemasAgree(t, migration) })
	}
}

func TestSchema29PointCodeDDL(t *testing.T) {
	if CurrentSchemaVersion < 29 {
		t.Fatalf("schema version = %d, want >= 29", CurrentSchemaVersion)
	}
	for _, dialect := range []string{"mysql", "postgres"} {
		source, err := migrationFiles.ReadFile("migrations/029_p2_scopes_and_point_codes." + dialect + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range []string{"allowed_scopes VARCHAR(512) NOT NULL DEFAULT ''", "PRIMARY KEY (code_hash, user_id)", "ON DELETE CASCADE", "point_codes_created_idx"} {
			if !strings.Contains(string(source), fragment) {
				t.Errorf("%s is missing %q", dialect, fragment)
			}
		}
	}
}

func TestSchema30EmailChangeDDL(t *testing.T) {
	if CurrentSchemaVersion < 30 {
		t.Fatalf("schema version = %d, want >= 30", CurrentSchemaVersion)
	}
	for _, dialect := range []string{"mysql", "postgres"} {
		source, err := migrationFiles.ReadFile("migrations/030_email_change_requests." + dialect + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range []string{"CREATE TABLE IF NOT EXISTS email_change_requests", "new_email_key VARCHAR(254)", "token_hash CHAR(64)", "email_change_requests_expiry_idx", "ON DELETE CASCADE"} {
			if !strings.Contains(string(source), fragment) {
				t.Errorf("%s is missing %q", dialect, fragment)
			}
		}
	}
}

func TestSchema31SecuritySessionsPasskeysDDL(t *testing.T) {
	if CurrentSchemaVersion < 31 {
		t.Fatalf("schema version = %d, want >= 31", CurrentSchemaVersion)
	}
	for _, dialect := range []string{"mysql", "postgres"} {
		source, err := migrationFiles.ReadFile("migrations/031_security_sessions_passkeys." + dialect + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range []string{
			"CREATE TABLE IF NOT EXISTS user_passkeys",
			"CREATE TABLE IF NOT EXISTS user_security_preferences",
			"CREATE TABLE IF NOT EXISTS auth_challenges",
			"ALTER TABLE web_sessions ADD COLUMN login_method",
			"ALTER TABLE game_tokens ADD COLUMN last_used_at",
			"ALTER TABLE email_change_requests ADD COLUMN stage",
			"CREATE INDEX texture_records_file_hash_idx ON texture_records(file_hash)",
			"CREATE INDEX web_sessions_user_expires_idx ON web_sessions(user_id, expires_at)",
		} {
			if !strings.Contains(string(source), fragment) {
				t.Errorf("%s is missing %q", dialect, fragment)
			}
		}
	}
}

func TestSchema32V050DDL(t *testing.T) {
	if CurrentSchemaVersion != 32 {
		t.Fatalf("schema version = %d, want 32", CurrentSchemaVersion)
	}
	assertEmbeddedSchemasAgree(t, "032_v050_outfits_collections_themes")
	for _, dialect := range []string{"mysql", "postgres"} {
		source, err := migrationFiles.ReadFile("migrations/032_v050_outfits_collections_themes." + dialect + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range []string{
			"ALTER TABLE users ADD COLUMN created_at",
			"CREATE INDEX users_created_idx ON users(created_at)",
			"CREATE TABLE IF NOT EXISTS character_outfits",
			"CREATE TABLE IF NOT EXISTS texture_collections",
			"CREATE TABLE IF NOT EXISTS texture_collection_items",
			"CREATE TABLE IF NOT EXISTS custom_theme_packs",
			"CREATE TABLE IF NOT EXISTS custom_theme_pack_assets",
		} {
			if !strings.Contains(string(source), fragment) {
				t.Errorf("%s is missing %q", dialect, fragment)
			}
		}
	}
}

func assertEmbeddedSchemasAgree(t *testing.T, migration string) {
	t.Helper()
	mysql, err := migrationFiles.ReadFile("migrations/" + migration + ".mysql.sql")
	if err != nil {
		t.Fatal(err)
	}
	postgres, err := migrationFiles.ReadFile("migrations/" + migration + ".postgres.sql")
	if err != nil {
		t.Fatal(err)
	}
	mysqlOptions := regexp.MustCompile(` ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin`)
	ownerIndex := regexp.MustCompile(`,? KEY texture_records_owner\s*\(owner_id\)|CREATE INDEX IF NOT EXISTS texture_records_owner ON texture_records\(owner_id\);`)
	foreignKeyIndex := regexp.MustCompile(`CREATE INDEX IF NOT EXISTS (wardrobe_record_id_idx ON wardrobe\(record_id\)|characters_user_id_idx ON characters\(user_id\));`)
	oidcIndex := regexp.MustCompile(`, INDEX oidc_flow_expiry\(expires_at\)|CREATE INDEX IF NOT EXISTS oidc_flow_expiry ON oidc_flows\(expires_at\);`)
	extensionIndex := regexp.MustCompile(`, INDEX (webhook_due|plugin_event_due)\(state,next_at\)|CREATE INDEX IF NOT EXISTS (webhook_due|plugin_event_due) ON (webhook_deliveries|plugin_event_deliveries)\(state,next_at\);`)
	likesIndex := regexp.MustCompile(`, INDEX texture_likes_record_created_idx \(record_id, created_at\)|CREATE INDEX IF NOT EXISTS texture_likes_record_created_idx ON texture_likes\(record_id, created_at\);`)
	newIndexes := regexp.MustCompile(`, INDEX (user_notifications_user_(created|unread)_idx|minecraft_flow_expiry)\([^)]*\)|CREATE INDEX IF NOT EXISTS (user_notifications_user_(created|unread)_idx|minecraft_flow_expiry) ON (user_notifications|minecraft_flows)\([^)]*\);`)
	pointCodeIndex := regexp.MustCompile(`, INDEX point_codes_created_idx\(created_at, code_hash\)|CREATE INDEX IF NOT EXISTS point_codes_created_idx ON point_codes\(created_at, code_hash\);`)
	emailChangeIndex := regexp.MustCompile(`, INDEX email_change_requests_expiry_idx\(expires_at\)|CREATE INDEX IF NOT EXISTS email_change_requests_expiry_idx ON email_change_requests\(expires_at\);`)
	normalize := func(source string) string {
		// Compare DDL here; dialect-specific backfill/upsert behavior is tested against both databases.
		source = strings.SplitN(migrationSQL(source), "INSERT INTO", 2)[0]
		source = strings.Join(strings.Fields(source), " ")
		source = strings.ReplaceAll(source, ` COLLATE "C"`, "")
		// PostgreSQL TEXT and MySQL LONGTEXT both preserve long legacy reasons.
		if migration == "009_legacy_reports" {
			source = strings.ReplaceAll(source, "LONGTEXT", "TEXT")
		}
		// PostgreSQL TEXT and MySQL MEDIUMTEXT both support large audit details.
		if migration == "019_admin_event_changes" || migration == "032_v050_outfits_collections_themes" {
			source = strings.ReplaceAll(source, "MEDIUMTEXT", "TEXT")
		}
		// Both forms widen the refresh credential column while retaining NOT NULL.
		if migration == "021_oauth_extensions" {
			source = strings.ReplaceAll(source, "MODIFY COLUMN credential_hash TEXT NOT NULL", "ALTER COLUMN credential_hash TYPE TEXT")
		}
		if migration == "023_theme_assets" {
			source = strings.ReplaceAll(source, "MODIFY COLUMN value MEDIUMTEXT NOT NULL", "ALTER COLUMN value TYPE TEXT")
		}
		source = extensionIndex.ReplaceAllString(source, "")
		source = mysqlOptions.ReplaceAllString(source, "")
		source = ownerIndex.ReplaceAllString(source, "")
		// InnoDB creates these indexes for the foreign keys automatically.
		source = foreignKeyIndex.ReplaceAllString(source, "")
		// The same OIDC expiry index is declared inline on MySQL.
		source = oidcIndex.ReplaceAllString(source, "")
		// The same likes index is declared inline on MySQL.
		source = likesIndex.ReplaceAllString(source, "")
		source = newIndexes.ReplaceAllString(source, "")
		if migration == "029_p2_scopes_and_point_codes" {
			source = pointCodeIndex.ReplaceAllString(source, "")
			source = strings.ReplaceAll(source, " CHARACTER SET ascii COLLATE ascii_bin", "")
			source = strings.ReplaceAll(source, "ADD COLUMN IF NOT EXISTS", "ADD COLUMN")
		}
		if migration == "030_email_change_requests" {
			source = emailChangeIndex.ReplaceAllString(source, "")
		}
		return strings.Join(strings.Fields(source), " ")
	}
	if normalize(string(mysql)) != normalize(string(postgres)) {
		t.Fatal("MySQL and PostgreSQL schema definitions differ")
	}
	tables := []string{"ygg_join_sessions"}
	if migration == "020_extensions" {
		tables = []string{"plugin_data", "plugin_migrations", "webhook_subscriptions", "webhook_deliveries", "oauth_code_metadata", "oauth_refresh_tokens", "plugin_event_deliveries"}
	}
	if migration == "021_oauth_extensions" {
		tables = []string{"oauth_access_families", "oauth_refresh_metadata", "web_session_auth"}
	}
	if migration == "022_account_verification" {
		tables = nil
	}
	if migration == "023_theme_assets" {
		tables = nil
	}
	if migration == "024_storage_integrity" {
		tables = []string{"texture_file_integrity"}
	}
	if migration == "025_texture_likes" {
		tables = []string{"texture_likes"}
		if !strings.Contains(string(mysql), "DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin") {
			t.Error("texture_likes table must match the referenced record ID collation")
		}
	}
	if migration == "026_user_limits_and_texture_dates" {
		tables = nil
		for _, fragment := range []string{"ALTER TABLE users ADD COLUMN character_limit", "ALTER TABLE texture_records ADD COLUMN created_at", "CREATE INDEX texture_records_created_idx"} {
			if !strings.Contains(string(mysql), fragment) || !strings.Contains(string(postgres), fragment) {
				t.Errorf("missing schema 26 DDL %q", fragment)
			}
		}
	}
	if migration == "027_characters_user_index" {
		tables = nil
		if !strings.Contains(string(postgres), "CREATE INDEX IF NOT EXISTS characters_user_id_idx ON characters(user_id);") {
			t.Error("missing PostgreSQL character owner index")
		}
	}
	if migration == "028_notifications_and_minecraft_verification" {
		tables = []string{"user_notifications", "minecraft_verifications", "minecraft_flows"}
		for _, index := range []struct{ name, table, columns string }{
			{"user_notifications_user_created_idx", "user_notifications", "(user_id, created_at, notification_id)"},
			{"user_notifications_user_unread_idx", "user_notifications", "(user_id, read_at)"},
			{"minecraft_flow_expiry", "minecraft_flows", "(expires_at)"},
		} {
			if !strings.Contains(string(mysql), "INDEX "+index.name+index.columns) || !strings.Contains(string(postgres), "INDEX IF NOT EXISTS "+index.name+" ON "+index.table+index.columns) {
				t.Errorf("missing schema 28 index %s", index.name)
			}
		}
	}
	if migration == "029_p2_scopes_and_point_codes" {
		tables = []string{"point_codes", "point_code_redemptions"}
	}
	if migration == "030_email_change_requests" {
		tables = []string{"email_change_requests"}
	}
	if migration == "031_security_sessions_passkeys" {
		tables = []string{"user_passkeys", "user_security_preferences", "auth_challenges"}
	}
	if migration == "032_v050_outfits_collections_themes" {
		tables = []string{"character_outfits", "texture_collections", "texture_collection_items", "custom_theme_packs", "custom_theme_pack_assets"}
	}
	if migration == "019_admin_event_changes" {
		tables = []string{"admin_event_changes"}
	}
	if migration == "017_account_integrations" {
		tables = []string{"oauth_clients", "oauth_codes", "oauth_tokens", "external_identities"}
	}
	if migration == "018_content_review" {
		tables = []string{"texture_metadata"}
		if !strings.Contains(string(mysql), "DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin") {
			t.Error("content metadata table must match the referenced record ID collation")
		}
	}
	if migration == "016_totp" {
		tables = []string{"user_totp", "user_totp_recovery"}
	}
	if migration == "015_oidc" {
		tables = []string{"oidc_identities", "oidc_flows"}
		if !strings.Contains(string(mysql), "INDEX oidc_flow_expiry(expires_at)") || !strings.Contains(string(postgres), "INDEX IF NOT EXISTS oidc_flow_expiry ON oidc_flows(expires_at)") {
			t.Error("missing OIDC expiry index")
		}
	}
	if migration == "011_site_notices" {
		tables = []string{"site_notices"}
	}
	if migration == "012_plugins" {
		tables = []string{"plugins"}
	}
	if migration == "013_invitation_export" {
		tables = nil
		if !strings.Contains(string(mysql), "ALTER TABLE invitation_codes") || !strings.Contains(string(postgres), "ALTER TABLE invitation_codes") {
			t.Errorf("missing invitation_codes upgrade")
		}
	}
	if migration == "014_homepage_blocks" {
		tables = nil
		if !strings.Contains(string(mysql), "homepage_blocks") || !strings.Contains(string(postgres), "homepage_blocks") {
			t.Errorf("missing homepage blocks default")
		}
	}
	if migration == "010_user_profiles" {
		tables = []string{"user_profiles"}
	}
	if migration == "009_legacy_reports" {
		tables = []string{"legacy_reports"}
	}
	if migration == "008_points" {
		tables = []string{"point_entries"}
	}
	if migration == "007_reports" {
		tables = []string{"reports"}
	}
	if migration == "006_admin_events" {
		tables = []string{"admin_events"}
	}
	if migration == "005_account_access" {
		tables = []string{"account_states", "account_tokens", "invitation_codes"}
	}
	if migration == "004_wardrobe" {
		tables = []string{"wardrobe"}
	}
	if migration == "003_texture_records" {
		tables = []string{"texture_records"}
	}
	if migration == "001_initial" {
		tables = []string{"users", "characters", "textures", "settings", "web_sessions", "game_tokens", "migration_state"}
	}
	for _, table := range tables {
		if !strings.Contains(string(mysql), "CREATE TABLE IF NOT EXISTS "+table+" (") {
			t.Errorf("missing retryable table creation for %s", table)
		}
	}
	if strings.Contains(string(mysql), "AUTO_INCREMENT") || strings.Contains(string(postgres), "SERIAL") {
		t.Fatal("source IDs must be retained without automatic allocation")
	}
}
