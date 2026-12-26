package migrations

import (
	"io/fs"
	"path"
	"strings"
	"testing"
)

func TestMigrationsHaveUpAndDownPairs(t *testing.T) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	up := map[string]bool{}
	down := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		base := strings.TrimSuffix(e.Name(), ".sql")
		switch {
		case strings.HasSuffix(base, ".up"):
			up[strings.TrimSuffix(base, ".up")] = true
		case strings.HasSuffix(base, ".down"):
			down[strings.TrimSuffix(base, ".down")] = true
		default:
			t.Errorf("unexpected migration filename: %s", e.Name())
		}
	}
	if len(up) == 0 {
		t.Fatal("no up migrations embedded")
	}
	for version := range up {
		if !down[version] {
			t.Errorf("missing down migration for %s", path.Base(version))
		}
	}
	for version := range down {
		if !up[version] {
			t.Errorf("missing up migration for %s", path.Base(version))
		}
	}
}
