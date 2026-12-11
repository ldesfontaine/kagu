package machine

import (
	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

type cloudConfigFile struct {
	Path        string `yaml:"path"`
	Owner       string `yaml:"owner"`
	Permissions string `yaml:"permissions"`
	Content     string `yaml:"content"`
}

type cloudConfig struct {
	WriteFiles []cloudConfigFile `yaml:"write_files"`
	RunCmd     []string          `yaml:"runcmd"`
}

// CloudInit est le bloc `#cloud-config` d'une VM neuve (R-E6-1) : la même
// commande que JoinLine, sans sudo (cloud-init tourne en root, une image
// minimale n'a pas sudo). Le jeton n'est que dans le fichier que write_files
// pose en 0600 ; join --token-file le lit puis l'efface. Le jeu et
// l'empreinte restent en clair, dans la commande.
func CloudInit(releasesURL, number, serverURL, serverKey string, set agentpolicy.Set, token string) (string, error) {
	command, err := joinCommand(releasesURL, number, serverURL, serverKey, set, "", " --token-file "+brand.JoinTokenPath+" --yes")
	if err != nil {
		return "", err
	}
	block, err := yaml.Marshal(cloudConfig{
		WriteFiles: []cloudConfigFile{{Path: brand.JoinTokenPath, Owner: "root:root", Permissions: "0600", Content: token + "\n"}},
		RunCmd:     []string{command},
	})
	if err != nil {
		return "", err
	}
	return "#cloud-config\n" + string(block), nil
}
