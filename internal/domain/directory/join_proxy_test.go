package directory_test

import (
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// R-D1-15 : rejoindre le réseau du proxy change ce qui joint le service ;
// c'est une redéfinition (niveau 2), jamais un changement sûr.
func TestR_D1_15_JoinProxyIsARedefinition(t *testing.T) {
	after := declared()
	after.Units[0].JoinProxy = true
	safe, redefines := directory.Classify(declared(), after)
	if len(safe) != 0 {
		t.Errorf("safe %v, want none", fieldNames(safe))
	}
	if !slices.Contains(fieldNames(redefines), "units[app].join_proxy") {
		t.Errorf("redefines %v, want units[app].join_proxy", fieldNames(redefines))
	}
}
