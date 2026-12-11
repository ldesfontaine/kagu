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

// Sécurité : la clé ne porte ni processus ni adresse (une machine qui écoute
// sur une adresse dit « address », pas laquelle) ; le compte est un nom de
// compte, jamais un uid ni un chemin.
func TestR_D5_13_ListeningCarriesNoProcessNorAddress(t *testing.T) {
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
			if !slices.Contains([]string{"port", "reach", "protocol", "account"}, key) {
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

// Les tables UDP du noyau : l'état 07 sans pair est une socket liée ; 01 est
// une socket connectée à un pair, qui n'écoute pas.
const listeningUDP = `   0: 00000000:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 51 2 0
   1: 0100007F:1F90 00000000:0000 07 00000000:00000000 00:00000000 00000000   990        0 52 2 0
   2: 0A01A8C0:0044 1401A8C0:0043 01 00000000:00000000 00:00000000 00000000     0        0 53 2 0
   3: 0A01A8C0:1388 00000000:0000 07 00000000:00000000 00:00000000 00000000  4242        0 54 2 0
`

const listeningUDP6 = `   0: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000  1001        0 61 2 0
   1: 00000000000000000000000000000000:0035 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 62 2 0
`

func writeUDP(t *testing.T, dir, udp, udp6 string) {
	t.Helper()
	for name, body := range map[string]string{"udp": udp, "udp6": udp6} {
		if err := os.WriteFile(dir+"/"+name, []byte(header+body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// R-E2-1 : un port UDP lié sans pair est relevé, avec son protocole et son
// compte (uid 4242, sans nom connu : « uid-4242 »). Une socket connectée
// (état 01) n'écoute pas ; le port 53 d'IPv4 et celui d'IPv6 n'en font qu'une
// ligne ; le port TCP 80 et un port UDP égal restent deux lignes.
func TestR_E2_1_AnUnconnectedUDPPortIsReported(t *testing.T) {
	dir := writeProc(t, listeningTCP, listeningTCP6)
	writeUDP(t, dir, listeningUDP, listeningUDP6)
	report := Read(fake(dir))
	if report.Listening == nil {
		t.Fatal("a readable table writes the listening key")
	}
	want := []Listener{
		{Port: 22, Reach: ReachAddress, Protocol: ProtocolTCP, Account: "root"},
		{Port: 53, Reach: ReachAny, Protocol: ProtocolUDP, Account: "root"},
		{Port: 80, Reach: ReachAny, Protocol: ProtocolTCP, Account: "root"},
		{Port: 443, Reach: ReachAny, Protocol: ProtocolTCP, Account: "root"},
		{Port: 443, Reach: ReachAny, Protocol: ProtocolUDP, Account: "forgejo"},
		{Port: 5000, Reach: ReachAddress, Protocol: ProtocolUDP, Account: "uid-4242"},
		{Port: 8080, Reach: ReachLoopback, Protocol: ProtocolTCP, Account: "uid-990"},
		{Port: 8080, Reach: ReachLoopback, Protocol: ProtocolUDP, Account: "uid-990"},
	}
	if !slices.Equal(*report.Listening, want) {
		t.Fatalf("listening = %+v, want %+v", *report.Listening, want)
	}
	if err := report.Validate(); err != nil {
		t.Errorf("what the agent reads, the server accepts: %v", err)
	}
	if len(report.Connections) != 0 {
		t.Errorf("a UDP socket is not a connection: %+v", report.Connections)
	}
}

// udp et udp6 manquants (noyau sans UDP, IPv6 coupé) ne rendent pas la clé
// inconnue : tcp suffit, comme pour tcp6.
func TestR_E2_1_MissingUDPTablesStillWriteTheKey(t *testing.T) {
	report := Read(fake(writeProc(t, listeningTCP, listeningTCP6)))
	if report.Listening == nil || len(*report.Listening) != 4 {
		t.Fatalf("listening = %+v", report.Listening)
	}
}

// Les ports UDP ne tiennent pas un port du proxy et ne s'ajoutent pas aux
// détenteurs de setup : HoldersOf ne nomme que l'écoute TCP.
func TestR_E2_1_HoldersOfIgnoresUDP(t *testing.T) {
	dir := writeProc(t, listeningTCP, listeningTCP6)
	writeUDP(t, dir, listeningUDP, listeningUDP6)
	holders, err := HoldersOf(fake(dir), []int{443})
	if err != nil || !slices.Equal(holders, []string{"root"}) {
		t.Fatalf("holders %v, %v", holders, err)
	}
}

// Le serveur ne croit pas l'agent : un protocole inconnu, ou un compte qui
// n'en est pas un, refuse le rapport en entier ; un agent d'avant (sans
// protocole ni compte) reste accepté.
func TestR_E2_1_TheServerRejudgesProtocolAndAccount(t *testing.T) {
	for name, line := range map[string]string{
		"an older agent": `{"port":80,"reach":"any"}`,
		"udp":            `{"port":53,"reach":"any","protocol":"udp","account":"root"}`,
	} {
		if err := reportWith(t, `{"available":true,"connections":[],"listening":[`+line+`]}`).Validate(); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
	for name, line := range map[string]string{
		"unknown protocol":  `{"port":53,"reach":"any","protocol":"sctp"}`,
		"account is a path": `{"port":53,"reach":"any","protocol":"udp","account":"../etc"}`,
		"account too long":  `{"port":53,"reach":"any","protocol":"udp","account":"` + strings.Repeat("a", 40) + `"}`,
	} {
		if reportWith(t, `{"available":true,"connections":[],"listening":[`+line+`]}`).Validate() == nil {
			t.Errorf("%s: report accepted", name)
		}
	}
}
