package hostconn

import (
	"encoding/json"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
)

// PREP T07-01 : la clé `listening` (B-10, R-D5-13) n'existe pas encore dans
// Report. Ces tests la lisent par son JSON, la forme que le serveur reçoit :
// ils compilent sans le champ et rougissent tant qu'il manque. La forme
// proposée est `{"port": 80, "reach": "any"}` (PREP-T07-01.md §6, P2).

// listeningLine est une ligne de la clé, telle que le JSON la porte.
type listeningLine struct {
	Port  int    `json:"port"`
	Reach string `json:"reach"`
}

// listeningOf rend la clé du rapport, et si elle est écrite : une clé absente
// veut dire « l'agent ne sait pas » (agent d'avant, table illisible), une clé
// vide « rien n'écoute ».
func listeningOf(t *testing.T, report Report) (lines []listeningLine, written bool) {
	t.Helper()
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Listening *[]listeningLine `json:"listening"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("listening in %s: %v", raw, err)
	}
	if parsed.Listening == nil {
		return nil, false
	}
	return *parsed.Listening, true
}

// reportWith lit un rapport tel que le serveur le reçoit de l'agent.
func reportWith(t *testing.T, text string) Report {
	t.Helper()
	var report Report
	if err := json.Unmarshal([]byte(text), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

// Les lignes du noyau : l'état 0A écoute, 01 est établi, 02 est un SYN envoyé.
const listeningTCP = `   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 31 1 0 100 0 0 10 0
   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000   990        0 32 1 0 100 0 0 10 0
   2: 0A01A8C0:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 33 1 0 100 0 0 10 0
   3: 0A01A8C0:270F 1401A8C0:D431 01 00000000:00000000 00:00000000 00000000   990        0 34 1 0 100 0 0 10 0
   4: 0A01A8C0:1E61 1401A8C0:D432 02 00000000:00000000 00:00000000 00000000   990        0 35 1 0 100 0 0 10 0
`

const listeningTCP6 = `   0: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 41 1 0 100 0 0 10 0
   1: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 42 1 0 100 0 0 10 0
`

// R-D5-13 : la clé dit les ports TCP à l'état 0A, avec leur portée, rien
// d'autre : ni un port établi (9999), ni un SYN (7777). Le port 80 écoute en
// IPv4 et en IPv6 : une seule ligne. Le tri est celui des connexions (port,
// puis portée), pour que le même état donne le même rapport.
func TestR_D5_13_ReadReportsEveryTCPPortInListenState(t *testing.T) {
	report := Read(fake(writeProc(t, listeningTCP, listeningTCP6)))
	got, written := listeningOf(t, report)
	if !written {
		t.Fatal("a readable table writes the listening key")
	}
	want := []listeningLine{{22, "address"}, {80, "any"}, {443, "any"}, {8080, "loopback"}}
	if !slices.Equal(got, want) {
		t.Fatalf("listening = %+v, want %+v", got, want)
	}
	if err := report.Validate(); err != nil {
		t.Errorf("what the agent reads, the server accepts: %v", err)
	}
}

// Le piège du ticket : « libre » et « inconnu » ne se confondent pas. Une
// table lue où rien n'écoute écrit `listening: []` ; une table illisible, ou
// un agent d'avant, n'écrit pas la clé. Le serveur n'installe que sur le
// premier cas (R-D5-13).
func TestR_D5_13_FreeAndUnknownAreNotTheSameReport(t *testing.T) {
	free := Read(fake(writeProc(t, "", "")))
	lines, written := listeningOf(t, free)
	if !written || len(lines) != 0 {
		t.Fatalf("nothing listens: written %v, lines %+v; want the key written and empty", written, lines)
	}
	raw, _ := json.Marshal(free)
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(raw, &keys)
	if string(keys["listening"]) != "[]" {
		t.Fatalf("an empty key is [] on the wire, not null: %s", raw)
	}

	if _, written := listeningOf(t, Read(Source{ProcNet: t.TempDir() + "/absent"})); written {
		t.Error("an unreadable table says nothing about the ports")
	}
	if _, written := listeningOf(t, reportWith(t, `{"available":true,"connections":[]}`)); written {
		t.Error("a report of an older agent has no listening key")
	}
}

// tcp6 manquant (IPv6 coupé) ne rend pas la clé inconnue : tcp suffit. tcp
// manquant, si : la table n'est pas lue (Read le fait déjà pour les
// connexions).
func TestR_D5_13_AMissingTcp6StillWritesTheKey(t *testing.T) {
	dir := writeProc(t, listeningTCP, "")
	if err := os.Remove(dir + "/tcp6"); err != nil {
		t.Fatal(err)
	}
	lines, written := listeningOf(t, Read(fake(dir)))
	if !written || !slices.Contains(lines, listeningLine{80, "any"}) {
		t.Fatalf("listening = %+v (written %v)", lines, written)
	}
}

// Sécurité : la clé ne porte ni compte, ni processus, ni adresse (une
// machine qui écoute sur une adresse dit « address », pas laquelle).
func TestR_D5_13_ListeningCarriesNoAccountNorAddress(t *testing.T) {
	raw, err := json.Marshal(Read(fake(writeProc(t, listeningTCP, listeningTCP6))))
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Listening []map[string]any `json:"listening"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Listening) == 0 {
		t.Fatal("no listening key to inspect")
	}
	for _, line := range parsed.Listening {
		for key := range line {
			if !slices.Contains([]string{"port", "reach", "protocol"}, key) {
				t.Errorf("listening line %v carries %q", line, key)
			}
		}
	}
	// L'adresse de la machine n'est dans le rapport nulle part.
	if strings.Contains(string(raw), "192.168.1.10") {
		t.Errorf("the report leaks the address of the machine: %s", raw)
	}
}

// Le serveur ne croit pas l'agent (un pair peut mentir) : un rapport dont la
// clé sort de ce qu'un agent relève est refusé en entier.
func TestR_D5_13_TheServerRejudgesTheListeningKey(t *testing.T) {
	good := reportWith(t, `{"available":true,"connections":[],"listening":[{"port":80,"reach":"any"},{"port":22,"reach":"address"},{"port":8080,"reach":"loopback"}]}`)
	if err := good.Validate(); err != nil {
		t.Fatalf("a good key is refused: %v", err)
	}
	if lines, written := listeningOf(t, good); !written || len(lines) != 3 {
		t.Fatalf("the key does not survive the wire: %+v (written %v)", lines, written)
	}
	bad := map[string]string{
		"port zero":              `{"available":true,"connections":[],"listening":[{"port":0,"reach":"any"}]}`,
		"port too high":          `{"available":true,"connections":[],"listening":[{"port":65536,"reach":"any"}]}`,
		"unknown reach":          `{"available":true,"connections":[],"listening":[{"port":80,"reach":"everywhere"}]}`,
		"empty reach":            `{"available":true,"connections":[],"listening":[{"port":80,"reach":""}]}`,
		"duplicate line":         `{"available":true,"connections":[],"listening":[{"port":80,"reach":"any"},{"port":80,"reach":"any"}]}`,
		"listening while unread": `{"available":false,"reason":"unreadable","connections":[],"listening":[{"port":80,"reach":"any"}]}`,
		"a null line":            `{"available":true,"connections":[],"listening":[null]}`,
		"a number for the reach": `{"available":true,"connections":[],"listening":[{"port":80,"reach":1}]}`,
		"a string for the port":  `{"available":true,"connections":[],"listening":[{"port":"80","reach":"any"}]}`,
		"a port as a float":      `{"available":true,"connections":[],"listening":[{"port":80.5,"reach":"any"}]}`,
	}
	for name, text := range bad {
		var report Report
		if err := json.Unmarshal([]byte(text), &report); err != nil {
			continue // refusé dès la lecture : la forme n'entre même pas
		}
		if report.Validate() == nil {
			t.Errorf("%s: report accepted", name)
		}
	}
}

// La borne de la clé est celle des connexions : 512 lignes au plus (P3).
func TestR_D5_13_TheListeningKeyIsBounded(t *testing.T) {
	lines := make([]listeningLine, 0, MaxConnections+1)
	for port := 1; port <= MaxConnections+1; port++ {
		lines = append(lines, listeningLine{port, "any"})
	}
	body, _ := json.Marshal(map[string]any{"available": true, "connections": []Connection{}, "listening": lines})
	var report Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	if report.Validate() == nil {
		t.Errorf("%d listening lines accepted, the bound is %d", len(lines), MaxConnections)
	}
	body, _ = json.Marshal(map[string]any{"available": true, "connections": []Connection{}, "listening": lines[:MaxConnections]})
	var edge Report
	if err := json.Unmarshal(body, &edge); err != nil {
		t.Fatal(err)
	}
	if err := edge.Validate(); err != nil {
		t.Errorf("%d lines refused: %v", MaxConnections, err)
	}
}

// Un agent d'avant, qui n'écrit pas la clé, reste accepté : le serveur sait
// seulement qu'il ne sait pas (garde, verte avant comme après le code).
func TestR_D5_13_AReportWithoutTheKeyIsStillAccepted(t *testing.T) {
	report := reportWith(t, `{"available":true,"connections":[{"port":3000,"origin":"internet"}]}`)
	if err := report.Validate(); err != nil {
		t.Fatalf("an older report is refused: %v", err)
	}
}

// Une mesure : un vrai socket qui écoute sur la boucle locale est dans la
// clé, avec la portée « loopback ». Sans /proc/net/tcp, le test saute.
func TestR_D5_13_RealListenerIsSeen(t *testing.T) {
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skip("pas de /proc/net/tcp")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skip("pas de bouclage IPv4")
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	lines, written := listeningOf(t, Read(Local()))
	if !written {
		t.Fatal("the real table writes the key")
	}
	if !slices.Contains(lines, listeningLine{port, "loopback"}) {
		t.Fatalf("the listener on %d is not in %+v", port, lines)
	}
}

// Q-T07-11-1 : setup dit qui tient 80 et 443 par le même lecteur que la clé,
// et ne nomme que le compte : root tient 80 en IPv4 et en IPv6, 443 en IPv6
// (un compte, une fois) ; le port 8080 (uid 990) n'est pas demandé.
func TestHoldersOf_NamesTheAccountsThatListenOnThePorts(t *testing.T) {
	source := fake(writeProc(t, listeningTCP, listeningTCP6))
	holders, err := HoldersOf(source, []int{80, 443})
	if err != nil || !slices.Equal(holders, []string{"root"}) {
		t.Fatalf("holders %v, %v", holders, err)
	}
	free, err := HoldersOf(source, []int{81})
	if err != nil || len(free) != 0 {
		t.Fatalf("a free port has holders %v, %v", free, err)
	}
	if _, err := HoldersOf(Source{ProcNet: t.TempDir() + "/absent"}, []int{80}); err == nil {
		t.Fatal("an unreadable table says the ports are free")
	}
}
