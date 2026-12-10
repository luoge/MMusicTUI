package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCookieStorePersistsWith0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	store, err := NewCookieStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("qq", "qm_keyst=abc; uin=123"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600, got %o", perm)
	}
	reloaded, err := NewCookieStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get("qq"); got != "qm_keyst=abc; uin=123" {
		t.Fatalf("unexpected cookie: %q", got)
	}
}
