package shape

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortNames_JudgeTheThreeForms(t *testing.T) {
	cases := []struct {
		name  string
		check func(string) error
		text  string
		ok    bool
	}{
		{"projet", ProjectName, "client-a", true},
		{"projet de 24", ProjectName, strings.Repeat("p", 24), true},
		{"projet de 25", ProjectName, strings.Repeat("p", 25), false},
		{"projet avec _", ProjectName, "client_a", false},
		{"projet en majuscules", ProjectName, "Client", false},
		{"projet qui finit par -", ProjectName, "client-", false},
		{"projet vide", ProjectName, "", false},
		{"service de 21", ServiceName, strings.Repeat("s", 21), true},
		{"service de 22", ServiceName, strings.Repeat("s", 22), false},
		{"environnement", EnvironmentName, "preprod", true},
		{"environnement de 16", EnvironmentName, strings.Repeat("e", 16), true},
		{"environnement de 17", EnvironmentName, strings.Repeat("e", 17), false},
		{"environnement avec -", EnvironmentName, "pre-prod", false},
		{"environnement vide", EnvironmentName, "", false},
		{"machine de 63", MachineName, strings.Repeat("m", 63), true},
		{"machine de 64", MachineName, strings.Repeat("m", 64), false},
		{"machine qui finit par -", MachineName, "vps-", false},
		{"machine en majuscules", MachineName, "VPS", false},
	}
	for _, c := range cases {
		if err := c.check(c.text); (err == nil) != c.ok {
			t.Errorf("%s (%q) : %v", c.name, c.text, err)
		}
	}
}

// shortenCase : une ligne de testdata/shorten.json, la table que le front
// relit aussi (names.test.ts) : la même proposition des deux côtés.
type shortenCase struct {
	Text      string `json:"text"`
	MaxLength int    `json:"max_length"`
	Want      string `json:"want"`
}

func TestR_C1_13_ShortenProposesTheSameNameAsTheScreen(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "shorten.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []shortenCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("empty case table")
	}
	for _, c := range cases {
		got := Shorten(c.Text, c.MaxLength)
		if got != c.Want || (got != "" && shortNameOf(got, c.MaxLength) != nil) {
			t.Errorf("Shorten(%q, %d) = %q, attendu %q", c.Text, c.MaxLength, got, c.Want)
		}
	}
}

func TestSuffixed_CutsTheNameNeverTheSuffix(t *testing.T) {
	if got := Suffixed("wiki", "vps-1", MaxProjectName); got != "wiki-vps-1" {
		t.Errorf("court : %q", got)
	}
	// Une machine au nom long ne vide pas le nom (relecture T05-10).
	if got := Suffixed("web", "backup-server-paris-0001", MaxProjectName); got != "w-backup-server-paris-00" || ProjectName(got) != nil {
		t.Errorf("suffixe long : %q", got)
	}
	got := Suffixed("my-very-long-service-nam", "vps-1", MaxProjectName)
	if got != "my-very-long-servi-vps-1" || ProjectName(got) != nil {
		t.Errorf("long : %q", got)
	}
}

// R-VIE-7 : un nom d'unité existant avec un point reste admis, et son
// ./data/<unité> ne change pas.
func TestR_VIE_7_AUnitNameWithADotStillNamesItsDataFolder(t *testing.T) {
	for _, name := range []string{"app.v2", "a.b.c", "db-1.old", "A"} {
		if !UnitName(name) {
			t.Errorf("%q devrait rester un nom d'unité", name)
		}
	}
	// Le nom de dossier est une autre forme : ni point, ni majuscule.
	for _, name := range []string{"app.v2", "App"} {
		if FolderName(name) {
			t.Errorf("%q n'est pas un nom de dossier", name)
		}
	}
}

func TestNameForms_RefuseWhatTheyDoNotName(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	hex := strings.Repeat("0f", 32)
	cases := []struct {
		name  string
		check func(string) bool
		text  string
		ok    bool
	}{
		{"unité de 63", UnitName, long(63), true},
		{"unité de 64", UnitName, long(64), false},
		{"unité qui commence par .", UnitName, ".a", false},
		{"unité avec espace", UnitName, "a b", false},
		{"unité avec /", UnitName, "a/../b", false},
		{"dossier", FolderName, "wiki_1-a", true},
		{"dossier de 64", FolderName, long(64), false},
		{"dossier vide", FolderName, "", false},
		{"slug avec _", Slug, "a_b", false},
		{"slug", Slug, "dest-1", true},
		{"tag de 128", Tag, long(128), true},
		{"tag de 129", Tag, long(129), false},
		{"tag qui commence par -", Tag, "-a", false},
		{"empreinte", Digest, "sha256:" + hex, true},
		{"empreinte sans préfixe", Digest, hex, false},
		{"empreinte en majuscules", Digest, "sha256:" + strings.ToUpper(hex), false},
		{"empreinte avec fin de ligne", Digest, "sha256:" + hex + "\n", false},
		{"hex64", Hex64, hex, true},
		{"hex63", Hex64, hex[1:], false},
		{"hex64 avec fin de ligne", Hex64, hex + "\n", false},
		{"chemin", DataPath, "/var/lib/app", true},
		{"chemin relatif", DataPath, "var/lib", false},
		{"chemin avec :", DataPath, "/data:ro", false},
		{"chemin avec espace", DataPath, "/a b", false},
		{"chemin de « / »", DataPath, "/", false},
		{"unité systemd", SystemdUnit, "nginx.service", true},
		{"unité systemd sans suffixe", SystemdUnit, "nginx", false},
		{"unité systemd avec /", SystemdUnit, "a/b.service", false},
		{"secret", PrintableASCII, "abc-123~", true},
		{"secret avec espace", PrintableASCII, "a b", false},
		{"secret vide", PrintableASCII, "", false},
		{"secret accentué", PrintableASCII, "é", false},
		{"port", Port, "8080:80/tcp", true},
		{"port seul", Port, "80", true},
		{"port 0", Port, "0", false},
		{"port 65536", Port, "65536", false},
		{"port hôte 70000", Port, "70000:80", false},
		{"port udp", Port, "53/udp", true},
		{"port sctp", Port, "53/sctp", false},
	}
	for _, c := range cases {
		if got := c.check(c.text); got != c.ok {
			t.Errorf("%s (%q) : %v", c.name, c.text, got)
		}
	}
}

func TestDebianForms(t *testing.T) {
	cases := []struct {
		name  string
		check func(string) bool
		input string
		want  bool
	}{
		{"paquet usuel", DebianPackage, "libc6", true},
		{"paquet avec plus et point", DebianPackage, "g++-12.dev", true},
		{"paquet d'une architecture étrangère", DebianPackage, "libc6:i386", true},
		{"paquet avec architecture vide", DebianPackage, "libc6:", false},
		{"paquet avec deux architectures", DebianPackage, "libc6:i386:amd64", false},
		{"paquet d'un signe", DebianPackage, "a", false},
		{"paquet en majuscules", DebianPackage, "Openssl", false},
		{"paquet avec espace", DebianPackage, "open ssl", false},
		{"paquet avec contrôle", DebianPackage, "openssl\x1b[0m", false},
		{"paquet trop long", DebianPackage, strings.Repeat("a", MaxDebianPackageName+1), false},
		{"version avec époque", DebianVersion, "1:2.38.1-5+deb12u4", true},
		{"version avec tilde", DebianVersion, "3.0.14-1~deb12u2", true},
		{"noyau Proxmox", DebianVersion, "6.8.12-4-pve", true},
		{"version vide", DebianVersion, "", false},
		{"version avec espace", DebianVersion, "1.0 2.0", false},
		{"version trop longue", DebianVersion, "1" + strings.Repeat("0", MaxDebianVersion), false},
	}
	for _, c := range cases {
		if got := c.check(c.input); got != c.want {
			t.Errorf("%s : %q → %v, attendu %v", c.name, c.input, got, c.want)
		}
	}
}
