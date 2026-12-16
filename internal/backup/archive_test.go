package backup

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestPackAndUnpackArchiveRoundTrip(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "files"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte(`{"schemaVersion":31}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "files", "abcd"), []byte("png-payload"), 0600); err != nil {
		t.Fatal(err)
	}

	plainArchive := filepath.Join(t.TempDir(), "backup.tar.gz")
	meta, err := PackArchive(src, plainArchive, "")
	if err != nil || meta.Encrypted || meta.SHA256 == "" || meta.Bytes == 0 {
		t.Fatalf("plain pack failed: meta=%+v err=%v", meta, err)
	}
	plainOut := filepath.Join(t.TempDir(), "restored-plain")
	if err := UnpackArchive(plainArchive, plainOut, ""); err != nil {
		t.Fatalf("plain unpack failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(plainOut, "files", "abcd"))
	if err != nil || string(got) != "png-payload" {
		t.Fatalf("unexpected plain restored content: %q (%v)", string(got), err)
	}

	encArchive := filepath.Join(t.TempDir(), "backup.tar.gz.wsenc")
	encMeta, err := PackArchive(src, encArchive, "correct-horse-battery-staple")
	if err != nil || !encMeta.Encrypted || encMeta.SHA256 == "" || encMeta.Bytes == 0 {
		t.Fatalf("encrypted pack failed: meta=%+v err=%v", encMeta, err)
	}

	if err := UnpackArchive(encArchive, filepath.Join(t.TempDir(), "wrong-pass"), "wrong-passphrase"); err == nil {
		t.Fatal("wrong passphrase succeeded")
	}

	encOut := filepath.Join(t.TempDir(), "restored-enc")
	if err := UnpackArchive(encArchive, encOut, "correct-horse-battery-staple"); err != nil {
		t.Fatalf("encrypted unpack failed: %v", err)
	}
	got, err = os.ReadFile(filepath.Join(encOut, "manifest.json"))
	if err != nil || string(got) != `{"schemaVersion":31}` {
		t.Fatalf("unexpected encrypted restored manifest: %q (%v)", string(got), err)
	}

	raw, err := os.ReadFile(encArchive)
	if err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte(nil), raw...)
	tampered[len(tampered)-5] ^= 0xff
	tamperedFile := filepath.Join(t.TempDir(), "tampered.wsenc")
	if err := os.WriteFile(tamperedFile, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	if err := UnpackArchive(tamperedFile, filepath.Join(t.TempDir(), "tampered-out"), "correct-horse-battery-staple"); err == nil {
		t.Fatal("tampered encrypted archive succeeded")
	}
}

func TestUnpackArchiveRejectsTraversal(t *testing.T) {
	badTar := filepath.Join(t.TempDir(), "bad.tar.gz")
	f, err := os.Create(badTar)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	payload := []byte("evil")
	if err := tw.WriteHeader(&tar.Header{Name: "../escape.txt", Mode: 0600, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	if err := UnpackArchive(badTar, filepath.Join(t.TempDir(), "dst"), ""); err == nil {
		t.Fatal("traversal archive was accepted")
	}
}
