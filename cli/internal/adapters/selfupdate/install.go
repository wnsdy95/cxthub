package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Identity is a file's device and inode: what tells the running program's
// file apart from another file put at the same path. On Windows Dev is the
// volume serial number, and High and Ino the halves of the 128-bit file ID;
// High is zero on Unix.
type Identity struct {
	Dev, High, Ino uint64
	Known          bool
}

// identityAt, ownsFile, access and the other functions that differ by
// system are in sys_unix.go and sys_windows.go.

// SelfIdentity is the identity of the running program's file, read at the
// start of main: /proc/self/exe on Linux still names the running file after
// a rename, and on macOS and Windows the path is read before anything can
// replace it.
func SelfIdentity() Identity {
	name := "/proc/self/exe"
	if runtime.GOOS != "linux" {
		exe, err := os.Executable()
		if err != nil {
			return Identity{}
		}
		name = exe
	}
	info, err := os.Stat(name)
	if err != nil {
		return Identity{}
	}
	return identityAt(name, info)
}

// InstallerOptions configure an Installer; tests set every field.
type InstallerOptions struct {
	// Self is the running program's identity, from SelfIdentity.
	Self Identity
	// Version is the running version.
	Version string
	// StateDir is ~/.cxt/update.
	StateDir string
	// Executable returns the running program's path; os.Executable when nil.
	Executable func() (string, error)
	// GOOS and GOARCH default to the running ones; Translated reports an
	// amd64 program under Rosetta.
	GOOS, GOARCH string
	Translated   func() bool
	// Getenv reads the variables that name Windows' system folders;
	// os.Getenv when nil.
	Getenv func(string) string
	// Smoke tries a candidate; runSmoke when nil.
	Smoke func(ctx context.Context, program, version string, post bool) error
	// EUID defaults to os.Geteuid(); Root, to whether it is 0.
	EUID *int
	Root *bool
}

// Installer replaces the running cxt's file.
type Installer struct {
	opt  InstallerOptions
	euid int
	root bool
}

// NewInstaller creates the installer.
func NewInstaller(opt InstallerOptions) *Installer {
	if opt.Executable == nil {
		opt.Executable = os.Executable
	}
	if opt.GOOS == "" {
		opt.GOOS, opt.GOARCH = runtime.GOOS, runtime.GOARCH
	}
	if opt.Translated == nil {
		opt.Translated = runningTranslated
	}
	if opt.Getenv == nil {
		opt.Getenv = os.Getenv
	}
	in := &Installer{opt: opt, euid: os.Geteuid()}
	if opt.EUID != nil {
		in.euid = *opt.EUID
	}
	in.root = in.euid == 0
	if opt.Root != nil {
		in.root = *opt.Root
	}
	if in.opt.Smoke == nil {
		in.opt.Smoke = func(ctx context.Context, program, version string, post bool) error {
			return runSmoke(ctx, program, version, in.opt.StateDir, post)
		}
	}
	return in
}

// ChoosePlatform is the release platform to install: the running one, except
// that an amd64 program under Rosetta gets the Apple silicon build, so that it
// is not left behind when Rosetta goes.
func ChoosePlatform(goos, goarch string, translated bool) (string, bool) {
	if goos == "darwin" && goarch == "amd64" && translated {
		return "darwin_arm64", true
	}
	return goos + "_" + goarch, false
}

// versionManagerDirs are path components of folders that a package or
// version manager owns.
var versionManagerDirs = map[string]bool{".asdf": true, "asdf": true, "mise": true, ".mise": true, "aqua": true, ".aqua": true, "proto": true, ".proto": true, "Cellar": true}

// managedBy says why path belongs to a package or version manager; empty when
// it does not.
func managedBy(path, version string) string {
	clean := filepath.Clean(path)
	for _, prefix := range []string{"/nix/store/", "/snap/", "/opt/homebrew/Cellar/", "/usr/local/Cellar/"} {
		if strings.HasPrefix(clean, prefix) {
			return "it is managed by a package manager (" + strings.TrimSuffix(prefix, "/") + ")"
		}
	}
	for _, part := range strings.Split(filepath.Dir(clean), string(filepath.Separator)) {
		switch {
		case versionManagerDirs[part]:
			return "it is managed by a version manager (" + part + ")"
		case version != "" && (part == version || part == "v"+version):
			return "it is in a folder named after its version, as a version manager keeps it"
		}
	}
	return ""
}

// Inspect says which file the running cxt is and whether this process may
// replace it.
func (in *Installer) Inspect(_ context.Context, automatic bool) domain.ProgramTarget {
	platform, rosetta := ChoosePlatform(in.opt.GOOS, in.opt.GOARCH, in.opt.Translated())
	target := domain.ProgramTarget{Platform: platform, Rosetta: rosetta}
	exe, err := in.opt.Executable()
	if err != nil {
		target.Problem = "the running program's path is unknown: " + err.Error()
		return target
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		target.Path, target.Problem = exe, "its path cannot be resolved: "+err.Error()
		return target
	}
	target.Path = real
	target.Problem, target.Refused = in.problem(real, automatic)
	return target
}

// problem says why this process cannot replace real; refused is true when
// that is because the system refuses this process a write to its folder
// that the folder's permissions allow, as a read-only mount or a coding
// agent's sandbox refuses it, and not because of the permissions.
func (in *Installer) problem(real string, automatic bool) (problem string, refused bool) {
	if automatic && in.root {
		return "cxt never replaces itself automatically as root", false
	}
	if problem := systemProblem(); problem != "" {
		return problem, false
	}
	info, err := os.Lstat(real)
	if err != nil {
		return err.Error(), false
	}
	if !info.Mode().IsRegular() {
		return real + " is not a regular file", false
	}
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return real + " has the setuid or setgid bit", false
	}
	if !ownsFile(real, info, in.euid) {
		return real + " belongs to another user", false
	}
	if why := managedBy(real, in.opt.Version); why != "" {
		return why, false
	}
	if why := in.systemLocation(real); why != "" {
		return why, false
	}
	dir := filepath.Dir(real)
	if err := access(dir, 2 /* W_OK */); err != nil {
		if refusedWrite(err) && permitsWrite(dir, in.euid) {
			return fmt.Sprintf("the system refuses writes to the folder %s (%v) that its permissions allow: a read-only mount, or a sandbox?", dir, err), true
		}
		return "the folder " + dir + " is not writable by this user", false
	}
	if info, err := os.Lstat(in.opt.StateDir); err == nil {
		if !info.IsDir() || !ownsFile(in.opt.StateDir, info, in.euid) {
			return in.opt.StateDir + " belongs to another user", false
		}
	}
	return "", false
}

// writeFailure classifies an error of writing a file. A write the
// permissions allow but the system refused (a sandbox, a read-only mount)
// and a full disk are temporary: a later run may succeed.
func writeFailure(err error) error {
	var failure *domain.UpdateFailure
	if errors.As(err, &failure) {
		return failure
	}
	switch {
	case platform.IsDiskFull(err):
		return domain.UpdateFailed(domain.OutcomeTemporary, "writing the new program", "the disk is full")
	case refusedWrite(err):
		return domain.UpdateFailed(domain.OutcomeTemporary, "writing the new program", "the system refused the write (%v); cxt tries again later", err)
	}
	return domain.UpdateFailed(domain.OutcomeTemporary, "writing the new program", "%v", err)
}

func openRegular(name string) (*os.File, error) {
	f, err := platform.OpenSharedNoFollow(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	return f, nil
}

// fileMark is what must not change between looking at the target and
// replacing it.
type fileMark struct {
	id    Identity
	size  int64
	mtime time.Time
}

func (m fileMark) same(o fileMark) bool {
	return m.id == o.id && m.size == o.size && m.mtime.Equal(o.mtime)
}

func markOf(name string) (fileMark, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return fileMark{}, err
	}
	return fileMark{id: identityAt(name, info), size: info.Size(), mtime: info.ModTime()}, nil
}

func syncDir(dir string) { _ = platform.SyncDir(dir) }

// removeLeftovers removes what an earlier attempt that was killed may have
// left, when it is older than an hour and this user's. It runs only under
// update.lock (Install runs there), so no other cxt is replacing the program
// meanwhile. The programs a swap moved aside on Windows, .cxt-old-*.exe, are
// removed once they were moved there more than leftoverOldAge ago (their
// change time, which a rename sets): one still running cannot be deleted and
// stays for a later run, and install.ps1, which takes no update.lock, puts
// back what it has just moved aside, so a younger one may still be needed.
// Only regular files are removed there, so that nothing put next to the
// program under such a name is followed.
// leftoverOldAge is how long ago a program must have been moved aside to be
// removed; a test sets it.
var leftoverOldAge = 10 * time.Minute

func (in *Installer) removeLeftovers(targetDir string) {
	cutoff := time.Now().Add(-time.Hour)
	patterns := []string{filepath.Join(in.opt.StateDir, "download-*"), filepath.Join(in.opt.StateDir, "smoke-*"),
		filepath.Join(in.opt.StateDir, "previous", "cxt.new"), filepath.Join(in.opt.StateDir, "previous", ".cxt-previous-*")}
	for _, pattern := range leftoverPatterns {
		patterns = append(patterns, filepath.Join(targetDir, pattern))
	}
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(pattern)
		for _, name := range matches {
			info, err := os.Lstat(name)
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			if ownsFile(name, info, in.euid) {
				_ = os.RemoveAll(name)
			}
		}
	}
	if in.opt.GOOS != "windows" {
		return
	}
	moved := time.Now().Add(-leftoverOldAge)
	matches, _ := filepath.Glob(filepath.Join(targetDir, ".cxt-old-*.exe"))
	for _, name := range matches {
		if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() && ownsFile(name, info, in.euid) && changedBefore(name, info, moved) {
			_ = os.Remove(name)
		}
	}
}

// copyInto writes src's content into a new temporary file in dir, made
// executable and synced, and returns its name and sha256.
func copyInto(dir, pattern string, src io.Reader) (string, string, error) {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", "", writeFailure(err)
	}
	name := tmp.Name()
	w := newHashingWriter(tmp)
	_, err = io.Copy(w, src)
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(name)
		return "", "", writeFailure(err)
	}
	return name, w.sum(), nil
}

// Install puts the release of plan in place of the target file. Every step
// before the rename leaves the file as it is; after the rename the new
// program is run once more, and the previous file is put back if it fails.
func (in *Installer) Install(ctx context.Context, target domain.ProgramTarget, plan domain.InstallPlan) (domain.InstallReceipt, error) {
	if target.Problem != "" {
		return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "%s", target.Problem)
	}
	real := target.Path
	dir := filepath.Dir(real)
	before, err := markOf(real)
	if err != nil {
		return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "%v", err)
	}
	if !in.opt.Self.Known || before.id != in.opt.Self {
		return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeNotThisProgram, "", "the file at %s is no longer this program; nothing was done", real)
	}
	if err := os.MkdirAll(in.opt.StateDir, 0o700); err != nil {
		return domain.InstallReceipt{}, writeFailure(err)
	}
	in.removeLeftovers(dir)

	// The archive, hashed while it is written.
	download, err := os.CreateTemp(in.opt.StateDir, "download-*")
	if err != nil {
		return domain.InstallReceipt{}, writeFailure(err)
	}
	defer os.Remove(download.Name())
	defer download.Close()
	archiveHash := newHashingWriter(download)
	if err := plan.Archive(ctx, archiveHash); err != nil {
		return domain.InstallReceipt{}, err
	}
	if got := archiveHash.sum(); got != plan.ArchiveSHA256 {
		return domain.InstallReceipt{}, checksumRefused("archive checksum", "the archive's sha256 %s is not the release statement's %s", got, plan.ArchiveSHA256)
	}
	if _, err := download.Seek(0, io.SeekStart); err != nil {
		return domain.InstallReceipt{}, writeFailure(err)
	}

	// The program, extracted next to the target so that the rename stays
	// on one file system.
	tmp, err := os.CreateTemp(dir, candidatePattern)
	if err != nil {
		return domain.InstallReceipt{}, writeFailure(err)
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	var binary string
	if strings.HasPrefix(target.Platform, "windows_") {
		var info os.FileInfo
		if info, err = download.Stat(); err == nil {
			binary, err = extractProgramZip(download, info.Size(), tmp)
		} else {
			err = writeFailure(err)
		}
	} else {
		binary, err = extractProgram(download, tmp)
	}
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil && cerr != nil {
		err = writeFailure(cerr)
	}
	if err != nil {
		return domain.InstallReceipt{}, err
	}
	if binary != plan.BinarySHA256 {
		return domain.InstallReceipt{}, checksumRefused("program checksum", "the program's sha256 %s is not the release statement's %s", binary, plan.BinarySHA256)
	}

	// Nothing downloaded ran before this point.
	if err := in.opt.Smoke(ctx, tmpName, plan.To, false); err != nil {
		return domain.InstallReceipt{}, err
	}

	// The previous program is kept as previous/cxt.new; it becomes
	// previous/cxt only once the new program passed its check at the real
	// path, so that a failed install leaves previous/cxt as the state names it.
	previousDir := filepath.Join(in.opt.StateDir, "previous")
	if err := os.MkdirAll(previousDir, 0o700); err != nil {
		return domain.InstallReceipt{}, writeFailure(err)
	}
	current, err := openRegular(real)
	if err != nil {
		return domain.InstallReceipt{}, writeFailure(err)
	}
	kept, previousSHA, err := copyInto(previousDir, ".cxt-previous-*", current)
	_ = current.Close()
	if err != nil {
		return domain.InstallReceipt{}, err
	}
	staged := filepath.Join(previousDir, "cxt.new")
	if err := os.Rename(kept, staged); err != nil {
		_ = os.Remove(kept)
		return domain.InstallReceipt{}, writeFailure(err)
	}

	after, err := markOf(real)
	if err != nil || !after.same(before) {
		_ = os.Remove(staged)
		return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeNotThisProgram, "", "%s changed meanwhile; nothing was done", real)
	}
	if err := replaceProgram(tmpName, real, before.id, staged); err != nil {
		return domain.InstallReceipt{}, in.swapFailure(err, staged, real)
	}
	keep = true
	syncDir(dir)

	// The file at the path is the new program now: it must start once more.
	if err := in.opt.Smoke(ctx, real, plan.To, true); err != nil {
		if rerr := in.putBack(staged, real, previousSHA); rerr != nil {
			// The previous program is then needed by hand, where the
			// documentation says it is.
			kept := filepath.Join(previousDir, "cxt")
			if os.Rename(staged, kept) != nil {
				kept = staged
			}
			// A swap that left nothing at the path moved aside the new
			// program, which just failed: only the kept one is named.
			var swap *swapError
			if errors.As(rerr, &swap) && swap.outcome == swapMissing {
				return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "%v, and putting the previous program back failed: %s", err, swap.Missing("", kept))
			}
			return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "%v, and putting the previous program back failed: %v (it is kept as %s)", err, rerr, kept)
		}
		_ = os.Remove(staged)
		var failure *domain.UpdateFailure
		if errors.As(err, &failure) && failure.Outcome == domain.OutcomeTemporary {
			// The check could not finish, which says nothing about the
			// program; the next attempt tries again.
			return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeTemporary, failure.Step, "%s; the previous program was put back", failure.Reason)
		}
		if failure != nil {
			return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "%s; the previous program was put back", failure.Error())
		}
		return domain.InstallReceipt{}, domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "%v; the previous program was put back", err)
	}
	if err := os.Rename(staged, filepath.Join(previousDir, "cxt")); err != nil {
		_ = os.Remove(staged)
	}
	syncDir(previousDir)
	return domain.InstallReceipt{SHA256: binary, Previous: domain.UpdatePrevious{Version: plan.From, SHA256: previousSHA, Path: real}}, nil
}

// swapFailure is the failure of an install whose replacing of real failed;
// staged is the copy of the program that was at real. A swap that left no
// program at real (see swapReplace) keeps the copy as previous/cxt, where the
// documentation says the previous program is, and says where both are.
func (in *Installer) swapFailure(err error, staged, real string) error {
	switch swapOutcomeOf(err) {
	case swapMissing:
		kept := filepath.Join(filepath.Dir(staged), "cxt")
		if os.Rename(staged, kept) != nil {
			kept = staged
		}
		var swap *swapError
		if errors.As(err, &swap) {
			return domain.UpdateFailed(domain.OutcomeTemporary, "replacing the program", "%s", swap.Missing(swap.old, kept))
		}
		return domain.UpdateFailed(domain.OutcomeTemporary, "replacing the program", "%v (the previous program is kept as %s)", err, kept)
	case swapChangedMeanwhile:
		_ = os.Remove(staged)
		return domain.UpdateFailed(domain.OutcomeNotThisProgram, "", "%v", err)
	case swapRestoredFromCopy:
		_ = os.Remove(staged)
		return domain.UpdateFailed(domain.OutcomeTemporary, "replacing the program", "%v", err)
	}
	_ = os.Remove(staged)
	return writeFailure(err)
}

// putBack copies the kept program into place by a temporary file and a rename.
func (in *Installer) putBack(kept, real, wantSHA string) error {
	src, err := openRegular(kept)
	if err != nil {
		return err
	}
	defer src.Close()
	installed, err := markOf(real)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, sum, err := copyInto(filepath.Dir(real), candidatePattern, src)
	if err != nil {
		return err
	}
	if sum != wantSHA {
		_ = os.Remove(tmp)
		return fmt.Errorf("the kept previous program was changed")
	}
	if installed == (fileMark{}) {
		// The new program is gone (an antivirus program removed it, or
		// the system did): the kept one fills the empty path.
		if err := fillEmpty(tmp, real); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		syncDir(filepath.Dir(real))
		return nil
	}
	if err := replaceProgram(tmp, real, installed.id, kept); err != nil {
		_ = os.Remove(tmp)
		if swapOutcomeOf(err) == swapRestoredFromCopy {
			// The copy written is the kept program itself.
			return nil
		}
		return err
	}
	syncDir(filepath.Dir(real))
	return nil
}

// Restore puts the kept previous program back at the installed path, while
// that file is still the one cxt installed. The kept program is checked
// against its sha256 and tried first, like a release.
func (in *Installer) Restore(ctx context.Context, _ domain.ProgramTarget, installed domain.UpdateInstalled, previous domain.UpdatePrevious) error {
	if problem := systemProblem(); problem != "" {
		return fmt.Errorf("%s; nothing was done", problem)
	}
	real := installed.Path
	sum, err := fileSHA256(real)
	if err != nil || sum != installed.SHA256 {
		return fmt.Errorf("this file was changed since cxt installed %s; nothing was done", installed.To)
	}
	info, err := os.Lstat(real)
	if err != nil {
		return err
	}
	if !ownsFile(real, info, in.euid) {
		return fmt.Errorf("%s belongs to another user; nothing was done", real)
	}
	before, _ := markOf(real)
	kept := filepath.Join(in.opt.StateDir, "previous", "cxt")
	src, err := openRegular(kept)
	if err != nil {
		return fmt.Errorf("the previous program is not kept any more (%v); nothing was done", err)
	}
	tmp, keptSHA, err := copyInto(filepath.Dir(real), candidatePattern, src)
	_ = src.Close()
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if keptSHA != previous.SHA256 {
		return fmt.Errorf("the kept previous program was changed; nothing was done")
	}
	if err := in.opt.Smoke(ctx, tmp, previous.Version, false); err != nil {
		return fmt.Errorf("the previous program does not start (%v); nothing was done", err)
	}
	if after, err := markOf(real); err != nil || !after.same(before) {
		return fmt.Errorf("%s changed meanwhile; nothing was done", real)
	}
	// A swap that could not move the installed program back after a
	// failure writes a copy of the kept program instead: what was asked.
	if err := replaceProgram(tmp, real, before.id, kept); err != nil && swapOutcomeOf(err) != swapRestoredFromCopy {
		return err
	}
	syncDir(filepath.Dir(real))
	return nil
}
