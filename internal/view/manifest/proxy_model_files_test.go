package manifest

import (
	"os"
	"path/filepath"
	"testing"
)

// Le modèle du proxy vit dans `internal/domain/proxymodel`, qui embarque
// `proxy.yml` et `traefik.yml` (go:embed) : un seul endroit à changer ici.
const (
	proxyModelDir   = "../../domain/proxymodel"
	proxyModelFile  = "proxy.yml"
	proxyStaticFile = "traefik.yml"
)

func readProxyFile(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(proxyModelDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// readProxyModel rend le modèle tel que livré avec le binaire.
func readProxyModel(t *testing.T) []byte { return readProxyFile(t, proxyModelFile) }

// readProxyStaticConfig rend le fichier statique de Traefik, `traefik.yml`.
func readProxyStaticConfig(t *testing.T) []byte { return readProxyFile(t, proxyStaticFile) }
