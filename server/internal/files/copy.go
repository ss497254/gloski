package files

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Conflict modes for Copy and Move: what to do when the target exists.
const (
	// ConflictFail refuses with ErrAlreadyExists.
	ConflictFail = ""
	// ConflictOverwrite replaces a file and merges a folder into a folder.
	ConflictOverwrite = "overwrite"
	// ConflictSkip leaves the existing target and reports the item skipped.
	ConflictSkip = "skip"
	// ConflictRename writes to a free name: "name (1).ext", "name (2).ext"...
	ConflictRename = "rename"
)

// PartSuffix marks a copy that is still being written. A copy is built under
// "<target>.gloski-part" and renamed into place only when complete, so an
// interrupted copy never leaves a half file under the real name.
const PartSuffix = ".gloski-part"

// More expected failures, worded so the master can map them to error codes.
var (
	// ErrCopyIntoItself means a folder would be copied or moved into itself or
	// one of its own subfolders, or onto a folder that contains it.
	ErrCopyIntoItself = errors.New("cannot copy or move a folder into itself")
	// ErrSamePath means an overwrite would replace the source with itself.
	ErrSamePath = errors.New("source and destination are the same")
	// ErrTypeMismatch means an overwrite would put a file over a folder or a
	// folder over a file.
	ErrTypeMismatch = errors.New("cannot overwrite a folder with a file or a file with a folder")
	// ErrSpecialFile means the source is a device, pipe or socket.
	ErrSpecialFile = errors.New("cannot copy a device, pipe or socket")
	// ErrBadConflict means the conflict mode is not one of the known values.
	ErrBadConflict = errors.New("unknown conflict mode")
)

// CopyResult describes one copy or move.
type CopyResult struct {
	// Target is the path written, which differs from the requested one after
	// a rename.
	Target string
	// Skipped is true when the item was left alone.
	Skipped bool
	// Bytes is the number of file bytes copied (0 for a plain rename).
	Bytes int64
}

// moveRename is os.Rename for the move itself; tests replace it to simulate a
// move across filesystems (EXDEV).
var moveRename = os.Rename

// Copy copies src to dst on this device. src may be a file, a symlink or a
// folder tree; mode bits and modification times are kept and symlinks are
// copied as links, not followed. dst is the full target path. Like Rename,
// dst may not be a protected root or below one (except under /tmp); the
// source may be anywhere readable.
func (s *Service) Copy(src, dst, conflict string) (CopyResult, error) {
	absSrc, err := s.resolveParentPlusBase(src)
	if err != nil {
		return CopyResult{}, err
	}
	absDst, err := s.resolveDestructivePath(dst)
	if err != nil {
		return CopyResult{}, err
	}
	if isProtectedTree(absDst) {
		return CopyResult{}, ErrDangerousPath
	}
	return s.copyOrMove(absSrc, absDst, conflict, false)
}

// Move moves src to dst on this device: a rename, or a copy and delete of the
// source when the two are on different filesystems. Both paths follow the
// protected-path rules of Rename.
func (s *Service) Move(src, dst, conflict string) (CopyResult, error) {
	absSrc, err := s.resolveDestructivePath(src)
	if err != nil {
		return CopyResult{}, err
	}
	absDst, err := s.resolveDestructivePath(dst)
	if err != nil {
		return CopyResult{}, err
	}
	if isProtectedTree(absSrc) || isProtectedTree(absDst) {
		return CopyResult{}, ErrDangerousPath
	}
	return s.copyOrMove(absSrc, absDst, conflict, true)
}

func (s *Service) copyOrMove(src, dst, conflict string, move bool) (CopyResult, error) {
	switch conflict {
	case ConflictFail, ConflictOverwrite, ConflictSkip, ConflictRename:
	default:
		return CopyResult{}, fmt.Errorf("%w: %q", ErrBadConflict, conflict)
	}
	srcInfo, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return CopyResult{}, ErrNotFound
		}
		return CopyResult{}, err
	}
	if !isCopyable(srcInfo.Mode()) {
		return CopyResult{}, ErrSpecialFile
	}
	if src == dst {
		// Moving an item onto itself does nothing. Copying onto itself is a
		// conflict like any other; only "overwrite" cannot be honoured.
		if move {
			return CopyResult{Target: dst, Skipped: true}, nil
		}
	} else if srcInfo.IsDir() && isWithin(dst, src) {
		return CopyResult{}, ErrCopyIntoItself
	}

	target := dst
	dstInfo, err := os.Lstat(dst)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return CopyResult{}, err
	}
	if exists {
		switch conflict {
		case ConflictFail:
			return CopyResult{}, ErrAlreadyExists
		case ConflictSkip:
			return CopyResult{Target: dst, Skipped: true}, nil
		case ConflictRename:
			target, err = nextFreeName(dst)
			if err != nil {
				return CopyResult{}, err
			}
			exists = false
		case ConflictOverwrite:
			if src == dst {
				return CopyResult{}, ErrSamePath
			}
			if isWithin(src, dst) {
				// The target holds the source: replacing or merging into it
				// would change the source while it is being read.
				return CopyResult{}, ErrCopyIntoItself
			}
			if srcInfo.IsDir() != dstInfo.IsDir() {
				return CopyResult{}, ErrTypeMismatch
			}
		}
	}

	result := CopyResult{Target: target}
	if move {
		// A rename replaces an existing file atomically; folders are merged
		// by copying, so only a missing target or a file target is renamed.
		if !exists || !srcInfo.IsDir() {
			err := moveRename(src, target)
			if err == nil {
				return result, nil
			}
			if !errors.Is(err, syscall.EXDEV) {
				return CopyResult{}, err
			}
		}
		// Special files cannot be copied, so a move that would delete them
		// with the source fails instead.
		bytes, err := copyIntoPlace(src, target, false)
		result.Bytes = bytes
		if err != nil {
			return result, err
		}
		// The source goes only after the whole copy is in place.
		if err := os.RemoveAll(src); err != nil {
			return result, fmt.Errorf("copied, but could not remove the source: %w", err)
		}
		return result, nil
	}
	bytes, err := copyIntoPlace(src, target, true)
	result.Bytes = bytes
	return result, err
}

// copyIntoPlace copies src to target. A missing target is built under its part name
// and renamed into place; an existing file is replaced the same way; an
// existing folder receives the source folder's entries (a merge).
// skipSpecial leaves out devices, pipes and sockets inside a folder; without
// it they are an error.
func copyIntoPlace(src, target string, skipSpecial bool) (int64, error) {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return 0, err
	}
	dstInfo, err := os.Lstat(target)
	if err == nil && srcInfo.IsDir() && dstInfo.IsDir() {
		entries, err := os.ReadDir(src)
		if err != nil {
			return 0, err
		}
		var total int64
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				return total, err
			}
			if !isCopyable(info.Mode()) {
				if skipSpecial {
					continue
				}
				return total, fmt.Errorf("%w: %s", ErrSpecialFile, filepath.Join(src, entry.Name()))
			}
			n, err := copyIntoPlace(filepath.Join(src, entry.Name()), filepath.Join(target, entry.Name()), skipSpecial)
			total += n
			if err != nil {
				return total, err
			}
		}
		return total, preserveModeAndTimes(target, srcInfo)
	}
	if err == nil && srcInfo.IsDir() != dstInfo.IsDir() {
		return 0, fmt.Errorf("%w: %s", ErrTypeMismatch, target)
	}
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}

	part := target + PartSuffix
	// A part left by an earlier interrupted copy is not resumed.
	if err := os.RemoveAll(part); err != nil {
		return 0, err
	}
	n, err := copyTree(src, part, skipSpecial)
	if err != nil {
		_ = os.RemoveAll(part)
		return n, err
	}
	if err := os.Rename(part, target); err != nil {
		_ = os.RemoveAll(part)
		return n, err
	}
	return n, nil
}

// copyTree copies src to dst, which must not exist. Devices, pipes and
// sockets inside a folder are left out when skipSpecial is set and an error
// otherwise; they are never opened, since opening a pipe blocks forever.
func copyTree(src, dst string, skipSpecial bool) (int64, error) {
	info, err := os.Lstat(src)
	if err != nil {
		return 0, err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		link, err := os.Readlink(src)
		if err != nil {
			return 0, err
		}
		return 0, os.Symlink(link, dst)
	case info.IsDir():
		if err := os.Mkdir(dst, 0o700); err != nil {
			return 0, err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return 0, err
		}
		var total int64
		for _, entry := range entries {
			childInfo, err := entry.Info()
			if err != nil {
				return total, err
			}
			if !isCopyable(childInfo.Mode()) {
				if skipSpecial {
					continue
				}
				return total, fmt.Errorf("%w: %s", ErrSpecialFile, filepath.Join(src, entry.Name()))
			}
			n, err := copyTree(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), skipSpecial)
			total += n
			if err != nil {
				return total, err
			}
		}
		// Mode and time last: writing children changes a folder's mtime, and
		// a read-only folder could not receive them.
		return total, preserveModeAndTimes(dst, info)
	case info.Mode().IsRegular():
		n, err := copyFile(src, dst, info)
		if err != nil {
			return n, err
		}
		return n, preserveModeAndTimes(dst, info)
	default:
		return 0, ErrSpecialFile
	}
}

func copyFile(src, dst string, info os.FileInfo) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	if err != nil {
		_ = out.Close()
		return n, err
	}
	return n, out.Close()
}

// preserveModeAndTimes sets path's permission bits and modification time from info.
func preserveModeAndTimes(path string, info os.FileInfo) error {
	if err := os.Chmod(path, info.Mode().Perm()|(info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky))); err != nil {
		return err
	}
	return os.Chtimes(path, info.ModTime(), info.ModTime())
}

func isCopyable(mode os.FileMode) bool {
	return mode.IsRegular() || mode.IsDir() || mode&os.ModeSymlink != 0
}

// isWithin reports whether path is below dir (not equal to it).
func isWithin(path, dir string) bool {
	if dir == "/" {
		return path != "/"
	}
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

// nextFreeName returns the first "name (n).ext" beside path that does not exist.
func nextFreeName(path string) (string, error) {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	for n := 1; n < 10000; n++ {
		candidate := filepath.Join(dir, NumberedName(base, n))
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("no free name for %s", base)
}

// NumberedName returns "name (n).ext" for base. The extension is the part
// after the last dot, except for a leading dot (".bashrc" -> ".bashrc (1)").
func NumberedName(base string, n int) string {
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" || stem == "." {
		stem, ext = base, ""
	}
	return fmt.Sprintf("%s (%d)%s", stem, n, ext)
}

// resolveParentPlusBase resolves every component except the last, like
// resolveDestructivePath, but without the protected-root check: a copy may
// read from anywhere the allowed roots permit.
func (s *Service) resolveParentPlusBase(path string) (string, error) {
	absPath, err := expandAbs(path)
	if err != nil {
		return "", err
	}
	if absPath == "/" {
		return absPath, nil
	}
	parent, err := s.validatePath(filepath.Dir(absPath))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(absPath)), nil
}
