package dockerwatch

import (
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// Garde, verte avant T06-31 : le label <préfixe>.conf que le rendu pose sur
// une unité qui a des fichiers déclarés (une empreinte) passe le juge des
// labels de l'agent. Il ne fait ni écarter la paire service et unité, ni
// marquer le conteneur mal étiqueté.
func TestOwnLabels_TheConfDigestIsAnOrdinaryLabel(t *testing.T) {
	digest := "sha256:" + strings.Repeat("0123456789abcdef", 4)
	own := ownLabels(map[string]string{
		brand.LabelPrefix + container.LabelService: "svc_0123456789abcdef",
		brand.LabelPrefix + container.LabelUnit:    "web",
		brand.LabelPrefix + "conf":                 digest,
		"com.docker.compose.service":               "web",
	})
	if own[container.LabelService] != "svc_0123456789abcdef" || own[container.LabelUnit] != "web" || own["conf"] != digest {
		t.Fatalf("labels kept %v", own)
	}
	if _, flagged := own[container.LabelInvalid]; flagged {
		t.Fatalf("the conf label flags the container: %v", own)
	}
}
