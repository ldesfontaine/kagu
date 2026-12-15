package directory_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/link"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
)

const (
	secondID = "22222222-3333-4444-8555-666666666666"
	baseOne  = "apps.example.fr"
	baseTwo  = "vps2.example.net"
)

// copyBench : le projet « wiki », production sur la machine vps-paris-1 avec
// un domaine de base et un proxy ; wiki (port 8081, adresse, sonde, variable
// saisie, un fichier), wiki-db, un lien de wiki vers wiki-db, et « legacy »,
// un service observé. vps-2 est enrôlée, avec ou sans domaine selon le cas.
type copyBench struct {
	*bench
	project    directory.Project
	production string
	wiki       directory.Service
	database   directory.Service
	legacy     directory.Service
	probeID    string
}

func newCopyBench(t *testing.T) *copyBench {
	t.Helper()
	b := &copyBench{bench: newBench(t)}
	ctx := context.Background()
	storetest.EnrollMachine(t, b.machines, secondID, "vps-2")
	if err := b.db.SetBaseDomain(ctx, remoteID, baseOne); err != nil {
		t.Fatal(err)
	}
	b.project = mustCreateProject(t, b.bench, "wiki")
	b.production = mainOf(t, b.project)

	base := mustCreateProject(t, b.bench, directory.BaseProjectName)
	mustCreate(t, b.bench, directory.ServiceDefinition{
		MachineID: remoteID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "caddy",
		Provides: []directory.Capability{directory.CapabilityProxy}, EnvironmentID: mainOf(t, base),
		Units: []directory.UnitDefinition{{Name: "proxy", Image: "caddy", Version: "2.8.4", Ports: []string{"80:80"}}},
	})

	wiki := directory.ServiceDefinition{
		MachineID: remoteID, Name: "wiki", Nature: directory.NatureApplication, Origin: directory.OriginCompose,
		ComposeProject: "wiki", EnvironmentID: b.production,
		Units: []directory.UnitDefinition{{
			Name: "app", Image: "ghcr.io/example/wiki", Version: "1.2.0", Ports: []string{"8081:80", "9000"},
			Command: []string{"serve", "--quiet"},
			Files:   []directory.FileDefinition{{Name: "app.conf", Path: "/etc/wiki/app.conf", Content: "name = {{kagu:SMTP_PASSWORD}}\n"}},
		}},
		Variables:  []directory.Variable{{Name: "SMTP_PASSWORD", Birth: directory.BirthTyped, Required: true, Aliases: []string{}, Source: directory.SourceOperator}},
		FirstStart: nil,
	}
	b.wiki = b.managed(t, wiki)
	b.database = b.managed(t, directory.ServiceDefinition{
		MachineID: remoteID, Name: "wiki-db", Nature: directory.NatureApplication, Origin: directory.OriginCompose,
		ComposeProject: "wiki-db", EnvironmentID: b.production,
		Units: []directory.UnitDefinition{{Name: "db", Image: "postgres", Version: "16.4"}},
	})
	legacy := containerDefinition(remoteID, "legacy", "legacy")
	legacy.EnvironmentID = b.production
	b.legacy = mustCreate(t, b.bench, legacy)
	if _, err := b.directory.AddAddress(ctx, b.wiki.ID, directory.AddressRequest{Host: "wiki." + baseOne, Path: "/"}); err != nil {
		t.Fatal(err)
	}
	b.probeID = "00000000000000b1"
	storetest.InsertProbe(t, b.db, b.probeID, probe.Definition{
		Name: "wiki", Kind: probe.KindHTTP, Target: "https://wiki." + baseOne + "/health", MachineID: remoteID, ServiceID: b.wiki.ID,
	}, testNow)
	storetest.InsertProbe(t, b.db, "00000000000000b2", probe.Definition{
		Name: "wiki-lan", Kind: probe.KindTCP, Target: "192.0.2.10:8081", MachineID: remoteID, ServiceID: b.wiki.ID,
	}, testNow)
	b.linkWikiToItsDatabase(t)
	return b
}

func (b *copyBench) managed(t *testing.T, definition directory.ServiceDefinition) directory.Service {
	t.Helper()
	created := mustCreate(t, b.bench, definition)
	managed, err := b.directory.ManageService(context.Background(), created.ID, directory.ManagedByDeploy)
	if err != nil {
		t.Fatal(err)
	}
	return managed
}

// linkWikiToItsDatabase écrit le lien de l'opérateur de wiki vers sa base.
func (b *copyBench) linkWikiToItsDatabase(t *testing.T) {
	t.Helper()
	from := link.Endpoint{MachineID: remoteID, Key: directory.UnitKey(b.wiki, b.wiki.Units[0])}
	to := link.Endpoint{MachineID: remoteID, Key: directory.UnitKey(b.database, b.database.Units[0])}
	err := b.db.InsertLink(context.Background(), link.Link{
		ID: "lnk_0000000000000001", From: from, To: to, Nature: link.NatureConfig, Proof: link.ProofDeclared,
		Signal: link.SignalOperator, Port: 5432, FirstSeen: testNow, LastSeen: testNow,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (b *copyBench) copyTo(t *testing.T, name, machineID string) (directory.Environment, directory.CopyPlan) {
	t.Helper()
	copied, plan, err := b.directory.CopyEnvironment(context.Background(), b.production, directory.CopyRequest{Name: name, MachineID: machineID})
	if err != nil {
		t.Fatalf("copy to %s: %v (plan %+v)", name, err, plan)
	}
	return copied, plan
}

func (b *copyBench) servicesOf(t *testing.T, environmentID string) map[string]directory.Service {
	t.Helper()
	listed, err := b.db.ListDeclaredServices(context.Background(), directory.Filter{EnvironmentID: environmentID})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]directory.Service{}
	for _, service := range listed {
		byName[service.Name] = service
	}
	return byName
}

// R-C2-1 : copier déclare, ne déploie jamais. Les services copiés naissent
// gérés, « declared », sans premier démarrage ; la source ne bouge pas ; les
// services observés se nomment « à recréer ».
func TestR_C2_1_ACopyDeclaresAndNeverDeploys(t *testing.T) {
	b := newCopyBench(t)
	before := b.servicesOf(t, b.production)
	copied, plan := b.copyTo(t, "staging", "")

	services := b.servicesOf(t, copied.ID)
	if len(services) != 2 {
		t.Fatalf("services copiés : %v", services)
	}
	for name, service := range services {
		if service.Mode != directory.ModeManaged || service.Life != directory.LifeDeclared || service.FirstStartDone {
			t.Errorf("%s : mode %s, vie %s, premier démarrage %v", name, service.Mode, service.Life, service.FirstStartDone)
		}
	}
	if !slices.Equal(plan.Recreate, []string{"legacy"}) {
		t.Errorf("à recréer : %v", plan.Recreate)
	}
	if _, found := services["legacy"]; found {
		t.Error("un service observé a été copié")
	}
	after := b.servicesOf(t, b.production)
	for name, service := range before {
		if after[name].UpdatedAt != service.UpdatedAt || after[name].Life != service.Life {
			t.Errorf("la source %s a bougé", name)
		}
	}
	read, err := b.db.GetProject(context.Background(), b.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := read.Environments[1]; got.Name != "staging" || got.CopiedFrom != b.production || got.Main {
		t.Errorf("environnement copié : %+v", got)
	}
}

// R-C2-2 : une copie ne prend ni valeur, ni version ; les noms de variables
// suivent, vus de nulle part ; la variable saisie est « à saisir ».
func TestR_C2_2_ACopyTakesTheVariableNamesAndNoVersion(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	copied, plan := b.copyTo(t, "staging", "")
	wiki := b.servicesOf(t, copied.ID)["wiki"]
	if len(wiki.Variables) != 1 || wiki.Variables[0].Name != "SMTP_PASSWORD" || !wiki.Variables[0].Declared || wiki.Variables[0].Seen || wiki.Variables[0].Present {
		t.Fatalf("variables copiées : %+v", wiki.Variables)
	}
	if wiki.Variables[0].State() != directory.VariableMissing {
		t.Errorf("état : %s", wiki.Variables[0].State())
	}
	for _, planned := range plan.Services {
		if planned.Name == "wiki" && !slices.Equal(planned.Variables, []string{"SMTP_PASSWORD"}) {
			t.Errorf("le plan ne dit pas la variable à saisir : %+v", planned)
		}
	}
	releases, err := b.db.ListServiceReleases(ctx, wiki.ID)
	if err != nil || len(releases) != 0 {
		t.Fatalf("versions de la copie : %v, %v", releases, err)
	}
}

// R-C2-3 : le dossier et le projet Compose se déduisent du nom de
// l'environnement ; le nom du service ne change pas ; deux dossiers sur la même
// machine.
func TestR_C2_3_TheCopyHasItsOwnFolderAndComposeProject(t *testing.T) {
	b := newCopyBench(t)
	copied, _ := b.copyTo(t, "staging", "")
	wiki := b.servicesOf(t, copied.ID)["wiki"]
	if wiki.Name != "wiki" || wiki.Folder != "wiki/wiki-staging" || wiki.ComposeProject != "wiki_wiki-staging" {
		t.Fatalf("wiki copié : nom %s, dossier %s, projet %s", wiki.Name, wiki.Folder, wiki.ComposeProject)
	}
	if database := b.servicesOf(t, copied.ID)["wiki-db"]; database.Folder != "wiki/wiki-db-staging" {
		t.Errorf("dossier de wiki-db : %s", database.Folder)
	}
	if source := b.servicesOf(t, b.production)["wiki"]; source.Folder != "wiki/wiki-production" || source.MachineID != wiki.MachineID {
		t.Errorf("la source : %+v", source)
	}
}

// R-C2-4 : l'adresse prend -<environnement> sous le domaine de base de la
// machine choisie ; sans domaine ou sans proxy, aucune adresse et le plan dit
// le port ; jamais l'adresse de la source.
func TestR_C2_4_TheAddressFollowsTheBaseDomainOfTheChosenMachine(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	sameMachine, err := b.directory.PlanCopy(ctx, b.production, directory.CopyRequest{Name: "staging"})
	if err != nil {
		t.Fatal(err)
	}
	if got := plannedOf(t, sameMachine, "wiki").Addresses; !slices.Equal(got, []string{"wiki-staging." + baseOne}) {
		t.Fatalf("adresses, même machine : %v", got)
	}

	// vps-2 n'a ni domaine de base ni proxy.
	bare, err := b.directory.PlanCopy(ctx, b.production, directory.CopyRequest{Name: "staging", MachineID: secondID})
	if err != nil {
		t.Fatal(err)
	}
	planned := plannedOf(t, bare, "wiki")
	if len(planned.Addresses) != 0 || !slices.Equal(planned.PortOnly, []int{8081}) {
		t.Errorf("sans domaine : %+v", planned)
	}
	if len(bare.Machines) != 1 || bare.Machines[0].Kind != directory.CopyNoBaseDomain {
		t.Errorf("note de machine : %+v", bare.Machines)
	}

	// Un domaine de base, sans proxy.
	if err := b.db.SetBaseDomain(ctx, secondID, baseTwo); err != nil {
		t.Fatal(err)
	}
	noProxy, err := b.directory.PlanCopy(ctx, b.production, directory.CopyRequest{Name: "staging", MachineID: secondID})
	if err != nil {
		t.Fatal(err)
	}
	if len(plannedOf(t, noProxy, "wiki").Addresses) != 0 || noProxy.Machines[0].Kind != directory.CopyNoProxy {
		t.Errorf("sans proxy : %+v", noProxy)
	}

	// Avec un proxy sur vps-2, l'adresse suit son domaine.
	mustCreate(t, b.bench, directory.ServiceDefinition{
		MachineID: secondID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "caddy",
		Provides: []directory.Capability{directory.CapabilityProxy},
		Units:    []directory.UnitDefinition{{Name: "proxy", Image: "caddy", Version: "2.8.4"}},
	})
	copied, plan := b.copyTo(t, "staging", secondID)
	if got := plannedOf(t, plan, "wiki").Addresses; !slices.Equal(got, []string{"wiki-staging." + baseTwo}) {
		t.Fatalf("adresses sur vps-2 : %v", got)
	}
	addresses, err := b.db.ListAddresses(ctx, b.servicesOf(t, copied.ID)["wiki"].ID)
	if err != nil || len(addresses) != 1 || addresses[0].Host != "wiki-staging."+baseTwo || !addresses[0].NoIndex {
		t.Fatalf("adresses écrites : %+v, %v", addresses, err)
	}
	if b.servicesOf(t, copied.ID)["wiki"].MachineID != secondID {
		t.Error("le service n'est pas sur la machine choisie")
	}
}

// R-C2-5 : un port publié en conflit sur la machine n'est pas copié, et le
// plan le dit ; celui qui ne publie rien reste.
func TestR_C2_5_ATakenPortIsNotCopied(t *testing.T) {
	b := newCopyBench(t)
	copied, plan := b.copyTo(t, "staging", "")
	if got := plannedOf(t, plan, "wiki").DroppedPorts; !slices.Equal(got, []int{8081}) {
		t.Fatalf("ports non copiés : %v", got)
	}
	wiki := b.servicesOf(t, copied.ID)["wiki"]
	if !slices.Equal(wiki.Units[0].Ports, []string{"9000"}) {
		t.Errorf("ports de la copie : %v", wiki.Units[0].Ports)
	}
	// Sur une machine où 8081 est libre, il est copié.
	other, plan := b.copyTo(t, "preprod", secondID)
	if got := b.servicesOf(t, other.ID)["wiki"].Units[0].Ports; !slices.Equal(got, []string{"8081:80", "9000"}) || len(plannedOf(t, plan, "wiki").DroppedPorts) != 0 {
		t.Errorf("ports sur vps-2 : %v", got)
	}
}

// R-C2-6 : une sonde est copiée en pause, sa cible réécrite vers l'adresse
// copiée ; celle dont la cible ne se réécrit pas n'est pas copiée et le plan
// la nomme ; aucune sonde copiée ne vise la source.
func TestR_C2_6_AProbeIsCopiedPausedAndNeverAimsAtTheSource(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	copied, plan := b.copyTo(t, "staging", "")
	planned := plannedOf(t, plan, "wiki")
	if !slices.Equal(planned.PausedProbes, []string{"wiki"}) || !slices.Equal(planned.SkippedProbes, []string{"wiki-lan"}) {
		t.Fatalf("sondes du plan : %+v", planned)
	}
	wiki := b.servicesOf(t, copied.ID)["wiki"]
	probes, err := b.db.ListProbes(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var found int
	for _, item := range probes {
		if item.ServiceID != wiki.ID {
			continue
		}
		found++
		if item.Status != probe.StatusPaused || item.Target != "https://wiki-staging."+baseOne+"/health" {
			t.Errorf("sonde copiée : %+v", item)
		}
		if strings.Contains(item.Target, "wiki."+baseOne) || strings.Contains(item.Target, "192.0.2.10") {
			t.Errorf("la sonde vise la source : %s", item.Target)
		}
	}
	if found != 1 {
		t.Fatalf("%d sondes copiées, attendu 1", found)
	}
}

// Les liens que l'opérateur a écrits entre deux services copiés se re-visent
// vers les copies, jamais vers la source.
func TestR_C2_1_ALinkBetweenTwoCopiedServicesAimsAtTheCopies(t *testing.T) {
	b := newCopyBench(t)
	copied, _ := b.copyTo(t, "staging", "")
	services := b.servicesOf(t, copied.ID)
	wantFrom := directory.UnitKey(services["wiki"], services["wiki"].Units[0])
	wantTo := directory.UnitKey(services["wiki-db"], services["wiki-db"].Units[0])
	links, err := b.db.ListLinks(context.Background(), remoteID)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, written := range links {
		if written.From.Key == wantFrom && written.To.Key == wantTo && written.Proof == link.ProofDeclared && written.Port == 5432 {
			found = true
		}
	}
	if !found || len(links) != 2 {
		t.Fatalf("liens : %+v (attendu %s -> %s)", links, wantFrom, wantTo)
	}
}

// Un plan périmé n'écrit rien : la source change entre le plan et « Copier »,
// la confirmation est refusée et rend le plan d'aujourd'hui.
func TestR_C2_7_AStalePlanIsRefusedAndRedone(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	request := directory.CopyRequest{Name: "staging"}
	plan, err := b.directory.PlanCopy(ctx, b.production, request)
	if err != nil {
		t.Fatal(err)
	}
	again, err := b.directory.PlanCopy(ctx, b.production, request)
	if err != nil || again.Hash != plan.Hash {
		t.Fatalf("le même plan deux fois : %v, %q != %q", err, again.Hash, plan.Hash)
	}
	definition := b.wiki.Definition()
	definition.Title = "Wiki de l'équipe"
	if _, err := b.directory.UpdateService(ctx, b.wiki.ID, definition); err != nil {
		t.Fatal(err)
	}
	request.PlanHash = plan.Hash
	_, fresh, err := b.directory.CopyEnvironment(ctx, b.production, request)
	if !errors.Is(err, directory.ErrCopyPlanChanged) || fresh.Hash == plan.Hash {
		t.Fatalf("plan périmé : %v (empreinte %q)", err, fresh.Hash)
	}
	if got := b.servicesOf(t, b.production); len(got) < 2 {
		t.Fatal("la source a changé")
	}
	read, err := b.db.GetProject(ctx, b.project.ID)
	if err != nil || len(read.Environments) != 1 {
		t.Fatalf("le refus a écrit : %+v, %v", read.Environments, err)
	}
	request.PlanHash = fresh.Hash
	if _, _, err := b.directory.CopyEnvironment(ctx, b.production, request); err != nil {
		t.Fatalf("le plan refait : %v", err)
	}
}

// Un conflit arrête le plan avant d'écrire, avec la liste : un service non
// rangé de la machine porte déjà le nom, ou le nom de l'environnement est pris.
func TestR_C2_7_AConflictStopsThePlanBeforeWriting(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	mustCreate(t, b.bench, containerDefinition(secondID, "wiki", "wiki"))
	plan, err := b.directory.PlanCopy(ctx, b.production, directory.CopyRequest{Name: "staging", MachineID: secondID})
	if err != nil {
		t.Fatal(err)
	}
	want := directory.CopyConflict{Kind: directory.CopyConflictName, Subject: "wiki"}
	if plan.Applicable() || !slices.Contains(plan.Conflicts, want) {
		t.Fatalf("conflits : %+v", plan.Conflicts)
	}
	if _, _, err := b.directory.CopyEnvironment(ctx, b.production, directory.CopyRequest{Name: "staging", MachineID: secondID}); !errors.Is(err, directory.ErrCopyNotApplicable) {
		t.Fatalf("copie en conflit : %v", err)
	}
	b.copyTo(t, "staging", "")
	if _, err := b.directory.PlanCopy(ctx, b.production, directory.CopyRequest{Name: "staging"}); !errors.Is(err, directory.ErrEnvironmentNameTaken) {
		t.Fatalf("nom pris : %v", err)
	}
	if _, err := b.directory.PlanCopy(ctx, b.production, directory.CopyRequest{Name: "pre-prod"}); !errors.Is(err, directory.ErrEnvironmentNameInvalid) {
		t.Fatalf("nom refusé : %v", err)
	}
	if _, err := b.directory.PlanCopy(ctx, b.production, directory.CopyRequest{Name: "other", MachineID: "inconnue"}); !errors.Is(err, machine.ErrUnknown) {
		t.Fatalf("machine inconnue : %v", err)
	}
}

// R-C2-11, côté annuaire : rien n'entre dans la copie que la source ne
// déclare déjà (images, commandes, fichiers, dossiers de données).
func TestR_C2_11_ACopyDeclaresNothingTheSourceDoesNot(t *testing.T) {
	b := newCopyBench(t)
	copied, _ := b.copyTo(t, "staging", "")
	source, copy := b.servicesOf(t, b.production), b.servicesOf(t, copied.ID)
	for name, service := range copy {
		original := source[name].Definition()
		for index, unit := range service.Definition().Units {
			from := original.Units[index]
			if unit.Image != from.Image || unit.Version != from.Version || !slices.Equal(unit.Command, from.Command) ||
				!slices.Equal(unit.Entrypoint, from.Entrypoint) || len(unit.Files) != len(from.Files) || len(unit.DataMounts) != len(from.DataMounts) {
				t.Errorf("%s/%s : %+v ne vient pas de %+v", name, unit.Name, unit, from)
			}
			for position, file := range unit.Files {
				if file.SHA256 != from.Files[position].SHA256 || file.Path != from.Files[position].Path {
					t.Errorf("fichier %s de %s", file.Name, name)
				}
			}
		}
	}
}

// R-D5-20 : copier ne change la case « Ne pas indexer » d'aucune adresse
// de la source ; seules les adresses de la copie naissent cochées.
func TestR_D5_20_CopyingAnEnvironmentChangesTheBoxOfNoAddress(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	docs, err := b.directory.AddAddress(ctx, b.wiki.ID, directory.AddressRequest{Host: "docs." + baseOne, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.directory.SetAddressNoIndex(ctx, b.wiki.ID, docs.ID, true); err != nil {
		t.Fatal(err)
	}
	before, err := b.db.ListAddresses(ctx, b.wiki.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 2 || before[0].NoIndex == before[1].NoIndex {
		t.Fatalf("source addresses must hold one ticked and one unticked box: %+v", before)
	}

	b.copyTo(t, "staging", "")

	after, err := b.db.ListAddresses(ctx, b.wiki.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("source addresses changed by the copy:\nbefore %+v\nafter  %+v", before, after)
	}
}

func plannedOf(t *testing.T, plan directory.CopyPlan, name string) directory.PlannedCopy {
	t.Helper()
	for _, planned := range plan.Services {
		if planned.Name == name {
			return planned
		}
	}
	t.Fatalf("le plan ne copie pas %s : %+v", name, plan.Services)
	return directory.PlannedCopy{}
}
