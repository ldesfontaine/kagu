package testkit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"testing"
)

// SkipOutsideCI arrête le test faute d'un prérequis : un échec quand la
// variable CI est posée (un saut y masquerait un prérequis que la CI ne pose
// plus), un saut sinon.
func SkipOutsideCI(t testing.TB, reasonInCI, reasonLocal string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatal(reasonInCI)
		return
	}
	t.Skip(reasonLocal)
}

// EmptyRoot ouvre une racine sur un dossier neuf, fermée en fin de test.
func EmptyRoot(t testing.TB) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// ClosedPort rend un port de la boucle locale où personne n'écoute.
func ClosedPort(t testing.TB) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

// AcceptingLoopback ouvre un écouteur TCP sur la boucle locale, qui accepte
// et referme chaque connexion, et rend son adresse : la cible d'une sonde vers
// le réseau local qui n'a rien à servir. Fermé en fin de test.
func AcceptingLoopback(t testing.TB) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return listener.Addr().String()
}

// SHA256Hex rend l'empreinte SHA-256 du contenu, en hexadécimal.
func SHA256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// MustJSON encode la valeur ou fait échouer le test.
func MustJSON(t testing.TB, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}
