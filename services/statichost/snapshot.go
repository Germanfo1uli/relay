package statichost

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"relay.local/relay/packages/protocol"
)

const (
	MaxArchive    = 64 << 20
	maxExpanded   = 128 << 20
	maxEntry      = 32 << 20
	maxEntries    = 4096
	UploadReserve = 224 << 20
)

var errSecret = errors.New("private key marker")

var ErrArchive = errors.New("invalid or oversized static-site ZIP")

func Snapshot(ctx context.Context, storage, account, site string, source io.Reader) (string, error) {
	if !protocol.IsLabel(account) || !protocol.IsLabel(site) {
		return "", errors.New("account and site must be DNS labels")
	}
	parent := filepath.Join(storage, account, site)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(parent, ".upload-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	input, err := os.Create(filepath.Join(work, "upload.zip"))
	if err != nil {
		return "", err
	}
	defer input.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(input, hash), io.LimitReader(source, MaxArchive+1))
	if err != nil || n > MaxArchive {
		return "", ErrArchive
	}
	archive, err := zip.NewReader(input, n)
	if err != nil || len(archive.File) > maxEntries {
		return "", ErrArchive
	}
	payload := filepath.Join(work, "files")
	if err := os.Mkdir(payload, 0700); err != nil {
		return "", err
	}
	var total uint64
	seen := make(map[string]bool)
	regular := make(map[string]bool)
	dirs := make(map[string]string)
	files := 0
	for _, entry := range archive.File {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := strings.TrimSuffix(entry.Name, "/")
		fold := strings.ToLower(name)
		if !safeName(name, entry.FileInfo().IsDir()) {
			return "", assetError("server_validation", name, "unsupported_asset", "", "check_file")
		}
		if seen[fold] {
			return "", assetError("server_validation", name, "path_conflict", "", "check_file")
		}
		seen[fold] = true
		parent := name
		if !entry.FileInfo().IsDir() {
			files++
			regular[fold] = true
			parent = path.Dir(name)
		}
		for parent != "." {
			key := strings.ToLower(parent)
			if regular[key] {
				return "", assetError("server_validation", name, "path_conflict", "", "check_file")
			}
			if known, ok := dirs[key]; ok {
				if known != parent {
					return "", assetError("server_validation", name, "path_conflict", "", "check_file")
				}
				break
			}
			dirs[key] = parent
			parent = path.Dir(parent)
		}
		if !entry.FileInfo().IsDir() && dirs[fold] != "" {
			return "", assetError("server_validation", name, "path_conflict", "", "check_file")
		}
		if files+len(dirs) > maxEntries {
			return "", ErrArchive
		}
		target := filepath.Join(payload, filepath.FromSlash(name))
		if entry.FileInfo().IsDir() {
			if entry.Mode().Type() != fs.ModeDir {
				return "", ErrArchive
			}
			if err := os.MkdirAll(target, 0700); err != nil {
				return "", err
			}
			continue
		}
		size := entry.UncompressedSize64
		if !entry.Mode().IsRegular() {
			return "", assetError("server_validation", name, "unsupported_asset", "", "check_file")
		}
		if size > maxEntry || total+size > maxExpanded {
			return "", assetError("server_validation", name, "size_limit", "", "reduce_output")
		}
		total += size
		if err := writeEntry(entry, target); err != nil {
			return "", err
		}
	}
	index, err := os.Stat(filepath.Join(payload, "index.html"))
	if err != nil || !index.Mode().IsRegular() || index.Size() == 0 {
		return "", assetError("server_validation", "index.html", "missing_index", "", "choose_output")
	}
	version := hex.EncodeToString(hash.Sum(nil))
	destination := filepath.Join(parent, version)
	if err := os.Rename(payload, destination); err != nil {
		if info, statErr := os.Stat(destination); statErr != nil || !info.IsDir() {
			return "", err
		}
	}
	return version, nil
}

func writeEntry(entry *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	src, err := entry.Open()
	if err != nil {
		return ErrArchive
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dst.Close()
	n, copyErr := io.Copy(&screenedWriter{dst: dst}, io.LimitReader(src, int64(entry.UncompressedSize64)+1))
	if errors.Is(copyErr, errSecret) {
		return assetError("server_validation", entry.Name, "secret_file", "", "check_file")
	}
	if copyErr != nil || uint64(n) != entry.UncompressedSize64 {
		return assetError("server_validation", entry.Name, "invalid_archive", "", "retry")
	}
	kind, _ := assetMIME(entry.Name)
	if kind == "image/png" {
		if _, err := dst.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if !validatePNG(dst) {
			return assetError("server_validation", entry.Name, "invalid_image", kind, "check_file")
		}
	}
	return dst.Close()
}

// The allowlist rejects secret file formats. Also detect common key blocks
// even when a file was given an otherwise public extension.
type screenedWriter struct {
	dst  io.Writer
	tail [64]byte
	n    int
}

func (s *screenedWriter) Write(data []byte) (int, error) {
	markers := [][]byte{[]byte("PRIVATE KEY-----"), []byte("BEGIN PGP PRIVATE KEY BLOCK")}
	var boundary [128]byte
	n := copy(boundary[:], s.tail[:s.n])
	n += copy(boundary[n:], data[:min(len(data), 64)])
	for _, marker := range markers {
		if bytes.Contains(data, marker) || bytes.Contains(boundary[:n], marker) {
			return 0, errSecret
		}
	}
	if len(data) >= len(s.tail) {
		s.n = copy(s.tail[:], data[len(data)-len(s.tail):])
	} else {
		keep := min(s.n, len(s.tail)-len(data))
		copy(s.tail[:], s.tail[s.n-keep:s.n])
		s.n = keep + copy(s.tail[keep:], data)
	}
	return s.dst.Write(data)
}
