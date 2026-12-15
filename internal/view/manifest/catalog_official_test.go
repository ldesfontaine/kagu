package manifest

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Le test du modèle Forgejo (T08-07) : lecture, rendu, empreinte. Le modèle
// est celui de catalog/forgejo, lu tel qu'il est au dépôt.

// servePort est le port de serve (config.ServePort), jamais publié par un
// modèle (R-ADR-7) ; l'importer ferait monter la famille view vers edge.
const servePort = 8080

// officialText est le model.yml officiel de ce nom, tel que le catalogue le range.
func officialText(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "catalog", name, ModelFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// forgejoText est le model.yml de Forgejo.
func forgejoText(t *testing.T) string {
	t.Helper()
	return officialText(t, "forgejo")
}

// forgejoModel lit le modèle officiel, sans refus.
func forgejoModel(t *testing.T) Model {
	t.Helper()
	model, problems := ParseModel([]byte(forgejoText(t)))
	if len(problems) > 0 {
		t.Fatalf("the Forgejo model is refused: %+v", problems)
	}
	return model
}

// forgejoUnit rend l'unité de ce nom, ou arrête le test.
func forgejoUnit(t *testing.T, model Model, name string) Unit {
	t.Helper()
	for _, unit := range model.Service.Units {
		if unit.Name == name {
			return unit
		}
	}
	t.Fatalf("the Forgejo model has no unit %q", name)
	return Unit{}
}

// forgejoService est le service que l'installation déclarerait, tel que
// deploy.Render le lit : le dossier de chaque unité est le premier de son nom
// (directory.frozenDataMounts).
func forgejoService(t *testing.T, text string) directory.Service {
	t.Helper()
	definition, err := InstallDefinition(catalog.Model{Fragment: text}, "m1")
	if err != nil {
		t.Fatal(err)
	}
	definition = definition.Complete()
	if err := definition.Validate(); err != nil {
		t.Fatal(err)
	}
	service := directory.Service{
		ID: "svc_00000000000000b1", MachineID: "m1", Name: definition.Name, Origin: directory.OriginCompose,
		ComposeProject: definition.ComposeProject, Nature: definition.Nature, Variables: nil,
	}
	for _, unit := range definition.Units {
		mounts := make([]directory.DataMount, 0, len(unit.DataMounts))
		for _, mount := range unit.DataMounts {
			mounts = append(mounts, directory.DataMount{Name: mount.Name, Path: mount.Path, Dir: unit.Name})
		}
		service.Units = append(service.Units, directory.Unit{
			Name: unit.Name, Kind: directory.UnitContainer, Image: unit.Image, Version: unit.Version, Digest: unit.Digest,
			Ports: unit.Ports, DataMounts: mounts, Env: unit.Env, Expose: unit.Expose, DependsOn: unit.DependsOn, Health: unit.Health,
		})
	}
	return service
}

func TestForgejoModel_IsReadWithoutRefusal(t *testing.T) {
	model := forgejoModel(t)
	if model.Name != "forgejo" || model.Category != directory.CategoryTools || model.Nature != directory.NatureApplication {
		t.Errorf("header: %q %q %q", model.Name, model.Category, model.Nature)
	}
	if len(model.Service.Units) != 2 {
		t.Fatalf("%d units, want 2 (app, db)", len(model.Service.Units))
	}
	forgejoUnit(t, model, "app")
	forgejoUnit(t, model, "db")
	if _, problems, err := ReadModel(filepath.Join("..", "..", "..", "catalog", "forgejo")); err != nil || len(problems) > 0 {
		t.Errorf("ReadModel: %v %+v", err, problems)
	}
}

// R-D6-5 : une image est épinglée par version et empreinte ; latest est refusé
// à la lecture, une empreinte absente ou mal formée aussi.
func TestR_D6_5_EveryForgejoImageIsPinnedByVersionAndDigest(t *testing.T) {
	text := forgejoText(t)
	model := forgejoModel(t)
	for _, unit := range model.Service.Units {
		if unit.Version == "" || strings.EqualFold(unit.Version, "latest") || !shape.Digest(unit.Digest) {
			t.Errorf("unit %s: version %q, digest %q", unit.Name, unit.Version, unit.Digest)
		}
	}
	compose, _, err := deploy.Render(forgejoService(t, text), "git.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(compose), "@sha256:"); got != 2 {
		t.Errorf("%d pinned images in the file, want 2:\n%s", got, compose)
	}
	if strings.Contains(strings.ToLower(string(compose)), "latest") {
		t.Errorf("latest in the rendered file:\n%s", compose)
	}

	for label, edited := range map[string]string{
		"latest":            strings.Replace(text, `version: "17.0.2"`, `version: latest`, 1),
		"empreinte absente": strings.Replace(text, "      digest: "+forgejoUnit(t, model, "app").Digest+"\n", "", 1),
		"empreinte courte":  strings.Replace(text, forgejoUnit(t, model, "db").Digest, "sha256:abc", 1),
	} {
		if edited == text {
			t.Fatalf("%s: the edit did not apply", label)
		}
		if _, problems := ParseModel([]byte(edited)); len(problems) == 0 {
			t.Errorf("%s: the model is read without refusal", label)
		}
	}
}

// R-ADR-7 : aucun port publié ne vaut celui de serve ; le piège du ticket :
// 2222 → 22, ni 8080, ni le 22 de la machine.
func TestR_ADR_7_ForgejoPublishesTheSSHPortAndNeverThePortOfServe(t *testing.T) {
	model := forgejoModel(t)
	var published []string
	for _, unit := range model.Service.Units {
		published = append(published, unit.Ports...)
		for _, port := range unit.Ports {
			host, _, found := strings.Cut(port, ":")
			if !found {
				t.Fatalf("port %q has no host side", port)
			}
			number, err := strconv.Atoi(host)
			if err != nil || number == servePort || number == 22 {
				t.Errorf("unit %s publishes %q: neither the port of serve nor the SSH of the machine", unit.Name, port)
			}
		}
	}
	if len(published) != 1 || published[0] != "2222:22" {
		t.Errorf("published ports %v, want [2222:22]", published)
	}
	compose, _, err := deploy.Render(forgejoService(t, forgejoText(t)), "git.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), `- "2222:22"`) {
		t.Errorf("2222:22 is not published in the rendered file:\n%s", compose)
	}
}

// Le rendu : ROOT_URL tiré de l'adresse, la base attendue en santé, aucun « $ »
// (D6 §5, ligne 3) ; sans adresse, le rendu est refusé, jamais écrit à moitié.
func TestForgejoModel_RendersTheAddressAndWaitsForItsDatabase(t *testing.T) {
	service := forgejoService(t, forgejoText(t))
	compose, _, err := deploy.Render(service, "git.example.org")
	if err != nil {
		t.Fatal(err)
	}
	rendered := string(compose)
	for _, want := range []string{
		`FORGEJO__server__ROOT_URL: "https://git.example.org/"`,
		`FORGEJO__server__DOMAIN: "git.example.org"`,
		"condition: service_healthy",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("the rendered file has no %q:\n%s", want, rendered)
		}
	}
	if strings.ContainsRune(rendered, '$') {
		t.Errorf("a $ is left in the rendered file:\n%s", rendered)
	}
	// L'adresse vient de l'installation, pas du modèle : une autre, un autre ROOT_URL.
	other, _, err := deploy.Render(service, "forge.example.net")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(other), `FORGEJO__server__ROOT_URL: "https://forge.example.net/"`) || strings.Contains(string(other), "git.example.org") {
		t.Errorf("ROOT_URL does not follow the address:\n%s", other)
	}
	if _, _, err := deploy.Render(service, ""); err == nil {
		t.Error("rendered without an address: ROOT_URL would be written empty")
	}
}

// R-D6-14 : Forgejo naît installé. L'assistant est fermé par INSTALL_LOCK, les
// inscriptions aussi, et le compte d'administration est créé par first_start
// (jamais par pre_deploy, qui tourne avant que la base existe). Son mot de
// passe est un secret saisi : il n'est ni dans l'env ni dans la commande.
func TestR_D6_14_ForgejoCreatesItsAdministratorByFirstStartNotPreDeploy(t *testing.T) {
	model := forgejoModel(t)
	if model.FirstAccountOpen {
		t.Error("Forgejo is born installed: first_account is not open")
	}
	for _, unit := range model.Service.Units {
		if len(unit.PreDeploy) > 0 {
			t.Errorf("unit %s runs %v before up: the database is not there yet", unit.Name, unit.PreDeploy)
		}
	}
	first := model.Service.FirstStart
	if first == nil || first.Unit != "app" || len(first.Command) == 0 || !strings.Contains(strings.Join(first.Command, " "), "forgejo admin user create") {
		t.Fatalf("first_start %+v: want the administrator created in the app unit", first)
	}
	env := forgejoUnit(t, model, "app").Env
	if env["FORGEJO__security__INSTALL_LOCK"] != "true" || env["FORGEJO__service__DISABLE_REGISTRATION"] != "true" {
		t.Errorf("the wizard or the registration is left open: %v", env)
	}

	const secret = "FORGEJO_ADMIN_PASSWORD"
	var variable *directory.Variable
	definition, err := InstallDefinition(catalog.Model{Fragment: forgejoText(t)}, "m1")
	if err != nil {
		t.Fatal(err)
	}
	for index := range definition.Variables {
		if definition.Variables[index].Name == secret {
			variable = &definition.Variables[index]
		}
	}
	if variable == nil || variable.Birth != directory.BirthTyped || !variable.Required {
		t.Fatalf("variable %s: %+v, want a required typed secret", secret, variable)
	}
	for _, unit := range model.Service.Units {
		for key, value := range unit.Env {
			if key == secret || strings.Contains(value, secret) {
				t.Errorf("unit %s carries the administrator secret in env %s", unit.Name, key)
			}
		}
	}
	for _, argument := range first.Command {
		// Le shell du conteneur le lit dans son environnement ; la ligne ne le porte qu'en référence.
		if strings.Contains(argument, secret) && !strings.Contains(argument, `"$`+secret+`"`) {
			t.Errorf("first_start argument %q holds the secret other than by reference", argument)
		}
	}
	compose, _, err := deploy.Render(forgejoService(t, forgejoText(t)), "git.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compose), secret) {
		t.Errorf("the administrator secret is named in the rendered file:\n%s", compose)
	}
}
