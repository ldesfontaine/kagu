package directory_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// La valeur témoin de R-MODE-5 : ni dans le rapport, ni en base, ni dans la
// réponse de l'API. Un agent sain ne l'envoie jamais ; ce banc la glisse dans
// un nom, comme le ferait un agent cassé ou hostile.
const adoptWitness = "temoin-adopt-Zq81vX"

// La racine de l'agent sur la machine du banc.
const adoptRoot = "/srv/workspace"

// adoptBench est le banc de l'annuaire (newBench) sur une base dont on garde
// le dossier, pour y chercher la valeur témoin octet par octet, avec le
// journal d'audit.
type adoptBench struct {
	*bench
	stateDir string
}

func newAdoptBench(t *testing.T) *adoptBench {
	t.Helper()
	root, db := storetest.OpenWithStateDir(t)
	logger := slog.New(slog.DiscardHandler)
	machines := machine.New(db, machine.NewSessions(), logger)
	machines.SetClock(func() time.Time { return testNow })
	storetest.EnsureLocalMachine(t, machines)
	storetest.EnrollMachine(t, machines, remoteID, "vps-paris-1")
	b := &bench{db: db, machines: machines}
	b.directory = directory.New(db, logger)
	b.directory.SetClock(func() time.Time { return testNow })
	b.directory.SetWatcher(b)
	b.directory.SetAuditor(audit.New(db, logger))
	b.containers = container.New(db, logger)
	b.containers.SetClock(func() time.Time { return testNow })
	b.containers.SetUnits(b.directory)
	b.directory.SetObserved(b.containers, update.New(db, logger))
	b.directory.SetRematcher(b.containers)
	return &adoptBench{bench: b, stateDir: root.Name()}
}

// wikiDefinition est le service lancé à la main dans /opt/wiki, déclaré
// (« non géré ») et non rangé.
func wikiDefinition() directory.ServiceDefinition {
	return directory.ServiceDefinition{
		MachineID: remoteID, Name: "wiki", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "wiki",
		Units: []directory.UnitDefinition{{Name: "app", Image: "ghcr.io/requarks/wiki", Version: "2.5", Ports: []string{"3000:3000"}}},
	}
}

// observedJSON rend un conteneur observé avec des champs du relevé de la
// prise en main (mounts, cap_add, devices, image_built_here), passés en JSON
// comme l'agent les envoie. Un env_names glissé par un agent hostile n'est
// pas un champ du relevé (ARB-77, P3) : il est ignoré.
func observedJSON(t *testing.T, base container.Observed, extra map[string]any) container.Observed {
	t.Helper()
	encoded, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for key, value := range extra {
		fields[key] = value
	}
	if encoded, err = json.Marshal(fields); err != nil {
		t.Fatal(err)
	}
	var observed container.Observed
	if err := json.Unmarshal(encoded, &observed); err != nil {
		t.Fatal(err)
	}
	return observed
}

// wikiMounts : un dossier de l'hôte et un volume nommé, comme les rend
// l'inspection.
func wikiMounts() []map[string]string {
	return []map[string]string{
		{"type": "bind", "source": "/opt/wiki/data", "destination": "/var/www/html/data"},
		{"type": "volume", "name": "wiki_db", "source": "/var/lib/docker/volumes/wiki_db/_data", "destination": "/var/lib/mysql"},
	}
}

// wikiContainer est le conteneur de l'ancien service, en marche, avec ses
// deux montages et les noms de son .env ; extra remplace ou ajoute des champs.
func wikiContainer(t *testing.T, extra map[string]any) container.Observed {
	t.Helper()
	base := composeContainerOf(containerID1, "wiki-app-1", "wiki", "app", "ghcr.io/requarks/wiki:2.5")
	base.ComposeDir, base.ComposeFile = "/opt/wiki", "/opt/wiki/compose.yml"
	base.Ports = []container.Port{{IP: "0.0.0.0", HostPort: 3000, ContainerPort: 3000, Protocol: "tcp"}}
	fields := map[string]any{
		"mounts":    wikiMounts(),
		"env_names": []string{"APP_URL", "DB_PASSWORD", "DB_PASSWORD=" + adoptWitness},
	}
	for key, value := range extra {
		fields[key] = value
	}
	return observedJSON(t, base, fields)
}

// declareWiki déclare le service non géré et enregistre ce que l'agent relève.
func declareWiki(t *testing.T, b *adoptBench, containers ...container.Observed) directory.Service {
	t.Helper()
	created := mustCreate(t, b.bench, wikiDefinition())
	if err := b.containers.Record(context.Background(), remoteID, inventoryOf(containers...)); err != nil {
		t.Fatal(err)
	}
	return created
}

// assertNoWitnessInTheDatabase lit chaque fichier du dossier de la base (la
// base, son journal WAL) et y cherche la valeur témoin.
func assertNoWitnessInTheDatabase(t *testing.T, b *adoptBench) {
	t.Helper()
	err := fs.WalkDir(os.DirFS(b.stateDir), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path.Join(b.stateDir, name))
		if err != nil {
			return err
		}
		if bytes.Contains(content, []byte(adoptWitness)) {
			t.Errorf("the witness value is in %s", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// R-MODE-5 : un conteneur à deux montages propose deux dossiers de données,
// sans rien saisir : le premier à data/<unité>, l'autre à côté (R-D1-4),
// chacun avec son chemin dans le conteneur et sa source ; la valeur témoin
// n'est ni en base, ni dans la réponse.
func TestR_MODE_5_AdoptionReadsMountsAndEnvNamesNeverValues(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	service := declareWiki(t, b, wikiContainer(t, nil))
	// Le relevé est écrit : la valeur glissée dans un nom n'y est pas.
	assertNoWitnessInTheDatabase(t, b)

	proposal := adoptionOf(t, b.directory, service.ID, adoptRoot)
	if len(proposal.Refusals) != 0 {
		t.Fatalf("a plain service is refused: %v", proposal.Refusals)
	}
	if len(proposal.Mounts) != 2 {
		t.Fatalf("two mounts give %d folders: %+v", len(proposal.Mounts), proposal.Mounts)
	}
	byPath := map[string]directory.AdoptedMount{}
	for _, mount := range proposal.Mounts {
		byPath[mount.Path] = mount
		if mount.Unit != "app" || mount.Name == "" {
			t.Errorf("mount %+v", mount)
		}
	}
	bind, volume := byPath["/var/www/html/data"], byPath["/var/lib/mysql"]
	if bind.Source != "/opt/wiki/data" || bind.Volume || volume.Source != "/var/lib/docker/volumes/wiki_db/_data" || !volume.Volume {
		t.Errorf("sources: bind %+v volume %+v", bind, volume)
	}
	// R-D1-4 : un dossier à data/app, l'autre à data/app.<nom> ; l'ordre est
	// celui de la proposition (P6), pas celui du test.
	dirs := []string{proposal.Mounts[0].Dir, proposal.Mounts[1].Dir}
	if dirs[0] != "app" || dirs[1] != "app."+proposal.Mounts[1].Name {
		t.Errorf("folders %v", dirs)
	}
	// Les noms du .env ne viennent pas du relevé : ils se lisent à la demande,
	// par un ordre (ARB-77, P1) ; le conteneur dont l'agent les lit est donné.
	if proposal.ContainerID != containerID1 || proposal.ComposeDir != "/opt/wiki" {
		t.Errorf("container %q, compose folder %q", proposal.ContainerID, proposal.ComposeDir)
	}
	// La déclaration proposée : image, version, port ; rien à taper.
	units := proposal.Definition.Units
	if len(units) != 1 || units[0].Image != "ghcr.io/requarks/wiki" || units[0].Version != "2.5" || !slices.Equal(units[0].Ports, []string{"3000:3000"}) {
		t.Errorf("proposed units %+v", units)
	}
	if bytes.Contains(proposal.JSON, []byte(adoptWitness)) {
		t.Errorf("the response carries the witness: %s", proposal.JSON)
	}

	adopted, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "wiki"})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if adopted.Mode != directory.ModeManaged || adopted.Life != directory.LifeDeclared || adopted.Folder != "wiki/wiki-production" {
		t.Errorf("adopted %+v", adopted)
	}
	// Les trois temps, tirés du dossier et des montages relevés.
	after := adoptionOf(t, b.directory, service.ID, adoptRoot)
	commands := after.Commands
	if commands.Stop != "cd /opt/wiki && docker compose down" {
		t.Errorf("stop command %q", commands.Stop)
	}
	target := adoptRoot + "/wiki/wiki-production"
	wantCopies := []string{
		"sudo cp -a /opt/wiki/data/. " + target + "/data/" + after.Mounts[slices.IndexFunc(after.Mounts, func(m directory.AdoptedMount) bool { return !m.Volume })].Dir + "/",
		"sudo cp -a /var/lib/docker/volumes/wiki_db/_data/. " + target + "/data/" + after.Mounts[slices.IndexFunc(after.Mounts, func(m directory.AdoptedMount) bool { return m.Volume })].Dir + "/",
	}
	for _, want := range wantCopies {
		if !slices.Contains(commands.Copies, want) {
			t.Errorf("copy command %q missing from %q", want, commands.Copies)
		}
	}
	if !strings.HasPrefix(commands.Env, "sudo install -m 600 ") || !strings.Contains(commands.Env, " /opt/wiki/.env ") || !strings.HasSuffix(commands.Env, " "+target+"/.env") {
		t.Errorf("env command %q", commands.Env)
	}
	if _, err := b.db.GetDeclaredService(ctx, service.ID); err != nil {
		t.Fatal(err)
	}
	assertNoWitnessInTheDatabase(t, b)
}

// R-MODE-5, R-D1-3 : ce qui ne se prend pas en main reste non géré, et la
// proposition dit pourquoi, clé par clé (ARB-77, P7).
// « Confirmer » refuse avec la même clé et n'écrit rien : ni rangement, ni
// prise en main.
func TestR_MODE_5_WhatCannotBeAdoptedStaysObservedWithItsReason(t *testing.T) {
	withMount := func(source, destination string) map[string]any {
		return map[string]any{"mounts": append(wikiMounts(), map[string]string{"type": "bind", "source": source, "destination": destination})}
	}
	// Un fichier seul, tel que l'agent le relève (Lstat) : sous une racine
	// admise, il ne se copie pas comme un dossier (ARB-77, P15).
	withFile := func(source, destination string) map[string]any {
		mount := map[string]string{"type": "bind", "source": source, "destination": destination, "nature": "file"}
		return map[string]any{"mounts": append(wikiMounts(), mount)}
	}
	cases := []struct {
		name  string
		extra map[string]any
		key   string
	}{
		{"privileged", map[string]any{"privileged": true}, "directory.adopt_privileged"},
		{"cap_add", map[string]any{"cap_add": []string{"NET_ADMIN"}}, "directory.adopt_cap_add"},
		{"devices", map[string]any{"devices": []string{"/dev/fuse"}}, "directory.adopt_devices"},
		{"socket Docker", withMount("/var/run/docker.sock", "/var/run/docker.sock"), "directory.adopt_docker_socket"},
		{"socket Docker par /run", withMount("/run/docker.sock", "/tmp/d.sock"), "directory.adopt_docker_socket"},
		{"réseau de l'hôte", map[string]any{"network_mode": "host"}, "directory.adopt_host_network"},
		{"montage de /", withMount("/", "/host"), "directory.adopt_mount_outside"},
		{"montage de /etc", withMount("/etc", "/etc/host"), "directory.adopt_mount_outside"},
		{"montage sous /etc", withMount("/etc/ssl/private", "/certs"), "directory.adopt_mount_outside"},
		{"$ dans une source", withMount("/opt/wiki/$HOME", "/home"), "directory.adopt_dollar"},
		{"fichier monté seul", withFile("/opt/wiki/config.yml", "/app/config.yml"), "directory.adopt_mount_file"},
		// Une commande à copier en root : un dossier qui n'est pas un chemin
		// simple ne se propose pas (P8).
		{"dossier Compose qui ferait une commande", map[string]any{"compose_dir": "/opt/wiki; touch /tmp/x"}, "directory.adopt_path_unsafe"},
		{"source qui ferait une commande", withMount("/opt/wiki/a b", "/ab"), "directory.adopt_path_unsafe"},
		{"image construite sur place", map[string]any{"image_built_here": true}, "directory.adopt_built_here"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newAdoptBench(t)
			ctx := context.Background()
			service := declareWiki(t, b, wikiContainer(t, c.extra))

			proposal := adoptionOf(t, b.directory, service.ID, adoptRoot)
			if !slices.Contains(proposal.Refusals, c.key) {
				t.Errorf("refusals %v, want %s", proposal.Refusals, c.key)
			}
			_, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "wiki"})
			if got := adoptKeyOf(err); got != c.key {
				t.Errorf("confirm: %v (key %q), want %s", err, got, c.key)
			}
			assertStillObservedAndUnplaced(t, b, service.ID)
			if projects, err := b.db.ListProjects(ctx); err != nil || len(projects) != 0 {
				t.Errorf("a refused confirm created a project: %+v %v", projects, err)
			}
		})
	}
}

// R-MODE-5 : un montage partagé avec le conteneur d'un autre service, ou un
// projet Compose partagé avec une autre déclaration, ne se prend pas en main.
func TestR_MODE_5_WhatIsSharedWithAnotherServiceIsNotAdopted(t *testing.T) {
	t.Run("montage partagé", func(t *testing.T) {
		b := newAdoptBench(t)
		mustCreate(t, b.bench, directory.ServiceDefinition{
			MachineID: remoteID, Name: "blog", Nature: directory.NatureApplication, Origin: directory.OriginCompose, ComposeProject: "blog",
			Units: []directory.UnitDefinition{{Name: "web", Image: "nginx", Version: "1.27"}},
		})
		neighbour := composeContainerOf(containerID2, "blog-web-1", "blog", "web", "nginx:1.27")
		neighbour = observedJSON(t, neighbour, map[string]any{"mounts": []map[string]string{{"type": "bind", "source": "/opt/wiki/data", "destination": "/usr/share/nginx/html"}}})
		service := declareWiki(t, b, wikiContainer(t, nil), neighbour)
		proposal := adoptionOf(t, b.directory, service.ID, adoptRoot)
		if !slices.Contains(proposal.Refusals, "directory.adopt_mount_shared") {
			t.Errorf("refusals %v", proposal.Refusals)
		}
		_, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "wiki"})
		if got := adoptKeyOf(err); got != "directory.adopt_mount_shared" {
			t.Errorf("confirm: %v (key %q)", err, got)
		}
		assertStillObservedAndUnplaced(t, b, service.ID)
	})
	t.Run("projet Compose partagé", func(t *testing.T) {
		b := newAdoptBench(t)
		mustCreate(t, b.bench, directory.ServiceDefinition{
			MachineID: remoteID, Name: "wiki-db", Nature: directory.NatureApplication, Origin: directory.OriginCompose, ComposeProject: "wiki",
			Units: []directory.UnitDefinition{{Name: "db", Image: "mariadb", Version: "11.4"}},
		})
		service := declareWiki(t, b, wikiContainer(t, nil))
		proposal := adoptionOf(t, b.directory, service.ID, adoptRoot)
		// La clé du déploiement, gardée telle quelle (ARB-77, P9).
		if !slices.Contains(proposal.Refusals, "deploy.project_shared") {
			t.Errorf("refusals %v", proposal.Refusals)
		}
		_, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "wiki"})
		if got := adoptKeyOf(err); got != "deploy.project_shared" {
			t.Errorf("confirm: %v (key %q)", err, got)
		}
		assertStillObservedAndUnplaced(t, b, service.ID)
	})
}

func assertStillObservedAndUnplaced(t *testing.T, b *adoptBench, serviceID string) {
	t.Helper()
	read, err := b.db.GetDeclaredService(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Mode != directory.ModeObserved || read.Folder != "" || read.EnvironmentID != "" {
		t.Errorf("a refused service moved: mode %q folder %q environment %q", read.Mode, read.Folder, read.EnvironmentID)
	}
}

// R-D1-9 : un service non rangé qui est pris en main finit dans un
// environnement, dans la même transaction que son passage en managed ; un
// refus ne laisse ni rangement ni projet créé à moitié. R-D1-1, ARB-18 :
// « Confirmer » passe par ManageService, une ligne service.manage.
func TestR_D1_9_AnAdoptedServiceIsFiledInTheSameTransaction(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	service := declareWiki(t, b, wikiContainer(t, nil))
	if service.EnvironmentID != "" {
		t.Fatalf("the bench service is already placed: %+v", service)
	}

	adopted, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "wiki"})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	read, err := b.db.GetDeclaredService(ctx, service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Mode != directory.ModeManaged || read.EnvironmentID == "" || read.ProjectName != "wiki" || read.EnvironmentName != directory.MainEnvironmentName {
		t.Errorf("adopted service %+v", read)
	}
	if read.Life != directory.LifeDeclared || read.Folder != "wiki/wiki-production" || read.ComposeProject != "wiki_wiki-production" {
		t.Errorf("life %q folder %q compose project %q", read.Life, read.Folder, read.ComposeProject)
	}
	if adopted.ID != read.ID || adopted.Folder != read.Folder {
		t.Errorf("confirm returned %+v", adopted)
	}
	events, err := b.db.ListAuditEvents(ctx, audit.Query{ObjectID: service.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var manages []audit.Event
	for _, event := range events {
		if event.Action == audit.ServiceManage {
			manages = append(manages, event)
		}
	}
	if len(manages) != 1 || manages[0].Details["trigger"] != "adopt" {
		t.Errorf("service.manage lines %+v", manages)
	}

	// Un second « Confirmer » ne prend pas deux fois : refusé avec sa clé.
	if _, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "autre"}); adoptKeyOf(err) == "" {
		t.Errorf("a managed service is adopted again: %v", err)
	}

	// Dans un environnement qui existe déjà.
	other := newAdoptBench(t)
	project := mustCreateProject(t, other.bench, "cloud")
	again := declareWiki(t, other, wikiContainer(t, nil))
	if _, err := adopt(t, other.directory, again.ID, directory.Destination{EnvironmentID: mainOf(t, project)}); err != nil {
		t.Fatalf("confirm into an environment: %v", err)
	}
	if read, err := other.db.GetDeclaredService(ctx, again.ID); err != nil || read.Folder != "cloud/wiki-production" || read.Mode != directory.ModeManaged {
		t.Errorf("adopted into cloud: %+v %v", read, err)
	}

	// La prise en main refusée après le rangement : rien ne reste, ni le
	// service rangé, ni le projet neuf.
	late := newAdoptBench(t)
	holder := composeHolder(t, late)
	refused := declareWiki(t, late, wikiContainer(t, nil))
	_, err = adopt(t, late.directory, refused.ID, directory.Destination{ProjectName: "wiki"})
	if got := adoptKeyOf(err); got != "directory.compose_project_taken" {
		t.Fatalf("confirm onto a taken compose project: %v (key %q)", err, got)
	}
	assertStillObservedAndUnplaced(t, late, refused.ID)
	projects, err := late.db.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].ID != holder.ProjectID {
		t.Errorf("a refused confirm created a project: %+v", projects)
	}
}

// composeHolder laisse sur la machine un service géré qui porte le projet
// Compose wiki_wiki-production (et le dossier wiki/wiki-production, figé)
// sans être dans le projet « wiki » : pris en main là, puis projet et service
// renommés. Le projet « wiki » se crée de nouveau, le rangement passe, la
// prise en main y bute.
func composeHolder(t *testing.T, b *adoptBench) directory.Service {
	t.Helper()
	ctx := context.Background()
	project := mustCreateProject(t, b.bench, "wiki")
	definition := wikiDefinition()
	definition.EnvironmentID = mainOf(t, project)
	holder := mustCreate(t, b.bench, definition)
	if _, err := b.directory.ManageService(ctx, holder.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	// Démarré : le projet Compose d'avant n'est plus le sien (ARB-77, P10),
	// le conteneur du wiki observé ne s'y rattache pas.
	if err := b.directory.SetServiceLife(ctx, holder.ID, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := b.directory.UpdateProject(ctx, project.ID, directory.ProjectDefinition{Name: "ancien", Title: "ancien"}); err != nil {
		t.Fatal(err)
	}
	definition.Name, definition.ComposeProject = "wiki-ancien", "wiki_wiki-production"
	if _, err := b.directory.UpdateService(ctx, holder.ID, definition); err != nil {
		t.Fatal(err)
	}
	read, err := b.db.GetDeclaredService(ctx, holder.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.ComposeProject != "wiki_wiki-production" || read.Folder != "wiki/wiki-production" || read.Mode != directory.ModeManaged {
		t.Fatalf("holder compose project %q folder %q mode %q", read.ComposeProject, read.Folder, read.Mode)
	}
	return read
}

// R-D1-1 : « Rendre la main » tant que life = declared, et seulement là : la
// déclaration redevient non gérée, rien n'a bougé sur la machine. Après
// « Démarrer », chaque vie refuse avec sa clé, et le service reste géré.
func TestR_D1_1_UnadoptOnlyWhileDeclared(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	service := declareWiki(t, b, wikiContainer(t, nil))
	if _, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "wiki"}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if err := unadopt(t, b.directory, service.ID); err != nil {
		t.Fatalf("unadopt while declared: %v", err)
	}
	read, err := b.db.GetDeclaredService(ctx, service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Mode != directory.ModeObserved || read.HasFolder() {
		t.Errorf("after unadopt: mode %q folder %q", read.Mode, read.Folder)
	}
	// Les conteneurs de l'ancien service s'y rattachent de nouveau.
	if read.ComposeProject != "wiki" {
		t.Errorf("compose project after unadopt %q", read.ComposeProject)
	}

	// Rendre la main laisse le service rangé (P12).
	if read.EnvironmentID == "" {
		t.Fatalf("unadopt unplaced the service")
	}

	for _, life := range []directory.Life{
		directory.LifeRunning, directory.LifeFailed, directory.LifeRolledBack, directory.LifeAwaitingDecision,
		directory.LifeStopped, directory.LifeRemoved,
	} {
		t.Run(string(life), func(t *testing.T) {
			b := newAdoptBench(t)
			service := declareWiki(t, b, wikiContainer(t, nil))
			if _, err := adopt(t, b.directory, service.ID, directory.Destination{ProjectName: "wiki"}); err != nil {
				t.Fatalf("confirm: %v", err)
			}
			if err := b.directory.SetServiceLife(ctx, service.ID, life); err != nil {
				t.Fatal(err)
			}
			err := unadopt(t, b.directory, service.ID)
			if got := adoptKeyOf(err); got != "directory.unadopt_started" {
				t.Fatalf("unadopt in %s: %v (key %q), want directory.unadopt_started", life, err, got)
			}
			if read, _ := b.db.GetDeclaredService(ctx, service.ID); read.Mode != directory.ModeManaged {
				t.Errorf("unadopt in %s left mode %q", life, read.Mode)
			}
		})
	}
}

// Sécurité : on ne prend en main qu'un service non géré d'origine Compose. Un
// conteneur seul, un binaire, ou un service qui ne montre aucun conteneur
// (rien à lire, rien à copier) sont refusés avec une clé, sans rien écrire.
func TestR_MODE_5_OnlyAnObservedComposeServiceIsAdopted(t *testing.T) {
	cases := map[string]directory.ServiceDefinition{
		"conteneur seul": containerDefinition(remoteID, "solo", "solo-1"),
		"binaire": {
			MachineID: remoteID, Name: "caddy", Nature: directory.NatureApplication, Origin: directory.OriginBinary,
			Units: []directory.UnitDefinition{{Name: "caddy", SystemdUnit: "caddy.service"}},
		},
		"aucun conteneur": wikiDefinition(),
	}
	for name, definition := range cases {
		t.Run(name, func(t *testing.T) {
			b := newAdoptBench(t)
			created := mustCreate(t, b.bench, definition)
			_, err := adopt(t, b.directory, created.ID, directory.Destination{ProjectName: "wiki"})
			if adoptKeyOf(err) == "" {
				t.Errorf("adopted: %v, want a refusal with its key", err)
			}
			assertStillObservedAndUnplaced(t, b, created.ID)
		})
	}
}

// adoptKeyOf rend la clé du refus, vide pour une erreur sans clé (ou nil).
func adoptKeyOf(err error) string {
	key, _ := refusal.KeyOf(err)
	return key
}

// proposal est ce que les tests lisent d'une proposition : les clés des refus
// à plat, et la réponse en JSON.
type proposal struct {
	directory.Adoption
	Refusals []string
	JSON     []byte
}

// adoptionOf lit la proposition de prise en main d'un service observé ; root
// est la racine de l'agent de sa machine.
func adoptionOf(t *testing.T, d *directory.Directory, serviceID, root string) proposal {
	t.Helper()
	adoption, err := d.Adoption(context.Background(), serviceID, root)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(adoption)
	if err != nil {
		t.Fatal(err)
	}
	return proposal{Adoption: adoption, Refusals: adoption.Keys(), JSON: encoded}
}

// adopt fait « Confirmer » : ranger (to) et prendre en main, d'un geste
// (R-D1-9, ARB-18).
func adopt(t *testing.T, d *directory.Directory, serviceID string, to directory.Destination) (directory.Service, error) {
	t.Helper()
	return d.AdoptService(context.Background(), serviceID, to, adoptRoot)
}

// unadopt fait « Rendre la main » (service.unadopt).
func unadopt(t *testing.T, d *directory.Directory, serviceID string) error {
	t.Helper()
	_, err := d.UnadoptService(context.Background(), serviceID)
	return err
}
