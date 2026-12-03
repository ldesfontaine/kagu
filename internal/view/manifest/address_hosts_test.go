package manifest_test

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// apply refuse ce que le serveur refuse (R-ADR-8, R-D5-16 : « au serveur et
// dans apply ») : l'adresse sur l'hôte de l'interface ou sur celui d'un autre
// service est un refus du plan, de clé address.host_reserved ou
// address.host_taken, par le juge unique de internal/domain/directory
// (JudgeClaim, qui prend JudgeAddress). Le juge, lui, est tenu côté serveur
// (api_address_hosts_test.go) ; ici, le fichier le consulte et n'en juge aucun.

const (
	interfaceURL    = "https://kagu.example.org"
	keyHostReserved = "address.host_reserved"
	keyHostTaken    = "address.host_taken"
	keyHostInvalid  = "address.host_invalid"
	proxyID         = "svc_00000000000000b2"
)

// addressBench : l'annuaire d'amorçage, l'hôte de l'interface posé, et le
// wiki qui tient wiki.example.org.
func addressBench(t *testing.T) (*bench, string) {
	t.Helper()
	b, _ := seeded(t)
	b.directory.SetInterfaceURL(interfaceURL)
	if _, err := b.directory.AddAddress(context.Background(), wikiID, directory.AddressRequest{Host: "wiki.example.org"}); err != nil {
		t.Fatal(err)
	}
	b.writes.reset()
	return b, string(b.export(t))
}

// at est une adresse du fichier : un nom et un chemin.
type at struct{ host, path string }

// exportedAddresses est le bloc « addresses » que l'export écrit.
var exportedAddresses = regexp.MustCompile(`(?m)^ *addresses:\n(?: *- host: .*\n *path: .*\n)+`)

// setAddresses remplace les adresses du service dans le fichier : sans
// adresse, la clé est là et vide, ce qui les retire toutes. Le fichier est un
// export où seul un service porte des adresses ; elles sont retirées d'abord.
func setAddresses(t *testing.T, text, serviceName string, addresses ...at) string {
	t.Helper()
	text = dropAddresses(t, text)
	head := regexp.MustCompile(`(?m)^( *)name: ` + regexp.QuoteMeta(serviceName) + `\n`)
	if len(head.FindAllString(text, -1)) != 1 {
		t.Fatalf("service %q must appear once in:\n%s", serviceName, text)
	}
	return head.ReplaceAllStringFunc(text, func(found string) string {
		indent := found[:len(found)-len(strings.TrimLeft(found, " "))]
		block := found
		if len(addresses) == 0 {
			return block + indent + "addresses: []\n"
		}
		block += indent + "addresses:\n"
		for _, item := range addresses {
			block += indent + "  - host: " + item.host + "\n" + indent + "    path: " + item.path + "\n"
		}
		return block
	})
}

// dropAddresses retire les blocs « addresses » de l'export : le fichier n'en
// dit rien.
func dropAddresses(t *testing.T, text string) string {
	t.Helper()
	return exportedAddresses.ReplaceAllString(text, "")
}

func addressesOf(t *testing.T, b *bench, serviceID string) []string {
	t.Helper()
	found, err := b.db.ListAddresses(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	listed := []string{}
	for _, item := range found {
		listed = append(listed, item.Host+item.Path)
	}
	return listed
}

func TestR_ADR_8_ApplyRefusesAnAddressOnTheInterfaceHostInEveryForm(t *testing.T) {
	b, exported := addressBench(t)
	for _, host := range []string{"kagu.example.org", "KAGU.Example.Org", "kagu.example.org."} {
		for _, path := range []string{"/", "/join", "/api/x"} {
			text := setAddresses(t, exported, "proxy", at{host, path})
			b.requireRefused(t, text, false, keyHostReserved)
		}
	}
}

func TestR_ADR_8_ApplyRefusesTheInterfaceHostInItsPunycodeForm(t *testing.T) {
	b, _ := seeded(t)
	b.directory.SetInterfaceURL("https://xn--caf-dma.example.org")
	exported := string(b.export(t))
	text := setAddresses(t, exported, "proxy", at{"XN--CAF-DMA.example.org", "/"})
	b.requireRefused(t, text, false, keyHostReserved)
	// Le nom accentué n'est pas une forme de l'hôte : il se refuse comme un nom
	// qui n'est pas ASCII, sans être pris pour celui de l'interface.
	accented := setAddresses(t, exported, "proxy", at{"café.example.org", "/"})
	b.requireRefused(t, accented, false, keyHostInvalid)
}

func TestR_ADR_8_ApplyRefusesAnAddressOnAnotherServicesHost(t *testing.T) {
	b, exported := addressBench(t)
	text := setAddresses(t, exported, "proxy", at{"Wiki.example.org", "/admin"})
	b.requireRefused(t, text, false, keyHostTaken)
}

// Un hôte que le fichier retire à un service ne passe pas à un autre dans le
// même fichier : le plan juge contre la base, la relance converge.
func TestR_ADR_8_ApplyDoesNotMoveAHostBetweenServicesInOnePass(t *testing.T) {
	b, exported := addressBench(t)
	text := setAddresses(t, exported, "wiki")
	text = setAddresses(t, text, "proxy", at{"wiki.example.org", "/"})
	b.requireRefused(t, text, false, keyHostTaken)
}

func TestR_ADR_8_ApplyRefusesTwoNewServicesOnTheSameHost(t *testing.T) {
	b, exported := addressBench(t)
	service := func(name string) string {
		return "  - machine: app-1\n    name: " + name + "\n    nature: application\n    origin: container\n    addresses:\n" +
			"      - host: shared.example.org\n        path: /" + name + "\n    units:\n      - name: " + name + "\n        image: example/" + name +
			"\n        version: \"1\"\n        container_name: " + name + "\n"
	}
	text := replaceOnce(t, exported, "\nservices:\n", "\nservices:\n"+service("first")+service("second"))
	plan := b.requireRefused(t, text, false, keyHostTaken)
	if len(plan.Problems) != 1 {
		t.Fatalf("one of the two is refused, the other holds the host: %+v", plan.Problems)
	}
}

func TestR_ADR_8_ApplyKeepsAServiceOnItsOwnHost(t *testing.T) {
	b, exported := addressBench(t)
	if plan := b.plan(t, exported, false); !plan.Applicable() || len(plan.Changes) != 0 {
		t.Fatalf("the export of an address reads back as nothing: %+v %v", plan.Problems, changeLabels(plan))
	}
	// Un second chemin sur le même hôte, et le service le garde.
	text := setAddresses(t, exported, "wiki", at{"wiki.example.org", "/"}, at{"wiki.example.org", "/docs"})
	apply, plan := b.apply(t, text, false)
	if apply.Done != 1 || len(plan.Changes) != 1 || plan.Changes[0].Fields[0].Field != "addresses" {
		t.Fatalf("one change, the addresses: %v", plan.Changes)
	}
	if got := addressesOf(t, b, wikiID); !slices.Equal(got, []string{"wiki.example.org/", "wiki.example.org/docs"}) {
		t.Fatalf("addresses %v", got)
	}
	// Le service n'est pas réécrit pour ses seules adresses.
	if calls := b.writes.written(); slices.ContainsFunc(calls, func(call string) bool { return strings.HasPrefix(call, "UpdateService") }) {
		t.Fatalf("an address change rewrote the service: %v", calls)
	}
	// Retirer la clé ne retire rien ; la vider retire tout.
	if again := b.plan(t, exported, false); len(again.Changes) != 1 {
		t.Fatalf("the earlier export now removes /docs: %v", changeLabels(again))
	}
	b.apply(t, setAddresses(t, exported, "wiki"), false)
	if got := addressesOf(t, b, wikiID); len(got) != 0 {
		t.Fatalf("an empty list keeps %v", got)
	}
}

func TestR_ADR_8_AServiceWithoutTheKeyKeepsItsAddresses(t *testing.T) {
	b, exported := addressBench(t)
	text := dropAddresses(t, exported)
	if plan := b.plan(t, text, false); len(plan.Changes) != 0 || !plan.Applicable() {
		t.Fatalf("no key, no change: %+v %v", plan.Problems, changeLabels(plan))
	}
}

func TestR_ADR_8_ARefusedAddressWritesNothingOfTheFile(t *testing.T) {
	b, exported := addressBench(t)
	// Un titre à changer et un nom réservé : le refus emporte tout le fichier.
	text := replaceOnce(t, exported, "    title: Wiki\n", "    title: Autre titre\n")
	text = setAddresses(t, text, "proxy", at{"kagu.example.org", "/join"})
	b.requireRefused(t, text, false, keyHostReserved)
}

func TestR_ADR_8_ANewServiceWritesItsAddressesAfterItself(t *testing.T) {
	b, exported := addressBench(t)
	text := replaceOnce(t, exported, "\nservices:\n", "\nservices:\n  - machine: app-1\n    name: fresh\n    nature: application\n    origin: container\n    addresses:\n"+
		"      - host: Fresh.Example.org\n        path: /\n    units:\n      - name: fresh\n        image: example/fresh\n        version: \"1\"\n        container_name: fresh\n")
	b.apply(t, text, false)
	calls := b.writes.written()
	if !slices.Equal(calls, []string{"CreateService fresh", "AddAddress fresh.example.org/"}) {
		t.Fatalf("writes %v", calls)
	}
}

// Une adresse hors du domaine de base de sa machine se signale ; sous le
// domaine, non (R-C1-11, R-D5-16). Le nom de l'interface n'est pas un signal :
// c'est un refus.
func TestR_C1_11_AnAddressOutsideTheBaseDomainIsSignalled(t *testing.T) {
	b, exported := addressBench(t)
	if _, err := b.machines.SetBaseDomain(context.Background(), remoteID, "apps.example.org"); err != nil {
		t.Fatal(err)
	}
	plan := b.plan(t, setAddresses(t, exported, "proxy",
		at{"proxy.apps.example.org", "/"}, at{"evilapps.example.org", "/"}, at{"elsewhere.example.net", "/"}), false)
	if !plan.Applicable() {
		t.Fatalf("problems %+v", plan.Problems)
	}
	want := []string{
		"manifest.warn_address service/infra/production/proxy evilapps.example.org",
		"manifest.warn_address service/infra/production/proxy elsewhere.example.net",
	}
	if got := warningLines(plan); !slices.Equal(got, want) {
		t.Fatalf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
