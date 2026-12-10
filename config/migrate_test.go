package config

import "testing"

func TestVersionedMigrationsMetadata(t *testing.T) {
	if LatestSchemaVersion() <= 0 {
		t.Fatalf("expected LatestSchemaVersion > 0, got %d", LatestSchemaVersion())
	}

	var prev int64
	seen := make(map[int64]bool, len(versionedMigrations))
	for _, m := range versionedMigrations {
		if m.version <= prev {
			t.Fatalf("migration version %d is not strictly increasing after %d", m.version, prev)
		}
		if seen[m.version] {
			t.Fatalf("duplicate migration version %d", m.version)
		}
		if m.name == "" {
			t.Fatalf("migration %d has empty name", m.version)
		}
		if m.up == nil {
			t.Fatalf("migration %d (%s) has nil up function", m.version, m.name)
		}
		seen[m.version] = true
		prev = m.version
	}
	if LatestSchemaVersion() != prev {
		t.Fatalf("LatestSchemaVersion() = %d, want %d", LatestSchemaVersion(), prev)
	}
}
