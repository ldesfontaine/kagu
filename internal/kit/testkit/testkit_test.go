package testkit

import (
	"encoding/hex"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"testing"
)

func TestSHA256Hex_KnownValue(t *testing.T) {
	const emptySum = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := SHA256Hex(nil); got != emptySum {
		t.Fatalf("got %s", got)
	}
}

func TestClosedPort_NobodyListens(t *testing.T) {
	port := ClosedPort(t)
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err == nil {
		_ = conn.Close()
		t.Fatal("the port must be closed")
	}
}

func TestEmptyRoot_StartsEmpty(t *testing.T) {
	root := EmptyRoot(t)
	directory, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	names, err := directory.Readdirnames(-1)
	if err != nil || len(names) != 0 {
		t.Fatalf("a new root must be empty, got %v (%v)", names, err)
	}
}

func TestMustJSON_EncodesTheValue(t *testing.T) {
	if got := string(MustJSON(t, map[string]int{"a": 1})); got != `{"a":1}` {
		t.Fatalf("got %s", got)
	}
}

// R-D3-9 : la recherche d'une valeur témoin voit aussi le JSON échappé deux
// fois et l'hexadécimal.
func TestR_D3_9_WitnessSearchSeesDoubleEscapedJSONAndHex(t *testing.T) {
	const value = `pa&ss"w<rd`
	once, _ := json.Marshal(value)
	twice, _ := json.Marshal(string(once))
	places := map[string]string{
		"double json":     "body=" + string(twice),
		"hex":             "dump " + hex.EncodeToString([]byte(value)),
		"hex upper":       "dump " + strings.ToUpper(hex.EncodeToString([]byte(value))),
		"innocent":        "nothing here " + hex.EncodeToString([]byte("autre chose")),
		"innocent quoted": `{"x":"autre"}`,
	}
	found := strings.Join(FindWitness(places, value), "\n")
	for _, place := range []string{"double json", "hex", "hex upper"} {
		if !strings.Contains(found, place+" (") {
			t.Errorf("%s is not found:\n%s", place, found)
		}
	}
	if strings.Contains(found, "innocent") {
		t.Errorf("an innocent place is reported:\n%s", found)
	}
}
