package acpagents

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxUnpackedBytes = 2 << 30

var errTooLarge = errors.New("the download is too large")

// unpack puts what the archive holds under dir. Everything goes through an
// os.Root, so no entry can land outside it. A download that is no archive is
// the program itself, saved as command.
func unpack(archive, url, dir, command string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	u := unpacker{root: root, left: maxUnpackedBytes}
	name := strings.ToLower(url)
	if strings.HasSuffix(name, ".zip") {
		return u.zip(archive)
	}
	f, err := os.Open(archive) // #nosec G304 -- the file this package just downloaded
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	switch {
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"):
		zipped, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		return u.tar(zipped)
	case strings.HasSuffix(name, ".tar.bz2"), strings.HasSuffix(name, ".tbz2"):
		return u.tar(bzip2.NewReader(f))
	}
	return u.file(filepath.ToSlash(command), 0o700, f)
}

type unpacker struct {
	root *os.Root
	left int64
}

func (u *unpacker) tar(r io.Reader) error {
	for tr := tar.NewReader(r); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = u.root.MkdirAll(path.Clean(h.Name), 0o700)
		case tar.TypeReg:
			err = u.file(h.Name, h.FileInfo().Mode(), tr)
		case tar.TypeSymlink:
			err = u.link(h.Name, h.Linkname)
		case tar.TypeLink:
			err = u.root.Link(path.Clean(h.Linkname), path.Clean(h.Name))
		}
		if err != nil {
			return err
		}
	}
}

func (u *unpacker) zip(archive string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = z.Close() }()
	for _, f := range z.File {
		if err := u.zipped(f); err != nil {
			return err
		}
	}
	return nil
}

func (u *unpacker) zipped(f *zip.File) error {
	if f.FileInfo().IsDir() {
		return u.root.MkdirAll(path.Clean(f.Name), 0o700)
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if f.Mode()&fs.ModeSymlink == 0 {
		return u.file(f.Name, f.Mode(), r)
	}
	target, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return err
	}
	return u.link(f.Name, string(target))
}

// link makes a link that stays inside the root. os.Root checks where a link is
// put and not where it points.
func (u *unpacker) link(name, target string) error {
	name = path.Clean(name)
	if path.IsAbs(target) || !filepath.IsLocal(path.Join(path.Dir(name), target)) {
		return errors.New("a link in the download points outside it: " + name)
	}
	if err := u.root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	return u.root.Symlink(target, name)
}

func (u *unpacker) file(name string, mode fs.FileMode, r io.Reader) error {
	name = path.Clean(name)
	if err := u.root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	// The owner's bits only: nobody else needs an agent installed for one person.
	f, err := u.root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm()&0o700|0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, u.left+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if u.left -= n; err == nil && u.left < 0 {
		return errTooLarge
	}
	return err
}
