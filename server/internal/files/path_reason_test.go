package files

import (
	"errors"
	"strings"
	"testing"

	"github.com/ss497254/gloski/internal/config"
)

func TestProtectedPathErrorNamesTheDirectory(t *testing.T) {
	t.Setenv("HOME", "/home/tester")
	service := NewService(&config.Config{})

	for _, tt := range []struct{ path, root string }{
		{"/etc/passwd", "/etc"},
		{"/var/log/app.log", "/var"},
		{"/run/gloski", "/run"},
		{"/home/tester", "/home/tester"},
		{"/", "/"},
	} {
		err := service.Delete(tt.path)
		if !errors.Is(err, ErrDangerousPath) {
			t.Errorf("Delete(%q) error = %v, want ErrDangerousPath", tt.path, err)
			continue
		}
		if !strings.Contains(err.Error(), tt.root) {
			t.Errorf("Delete(%q) error = %q, want it to name %q", tt.path, err, tt.root)
		}
	}
}
