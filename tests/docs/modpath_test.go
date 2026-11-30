package docs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestModulePathMatchesRepository guards MOD-PATH: the module path is case-sensitive and must match the GitHub repository.
func TestModulePathMatchesRepository(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(findRepoRoot(t), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	if want := "module github.com/BlaZe08-Dev/MiniCloud"; strings.TrimSpace(first) != want {
		t.Fatalf("go.mod module line = %q, want %q", first, want)
	}
}
