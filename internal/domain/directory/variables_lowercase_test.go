package directory_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// ghostDefinition : Ghost écrit à la main, tel que 06 §4.6 le donne en
// exemple. Ghost lit ses réglages sous des noms en minuscules (D3 §5 : le
// motif de env, D1, `^[A-Za-z_][A-Za-z0-9_]{0,63}$`).
func ghostDefinition() directory.ServiceDefinition {
	definition := ghostBase()
	definition.Units = append(definition.Units, directory.UnitDefinition{Name: "db", Image: "mysql", Version: "8.0"})
	definition.Units[0].Env = ghostSettings()
	definition.Variables = []directory.Variable{
		{Name: "database__connection__password", Birth: directory.BirthGenerated, Generator: directory.GeneratorPassword, Length: 32},
		{Name: "mail__options__auth__pass", Birth: directory.BirthTyped},
	}
	return definition
}

func ghostSettings() map[string]string {
	return map[string]string{"url": "https://blog.example.org", "mail__transport": "SMTP"}
}

// R-D3-11, D3 §9 ligne 7 (« motif de nom élargi aux minuscules ») : un
// service écrit à la main dont les variables sont en minuscules se déclare
// et se relit sans erreur, chaque nom tel qu'il a été écrit (rien ne le
// passe en majuscules : Compose distingue la casse).
func TestR_D3_11_AHandWrittenServiceWithLowercaseNamesReads(t *testing.T) {
	b := newBench(t)
	definition := ghostDefinition()
	if err := definition.Complete().Validate(); err != nil {
		t.Fatalf("Ghost refused: %v", err)
	}
	created := mustCreate(t, b, definition)
	read, err := b.db.GetDeclaredService(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := read.Units[0].Env; !maps.Equal(got, ghostSettings()) {
		t.Fatalf("settings read %v, want %v", got, ghostSettings())
	}
	var got []string
	for _, variable := range read.Variables {
		got = append(got, variable.Name)
	}
	slices.Sort(got)
	want := []string{"database__connection__password", "mail__options__auth__pass"}
	if !slices.Equal(got, want) {
		t.Fatalf("secret names read %v, want %v", got, want)
	}
}

// D3 §9 ligne 7 : « le même motif de nom pour service_variables, env et
// les références {{kagu:NOM}} ». Un nom est admis comme clé de env si et
// seulement s'il l'est comme nom de secret : une seule définition les juge
// (les clés des refus diffèrent, env_invalid et variables_invalid, l'accord
// porte sur l'admission). Les cas hostiles sont ceux qu'un nom ne doit pas
// pouvoir porter dans un .env : une valeur, un retour à la ligne, une
// expansion.
func TestR_D3_11_EnvAndSecretsJudgeANameAlike(t *testing.T) {
	names := []string{
		"url", "URL", "_x", "mail__transport", "database__connection__password", "A" + strings.Repeat("b", 63),
		"", "1url", "url-x", "url.x", "url x", "url=https://x", "url\nB=1", "${url}", "mot_de_passé", "A" + strings.Repeat("b", 64),
	}
	for _, name := range names {
		asSetting := ghostBase()
		asSetting.Units[0].Env = map[string]string{name: "x"}
		asSecret := ghostBase()
		asSecret.Variables = []directory.Variable{{Name: name, Birth: directory.BirthTyped}}
		settingErr := asSetting.Complete().Validate()
		secretErr := asSecret.Complete().Validate()
		if (settingErr == nil) != (secretErr == nil) {
			t.Errorf("%q: as a setting %v, as a secret %v: one shape must judge both", name, settingErr, secretErr)
		}
		for _, err := range []error{settingErr, secretErr} {
			if err == nil {
				continue
			}
			if _, isRefusal := refusal.KeyOf(err); !isRefusal {
				t.Errorf("%q: %v is not a refusal with its key", name, err)
			}
		}
	}
}

// ghostBase : Ghost sans réglage ni secret.
func ghostBase() directory.ServiceDefinition {
	return directory.ServiceDefinition{
		MachineID: remoteID, Name: "blog", Nature: directory.NatureApplication, Origin: directory.OriginCompose, ComposeProject: "blog",
		Units: []directory.UnitDefinition{{Name: "app", Image: "ghost", Version: "5.96.0"}},
	}
}
