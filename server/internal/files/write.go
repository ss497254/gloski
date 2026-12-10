package files

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// copyBufferPool holds the large buffers network receives copy through.
// io.Copy's 32KB default costs a read+write syscall pair per 32KB; at
// 256KB the syscall rate drops 8x, which matters on Pi-class agents and
// loopback/unix transfers. Pooling keeps many-small-files copies from
// allocating 256KB per file. CopyBuffer still prefers WriterTo/ReaderFrom,
// so zero-copy paths (local copies) are unaffected.
var copyBufferPool = sync.Pool{New: func() any {
	buf := make([]byte, 256<<10)
	return &buf
}}

func copyLarge(dst io.Writer, src io.Reader) (int64, error) {
	buf := copyBufferPool.Get().(*[]byte)
	defer copyBufferPool.Put(buf)
	return io.CopyBuffer(dst, src, *buf)
}

// Write replaces a file with content, creating parent directories and setting
// mode 0644.
func (s *Service) Write(path, content string) error {
	absPath, err := s.validatePath(path)
	if err != nil {
		return err
	}

	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	return os.WriteFile(absPath, []byte(content), 0644)
}

// WriteStream copies content into path atomically: bytes accumulate in a
// temporary file beside the target, which replaces it only when the copy
// completes. A failed or interrupted transfer therefore leaves the old file
// untouched. Replacing a file keeps its mode; root also keeps its owner.
func (s *Service) WriteStream(path string, content io.Reader) (int64, error) {
	absPath, err := s.validatePath(path)
	if err != nil {
		return 0, err
	}
	// A replacement must keep the old file's permissions, or an executable
	// script uploaded a second time stops being executable. Root also keeps
	// the owner so a file owned by another user stays usable by them.
	mode := os.FileMode(0644)
	var owner *syscall.Stat_t
	info, err := os.Stat(absPath)
	switch {
	case err == nil:
		if info.IsDir() {
			return 0, ErrIsDirectory
		}
		mode = info.Mode().Perm()
		if os.Geteuid() == 0 {
			if stat, ok := info.Sys().(*syscall.Stat_t); ok {
				owner = stat
			}
		}
	case !os.IsNotExist(err):
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0755); err != nil {
		return 0, err
	}

	file, err := os.CreateTemp(filepath.Dir(absPath), "."+filepath.Base(absPath)+".gloski-upload-*")
	if err != nil {
		return 0, err
	}
	temp := file.Name()
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return 0, err
	}
	if owner != nil {
		if err := file.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
			_ = file.Close()
			_ = os.Remove(temp)
			return 0, err
		}
	}
	written, copyErr := copyLarge(file, content)
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.Remove(temp)
		return written, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(temp)
		return written, closeErr
	}
	if err := os.Rename(temp, absPath); err != nil {
		_ = os.Remove(temp)
		return written, err
	}
	return written, nil
}

// Mkdir creates a directory and any missing parents with mode 0755.
func (s *Service) Mkdir(path string) error {
	absPath, err := s.validatePath(path)
	if err != nil {
		return err
	}

	return os.MkdirAll(absPath, 0755)
}
