package sessionmove

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	// pieceSize keeps a message well inside the streams' limits.
	pieceSize = 512 << 10
	// maxMoveBytes bounds what one session may bring along.
	maxMoveBytes = 1 << 30
)

var (
	digestPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// source finds a piece in the files it was cut from.
type source map[string]pieceAt

type pieceAt struct {
	path   string
	offset int64
	size   int
}

// add cuts the file at path into pieces, to be called name on the other side.
func (s source) add(path, name string) (*pb.MovedFile, error) {
	f, err := os.Open(path) // #nosec G304 -- the session's own bundle, or a file its agent's plugin named
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out := &pb.MovedFile{Name: name}
	buffer := make([]byte, pieceSize)
	for offset := int64(0); ; {
		n, err := io.ReadFull(f, buffer)
		if n > 0 {
			sum := sha256.Sum256(buffer[:n])
			digest := hex.EncodeToString(sum[:])
			s[digest] = pieceAt{path: path, offset: offset, size: n}
			out.Digests = append(out.Digests, digest)
			offset += int64(n)
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (s source) size() int64 {
	var total int64
	for _, at := range s {
		total += int64(at.size)
	}
	return total
}

func (s source) read(digest string) ([]byte, error) {
	at, ok := s[digest]
	if !ok {
		return nil, fmt.Errorf("the other computer asked for a piece this one does not have")
	}
	f, err := os.Open(at.path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data := make([]byte, at.size)
	if _, err := f.ReadAt(data, at.offset); err != nil {
		return nil, err
	}
	return data, nil
}

// pieceDir keeps the pieces of one session as they come in.
type pieceDir string

func (d pieceDir) path(digest string) string { return filepath.Join(string(d), digest) }

func (d pieceDir) put(piece *pb.MovePiece) error {
	if len(piece.GetData()) > pieceSize || !digestPattern.MatchString(piece.GetDigest()) {
		return errors.New("a piece of the session is malformed")
	}
	if sum := sha256.Sum256(piece.GetData()); hex.EncodeToString(sum[:]) != piece.GetDigest() {
		return errors.New("a piece of the session arrived damaged")
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(string(d), ".piece-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(piece.GetData())
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), d.path(piece.GetDigest()))
}

// missing lists the pieces of files that have not come in, each once.
func (d pieceDir) missing(files []*pb.MovedFile) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, file := range files {
		for _, digest := range file.GetDigests() {
			if !digestPattern.MatchString(digest) {
				return nil, errors.New("the session is malformed")
			}
			if seen[digest] {
				continue
			}
			seen[digest] = true
			if _, err := os.Stat(d.path(digest)); errors.Is(err, fs.ErrNotExist) {
				out = append(out, digest)
			} else if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// keepOnly removes the pieces that are in none of files.
func (d pieceDir) keepOnly(files []*pb.MovedFile) {
	wanted := map[string]bool{}
	for _, file := range files {
		for _, digest := range file.GetDigests() {
			wanted[digest] = true
		}
	}
	entries, _ := os.ReadDir(string(d))
	for _, entry := range entries {
		if !wanted[entry.Name()] {
			_ = os.Remove(d.path(entry.Name()))
		}
	}
}

// join writes file under dir, by its name.
func (d pieceDir) join(file *pb.MovedFile, dir string) (string, error) {
	name := filepath.FromSlash(file.GetName())
	if !filepath.IsLocal(name) {
		return "", errors.New("the session is malformed")
	}
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- IsLocal keeps it under dir
	if err != nil {
		return "", err
	}
	for _, digest := range file.GetDigests() {
		if err := appendFile(out, d.path(digest)); err != nil {
			_ = out.Close()
			return "", err
		}
	}
	return path, out.Close()
}

func appendFile(w io.Writer, path string) error {
	in, err := os.Open(path) // #nosec G304 -- a piece, named by its checked digest
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	_, err = io.Copy(w, in)
	return err
}

func movedFiles(m *pb.MovedSession) []*pb.MovedFile {
	var files []*pb.MovedFile
	if m.GetBundle() != nil {
		files = append(files, m.GetBundle())
	}
	for _, talk := range m.GetConversations() {
		files = append(files, talk.GetFiles()...)
	}
	return files
}
