package directory_test

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
)

// L'arrêt vise le projet Compose relevé : un projet lancé avec -p, ou depuis
// un autre fichier que celui du dossier, s'arrête quand même. Un projet qui
// manque ou n'a pas la forme d'un nom de projet laisse l'arrêt vide.
func TestR_MODE_5_StopTargetsTheFormerComposeProject(t *testing.T) {
	cases := map[string]string{
		"wiki-prod":    "docker compose -p wiki-prod down",
		"":             "",
		"-f x.yml":     "",
		"wiki; rm -rf": "",
	}
	for former, want := range cases {
		service := directory.Service{
			ID: "svc_wiki", Name: "wiki", Origin: directory.OriginCompose,
			Mode: directory.ModeManaged, Life: directory.LifeDeclared,
			Folder: "wiki/wiki-production", FormerComposeProject: former,
		}
		running := container.Container{ContainerID: "c1", Name: "wiki", DeclaredServiceID: "svc_wiki", ComposeDir: "/opt/wiki"}
		adoption := directory.ProposeAdoption(service, []container.Container{running}, nil, "/srv/kagu")
		if adoption.Commands.Stop != want {
			t.Errorf("former project %q: stop %q, want %q (refusals %+v)", former, adoption.Commands.Stop, want, adoption.Refusals)
		}
		if adoption.Commands.Env == "" && len(adoption.Refusals) == 0 {
			t.Errorf("former project %q: commands dropped %+v", former, adoption.Commands)
		}
	}
}
