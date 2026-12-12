package statichost

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type PackReport func(files int, bytes int64)

// Pack validates an output directory before transmitting it. Snapshot repeats
// the checks independently when extracting the resulting ZIP.
func Pack(ctx context.Context, folder string, dst io.Writer) error {
	return PackWithReport(ctx, folder, dst, nil)
}

func PackWithReport(ctx context.Context, folder string, dst io.Writer, report PackReport) error {
	if !filepath.IsAbs(folder) {
		return assetError("preparation", "", "invalid_folder", "", "choose_folder")
	}
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() {
		return assetError("preparation", "", "invalid_folder", "", "choose_folder")
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return assetError("preparation", "", "invalid_folder", "", "choose_folder")
	}
	defer root.Close()
	index, err := root.Lstat("index.html")
	if err != nil || !index.Mode().IsRegular() || index.Size() == 0 {
		return assetError("file_validation", "index.html", "missing_index", "", "choose_output")
	}
	archive := zip.NewWriter(&cappedArchive{writer: dst})
	var total int64
	entries, files := 0, 0
	seen := make(map[string]bool)
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return assetError("file_validation", name, "unreadable_file", "", "check_file")
		}
		if name == "." {
			return nil
		}
		if entry.Type().IsRegular() {
			switch strings.ToLower(entry.Name()) {
			case ".ds_store", "thumbs.db", "desktop.ini":
				return nil
			}
		}
		entries++
		if entries > maxEntries {
			return assetError("file_validation", name, "entry_limit", "", "reduce_output")
		}
		if !safeName(name, entry.IsDir()) {
			return assetError("file_validation", name, "unsupported_asset", "", "check_file")
		}
		fold := strings.ToLower(name)
		if seen[fold] {
			return assetError("file_validation", name, "path_conflict", "", "check_file")
		}
		seen[fold] = true
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return assetError("file_validation", name, "unreadable_file", "", "check_file")
		}
		if info.Size() > maxEntry || total+info.Size() > maxExpanded {
			return assetError("file_validation", name, "size_limit", "", "reduce_output")
		}
		total += info.Size()
		file, err := root.Open(name)
		if err != nil {
			return assetError("file_validation", name, "unreadable_file", "", "check_file")
		}
		defer file.Close()
		current, err := file.Stat()
		if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() {
			return assetError("file_validation", name, "unreadable_file", "", "check_file")
		}
		kind, _ := assetMIME(name)
		if kind == "image/png" {
			if !validatePNG(file) {
				return assetError("file_validation", name, "invalid_image", kind, "check_file")
			}
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return assetError("file_validation", name, "unreadable_file", "", "check_file")
			}
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0600)
		w, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		n, err := io.Copy(&screenedWriter{dst: w}, io.LimitReader(file, info.Size()+1))
		if errors.Is(err, errSecret) {
			return assetError("file_validation", name, "secret_file", "", "check_file")
		}
		if errors.Is(err, ErrArchive) {
			return assetError("packaging", "", "archive_limit", "", "reduce_output")
		}
		if err != nil || n != info.Size() {
			return assetError("file_validation", name, "unreadable_file", "", "check_file")
		}
		files++
		if report != nil {
			report(files, total)
		}
		return nil
	})
	closeErr := archive.Close()
	if err != nil {
		return err
	}
	if errors.Is(closeErr, ErrArchive) {
		return assetError("packaging", "", "archive_limit", "", "reduce_output")
	}
	return closeErr
}

type cappedArchive struct {
	writer io.Writer
	size   int
}

func (c *cappedArchive) Write(data []byte) (int, error) {
	if len(data) > MaxArchive-c.size {
		return 0, ErrArchive
	}
	n, err := c.writer.Write(data)
	c.size += n
	return n, err
}
