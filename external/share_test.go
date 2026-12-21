package external

import (
	"strings"
	"testing"
)

// Validation must fail before any socket access; the runtime path does not exist.
func TestDeleteShareByMountPointRejectsInvalidPaths(t *testing.T) {
	svc := NewShareService(t.TempDir() + "/missing")
	for name, p := range map[string]string{
		"empty": "", "relative": "mnt/a", "root": "/", "unclean": "/mnt/a/", "dotdot": "/mnt/../a",
		"double slash": "/mnt//a", "nul": "/mnt/a\x00b", "too long": "/" + strings.Repeat("a", 4096),
	} {
		err := svc.DeleteShareByMountPoint(p)
		if err == nil || strings.Contains(err.Error(), "not implemented") || strings.Contains(err.Error(), "no such file") {
			t.Errorf("%s: err = %v, want validation error", name, err)
		}
	}
}
