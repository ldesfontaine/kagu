package machine

import (
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

const cloudInitKey = "SHA256:Zmh6rfhivXdsj8GLjp+OIAiXFIVu4jOzkCpZHQ1fKSU"

// R-E6-1 : le bloc est un YAML #cloud-config valide ; le jeu et l'empreinte
// sont en clair dans runcmd, le jeton seulement dans write_files[0].content,
// et aucun sudo.
func TestR_E6_1_CloudInitCarriesTheTokenOnlyInTheFile(t *testing.T) {
	token := brand.EnrollmentTokenScheme + "mfrggzdfmztwq2lknnwg23tpobyxe43uov3ho6dzpi"
	for _, releases := range []string{brand.ReleaseBaseURL, "https://miroir.exemple.fr/kagu it's"} {
		block, err := CloudInit(releases, "v1.0.0", "https://kagu.exemple.fr", cloudInitKey, agentpolicy.SetManage, token)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(block, "#cloud-config\n") {
			t.Fatalf("no header: %q", block)
		}
		var parsed struct {
			WriteFiles []struct {
				Path        string `yaml:"path"`
				Permissions string `yaml:"permissions"`
				Content     string `yaml:"content"`
			} `yaml:"write_files"`
			RunCmd []string `yaml:"runcmd"`
		}
		if err := yaml.Unmarshal([]byte(block), &parsed); err != nil {
			t.Fatalf("invalid YAML: %v\n%s", err, block)
		}
		if len(parsed.WriteFiles) != 1 || len(parsed.RunCmd) != 1 {
			t.Fatalf("shape: %+v", parsed)
		}
		file := parsed.WriteFiles[0]
		if file.Path != brand.JoinTokenPath || file.Permissions != "0600" || strings.TrimSpace(file.Content) != token {
			t.Errorf("file: %+v", file)
		}
		run := parsed.RunCmd[0]
		for _, want := range []string{"--server-key " + cloudInitKey, "--rights manage", "--token-file " + brand.JoinTokenPath, "--yes", "https://kagu.exemple.fr"} {
			if !strings.Contains(run, want) {
				t.Errorf("runcmd lacks %q: %s", want, run)
			}
		}
		if !strings.HasPrefix(run, "curl -fsSL ") || strings.Contains(run, "sudo") || strings.Contains(block, "sudo") {
			t.Errorf("sudo or bad start: %s", run)
		}
		if strings.Contains(run, token) || strings.Count(block, token) != 1 {
			t.Errorf("token leaks outside write_files[0].content:\n%s", block)
		}
	}
}

// Sans https, pas de bloc : il n'y aurait pas de serveur où s'enrôler.
func TestCloudInit_RefusesAServerWithoutHTTPS(t *testing.T) {
	for _, server := range []string{"", "http://kagu.exemple.fr"} {
		block, err := CloudInit(brand.ReleaseBaseURL, "v1.0.0", server, cloudInitKey, agentpolicy.SetObserve, "kg_secret")
		if !errors.Is(err, ErrJoinNeedsDomain) || block != "" {
			t.Errorf("%q: %q %v", server, block, err)
		}
	}
}
