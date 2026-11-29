package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ss497254/gloski/internal/config"
)

func TestReadRefusesBinaryUnlessForced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.bin")
	if err := os.WriteFile(path, []byte("abc\x00def"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := NewService(&config.Config{AllowedPaths: []string{dir}})
	if _, err := service.Read(path, false); !errors.Is(err, ErrBinaryFile) {
		t.Fatalf("Read(force=false) error = %v, want ErrBinaryFile", err)
	}

	content, err := service.Read(path, true)
	if err != nil {
		t.Fatalf("Read(force=true) error = %v", err)
	}
	if content != "abc\x00def" {
		t.Fatalf("Read(force=true) = %q", content)
	}
}
