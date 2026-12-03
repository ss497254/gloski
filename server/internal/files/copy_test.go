package files

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/config"
)

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCopyTreeKeepsModeTimesAndSymlinks(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, filepath.Join(src, "run.sh"), "#!/bin/sh\n", 0o751)
	writeFile(t, filepath.Join(src, "sub", "data.txt"), "hello", 0o640)
	if err := os.Symlink("sub/data.txt", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, p := range []string{filepath.Join(src, "run.sh"), filepath.Join(src, "sub", "data.txt"), filepath.Join(src, "sub"), src} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(src, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	service := NewService(&config.Config{})
	dst := filepath.Join(root, "dst", "src")
	if err := os.Mkdir(filepath.Join(root, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := service.Copy(src, dst, ConflictFail)
	if err != nil {
		t.Fatal(err)
	}
	if result.Target != dst || result.Skipped || result.Bytes != int64(len("#!/bin/sh\n")+len("hello")) {
		t.Fatalf("unexpected result %+v", result)
	}

	for name, want := range map[string]os.FileMode{"run.sh": 0o751, "sub/data.txt": 0o640, "sub": 0o750} {
		info, err := os.Lstat(filepath.Join(dst, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %v, want %v", name, info.Mode().Perm(), want)
		}
		if !info.ModTime().Equal(old) {
			t.Errorf("%s mtime = %v, want %v", name, info.ModTime(), old)
		}
	}
	if info, err := os.Stat(dst); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("top folder mtime not kept: %v %v", info, err)
	}
	link, err := os.Readlink(filepath.Join(dst, "link"))
	if err != nil || link != "sub/data.txt" {
		t.Fatalf("symlink not copied as a link: %q %v", link, err)
	}
	if _, err := os.Stat(dst + PartSuffix); !os.IsNotExist(err) {
		t.Fatalf("part folder left behind: %v", err)
	}
	if readFile(t, filepath.Join(src, "sub", "data.txt")) != "hello" {
		t.Fatal("source changed")
	}
}

func TestCopyReplacesStalePart(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "f.txt")
	writeFile(t, src, "fresh", 0o644)
	dst := filepath.Join(root, "out", "f.txt")
	writeFile(t, dst+PartSuffix, "half a file from an interrupted copy", 0o644)

	if _, err := NewService(&config.Config{}).Copy(src, dst, ConflictFail); err != nil {
		t.Fatal(err)
	}
	if readFile(t, dst) != "fresh" {
		t.Fatal("stale part content leaked into the copy")
	}
	if _, err := os.Lstat(dst + PartSuffix); !os.IsNotExist(err) {
		t.Fatal("part file left behind")
	}
}

func TestCopyRemovesPartOnFailure(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, filepath.Join(src, "ok.txt"), "ok", 0o644)
	writeFile(t, filepath.Join(src, "locked.txt"), "secret", 0o000)
	if f, err := os.Open(filepath.Join(src, "locked.txt")); err == nil {
		_ = f.Close()
		t.Skip("running as root: unreadable files are readable")
	}
	dst := filepath.Join(root, "copy")
	if _, err := NewService(&config.Config{}).Copy(src, dst, ConflictFail); err == nil {
		t.Fatal("expected a permission error")
	}
	for _, p := range []string{dst, dst + PartSuffix} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s exists after a failed copy", p)
		}
	}
}

func TestCopyConflictModes(t *testing.T) {
	root := t.TempDir()
	service := NewService(&config.Config{})
	src := filepath.Join(root, "a", "notes.txt")
	writeFile(t, src, "new", 0o644)
	dst := filepath.Join(root, "b", "notes.txt")
	writeFile(t, dst, "old", 0o644)

	if _, err := service.Copy(src, dst, ConflictFail); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("no conflict mode: got %v, want ErrAlreadyExists", err)
	}
	result, err := service.Copy(src, dst, ConflictSkip)
	if err != nil || !result.Skipped || readFile(t, dst) != "old" {
		t.Fatalf("skip: %+v %v %q", result, err, readFile(t, dst))
	}
	result, err = service.Copy(src, dst, ConflictRename)
	if err != nil || result.Target != filepath.Join(root, "b", "notes (1).txt") {
		t.Fatalf("rename: %+v %v", result, err)
	}
	result, err = service.Copy(src, dst, ConflictRename)
	if err != nil || result.Target != filepath.Join(root, "b", "notes (2).txt") {
		t.Fatalf("second rename: %+v %v", result, err)
	}
	if _, err := service.Copy(src, dst, ConflictOverwrite); err != nil || readFile(t, dst) != "new" {
		t.Fatalf("overwrite: %v %q", err, readFile(t, dst))
	}
	if _, err := service.Copy(src, src, ConflictOverwrite); !errors.Is(err, ErrSamePath) {
		t.Fatalf("overwrite onto itself: got %v", err)
	}
	if result, err := service.Copy(src, src, ConflictRename); err != nil || result.Target != filepath.Join(root, "a", "notes (1).txt") {
		t.Fatalf("duplicate in place: %+v %v", result, err)
	}
	if _, err := service.Copy(src, dst, "bogus"); !errors.Is(err, ErrBadConflict) {
		t.Fatalf("bad conflict: %v", err)
	}
}

func TestCopyOverwriteMergesFolders(t *testing.T) {
	root := t.TempDir()
	service := NewService(&config.Config{})
	writeFile(t, filepath.Join(root, "src", "site", "index.html"), "new", 0o644)
	writeFile(t, filepath.Join(root, "dst", "site", "index.html"), "old", 0o644)
	writeFile(t, filepath.Join(root, "dst", "site", "keep.txt"), "keep", 0o644)

	if _, err := service.Copy(filepath.Join(root, "src", "site"), filepath.Join(root, "dst", "site"), ConflictOverwrite); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(root, "dst", "site", "index.html")) != "new" {
		t.Fatal("file not replaced")
	}
	if readFile(t, filepath.Join(root, "dst", "site", "keep.txt")) != "keep" {
		t.Fatal("merge removed a file that was not in the source")
	}

	writeFile(t, filepath.Join(root, "dst", "file"), "x", 0o644)
	if _, err := service.Copy(filepath.Join(root, "src", "site"), filepath.Join(root, "dst", "file"), ConflictOverwrite); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("folder over file: %v", err)
	}
}

func TestCopyIntoItselfIsRefused(t *testing.T) {
	root := t.TempDir()
	service := NewService(&config.Config{})
	writeFile(t, filepath.Join(root, "dir", "sub", "f"), "x", 0o644)
	writeFile(t, filepath.Join(root, "dirx", "f"), "x", 0o644)

	for _, dst := range []string{filepath.Join(root, "dir", "dir"), filepath.Join(root, "dir", "sub", "dir")} {
		if _, err := service.Copy(filepath.Join(root, "dir"), dst, ConflictFail); !errors.Is(err, ErrCopyIntoItself) {
			t.Errorf("copy into %s: got %v", dst, err)
		}
		if _, err := service.Move(filepath.Join(root, "dir"), dst, ConflictFail); !errors.Is(err, ErrCopyIntoItself) {
			t.Errorf("move into %s: got %v", dst, err)
		}
	}
	// A sibling whose name starts the same is not inside.
	if _, err := service.Copy(filepath.Join(root, "dir"), filepath.Join(root, "dirx", "dir"), ConflictFail); err != nil {
		t.Fatalf("copy to a sibling: %v", err)
	}
	// Overwriting the folder that contains the source is refused.
	if _, err := service.Copy(filepath.Join(root, "dir", "sub"), filepath.Join(root, "dir"), ConflictOverwrite); !errors.Is(err, ErrCopyIntoItself) {
		t.Fatalf("overwrite the parent: %v", err)
	}
}

func TestCopyAndMoveRespectProtectedPaths(t *testing.T) {
	service := NewService(&config.Config{})
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f"), "x", 0o644)

	if _, err := service.Copy(filepath.Join(root, "f"), "/etc/gloski-copy-test", ConflictFail); !errors.Is(err, ErrDangerousPath) {
		t.Fatalf("copy into /etc: %v", err)
	}
	// A path that does not exist: if the protection ever broke, nothing real moves.
	if _, err := service.Move("/etc/gloski-no-such-file", filepath.Join(root, "moved"), ConflictFail); !errors.Is(err, ErrDangerousPath) {
		t.Fatalf("move out of /etc: %v", err)
	}
	if _, err := os.Stat("/etc/hostname"); err == nil {
		// Copying out of a protected directory is allowed: it changes nothing there.
		if _, err := service.Copy("/etc/hostname", filepath.Join(root, "hostname"), ConflictFail); err != nil {
			t.Fatalf("copy out of /etc: %v", err)
		}
	}
}

func TestMoveRenamesAndSkipsInPlace(t *testing.T) {
	root := t.TempDir()
	service := NewService(&config.Config{})
	src := filepath.Join(root, "a", "f.txt")
	writeFile(t, src, "x", 0o644)

	if result, err := service.Move(src, src, ConflictFail); err != nil || !result.Skipped {
		t.Fatalf("move onto itself: %+v %v", result, err)
	}
	dst := filepath.Join(root, "b", "f.txt")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := service.Move(src, dst, ConflictFail)
	if err != nil || result.Bytes != 0 || readFile(t, dst) != "x" {
		t.Fatalf("move: %+v %v", result, err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatal("source still exists after a move")
	}
}

func TestMoveAcrossFilesystemsCopiesThenDeletes(t *testing.T) {
	previous := moveRename
	moveRename = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { moveRename = previous })

	root := t.TempDir()
	service := NewService(&config.Config{})
	src := filepath.Join(root, "a", "tree")
	writeFile(t, filepath.Join(src, "one.txt"), "1", 0o600)
	writeFile(t, filepath.Join(src, "deep", "two.txt"), "22", 0o644)
	dst := filepath.Join(root, "b", "tree")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}

	result, err := service.Move(src, dst, ConflictFail)
	if err != nil {
		t.Fatal(err)
	}
	if result.Bytes != 3 {
		t.Fatalf("bytes = %d, want 3 (copied, not renamed)", result.Bytes)
	}
	if readFile(t, filepath.Join(dst, "deep", "two.txt")) != "22" {
		t.Fatal("tree not copied")
	}
	if info, err := os.Stat(filepath.Join(dst, "one.txt")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode not kept: %v %v", info, err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatal("source not removed after a copy-and-delete move")
	}

	// A pipe inside the tree cannot be copied, so the move fails and the
	// source stays rather than losing the pipe; a copy leaves it out.
	piped := filepath.Join(root, "piped")
	writeFile(t, filepath.Join(piped, "f"), "f", 0o644)
	if err := syscall.Mkfifo(filepath.Join(piped, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Move(piped, filepath.Join(root, "b", "piped"), ConflictFail); !errors.Is(err, ErrSpecialFile) {
		t.Fatalf("move with a pipe: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(piped, "fifo")); err != nil {
		t.Fatal("source pipe removed by a failed move")
	}
	if _, err := os.Lstat(filepath.Join(root, "b", "piped")); !os.IsNotExist(err) {
		t.Fatal("failed move left a target")
	}
	if _, err := service.Copy(piped, filepath.Join(root, "b", "piped-copy"), ConflictFail); err != nil {
		t.Fatalf("copy with a pipe: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "b", "piped-copy", "fifo")); !os.IsNotExist(err) {
		t.Fatal("copy should leave the pipe out")
	}

	// Any other rename error is reported, and the source stays.
	moveRename = func(string, string) error { return syscall.EACCES }
	writeFile(t, filepath.Join(root, "c"), "c", 0o644)
	if _, err := service.Move(filepath.Join(root, "c"), filepath.Join(root, "b", "c"), ConflictFail); !errors.Is(err, syscall.EACCES) {
		t.Fatalf("got %v, want EACCES", err)
	}
	if _, err := os.Stat(filepath.Join(root, "c")); err != nil {
		t.Fatal("source removed after a failed move")
	}
}

func TestNumberedName(t *testing.T) {
	for base, want := range map[string]string{
		"notes.txt":      "notes (2).txt",
		"archive.tar.gz": "archive.tar (2).gz",
		".bashrc":        ".bashrc (2)",
		"folder":         "folder (2)",
		".config.json":   ".config (2).json",
	} {
		if got := NumberedName(base, 2); got != want {
			t.Errorf("NumberedName(%q) = %q, want %q", base, got, want)
		}
	}
}
