package selfupdate

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"io"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// windowsProgramName is the program's name in a Windows release's zip.
const windowsProgramName = "cxt.exe"

// zipFlagEncrypted is bit 0 of a zip entry's general purpose flags.
const zipFlagEncrypted = 0x1

// extractProgramZip reads a Windows release archive (a zip) and copies the
// one regular file named exactly "cxt.exe", at the top of the archive, to w,
// returning its sha256. Other files, such as the licence, are skipped. An
// entry that Windows could open as cxt.exe under another spelling is refused,
// not skipped: another case (CXT.EXE), a folder (bin/cxt.exe, bin\cxt.exe),
// a parent (..\cxt.exe), the trailing dots and spaces Windows strips
// (cxt.exe., "cxt.exe "), and an alternate data stream (cxt.exe:Zone.Identifier).
// So are a second cxt.exe, one that is a link or a folder, an encrypted one,
// one stored with a method other than store or deflate, one larger than
// 128 MiB, and one whose content does not match its CRC-32. Nothing is
// written outside w.
func extractProgramZip(r io.ReaderAt, size int64, w io.Writer) (string, error) {
	archive, err := zip.NewReader(r, size)
	if err != nil {
		return "", archiveRefused("not a zip archive: %v", err)
	}
	var program *zip.File
	for _, entry := range archive.File {
		if !namesWindowsProgram(entry.Name) {
			continue
		}
		if entry.Name != windowsProgramName {
			return "", archiveRefused("the archive holds an entry named %q", entry.Name)
		}
		if program != nil {
			return "", archiveRefused("the archive holds %s twice", windowsProgramName)
		}
		program = entry
	}
	if program == nil {
		return "", archiveRefused("the archive holds no %s", windowsProgramName)
	}
	switch {
	case !program.Mode().IsRegular():
		return "", archiveRefused("%s in the archive is not a regular file", windowsProgramName)
	case program.Flags&zipFlagEncrypted != 0:
		return "", archiveRefused("%s in the archive is encrypted", windowsProgramName)
	case program.Method != zip.Store && program.Method != zip.Deflate:
		return "", archiveRefused("%s in the archive is compressed with method %d, which cxt does not read", windowsProgramName, program.Method)
	case program.UncompressedSize64 > programLimit:
		return "", archiveRefused("%s in the archive is larger than %d bytes", windowsProgramName, programLimit)
	}
	content, err := program.Open()
	if err != nil {
		return "", archiveRefused("%s in the archive cannot be read: %v", windowsProgramName, err)
	}
	defer content.Close()
	hash, crc := sha256.New(), crc32.NewIEEE()
	n, err := io.Copy(io.MultiWriter(w, hash, crc), io.LimitReader(&zipContent{content}, programLimit+1))
	if err != nil {
		var failure *domain.UpdateFailure
		if errors.As(err, &failure) {
			return "", failure
		}
		return "", writeFailure(err)
	}
	if n != int64(program.UncompressedSize64) || n > programLimit {
		return "", archiveRefused("%s in the archive is not as long as its header says", windowsProgramName)
	}
	// archive/zip checks the CRC-32 at the end of the content too, but only
	// when the entry has one; checked here, an entry that claims none fails.
	if crc.Sum32() != program.CRC32 {
		return "", archiveRefused("%s in the archive does not match its CRC-32", windowsProgramName)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// zipContent turns the errors of reading an entry's content (a bad CRC, a
// broken deflate stream, a truncated archive) into a refused archive, so
// that io.Copy does not report them as a failed write.
type zipContent struct{ r io.Reader }

func (z *zipContent) Read(p []byte) (int, error) {
	n, err := z.r.Read(p)
	if err != nil && err != io.EOF {
		return n, archiveRefused("%s in the archive cannot be read: %v", windowsProgramName, err)
	}
	return n, err
}

// namesWindowsProgram reports whether Windows could take name, a zip entry's
// name, for cxt.exe somewhere: its last part, after either separator and
// without trailing ones, is cxt.exe in any case, with any trailing dots and
// spaces, or with a stream name after a colon.
func namesWindowsProgram(name string) bool {
	name = strings.TrimRight(name, `/\`)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.IndexByte(name, ':'); i >= 0 {
		name = name[:i]
	}
	return strings.EqualFold(strings.TrimRight(name, ". "), windowsProgramName)
}
