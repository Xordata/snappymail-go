package api

// tar.gz writer for the admin backup (PHP Upgrade::backup parity:
// entries relative to the webmail root, /cache/ excluded).

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func writeTarGz(dst io.Writer, srcRoot, prefixStrip string) error {
	gz := gzip.NewWriter(dst)
	tw := tar.NewWriter(gz)
	err := filepath.Walk(srcRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(prefixStrip, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if strings.Contains(rel, "/cache/") {
			return nil
		}
		hdr, herr := tar.FileInfoHeader(info, "")
		if herr != nil {
			return nil
		}
		hdr.Name = rel
		f, oerr := os.Open(path)
		if oerr != nil {
			return nil
		}
		defer f.Close()
		if werr := tw.WriteHeader(hdr); werr != nil {
			return werr
		}
		_, werr := io.Copy(tw, f)
		return werr
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}
