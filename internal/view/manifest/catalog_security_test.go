package manifest

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Le test du modèle Vaultwarden (T08-06) : lecture, rendu, empreinte. Les aides
// sont celles du test de Forgejo (catalog_official_test.go).

func vaultwardenText(t *testing.T) string {
	t.Helper()
	return officialText(t, "vaultwarden")
}

func vaultwardenModel(t *testing.T) Model {
	t.Helper()
	model, problems := ParseModel([]byte(vaultwardenText(t)))
	if len(problems) > 0 {
		t.Fatalf("the Vaultwarden model is refused: %+v", problems)
	}
	return model
}

func TestVaultwardenModel_IsReadWithoutRefusal(t *testing.T) {
	model := vaultwardenModel(t)
	if model.Name != "vaultwarden" || model.Category != directory.CategorySecurity || model.Nature != directory.NatureApplication {
		t.Errorf("header: %q %q %q", model.Name, model.Category, model.Nature)
	}
	if len(model.Service.Units) != 1 || model.Service.Units[0].Name != "app" {
		t.Fatalf("units %+v, want the single unit app", model.Service.Units)
	}
	if _, problems, err := ReadModel(filepath.Join("..", "..", "..", "catalog", "vaultwarden")); err != nil || len(problems) > 0 {
		t.Errorf("ReadModel: %v %+v", err, problems)
	}
}

// R-D6-5 : version et empreinte, jamais latest ; une empreinte absente, courte
// ou un latest refuse le modèle.
func TestR_D6_5_TheVaultwardenImageIsPinnedByVersionAndDigest(t *testing.T) {
	text := vaultwardenText(t)
	unit := vaultwardenModel(t).Service.Units[0]
	if unit.Version == "" || strings.EqualFold(unit.Version, "latest") || !shape.Digest(unit.Digest) {
		t.Errorf("version %q, digest %q", unit.Version, unit.Digest)
	}
	compose, _, err := deploy.Render(forgejoService(t, text), "pass.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "docker.io/vaultwarden/server:"+unit.Version+"@"+unit.Digest) {
		t.Errorf("the image is not pinned in the rendered file:\n%s", compose)
	}
	if strings.Contains(strings.ToLower(string(compose)), "latest") {
		t.Errorf("latest in the rendered file:\n%s", compose)
	}
	for label, edited := range map[string]string{
		"latest":            strings.Replace(text, `version: "`+unit.Version+`"`, `version: latest`, 1),
		"empreinte absente": strings.Replace(text, "      digest: "+unit.Digest+"\n", "", 1),
		"empreinte courte":  strings.Replace(text, unit.Digest, "sha256:abc", 1),
	} {
		if edited == text {
			t.Fatalf("%s: the edit did not apply", label)
		}
		if _, problems := ParseModel([]byte(edited)); len(problems) == 0 {
			t.Errorf("%s: the model is read without refusal", label)
		}
	}
}

// Le rendu : DOMAIN tiré de l'adresse, jamais écrit en dur ; aucun « $ » ; sans
// adresse, le rendu est refusé.
func TestVaultwardenModel_RendersTheAddressInDomain(t *testing.T) {
	text := vaultwardenText(t)
	if strings.Contains(text, "https://pass") || strings.Count(text, "https://") != 1 || !strings.Contains(text, `DOMAIN: "https://${address}"`) {
		t.Errorf("DOMAIN is not drawn from ${address}:\n%s", text)
	}
	service := forgejoService(t, text)
	compose, _, err := deploy.Render(service, "pass.example.org")
	if err != nil {
		t.Fatal(err)
	}
	rendered := string(compose)
	if !strings.Contains(rendered, `DOMAIN: "https://pass.example.org"`) {
		t.Errorf("DOMAIN is not the address:\n%s", rendered)
	}
	if strings.ContainsRune(rendered, '$') {
		t.Errorf("a $ is left in the rendered file:\n%s", rendered)
	}
	other, _, err := deploy.Render(service, "vault.example.net")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(other), `DOMAIN: "https://vault.example.net"`) || strings.Contains(string(other), "pass.example.org") {
		t.Errorf("DOMAIN does not follow the address:\n%s", other)
	}
	if _, _, err := deploy.Render(service, ""); err == nil {
		t.Error("rendered without an address: DOMAIN would be written empty")
	}
}

// R-D6-14 : les inscriptions sont fermées, le modèle n'offre aucun premier
// compte ; on invite depuis le panneau d'administration (Q-T08-06-1).
func TestR_D6_14_VaultwardenClosesItsSignups(t *testing.T) {
	model := vaultwardenModel(t)
	if model.FirstAccountOpen {
		t.Error("the first account is left open to whoever opens the address")
	}
	if got := model.Service.Units[0].Env["SIGNUPS_ALLOWED"]; got != "false" {
		t.Errorf("SIGNUPS_ALLOWED = %q, want false", got)
	}
	compose, _, err := deploy.Render(forgejoService(t, vaultwardenText(t)), "pass.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), `SIGNUPS_ALLOWED: "false"`) {
		t.Errorf("signups are not closed in the rendered file:\n%s", compose)
	}
	if strings.Contains(vaultwardenText(t), "first_account") {
		t.Error("the model declares a first account")
	}
}

// R-SEC-3 : ADMIN_TOKEN est un secret saisi, requis ; aucune valeur dans le
// modèle, ni dans l'env, ni dans le fichier rendu.
func TestR_SEC_3_VaultwardenAdminTokenIsTypedAndCarriesNoValue(t *testing.T) {
	const secret = "ADMIN_TOKEN"
	text := vaultwardenText(t)
	definition, err := InstallDefinition(catalog.Model{Fragment: text}, "m1")
	if err != nil {
		t.Fatal(err)
	}
	var found []directory.Variable
	for _, variable := range definition.Variables {
		if variable.Name == secret {
			found = append(found, variable)
		}
	}
	if len(found) != 1 || found[0].Birth != directory.BirthTyped || !found[0].Required {
		t.Fatalf("variable %s: %+v, want one required typed secret", secret, found)
	}
	if found[0].Generator != "" {
		t.Errorf("the typed secret carries a generator: %+v", found[0])
	}
	if len(definition.Variables) != 1 {
		t.Errorf("%d variables, want only %s typed", len(definition.Variables), secret)
	}
	for key, value := range vaultwardenModel(t).Service.Units[0].Env {
		if key == secret || strings.Contains(value, secret) {
			t.Errorf("env %s carries the token", key)
		}
	}
	compose, _, err := deploy.Render(forgejoService(t, text), "pass.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compose), secret) {
		t.Errorf("the token is named in the rendered file:\n%s", compose)
	}
}
