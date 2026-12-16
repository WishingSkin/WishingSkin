package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/backup"
	"github.com/WishingSkin/WishingSkin/internal/securebox"
	localstorage "github.com/WishingSkin/WishingSkin/internal/storage"
	"github.com/WishingSkin/WishingSkin/internal/store"
	sdk "github.com/WishingSkin/WishingSkin/pkg/plugin"
	blob "github.com/WishingSkin/WishingSkin/pkg/storage"
)

const backupOffsitePurpose = "wishingskin:backup-offsite:v1"

var (
	offsitePrefixPattern = regexp.MustCompile(`^[a-zA-Z0-9/_-]{1,128}$`)
	managedArchiveName   = regexp.MustCompile(`^(wishingskin-backup-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{8})\.tar\.gz(\.wsenc)?$`)
)

type backupOffsiteConfig struct {
	Enabled    bool   `json:"enabled"`
	Mode       string `json:"mode"`
	Endpoint   string `json:"endpoint"`
	Bucket     string `json:"bucket"`
	Region     string `json:"region"`
	Prefix     string `json:"prefix"`
	KeepRemote int    `json:"keepRemote"`
	Encrypt    bool   `json:"encrypt"`
	AccessKey  string `json:"accessKey,omitempty"`
	SecretKey  string `json:"secretKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

type fileUploadStore interface {
	PutFile(ctx context.Context, key, contentType, filePath string) error
}

type prefixListStore interface {
	ListPrefix(ctx context.Context, subPrefix string, limit int) ([]blob.ObjectInfo, error)
}

func defaultBackupOffsiteConfig() backupOffsiteConfig {
	return backupOffsiteConfig{
		Mode:   "reuse_object_storage",
		Region: "us-east-1",
		Prefix: "backups",
	}
}

func normalizeOffsitePrefix(raw string) string {
	cleaned := strings.Trim(strings.TrimSpace(raw), "/")
	if cleaned == "" {
		return "backups"
	}
	return cleaned
}

func (a *Server) backupOffsiteSettings(ctx context.Context) (backupOffsiteConfig, bool, error) {
	cfg := defaultBackupOffsiteConfig()
	var sealed string
	saved, err := a.readSetting(ctx, "backup_offsite_config", &sealed)
	if err != nil {
		return cfg, false, err
	}
	if !saved || sealed == "" {
		return cfg, false, nil
	}
	if len(a.cfg.SettingsKey) != 32 {
		return cfg, true, errors.New("settings key unavailable")
	}
	plain, err := securebox.Open(a.cfg.SettingsKey, sealed, backupOffsitePurpose)
	if err != nil {
		return cfg, true, err
	}
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return cfg, true, err
	}
	if cfg.Mode != "custom_s3" && cfg.Mode != "reuse_object_storage" {
		cfg.Mode = "reuse_object_storage"
	}
	cfg.Prefix = normalizeOffsitePrefix(cfg.Prefix)
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	return cfg, true, nil
}

func (a *Server) adminBackupOffsite(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	cfg, _, err := a.backupOffsiteSettings(r.Context())
	if err != nil {
		failure(w, 503, "暂时无法读取异地备份配置")
		return
	}
	objCfg, objSealed, _ := a.objectStorageSettings(r.Context())
	objAvailable := objSealed != "" && objCfg.AccessKey != "" && objCfg.SecretKey != "" && localstorage.ValidateS3(objCfg) == nil
	credsConfigured := cfg.AccessKey != "" && cfg.SecretKey != ""
	passConfigured := cfg.Passphrase != ""
	cfg.AccessKey = ""
	cfg.SecretKey = ""
	cfg.Passphrase = ""
	respond(w, 200, map[string]any{
		"config":                cfg,
		"credentialsConfigured": credsConfigured,
		"passphraseConfigured":  passConfigured,
		"objectStorageReady":    objAvailable,
	})
}

func (a *Server) updateBackupOffsite(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	if len(a.cfg.SettingsKey) != 32 {
		failure(w, 503, "站点设置密钥不可用")
		return
	}
	var body backupOffsiteConfig
	if !decode(w, r, &body) {
		return
	}
	previous, _, err := a.backupOffsiteSettings(r.Context())
	if err != nil {
		failure(w, 503, "暂时无法读取异地备份配置")
		return
	}
	body.Mode = strings.TrimSpace(body.Mode)
	if body.Mode == "" {
		body.Mode = "reuse_object_storage"
	}
	if body.Mode != "reuse_object_storage" && body.Mode != "custom_s3" {
		failure(w, 400, "不支持的异地存储模式")
		return
	}
	body.Prefix = normalizeOffsitePrefix(body.Prefix)
	if !offsitePrefixPattern.MatchString(body.Prefix) {
		failure(w, 400, "远端存储前缀格式无效")
		return
	}
	if body.KeepRemote < 0 || body.KeepRemote > 1000 {
		failure(w, 400, "远端保留份数须为 0 至 1000")
		return
	}
	body.Endpoint = strings.TrimRight(strings.TrimSpace(body.Endpoint), "/")
	body.Bucket = strings.TrimSpace(body.Bucket)
	body.Region = strings.TrimSpace(body.Region)
	if body.Region == "" {
		body.Region = "us-east-1"
	}
	if body.AccessKey == "" {
		body.AccessKey = previous.AccessKey
	}
	if body.SecretKey == "" {
		body.SecretKey = previous.SecretKey
	}
	if body.Passphrase == "" {
		body.Passphrase = previous.Passphrase
	}
	if body.Encrypt && body.Enabled {
		if len(body.Passphrase) < 8 || len(body.Passphrase) > 256 {
			failure(w, 400, "启用归档加密时，请设置 8 至 256 位加密口令")
			return
		}
	} else if body.Passphrase != "" && (len(body.Passphrase) < 8 || len(body.Passphrase) > 256) {
		failure(w, 400, "归档加密口令须为 8 至 256 个字符")
		return
	}
	if body.Mode == "custom_s3" && (body.Enabled || body.Endpoint != "" || body.Bucket != "") {
		if localstorage.ValidateS3(localstorage.S3Options{
			Endpoint:  body.Endpoint,
			Bucket:    body.Bucket,
			Region:    body.Region,
			Prefix:    body.Prefix,
			AccessKey: body.AccessKey,
			SecretKey: body.SecretKey,
		}) != nil {
			failure(w, 400, "请填写有效的 S3 地址、存储桶和访问凭据")
			return
		}
	}
	if body.Mode == "reuse_object_storage" && body.Enabled {
		objCfg, objSealed, err := a.objectStorageSettings(r.Context())
		if err != nil || objSealed == "" || localstorage.ValidateS3(objCfg) != nil {
			failure(w, 400, "对象存储 S3 尚未配置或配置无效，请先配置对象存储或切换为独立 S3")
			return
		}
	}

	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	a.auditJSON(r.Context(), "backupOffsite",
		map[string]any{"enabled": previous.Enabled, "mode": previous.Mode, "endpoint": previous.Endpoint, "bucket": previous.Bucket, "prefix": previous.Prefix, "keepRemote": previous.KeepRemote, "encrypt": previous.Encrypt},
		map[string]any{"enabled": body.Enabled, "mode": body.Mode, "endpoint": body.Endpoint, "bucket": body.Bucket, "prefix": body.Prefix, "keepRemote": body.KeepRemote, "encrypt": body.Encrypt},
	)
	if previous.AccessKey != body.AccessKey || previous.SecretKey != body.SecretKey {
		store.CaptureAdminChange(r.Context(), "backupOffsite.credentials", "", "凭据已更新")
	}
	if previous.Passphrase != body.Passphrase {
		store.CaptureAdminChange(r.Context(), "backupOffsite.passphrase", "", "加密口令已更新")
	}
	raw, err := json.Marshal(body)
	var sealed string
	if err == nil {
		sealed, err = securebox.Seal(a.cfg.SettingsKey, string(raw), backupOffsitePurpose)
	}
	if err == nil {
		err = a.putSetting(r.Context(), tx, "backup_offsite_config", sealed)
	}
	if err == nil {
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "settings.backup_offsite", "site", "backup-offsite")
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "暂时无法保存异地备份配置")
		return
	}
	respond(w, 200, map[string]bool{"saved": true})
}

func (a *Server) offsiteBlobStore(ctx context.Context, cfg backupOffsiteConfig) (blob.BlobStore, string, error) {
	prefix := normalizeOffsitePrefix(cfg.Prefix)
	if a.offsiteStoreOverride != nil {
		return a.offsiteStoreOverride, prefix, nil
	}
	var opts localstorage.S3Options
	if cfg.Mode == "reuse_object_storage" {
		objOpts, sealed, err := a.objectStorageSettings(ctx)
		if err != nil || sealed == "" {
			return nil, "", errors.New("object storage not configured")
		}
		opts = objOpts
		opts.Prefix = prefix
	} else {
		opts = localstorage.S3Options{
			Endpoint:  cfg.Endpoint,
			Bucket:    cfg.Bucket,
			Region:    cfg.Region,
			Prefix:    prefix,
			AccessKey: cfg.AccessKey,
			SecretKey: cfg.SecretKey,
		}
	}
	s3Store, err := localstorage.NewS3(opts)
	if err != nil {
		return nil, "", err
	}
	return s3Store, prefix, nil
}

func (a *Server) testBackupOffsite(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRequest(w, r); !ok {
		return
	}
	cfg, _, err := a.backupOffsiteSettings(r.Context())
	if err != nil {
		failure(w, 503, "暂时无法读取异地备份配置")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	provider, _, err := a.offsiteBlobStore(ctx, cfg)
	if err != nil {
		failure(w, 400, "异地 S3 配置无效或尚未完善")
		return
	}
	if lister, ok := provider.(prefixListStore); ok {
		if _, err := lister.ListPrefix(ctx, "", 5); err != nil {
			failure(w, 502, "无法连接至异地 S3 存储桶，请检查地址、凭据与网络权限")
			return
		}
	} else if inv, ok := provider.(blob.InventoryStore); ok {
		if _, err := inv.List(ctx, "", 5); err != nil {
			failure(w, 502, "无法连接至异地 S3 存储桶")
			return
		}
	}
	respond(w, 200, map[string]any{"ok": true, "message": "异地 S3 存储桶连接测试通过"})
}

func (a *Server) syncBackupOffsiteEntry(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	path, err := a.selectedBackup(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, 404, "备份不存在")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	key, encrypted, err := a.syncBackupOffsite(ctx, path)
	if err != nil {
		failure(w, 502, "同步备份至异地存储失败，请检查配置与网络连接")
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if ok {
		_ = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "backup.offsite.sync", "site", filepath.Base(path))
		_ = tx.Commit()
		_ = tx.Rollback()
	}
	respond(w, 200, map[string]any{"synced": true, "key": key, "encrypted": encrypted})
}

func (a *Server) syncBackupOffsite(ctx context.Context, backupDir string) (string, bool, error) {
	cfg, _, err := a.backupOffsiteSettings(ctx)
	if err != nil {
		return "", false, err
	}
	if _, err := backup.Verify(ctx, backupDir); err != nil {
		return "", false, err
	}
	provider, prefix, err := a.offsiteBlobStore(ctx, cfg)
	if err != nil {
		return "", false, err
	}
	passphrase := ""
	if cfg.Encrypt {
		if len(cfg.Passphrase) < 8 {
			return "", false, errors.New("offsite encryption passphrase unavailable")
		}
		passphrase = cfg.Passphrase
	}

	tmp, err := os.CreateTemp("", "wishingskin-offsite-*.archive")
	if err != nil {
		return "", false, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	meta, err := backup.PackArchive(backupDir, tmpPath, passphrase)
	if err != nil {
		return "", false, err
	}

	backupID := filepath.Base(backupDir)
	ext := ".tar.gz"
	contentType := "application/gzip"
	if meta.Encrypted {
		ext = ".tar.gz.wsenc"
		contentType = "application/octet-stream"
	}
	fileKey := backupID + ext
	checksumKey := fileKey + ".sha256"

	if uploader, ok := provider.(fileUploadStore); ok {
		err = uploader.PutFile(ctx, fileKey, contentType, tmpPath)
	} else {
		f, openErr := os.Open(tmpPath)
		if openErr != nil {
			return "", false, openErr
		}
		err = provider.Put(ctx, fileKey, contentType, f)
		_ = f.Close()
	}
	if err != nil {
		return "", false, err
	}

	checksumBody := fmt.Sprintf("%s  %s\n", meta.SHA256, fileKey)
	if err := provider.Put(ctx, checksumKey, "text/plain; charset=utf-8", bytes.NewBufferString(checksumBody)); err != nil {
		return "", false, err
	}

	if cfg.KeepRemote > 0 {
		_ = a.pruneOffsiteBackups(ctx, provider, cfg.KeepRemote, fileKey)
	}
	return prefix + "/" + fileKey, meta.Encrypted, nil
}

func (a *Server) pruneOffsiteBackups(ctx context.Context, provider blob.BlobStore, keep int, newestKey string) error {
	if keep <= 0 {
		return nil
	}
	var objects []blob.ObjectInfo
	if lister, ok := provider.(prefixListStore); ok {
		var err error
		objects, err = lister.ListPrefix(ctx, "", 1000)
		if err != nil {
			return err
		}
	} else if inv, ok := provider.(blob.InventoryStore); ok {
		page, err := inv.List(ctx, "", 1000)
		if err != nil {
			return err
		}
		objects = page.Objects
	} else {
		return nil
	}

	type remoteBackup struct {
		key string
		id  string
	}
	items := []remoteBackup{}
	seen := map[string]bool{}
	for _, obj := range objects {
		m := managedArchiveName.FindStringSubmatch(obj.Key)
		if len(m) < 2 {
			continue
		}
		if !seen[obj.Key] {
			seen[obj.Key] = true
			items = append(items, remoteBackup{key: obj.Key, id: m[1]})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].id != items[j].id {
			return items[i].id > items[j].id
		}
		return items[i].key > items[j].key
	})
	kept := 0
	for _, item := range items {
		if item.key == newestKey {
			kept++
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		_ = provider.Delete(ctx, item.key)
		_ = provider.Delete(ctx, item.key+".sha256")
	}
	return nil
}

func (a *Server) emitBackupWebhookEvent(ctx context.Context, job operationStatus) {
	name := "backup.completed"
	if job.State == "failed" {
		name = "backup.failed"
	}
	resourceID := filepath.Base(job.Destination)
	if resourceID == "" || resourceID == "." {
		resourceID = job.ID
	}
	if job.OffsiteKey != "" {
		resourceID = resourceID + ":" + job.OffsiteKey
	} else if job.OffsiteState != "" && job.OffsiteState != "disabled" {
		resourceID = resourceID + ":" + job.OffsiteState
	}
	_ = a.queueExtensionEvent(ctx, sdk.Event{
		Name:       name,
		ResourceID: resourceID,
	})
}
