package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	archiveMagic      = "WSENC1\x00\x00"
	archiveChunkBytes = 64 * 1024
	archiveSaltBytes  = 16
	archiveNoncePref  = 8
	maxArchiveEntries = 500000
	maxArchiveFile    = 256 << 20
)

type ArchiveMeta struct {
	SHA256    string `json:"sha256"`
	Bytes     int64  `json:"bytes"`
	Encrypted bool   `json:"encrypted"`
}

func deriveArchiveKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, 2, 64*1024, 1, 32)
}

func chunkNonce(prefix []byte, index uint32) []byte {
	var nonce [12]byte
	copy(nonce[:archiveNoncePref], prefix[:archiveNoncePref])
	binary.BigEndian.PutUint32(nonce[archiveNoncePref:], index)
	return nonce[:]
}

func chunkAAD(index uint32, final bool) []byte {
	var aad [9]byte
	binary.BigEndian.PutUint32(aad[:4], index)
	if final {
		aad[8] = 1
	}
	return aad[:]
}

type chunkedEncryptWriter struct {
	w      io.Writer
	aead   cipher.AEAD
	prefix []byte
	buf    []byte
	index  uint32
	closed bool
}

func newChunkedEncryptWriter(w io.Writer, passphrase string) (*chunkedEncryptWriter, error) {
	salt := make([]byte, archiveSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	prefix := make([]byte, archiveNoncePref)
	if _, err := rand.Read(prefix); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(deriveArchiveKey(passphrase, salt))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write([]byte(archiveMagic)); err != nil {
		return nil, err
	}
	if _, err := w.Write(salt); err != nil {
		return nil, err
	}
	if _, err := w.Write(prefix); err != nil {
		return nil, err
	}
	return &chunkedEncryptWriter{w: w, aead: aead, prefix: prefix}, nil
}

func (c *chunkedEncryptWriter) flushBlock(plain []byte, final bool) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(plain)))
	if _, err := c.w.Write(hdr[:]); err != nil {
		return err
	}
	sealed := c.aead.Seal(nil, chunkNonce(c.prefix, c.index), plain, chunkAAD(c.index, final))
	if _, err := c.w.Write(sealed); err != nil {
		return err
	}
	c.index++
	return nil
}

func (c *chunkedEncryptWriter) Write(p []byte) (int, error) {
	if c.closed {
		return 0, errors.New("writer closed")
	}
	c.buf = append(c.buf, p...)
	for len(c.buf) >= archiveChunkBytes {
		if c.index == ^uint32(0) {
			return 0, errors.New("archive exceeds maximum encrypted chunk count")
		}
		if err := c.flushBlock(c.buf[:archiveChunkBytes], false); err != nil {
			return 0, err
		}
		c.buf = c.buf[archiveChunkBytes:]
	}
	return len(p), nil
}

func (c *chunkedEncryptWriter) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	if len(c.buf) > 0 {
		if err := c.flushBlock(c.buf, true); err != nil {
			return err
		}
		c.buf = nil
		return nil
	}
	return c.flushBlock(nil, true)
}

type countingWriter struct {
	w     io.Writer
	bytes int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.bytes += int64(n)
	return n, err
}

// PackArchive packages sourceDir into a deterministic tar.gz archive at dstFile.
// If passphrase is non-empty, the stream is wrapped in WSENC1 Argon2id + chunked AES-256-GCM.
func PackArchive(sourceDir, dstFile, passphrase string) (ArchiveMeta, error) {
	info, err := os.Stat(sourceDir)
	if err != nil || !info.IsDir() {
		return ArchiveMeta{}, errors.New("source backup directory unavailable")
	}
	var relFiles []string
	err = filepath.WalkDir(sourceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are not allowed in backup: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular file in backup: %s", path)
		}
		rel, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		relFiles = append(relFiles, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return ArchiveMeta{}, err
	}
	sort.Strings(relFiles)

	out, err := os.OpenFile(dstFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return ArchiveMeta{}, err
	}
	cleanup := true
	defer func() {
		_ = out.Close()
		if cleanup {
			_ = os.Remove(dstFile)
		}
	}()

	hasher := sha256.New()
	bufOut := bufio.NewWriterSize(out, 64*1024)
	cw := &countingWriter{w: io.MultiWriter(bufOut, hasher)}

	var sink io.WriteCloser
	encrypted := passphrase != ""
	if encrypted {
		enc, err := newChunkedEncryptWriter(cw, passphrase)
		if err != nil {
			return ArchiveMeta{}, err
		}
		sink = enc
	} else {
		sink = nopWriteCloser{cw}
	}

	gz := gzip.NewWriter(sink)
	tw := tar.NewWriter(gz)

	for _, rel := range relFiles {
		full := filepath.Join(sourceDir, filepath.FromSlash(rel))
		st, err := os.Lstat(full)
		if err != nil || !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
			return ArchiveMeta{}, fmt.Errorf("invalid file during archive pack: %s", rel)
		}
		hdr := &tar.Header{
			Name:     rel,
			Mode:     0600,
			Size:     st.Size(),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return ArchiveMeta{}, err
		}
		f, err := os.Open(full)
		if err != nil {
			return ArchiveMeta{}, err
		}
		n, err := io.Copy(tw, io.LimitReader(f, st.Size()))
		_ = f.Close()
		if err != nil || n != st.Size() {
			return ArchiveMeta{}, fmt.Errorf("failed to archive file %s", rel)
		}
	}

	if err := tw.Close(); err != nil {
		return ArchiveMeta{}, err
	}
	if err := gz.Close(); err != nil {
		return ArchiveMeta{}, err
	}
	if err := sink.Close(); err != nil {
		return ArchiveMeta{}, err
	}
	if err := bufOut.Flush(); err != nil {
		return ArchiveMeta{}, err
	}
	if err := out.Sync(); err != nil {
		return ArchiveMeta{}, err
	}
	cleanup = false
	return ArchiveMeta{
		SHA256:    hex.EncodeToString(hasher.Sum(nil)),
		Bytes:     cw.bytes,
		Encrypted: encrypted,
	}, nil
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func openDecryptReader(r io.Reader, passphrase string) (io.Reader, error) {
	header := make([]byte, len(archiveMagic)+archiveSaltBytes+archiveNoncePref)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, errors.New("invalid encrypted archive header")
	}
	if string(header[:len(archiveMagic)]) != archiveMagic {
		return nil, errors.New("unsupported encrypted archive format")
	}
	if passphrase == "" {
		return nil, errors.New("passphrase required for encrypted backup archive")
	}
	salt := header[len(archiveMagic) : len(archiveMagic)+archiveSaltBytes]
	prefix := header[len(archiveMagic)+archiveSaltBytes:]
	block, err := aes.NewCipher(deriveArchiveKey(passphrase, salt))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	pr, pw := io.Pipe()
	go func() {
		var index uint32
		var lenBuf [4]byte
		for {
			if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
				_ = pw.CloseWithError(errors.New("truncated encrypted backup archive"))
				return
			}
			plainLen := binary.BigEndian.Uint32(lenBuf[:])
			if plainLen > archiveChunkBytes {
				_ = pw.CloseWithError(errors.New("invalid encrypted chunk size"))
				return
			}
			cipherBuf := make([]byte, int(plainLen)+aead.Overhead())
			if _, err := io.ReadFull(r, cipherBuf); err != nil {
				_ = pw.CloseWithError(errors.New("truncated encrypted backup chunk"))
				return
			}
			isLast := plainLen < archiveChunkBytes
			plain, err := aead.Open(nil, chunkNonce(prefix, index), cipherBuf, chunkAAD(index, isLast))
			if err != nil {
				// Also reject wrong passphrase or tampered bytes immediately.
				_ = pw.CloseWithError(errors.New("backup archive decryption failed (invalid passphrase or corrupted data)"))
				return
			}
			if len(plain) > 0 {
				if _, err := pw.Write(plain); err != nil {
					return
				}
			}
			if isLast {
				var extra [1]byte
				if n, err := r.Read(extra[:]); n > 0 || (err != nil && !errors.Is(err, io.EOF)) {
					_ = pw.CloseWithError(errors.New("unexpected trailing bytes in encrypted backup archive"))
					return
				}
				_ = pw.Close()
				return
			}
			index++
		}
	}()
	return pr, nil
}

// UnpackArchive extracts a tar.gz or WSENC1 encrypted backup archive into dstDir.
func UnpackArchive(srcFile, dstDir, passphrase string) error {
	if _, err := os.Stat(dstDir); err == nil {
		entries, err := os.ReadDir(dstDir)
		if err != nil || len(entries) > 0 {
			return errors.New("destination directory must be empty or not yet exist")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dstDir, 0700); err != nil {
		return err
	}

	f, err := os.Open(srcFile)
	if err != nil {
		return err
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, 64*1024)
	peek, err := br.Peek(len(archiveMagic))
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	var tarStream io.Reader = br
	if len(peek) == len(archiveMagic) && string(peek) == archiveMagic {
		tarStream, err = openDecryptReader(br, passphrase)
		if err != nil {
			return err
		}
	}

	gz, err := gzip.NewReader(tarStream)
	if err != nil {
		return fmt.Errorf("open archive gzip stream: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	count := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		count++
		if count > maxArchiveEntries {
			return errors.New("archive exceeds maximum entry count")
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("unsupported tar entry type: %s", hdr.Name)
		}
		clean := filepath.Clean(filepath.FromSlash(hdr.Name))
		if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") || hdr.Size < 0 || hdr.Size > maxArchiveFile {
			return fmt.Errorf("unsafe archive path or size: %s", hdr.Name)
		}
		target := filepath.Join(dstDir, clean)
		relCheck, err := filepath.Rel(dstDir, target)
		if err != nil || strings.HasPrefix(relCheck, "..") {
			return fmt.Errorf("unsafe archive target: %s", hdr.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(tr, hdr.Size+1))
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil || n != hdr.Size {
			return fmt.Errorf("failed writing %s", hdr.Name)
		}
	}
	return nil
}
