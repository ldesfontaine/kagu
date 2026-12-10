package directory_test

import (
	"context"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// T06-33 (PREP-T06-33.md) : à l'enregistrement, une référence {{kagu:NOM}}
// à un nom qui n'est pas une variable secrète déclarée du service est
// refusée (directory.file_ref_unknown) ; refs liste les noms cités (D4 §5).

const fileRefUnknownKey = "directory.file_ref_unknown"

// citedSecret : une variable secrète déclarée du service, sans valeur.
type citedSecret struct {
	Name    string
	Birth   directory.Birth
	Aliases []string
}

func withCitedSecrets(definition *directory.ServiceDefinition, secrets ...citedSecret) {
	for _, secret := range secrets {
		variable := directory.Variable{Name: secret.Name, Birth: secret.Birth, Aliases: secret.Aliases, Source: directory.SourceOperator}
		if secret.Birth == directory.BirthGenerated {
			variable.Generator, variable.Length = directory.GeneratorPassword, 24
		}
		definition.Variables = append(definition.Variables, variable)
	}
}

func withCitingFile(unit *directory.UnitDefinition, name, path, content string) {
	unit.Files = append(unit.Files, directory.FileDefinition{Name: name, Path: path, Content: content})
}

// storedRefs rend les refs gardées de chaque fichier d'un service lu, par
// « <unité>/<nom> ».
func storedRefs(service directory.Service) map[string][]string {
	refs := map[string][]string{}
	for _, unit := range service.Units {
		for _, file := range unit.Files {
			refs[unit.Name+"/"+file.Name] = file.Refs
		}
	}
	return refs
}

// mailDefinition : le service du banc, avec deux secrets déclarés (un saisi,
// un tiré avec son alias) et une variable non secrète dans l'env de app.
func mailDefinition(t *testing.T) directory.ServiceDefinition {
	t.Helper()
	definition := composeDefinition(remoteID)
	withCitedSecrets(&definition,
		citedSecret{Name: "SMTP_PASSWORD", Birth: directory.BirthTyped},
		citedSecret{Name: "DB_PASSWORD", Birth: directory.BirthGenerated, Aliases: []string{"POSTGRES_PASSWORD"}},
	)
	definition.Units[0].Env = map[string]string{"MAIL_HOST": "smtp.exemple.fr"}
	return definition
}

func declaredCount(t *testing.T, b *bench) int {
	t.Helper()
	services, err := b.db.ListDeclaredServices(context.Background(), directory.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	return len(services)
}

// R-D4-5, D4 §5 : NOM est une variable secrète déclarée du service, sinon
// file_ref_unknown, et rien ne s'écrit. Une valeur non secrète (env), un nom
// d'un autre service, un nom d'une autre casse ne sont pas des secrets
// déclarés du service. Ce qui n'est pas une référence ne se juge pas.
func TestR_D4_5_AReferenceToAnUndeclaredSecretIsRefused(t *testing.T) {
	accepted := map[string]string{
		"a typed secret":        "password {{kagu:SMTP_PASSWORD}}\n",
		"a generated secret":    "{{kagu:DB_PASSWORD}}",
		"no reference":          "events {}\n",
		"what is not one":       "Host $host; ${ABSENT} {{ .Values.ABSENT }} {{ kagu:ABSENT }} {{KAGU:ABSENT}}\n",
		"two secrets, one line": "{{kagu:SMTP_PASSWORD}}:{{kagu:DB_PASSWORD}}",
	}
	refused := map[string]string{
		"an unknown name":             "{{kagu:ABSENT}}",
		"a plain env value":           "{{kagu:MAIL_HOST}}",
		"another case":                "{{kagu:smtp_password}}",
		"after a known one":           "{{kagu:SMTP_PASSWORD}} {{kagu:ABSENT}}",
		"a secret of another service": "{{kagu:OTHER_SECRET}}",
	}
	newMailBench := func(t *testing.T) *bench {
		t.Helper()
		b := newBench(t)
		neighbour := composeDefinition(remoteID)
		neighbour.Name, neighbour.ComposeProject = "voisin", "voisin"
		withCitedSecrets(&neighbour, citedSecret{Name: "OTHER_SECRET", Birth: directory.BirthTyped})
		mustCreate(t, b, neighbour)
		return b
	}
	for name, content := range accepted {
		t.Run("accepted/"+name, func(t *testing.T) {
			b := newMailBench(t)
			definition := mailDefinition(t)
			withCitingFile(&definition.Units[0], "app.conf", "/etc/app.conf", content)
			mustCreate(t, b, definition)
		})
	}
	for name, content := range refused {
		t.Run("refused on create/"+name, func(t *testing.T) {
			b := newMailBench(t)
			before := declaredCount(t, b)
			definition := mailDefinition(t)
			withCitingFile(&definition.Units[0], "app.conf", "/etc/app.conf", content)
			_, err := b.directory.CreateService(context.Background(), definition)
			if key, _ := refusal.KeyOf(err); key != fileRefUnknownKey {
				t.Fatalf("err %v, want %s", err, fileRefUnknownKey)
			}
			if after := declaredCount(t, b); after != before {
				t.Fatalf("%d services after the refusal, %d before", after, before)
			}
		})
		t.Run("refused on update/"+name, func(t *testing.T) {
			b := newMailBench(t)
			created := mustCreate(t, b, mailDefinition(t))
			changed := created.Definition()
			withCitingFile(&changed.Units[0], "app.conf", "/etc/app.conf", content)
			_, err := b.directory.UpdateService(context.Background(), created.ID, changed)
			if key, _ := refusal.KeyOf(err); key != fileRefUnknownKey {
				t.Fatalf("err %v, want %s", err, fileRefUnknownKey)
			}
			read, err := b.db.GetDeclaredService(context.Background(), created.ID)
			if err != nil {
				t.Fatal(err)
			}
			if refs := storedRefs(read); len(refs) != 0 {
				t.Fatalf("a file was kept after the refusal: %v", refs)
			}
		})
	}
}

// D3 §5 « Serveur », P5 : retirer une variable secrète qu'un fichier cite
// laisserait une référence à un nom inconnu ; l'enregistrement la refuse
// de même.
func TestR_D4_5_ASecretCitedByAFileIsNotWithdrawnSilently(t *testing.T) {
	b := newBench(t)
	definition := mailDefinition(t)
	withCitingFile(&definition.Units[0], "msmtprc", "/etc/msmtprc", "password {{kagu:SMTP_PASSWORD}}\n")
	created := mustCreate(t, b, definition)

	withdrawn := composeDefinition(remoteID)
	withCitedSecrets(&withdrawn, citedSecret{Name: "DB_PASSWORD", Birth: directory.BirthGenerated, Aliases: []string{"POSTGRES_PASSWORD"}})
	withCitingFile(&withdrawn.Units[0], "msmtprc", "/etc/msmtprc", "password {{kagu:SMTP_PASSWORD}}\n")
	_, err := b.directory.UpdateService(context.Background(), created.ID, withdrawn)
	if key, _ := refusal.KeyOf(err); key != fileRefUnknownKey {
		t.Fatalf("err %v, want %s", err, fileRefUnknownKey)
	}
}

// D4 §5 : refs (JSON de service_files) liste les noms cités, chacun une
// fois ; un fichier sans référence a une liste vide. Un enregistrement qui
// change le contenu change refs.
func TestR_D4_5_RefsListTheCitedNames(t *testing.T) {
	b := newBench(t)
	definition := mailDefinition(t)
	withCitingFile(&definition.Units[0], "msmtprc", "/etc/msmtprc", "user {{kagu:SMTP_PASSWORD}}\npassword {{kagu:SMTP_PASSWORD}}\ndb {{kagu:DB_PASSWORD}}\n")
	withCitingFile(&definition.Units[0], "nginx.conf", "/etc/nginx/nginx.conf", "proxy_set_header Host $host;\n")
	created := mustCreate(t, b, definition)

	read, err := b.db.GetDeclaredService(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	refs := storedRefs(read)
	assertSameNames(t, refs["app/msmtprc"], []string{"DB_PASSWORD", "SMTP_PASSWORD"})
	if got, ok := refs["app/nginx.conf"]; !ok || len(got) != 0 {
		t.Fatalf("nginx.conf refs %q (%v), want an empty list", got, ok)
	}

	replaced := mailDefinition(t)
	withCitingFile(&replaced.Units[0], "msmtprc", "/etc/msmtprc", "password {{kagu:SMTP_PASSWORD}}\n")
	if _, err := b.directory.UpdateService(context.Background(), created.ID, replaced); err != nil {
		t.Fatal(err)
	}
	read, err = b.db.GetDeclaredService(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertSameNames(t, storedRefs(read)["app/msmtprc"], []string{"SMTP_PASSWORD"})
}

func assertSameNames(t *testing.T, got, want []string) {
	t.Helper()
	sorted := slices.Sorted(slices.Values(got))
	if len(slices.Compact(slices.Clone(sorted))) != len(got) || !slices.Equal(sorted, want) {
		t.Fatalf("refs %q, want %q, each once", got, want)
	}
}
