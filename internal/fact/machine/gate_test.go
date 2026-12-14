package machine

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// codeLines rend un fichier livré sans ses commentaires : les lignes que
// systemd lit.
func codeLines(t *testing.T, path string) string {
	t.Helper()
	shipped, err := os.ReadFile(path) // #nosec G304 -- le fichier livré, lu par un test.
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for line := range strings.SplitSeq(string(shipped), "\n") {
		if !strings.HasPrefix(line, "#") {
			kept = append(kept, line)
		}
	}
	return strings.TrimRight(strings.Join(kept, "\n"), "\n")
}

// R-A5-1 : la socket est à root et au groupe de l'agent en 0660, une
// connexion une demande, huit au plus ; l'unité d'une connexion ne laisse
// passer que AF_UNIX et AF_NETLINK, jamais AF_INET ni AF_INET6 : la porte
// n'ouvre aucune socket réseau.
func TestR_A5_1_TheGateUnitHasNoAFInet(t *testing.T) {
	service := GateServiceLines()
	var families []string
	for _, line := range service {
		if value, found := strings.CutPrefix(line, "RestrictAddressFamilies="); found {
			families = append(families, value)
		}
	}
	if len(families) != 1 || families[0] != "AF_UNIX AF_NETLINK" {
		t.Fatalf("RestrictAddressFamilies = %q, want exactly AF_UNIX AF_NETLINK", families)
	}
	for _, unit := range [][]string{service, GateSocketLines("kagu-agent")} {
		if text := strings.Join(unit, "\n"); strings.Contains(text, "AF_INET") {
			t.Fatalf("a gate unit names AF_INET:\n%s", text)
		}
	}
	for _, want := range []string{
		"ListenStream=" + brand.GateSocket, "SocketUser=root", "SocketGroup=kagu-agent", "SocketMode=0660", "Accept=yes", "MaxConnections=8",
	} {
		if !slices.Contains(GateSocketLines("kagu-agent"), want) {
			t.Errorf("the gate socket lacks %q", want)
		}
	}
	if !slices.Contains(service, "ExecStart="+brand.GatePath+" "+GateCommand) || !slices.Contains(service, "StandardInput=socket") {
		t.Fatalf("the gate unit does not run the root copy on the socket:\n%s", strings.Join(service, "\n"))
	}
	// La socket de la porte est un chemin Unix : aucune adresse réseau.
	if strings.Contains(brand.GateSocket, ":") || !strings.HasPrefix(brand.GateSocket, "/run/") {
		t.Fatalf("the gate socket %q is not a path under /run", brand.GateSocket)
	}
}

// Les unités que grant pose sont celles des fichiers livrés, commentaires mis
// à part : un seul texte de référence, deux présentations.
func TestGateUnitLines_MatchTheShippedUnits(t *testing.T) {
	// Le groupe du compte de l'agent : celui de l'unité livrée.
	for path, lines := range map[string][]string{
		"../../../docs/installation/kagu-gate.socket":   GateSocketLines(brand.AgentAccount),
		"../../../docs/installation/kagu-gate@.service": GateServiceLines(),
	} {
		if got, want := strings.Join(lines, "\n"), codeLines(t, path); got != want {
			t.Errorf("%s differs from the unit grant lays.\ngrant:\n%s\nshipped:\n%s", path, got, want)
		}
	}
}
