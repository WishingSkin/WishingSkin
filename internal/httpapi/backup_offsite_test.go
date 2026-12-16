package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/backup"
	blob "github.com/WishingSkin/WishingSkin/pkg/storage"
)

type memoryOffsiteStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newMemoryOffsiteStore() *memoryOffsiteStore {
	return &memoryOffsiteStore{objects: map[string][]byte{}}
}

func (m *memoryOffsiteStore) Put(_ context.Context, key, _ string, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = data
	return nil
}

func (m *memoryOffsiteStore) PutFile(ctx context.Context, key, contentType, filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	return m.Put(ctx, key, contentType, bytes.NewReader(data))
}

func (m *memoryOffsiteStore) Open(_ context.Context, key string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.objects[key]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (m *memoryOffsiteStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

func (m *memoryOffsiteStore) ListPrefix(_ context.Context, subPrefix string, limit int) ([]blob.ObjectInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []blob.ObjectInfo{}
	for k, v := range m.objects {
		if subPrefix != "" && !strings.HasPrefix(k, subPrefix) {
			continue
		}
		out = append(out, blob.ObjectInfo{Key: k, Bytes: int64(len(v)), ModifiedAt: time.Now()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func TestNormalizeOffsitePrefix(t *testing.T) {
	cases := map[string]string{
		"":              "backups",
		"///":           "backups",
		"  /site/bak/ ": "site/bak",
		"ws-prod":       "ws-prod",
	}
	for in, want := range cases {
		if got := normalizeOffsitePrefix(in); got != want {
			t.Fatalf("normalizeOffsitePrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPruneOffsiteBackupsRetention(t *testing.T) {
	store := newMemoryOffsiteStore()
	keys := []string{
		"wishingskin-backup-20260101T010000Z-aaaa1111.tar.gz",
		"wishingskin-backup-20260102T010000Z-bbbb2222.tar.gz",
		"wishingskin-backup-20260103T010000Z-cccc3333.tar.gz.wsenc",
		"unrelated-file.txt",
	}
	for _, k := range keys {
		store.objects[k] = []byte("archive:" + k)
		if strings.HasPrefix(k, "wishingskin-backup-") {
			store.objects[k+".sha256"] = []byte("sum  " + k + "\n")
		}
	}

	s := &Server{}
	newest := "wishingskin-backup-20260103T010000Z-cccc3333.tar.gz.wsenc"
	if err := s.pruneOffsiteBackups(context.Background(), store, 2, newest); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.objects["wishingskin-backup-20260101T010000Z-aaaa1111.tar.gz"]; ok {
		t.Fatal("expected oldest offsite archive to be pruned")
	}
	if _, ok := store.objects["wishingskin-backup-20260101T010000Z-aaaa1111.tar.gz.sha256"]; ok {
		t.Fatal("expected oldest offsite archive sha256 sidecar to be pruned")
	}
	if _, ok := store.objects["wishingskin-backup-20260102T010000Z-bbbb2222.tar.gz"]; !ok {
		t.Fatal("expected second newest archive to be kept")
	}
	if _, ok := store.objects[newest]; !ok {
		t.Fatal("expected newest archive to be kept")
	}
	if _, ok := store.objects["unrelated-file.txt"]; !ok {
		t.Fatal("expected unmanaged remote file to stay untouched")
	}
}

func TestOffsiteBackupSyncAndIntegrationBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			offsite := newMemoryOffsiteStore()
			f.app.offsiteStoreOverride = offsite

			backupRoot := t.TempDir()
			webStatus(t, f.call(3, "PATCH", "/api/admin/operations", map[string]any{
				"backup": map[string]any{"enabled": false, "directory": backupRoot, "time": "03:00", "timezone": "UTC", "keep": 0},
				"cdn":    map[string]any{"enabled": false, "baseUrl": "", "maxAge": 60},
				"quota":  map[string]any{"accountLimitBytes": 0, "siteLimitBytes": 0},
			}), 204)

			backupID := "wishingskin-backup-20261216T030000Z-1234abcd"
			backupSubdir := filepath.Join(backupRoot, backupID)
			if _, err := backup.Export(context.Background(), f.db, f.app.cfg.TextureDir, backupSubdir); err != nil {
				t.Fatal(err)
			}

			// Non-admin rejected; invalid offsite S3 rejected
			webStatus(t, f.call(1, "GET", "/api/admin/backups/offsite", nil), 403)
			webStatus(t, f.call(3, "PATCH", "/api/admin/backups/offsite", map[string]any{
				"enabled": true,
				"mode":    "custom_s3",
			}), 400)

			// Save encrypted custom S3 offsite config & check GET redacts credentials
			webStatus(t, f.call(3, "PATCH", "/api/admin/backups/offsite", map[string]any{
				"enabled":    true,
				"mode":       "custom_s3",
				"endpoint":   "https://s3.example.test",
				"bucket":     "ws-offsite",
				"region":     "us-east-1",
				"prefix":     "prod/backups",
				"keepRemote": 2,
				"encrypt":    true,
				"accessKey":  "ak-test",
				"secretKey":  "sk-secret-test",
				"passphrase": "offsite-test-passphrase",
			}), 200)

			getResp := f.call(3, "GET", "/api/admin/backups/offsite", nil)
			webStatus(t, getResp, 200)
			if strings.Contains(getResp.Body.String(), "sk-secret-test") || strings.Contains(getResp.Body.String(), "offsite-test-passphrase") {
				t.Fatal("offsite secret leaked in GET response")
			}
			if !strings.Contains(getResp.Body.String(), `"credentialsConfigured":true`) || !strings.Contains(getResp.Body.String(), `"passphraseConfigured":true`) {
				t.Fatalf("expected configured flags in GET response: %s", getResp.Body.String())
			}

			webStatus(t, f.call(3, "POST", "/api/admin/backups/offsite/test", map[string]any{}), 200)

			// Seed an older remote entry to exercise retention during manual sync
			offsite.objects["wishingskin-backup-20260101T000000Z-00000001.tar.gz"] = []byte("old-1")
			offsite.objects["wishingskin-backup-20260102T000000Z-00000002.tar.gz"] = []byte("old-2")

			syncResp := f.call(3, "POST", "/api/admin/backups/"+backupID+"/sync-offsite", map[string]any{})
			webStatus(t, syncResp, 200)
			var syncRes struct {
				Synced    bool   `json:"synced"`
				Key       string `json:"key"`
				Encrypted bool   `json:"encrypted"`
			}
			if err := json.Unmarshal(syncResp.Body.Bytes(), &syncRes); err != nil || !syncRes.Synced || !syncRes.Encrypted || !strings.HasSuffix(syncRes.Key, ".tar.gz.wsenc") {
				t.Fatalf("unexpected offsite sync result: %s (%v)", syncResp.Body.String(), err)
			}

			fileKey := backupID + ".tar.gz.wsenc"
			rawEnc, ok := offsite.objects[fileKey]
			if !ok {
				t.Fatalf("missing uploaded encrypted archive %s", fileKey)
			}
			if _, ok := offsite.objects[fileKey+".sha256"]; !ok {
				t.Fatalf("missing checksum sidecar %s.sha256", fileKey)
			}
			if _, ok := offsite.objects["wishingskin-backup-20260101T000000Z-00000001.tar.gz"]; ok {
				t.Fatal("oldest remote archive should have been pruned when keepRemote=2")
			}

			// Decrypt downloaded offsite archive and verify backup manifest
			tmpEnc := filepath.Join(t.TempDir(), fileKey)
			if err := os.WriteFile(tmpEnc, rawEnc, 0600); err != nil {
				t.Fatal(err)
			}
			unpacked := filepath.Join(t.TempDir(), "restored")
			if err := backup.UnpackArchive(tmpEnc, unpacked, "offsite-test-passphrase"); err != nil {
				t.Fatalf("UnpackArchive failed on synced offsite archive: %v", err)
			}
			if _, err := backup.Verify(context.Background(), unpacked); err != nil {
				t.Fatalf("backup.Verify failed after unpacking offsite archive: %v", err)
			}

			// Also verify GET /api/integration serverIntegration block
			req := httptest.NewRequest(http.MethodGet, "http://example.test/api/integration", nil)
			w := httptest.NewRecorder()
			f.app.ServeHTTP(w, req)
			webStatus(t, w, 200)
			var intResp struct {
				ServerIntegration struct {
					YggdrasilURL             string            `json:"yggdrasilUrl"`
					JVMFlag                  string            `json:"jvmFlag"`
					AuthlibInjectorDownloads map[string]string `json:"authlibInjectorDownloads"`
				} `json:"serverIntegration"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &intResp); err != nil {
				t.Fatal(err)
			}
			if intResp.ServerIntegration.YggdrasilURL != "http://example.test/api/yggdrasil/" ||
				!strings.Contains(intResp.ServerIntegration.JVMFlag, "-javaagent:/path/to/authlib-injector.jar=http://example.test/api/yggdrasil/") ||
				intResp.ServerIntegration.AuthlibInjectorDownloads["mirrorLatestJson"] == "" {
				t.Fatalf("unexpected serverIntegration payload: %+v", intResp.ServerIntegration)
			}
		})
	}
}
