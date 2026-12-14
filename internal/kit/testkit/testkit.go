package testkit

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	_ "modernc.org/sqlite"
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

// DumpDatabase relit chaque table de la base du dossier d'état, chaque valeur
// en texte : ce qu'un « sqlite3 .dump » montrerait. La liste des tables vient
// de sqlite_master, une table ajoutée demain est lue sans retoucher le test.
func DumpDatabase(t testing.TB, stateDir string) string {
	t.Helper()
	path := filepath.Join(stateDir, brand.DatabaseFile)
	reader, err := sql.Open("sqlite", "file:"+path+"?"+url.Values{"mode": {"ro"}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	tables, err := reader.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	_ = tables.Close()
	var dump strings.Builder
	for _, name := range names {
		// Un nom de table ne se passe pas en paramètre : il se cite, guillemets
		// doublés.
		quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
		rows, err := reader.Query(`SELECT * FROM ` + quoted) // #nosec G202 -- le nom vient de sqlite_master, cité.
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for index := range values {
				pointers[index] = &values[index]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			for _, value := range values {
				if raw, isBytes := value.([]byte); isBytes {
					value = string(raw)
				}
				fmt.Fprintf(&dump, "%s: %v\n", name, value)
			}
		}
		_ = rows.Close()
	}
	return dump.String()
}

// WitnessForms rend ce que cherche la recherche d'une valeur témoin : la
// forme en clair, pour une URL (requête et chemin), citée comme Compose la
// cite (%q), dans un corps JSON, et en base64 (standard et URL, trois
// alignements : la valeur citée au milieu d'un texte ne tombe pas toujours
// sur une frontière de trois octets), dans un JSON lui-même mis dans une
// chaîne JSON (échappé deux fois), et en hexadécimal (minuscules et
// majuscules). Le masque (internal/kit/redact) n'en
// connaît que certaines (R-D3-9) ; la recherche en sait plus.
func WitnessForms(value string) []string {
	quoted := strconv.Quote(value)
	forms := []string{value, url.QueryEscape(value), url.PathEscape(value), quoted[1 : len(quoted)-1], jsonText(value), jsonText(jsonText(value)), hex.EncodeToString([]byte(value)), strings.ToUpper(hex.EncodeToString([]byte(value)))}
	for offset := range 3 {
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
			forms = append(forms, base64Core(encoding, offset, value))
		}
	}
	slices.Sort(forms)
	return slices.Compact(forms)
}

// jsonText est la valeur telle qu'un corps JSON l'écrit : « & » y devient
// &, et la forme en clair d'une réponse n'y serait pas vue.
func jsonText(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded[1 : len(encoded)-1])
}

// base64Core rend les caractères base64 de la valeur que le texte autour ne
// change pas : sans ceux qui mêlent ses bits à ceux d'un octet voisin.
func base64Core(encoding *base64.Encoding, offset int, value string) string {
	encoded := strings.TrimRight(encoding.EncodeToString([]byte(strings.Repeat("x", offset)+value)), "=")
	skipped := (offset*8 + 5) / 6
	return encoded[skipped : len(encoded)-1]
}

// FindWitness dit où la valeur sort, sous quelle forme : « lieu (forme) ».
func FindWitness(places map[string]string, value string) []string {
	var found []string
	for place, content := range places {
		for _, form := range WitnessForms(value) {
			if strings.Contains(content, form) {
				found = append(found, fmt.Sprintf("%s (%q)", place, form))
			}
		}
	}
	slices.Sort(found)
	return found
}
