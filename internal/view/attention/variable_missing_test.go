package attention

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// G1 R-G1-11, D3 : le genre variable_missing est déclaré une fois, par
// attention.Define, et la liste le rend (une seule source) : ni un second
// Define, ni une liste refaite ailleurs.
func TestR_G1_11_VariableMissingIsDefinedOnce(t *testing.T) {
	if !slices.Contains(Kinds(), Kind("variable_missing")) {
		t.Fatalf("kinds %v: variable_missing is not defined", Kinds())
	}
	var defines []string
	root := filepath.Join("..", "..", "..")
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(source), `Define("variable_missing")`) {
			defines = append(defines, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "internal", "view", "attention", "attention.go"); !slices.Equal(defines, []string{want}) {
		t.Fatalf("variable_missing defined in %v, want once in %s", defines, want)
	}
}
