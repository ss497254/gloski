package files

import (
	"io"
	"os"
	"time"
)

// The functions below write the target side of a copy between devices. The
// bytes arrive from the master or straight from the other device, so the
// destination checks are those of Copy: a protected root or anything below
// it is refused, except under /tmp.

// copyTarget resolves a copy destination and refuses a protected one.
func (s *Service) copyTarget(path string) (string, error) {
	abs, err := s.resolveDestructivePath(path)
	if err != nil {
		return "", err
	}
	if isProtectedTree(abs) {
		return "", ErrDangerousPath
	}
	return abs, nil
}

// ReceiveCopy writes content to dst as one file of a copy: it builds
// "<dst>.gloski-part", sets mode and modification time, and renames it into
// place, replacing a file already there. A failed or interrupted write removes
// the part file and leaves any previous file untouched.
func (s *Service) ReceiveCopy(dst string, content io.Reader, mode os.FileMode, modTime time.Time) (int64, error) {
	abs, err := s.copyTarget(dst)
	if err != nil {
		return 0, err
	}
	if info, err := os.Lstat(abs); err == nil && info.IsDir() {
		return 0, ErrTypeMismatch
	}
	part := abs + PartSuffix
	// A part left by an earlier interrupted copy is not resumed.
	if err := os.RemoveAll(part); err != nil {
		return 0, err
	}
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	written, err := copyLarge(out, content)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = setMeta(part, mode, modTime)
	}
	if err == nil {
		err = os.Rename(part, abs)
	}
	if err != nil {
		_ = os.Remove(part)
		return written, err
	}
	return written, nil
}

// MkdirCopy creates a folder of a copy (and missing parents). An existing
// folder is fine: an overwrite merges into it.
func (s *Service) MkdirCopy(path string) error {
	abs, err := s.copyTarget(path)
	if err != nil {
		return err
	}
	return os.MkdirAll(abs, 0o755)
}

// SymlinkCopy creates a symlink at path pointing to target, replacing a file or
// link already there. It is built under the part name and renamed, like a
// file.
func (s *Service) SymlinkCopy(path, target string) error {
	abs, err := s.copyTarget(path)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(abs); err == nil && info.IsDir() {
		return ErrTypeMismatch
	}
	part := abs + PartSuffix
	if err := os.RemoveAll(part); err != nil {
		return err
	}
	if err := os.Symlink(target, part); err != nil {
		return err
	}
	if err := os.Rename(part, abs); err != nil {
		_ = os.Remove(part)
		return err
	}
	return nil
}

// SetMetaCopy sets a copied folder's mode and modification time once its
// contents are written (writing children changes a folder's time).
func (s *Service) SetMetaCopy(path string, mode os.FileMode, modTime time.Time) error {
	abs, err := s.copyTarget(path)
	if err != nil {
		return err
	}
	return setMeta(abs, mode, modTime)
}

// setMeta applies permission bits (with setuid, setgid and sticky) and the
// modification time. A zero mode or time leaves that part alone.
func setMeta(path string, mode os.FileMode, modTime time.Time) error {
	if mode != 0 {
		if err := os.Chmod(path, mode.Perm()|(mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky))); err != nil {
			return err
		}
	}
	if !modTime.IsZero() {
		return os.Chtimes(path, modTime, modTime)
	}
	return nil
}
