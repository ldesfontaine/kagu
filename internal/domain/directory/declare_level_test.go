package directory

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// levelDeclared est un service tel qu'en base, à deux unités gardées : une
// application du Hub et sa base. Les champs que les tickets suivants
// ajoutent se posent par les ponts de declare_level_prep_test.go.
func levelDeclared() ServiceDefinition {
	return ServiceDefinition{
		MachineID: "m_remote", Name: "blog", Title: "Blog", Nature: NatureApplication,
		Origin: OriginCompose, ComposeProject: "blog", EnvironmentID: "env_1",
		Units: []UnitDefinition{
			{ID: "unit_1", Name: "app", Image: "ghost", Version: "5.80", Ports: []string{"2368", "8443"}, DataMounts: []DataMount{{Name: "data", Path: "/var/lib/ghost"}}},
			{ID: "unit_2", Name: "db", Image: "mysql", Version: "8.0"},
		},
	}
}

// levelEdit change une copie de la déclaration ; l'unité app est la
// première.
func levelEdit(definition ServiceDefinition, edit func(*ServiceDefinition)) ServiceDefinition {
	definition.Units = slices.Clone(definition.Units)
	edit(&definition)
	return definition
}

func levelNames(fields []Field) []string {
	names := []string{}
	for _, field := range fields {
		names = append(names, field.Name)
	}
	return names
}

// R-D1-15 : par jeton, seule la version (et l'empreinte) d'une image déjà
// déclarée reste au niveau 1. Tout ce que la fiche cite au premier rang (le
// dépôt, command, entrypoint, health.test, un fichier déclaré, un dossier de
// données, une unité de plus) puis au second (un port publié, une valeur
// visible d'env, join_proxy), et ce qu'elle ne cite pas (expose,
// depends_on), est redéfini : la liste est blanche. Un changement sûr mêlé à
// un changement redéfini ne le cache pas. La comparaison est celle de la
// déclaration typée : un ordre de liste changé ne fait pas passer au niveau 1
// un changement d'image.
func TestR_D1_15_AnythingButTheVersionOfADeclaredImageIsLevel2(t *testing.T) {
	redefinitions := map[string]func(*testing.T, *ServiceDefinition){
		"another repository": func(_ *testing.T, d *ServiceDefinition) {
			d.Units[0].Image, d.Units[0].Version = "ghcr.io/x/debug", "1"
		},
		"another registry": func(_ *testing.T, d *ServiceDefinition) { d.Units[0].Image = "ghcr.io/library/ghost" },
		"command": func(t *testing.T, d *ServiceDefinition) {
			d.Units[0] = levelCommand(t, d.Units[0], []string{"sh", "-c", "env"})
		},
		"entrypoint": func(t *testing.T, d *ServiceDefinition) {
			d.Units[0] = levelEntrypoint(t, d.Units[0], []string{"/bin/sh"})
		},
		"health.test": func(_ *testing.T, d *ServiceDefinition) {
			d.Units[0].Health = &agentwire.ComposeHealth{Test: []string{"sh", "-c", "rm -rf /var/lib/ghost"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3}
		},
		"a declared file": func(t *testing.T, d *ServiceDefinition) {
			d.Units[0] = levelDeclaredFile(t, d.Units[0], "/etc/nginx/nginx.conf", "events {}")
		},
		"a data folder": func(_ *testing.T, d *ServiceDefinition) {
			d.Units[0].DataMounts = []DataMount{{Name: "data", Path: "/" + "etc"}}
		},
		"an added unit": func(_ *testing.T, d *ServiceDefinition) {
			d.Units = append(d.Units, UnitDefinition{Name: "debug", Image: "busybox", Version: "1.36"})
		},
		"a published port":  func(_ *testing.T, d *ServiceDefinition) { d.Units[0].Ports = append(d.Units[0].Ports, "22") },
		"a value of env":    func(_ *testing.T, d *ServiceDefinition) { d.Units[0].Env = map[string]string{"NODE_ENV": "x"} },
		"join_proxy":        func(t *testing.T, d *ServiceDefinition) { d.Units[0] = levelJoinProxy(t, d.Units[0]) },
		"expose":            func(_ *testing.T, d *ServiceDefinition) { d.Units[1].Expose = []string{"3306"} },
		"depends_on":        func(_ *testing.T, d *ServiceDefinition) { d.Units[0].DependsOn = []string{"db"} },
		"version + command": versionAnd(func(t *testing.T, d *ServiceDefinition) { d.Units[0] = levelCommand(t, d.Units[0], []string{"id"}) }),
		"version + port":    versionAnd(func(_ *testing.T, d *ServiceDefinition) { d.Units[0].Ports = []string{"2368"} }),
	}
	for label, edit := range redefinitions {
		t.Run(label, func(t *testing.T) {
			after := levelEdit(levelDeclared(), func(d *ServiceDefinition) { edit(t, d) })
			if _, redefines := Classify(levelDeclared(), after); len(redefines) == 0 {
				t.Fatalf("%s: nothing redefined, the token would act at level 1", label)
			}
		})
	}

	t.Run("the version alone", func(t *testing.T) {
		after := levelEdit(levelDeclared(), func(d *ServiceDefinition) {
			d.Units[0].Version = "5.81"
			d.Units[1].Digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		})
		safe, redefines := Classify(levelDeclared(), after)
		if len(redefines) != 0 || len(safe) != 2 {
			t.Fatalf("safe %v, redefines %v, want two safe changes", levelNames(safe), levelNames(redefines))
		}
	})

	// L'ordre d'une liste n'est jamais une raison de passer au niveau 1 :
	// l'image changée reste redéfinie quand les ports, ou les unités,
	// changent d'ordre à côté.
	for label, reorder := range map[string]func(*ServiceDefinition){
		"ports reordered": func(d *ServiceDefinition) { d.Units[0].Ports = []string{"8443", "2368"} },
		"units reordered": func(d *ServiceDefinition) { d.Units[0], d.Units[1] = d.Units[1], d.Units[0] },
	} {
		t.Run("an image change with "+label, func(t *testing.T) {
			after := levelEdit(levelDeclared(), func(d *ServiceDefinition) {
				d.Units[0].Image = "ghcr.io/x/debug"
				reorder(d)
			})
			_, redefines := Classify(levelDeclared(), after)
			if !slices.Contains(levelNames(redefines), "units[app].image") {
				t.Fatalf("redefines %v, want units[app].image in it", levelNames(redefines))
			}
		})
	}
}

// versionAnd mêle une version sûre à une autre différence.
func versionAnd(edit func(*testing.T, *ServiceDefinition)) func(*testing.T, *ServiceDefinition) {
	return func(t *testing.T, d *ServiceDefinition) {
		d.Units[0].Version = "5.81"
		edit(t, d)
	}
}

// R-D1-15 : des noms de variables sont sûrs, comme la version ; leur valeur
// visible (env) ne l'est pas. Un ajout de nom seul ne redéfinit rien.
func TestR_D1_15_VariableNamesStayAtLevel1(t *testing.T) {
	after := levelVariableNames(t, levelDeclared(), []string{"SMTP_PASSWORD"})
	safe, redefines := Classify(levelDeclared(), after)
	if len(redefines) != 0 || len(safe) == 0 {
		t.Fatalf("safe %v, redefines %v, want a safe change only", levelNames(safe), levelNames(redefines))
	}
}

// R-D1-16 : au moment de déclarer, l'hôte du registre de chaque image
// nouvelle (une unité ajoutée, une image changée) est jugé : local (la boucle
// locale, le pont Docker, un réseau privé, le lien-local, écrit ou résolu ;
// une seule adresse privée parmi d'autres suffit), non résolu, ou public.
func TestR_D1_16_TheRegistryHostIsJudged(t *testing.T) {
	judged := map[string]registryHost{
		"127.0.0.1:5000":       registryLocal,
		"172.17.0.1:5000":      registryLocal,
		"192.168.1.10:5000":    registryLocal,
		"10.0.0.5":             registryLocal,
		"100.64.0.1:5000":      registryLocal,
		"169.254.169.254":      registryLocal,
		"[::1]:5000":           registryLocal,
		"localhost:5000":       registryLocal,
		"registry.lan":         registryLocal,
		"mixed.example.test":   registryLocal,
		"unknown.example.test": registryUnresolved,
		"ghcr.io":              registryPublic,
		"registry-1.docker.io": registryPublic,
		"192.0.2.14:5000":      registryPublic,
	}
	declared := directoryResolving(levelHosts)
	for host, want := range judged {
		if got := declared.judgeRegistryHost(context.Background(), host); got != want {
			t.Errorf("%s: judged %d, want %d", host, got, want)
		}
	}
}

// R-D1-16 : un jeton est refusé pour un registre local comme pour un nom non
// résolu, sous la même clé ; une personne voit la question pour un registre
// local seul, et un nom non résolu s'écrit sans elle ; la personne qui a
// confirmé déclare. Une image qui reste ne se rejuge pas.
func TestR_D1_16_ALocalRegistryIsDeclaredOnlyByAPerson(t *testing.T) {
	withImage := func(image string) ServiceDefinition {
		return levelEdit(levelDeclared(), func(d *ServiceDefinition) { d.Units[0].Image = image })
	}
	refused := map[string]map[Declarant]bool{
		"127.0.0.1:5000/x":              {DeclaredByToken: true, DeclaredByPerson: true, ConfirmedByPerson: false},
		"registry.lan/team/app":         {DeclaredByToken: true, DeclaredByPerson: true, ConfirmedByPerson: false},
		"unknown.example.test/app":      {DeclaredByToken: true, DeclaredByPerson: false, ConfirmedByPerson: false},
		"ghcr.io/x/app":                 {DeclaredByToken: false, DeclaredByPerson: false, ConfirmedByPerson: false},
		"docker.io/library/ghost":       {DeclaredByToken: false, DeclaredByPerson: false, ConfirmedByPerson: false},
		"ghost":                         {DeclaredByToken: false, DeclaredByPerson: false, ConfirmedByPerson: false},
		"registry.example.test:5000/me": {DeclaredByToken: false, DeclaredByPerson: false, ConfirmedByPerson: false},
	}
	declared := directoryResolving(levelHosts)
	for image, byDeclarant := range refused {
		for declarant, want := range byDeclarant {
			err := declared.CheckRegistries(context.Background(), levelDeclared(), withImage(image), declarant)
			if got := errors.Is(err, ErrRegistryLocal); got != want {
				t.Errorf("%s, declarant %d: refused %v (%v), want %v", image, declarant, got, err, want)
			}
		}
	}
	t.Run("an added unit", func(t *testing.T) {
		after := levelEdit(levelDeclared(), func(d *ServiceDefinition) {
			d.Units = append(d.Units, UnitDefinition{Name: "side", Image: "172.17.0.1:5000/side", Version: "1"})
		})
		if err := declared.CheckRegistries(context.Background(), levelDeclared(), after, DeclaredByPerson); !errors.Is(err, ErrRegistryLocal) {
			t.Fatalf("an added local unit: %v, want %v", err, ErrRegistryLocal)
		}
	})
	t.Run("a creation", func(t *testing.T) {
		if err := declared.CheckRegistries(context.Background(), ServiceDefinition{}, withImage("127.0.0.1:5000/x"), DeclaredByToken); !errors.Is(err, ErrRegistryLocal) {
			t.Fatalf("a local creation: %v, want %v", err, ErrRegistryLocal)
		}
	})
	t.Run("an image that stays is not judged again", func(t *testing.T) {
		before := withImage("127.0.0.1:5000/x")
		after := levelEdit(before, func(d *ServiceDefinition) { d.Units[0].Version = "5.81" })
		if err := declared.CheckRegistries(context.Background(), before, after, DeclaredByToken); err != nil {
			t.Fatalf("a version of a local image: %v, want none", err)
		}
	})
}

// levelHosts tient lieu de DNS ; un hôte absent ne résout pas.
var levelHosts = map[string][]net.IP{
	"ghcr.io":               {net.ParseIP("203.0.113.34")},
	"registry-1.docker.io":  {net.ParseIP("198.51.100.205")},
	"registry.example.test": {net.ParseIP("198.51.100.20")},
	"registry.lan":          {net.ParseIP("192.168.1.20")},
	"mixed.example.test":    {net.ParseIP("192.0.2.14"), net.ParseIP("10.0.0.9")},
	"localhost":             {net.ParseIP("127.0.0.1")},
}

// directoryResolving rend un annuaire sans base qui résout par hosts.
func directoryResolving(hosts map[string][]net.IP) *Directory {
	declared := New(nil, nil)
	declared.SetResolver(hostsResolver(hosts))
	return declared
}

// hostsResolver résout par une table ; un hôte absent ne résout pas.
type hostsResolver map[string][]net.IP

func (hosts hostsResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	found, ok := hosts[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	addresses := make([]net.IPAddr, 0, len(found))
	for _, ip := range found {
		addresses = append(addresses, net.IPAddr{IP: ip})
	}
	return addresses, nil
}

// LookupNS : aucun hôte de la table n'est l'apex d'une zone.
func (hosts hostsResolver) LookupNS(_ context.Context, host string) ([]*net.NS, error) {
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}
