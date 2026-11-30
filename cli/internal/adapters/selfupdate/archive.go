package selfupdate

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// programLimit bounds the size of the cxt program in an archive.
const programLimit = 128 << 20

func archiveRefused(format string, args ...any) error {
	return domain.UpdateFailed(domain.OutcomeVerification, "archive", format, args...)
}

// extractProgram reads a release archive (gzip and tar) and copies the one
// regular file named exactly "cxt" to w, returning its sha256. Other files,
// such as the licence, are skipped. An entry that would be cxt by another
// name or type (a link, a directory, ../cxt, /cxt) is refused, and so are a
// second cxt and one larger than 128 MiB. Nothing is written outside w.
func extractProgram(r io.Reader, w io.Writer) (string, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return "", archiveRefused("not a gzip archive: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	found := false
	sum := ""
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", archiveRefused("not a tar archive: %v", err)
		}
		if path.Base(path.Clean(header.Name)) != "cxt" {
			continue
		}
		if header.Name != "cxt" {
			return "", archiveRefused("the archive holds an entry named %q", header.Name)
		}
		if header.Typeflag != tar.TypeReg {
			return "", archiveRefused("cxt in the archive is not a regular file")
		}
		if found {
			return "", archiveRefused("the archive holds cxt twice")
		}
		if header.Size < 0 || header.Size > programLimit {
			return "", archiveRefused("cxt in the archive is larger than %d bytes", programLimit)
		}
		found = true
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(w, hash), io.LimitReader(tr, programLimit+1))
		if err != nil {
			var failure *domain.UpdateFailure
			if errors.As(err, &failure) {
				return "", failure
			}
			return "", writeFailure(err)
		}
		if n != header.Size {
			return "", archiveRefused("cxt in the archive is truncated")
		}
		sum = hex.EncodeToString(hash.Sum(nil))
	}
	if !found {
		return "", archiveRefused("the archive holds no cxt")
	}
	return sum, nil
}

// hashingWriter counts and hashes what passes through it.
type hashingWriter struct {
	w    io.Writer
	hash interface {
		io.Writer
		Sum([]byte) []byte
	}
}

func newHashingWriter(w io.Writer) *hashingWriter { return &hashingWriter{w: w, hash: sha256.New()} }

func (h *hashingWriter) Write(p []byte) (int, error) {
	n, err := h.w.Write(p)
	_, _ = h.hash.Write(p[:n])
	if err != nil {
		return n, writeFailure(err)
	}
	return n, nil
}

func (h *hashingWriter) sum() string { return hex.EncodeToString(h.hash.Sum(nil)) }

// fileSHA256 is the sha256 of the file at name.
func fileSHA256(name string) (string, error) {
	f, err := openRegular(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func checksumRefused(step, format string, args ...any) error {
	return domain.UpdateFailed(domain.OutcomeVerification, step, "%s", fmt.Sprintf(format, args...))
}
