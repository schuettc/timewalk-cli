package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveWritesTheTokenFileMode600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes on windows")
	}
	dir := filepath.Join(t.TempDir(), ".timewalk")
	p := filepath.Join(dir, "token.json")
	if err := Save(p, &Token{AccessToken: "a", RefreshToken: "r", ExpiresAt: 1}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("token.json mode = %o, want 600", st.Mode().Perm())
	}
	dst, _ := os.Stat(dir)
	if dst.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %o, want 700", dst.Mode().Perm())
	}
	got, err := Load(p)
	if err != nil || got.RefreshToken != "r" {
		t.Fatalf("Load = %+v, %v", got, err)
	}
}
