package files

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ss497254/gloski/internal/config"
)

func TestListShowsLinkToFolderAsFolder(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "file.txt"), "x", 0o644)
	for name, target := range map[string]string{"dirlink": "real", "filelink": "file.txt", "broken": "missing"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}

	listing, err := NewService(&config.Config{}).List(root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"real": "directory", "file.txt": "file", "dirlink": "directory", "filelink": "file", "broken": "file"}
	for _, entry := range listing.Entries {
		if got := entry.Type; got != want[entry.Name] {
			t.Errorf("%s: type %q, want %q", entry.Name, got, want[entry.Name])
		}
		isLink := os.FileMode(entry.Mode)&os.ModeSymlink != 0
		if wantLink := entry.Name == "dirlink" || entry.Name == "filelink" || entry.Name == "broken"; isLink != wantLink {
			t.Errorf("%s: symlink mode %v, want %v", entry.Name, isLink, wantLink)
		}
		if entry.Owner == "" || entry.Group == "" {
			t.Errorf("%s: owner/group = %q/%q, want resolved names or numeric ids", entry.Name, entry.Owner, entry.Group)
		}
	}
}
