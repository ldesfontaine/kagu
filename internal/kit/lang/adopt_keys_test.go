package lang

import (
	"strings"
	"testing"
)

// T06-14 : chaque refus motivé de la prise en main, le refus de
// « Démarrer », les verbes et les mots de l'écran ont leur texte dans chaque
// langue. Une clé par cause (ARB-77, P7) ; deploy.foreign_project_running
// et les clés adopt.* sont nommées par le dossier (06, D1).
func TestAdoptionKeysAreTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"deploy.foreign_project_running",
		"directory.adopt_privileged",
		"directory.adopt_cap_add",
		"directory.adopt_devices",
		"directory.adopt_docker_socket",
		"directory.adopt_host_network",
		"directory.adopt_mount_outside",
		"directory.adopt_dollar",
		"directory.adopt_path_unsafe",
		"directory.adopt_built_here",
		"directory.adopt_mount_shared",
		"directory.adopt_mount_file",
		"directory.unadopt_started",
		"directory.unadopt_starting",
		"api_token.verb_service_adopt",
		"api_token.verb_service_adopt_text",
		"api_token.verb_service_unadopt",
		"api_token.verb_service_unadopt_text",
		"api_token.verb_service_adopt_propose",
		"api_token.verb_service_adopt_propose_text",
		"service.adopt",
		"service.unadopt",
		"service.unmanaged",
		"adopt.cut",
		"adopt.env_names",
		"adopt.optional",
	}
	for _, code := range Codes() {
		for _, key := range keys {
			if text := catalogs[code].Get(key); strings.HasPrefix(text, "[") {
				t.Errorf("%s: %s is missing", code, key)
			}
		}
	}
}
