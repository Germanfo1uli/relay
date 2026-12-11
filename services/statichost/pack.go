package statichost

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrBuild = errors.New("select an output folder with an index.html and public assets only")

// Pack is used by Desktop before transmitting a selected build. The server
// independently repeats all of the checks when extracting the resulting ZIP.
func Pack(ctx context.Context, folder string, dst io.Writer) error {
	if !filepath.IsAbs(folder) {
		return ErrBuild
	}
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() {
		return ErrBuild
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return ErrBuild
	}
	defer root.Close()
	index, err := root.Lstat("index.html")
	if err != nil || !index.Mode().IsRegular() || index.Size() == 0 {
		return ErrBuild
	}
	archive := zip.NewWriter(&cappedArchive{writer: dst})
	var total int64
	entries := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return ErrBuild
		}
		if name == "." {
			return nil
		}
		entries++
		if entries > maxEntries || !safeName(name, entry.IsDir()) {
			return ErrBuild
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxEntry || total+info.Size() > maxExpanded {
			return ErrBuild
		}
		total += info.Size()
		file, err := root.Open(name)
		if err != nil {
			return ErrBuild
		}
		defer file.Close()
		current, err := file.Stat()
		if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() {
			return ErrBuild
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0600)
		w, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		n, err := io.Copy(&screenedWriter{dst: w}, io.LimitReader(file, info.Size()+1))
		if err != nil || n != info.Size() {
			return ErrBuild
		}
		return nil
	})
	closeErr := archive.Close()
	if err != nil {
		return err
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
