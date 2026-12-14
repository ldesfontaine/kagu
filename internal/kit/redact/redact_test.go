package redact

import (
	"encoding/base64"
	"strings"
	"testing"
)

const basicWitness = "d3t/Zq+9&Wx=mR 4vK" // gitleaks:allow

// R-D3-9 (ferme T06-28) : la valeur citée au milieu d'un texte base64, sous
// n'importe lequel des trois alignements, est masquée ; « Basic base64("app:"+v) »
// n'en laisse aucune forme.
func TestR_D3_9_TheValueInsideBase64TextIsMasked(t *testing.T) {
	secrets := Secrets([]string{basicWitness})
	for before := range 3 {
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding} {
			text := strings.Repeat("a", before) + basicWitness + "zz"
			line := "Authorization: Basic " + encoding.EncodeToString([]byte("app:"+text))
			masked := Text(line, secrets, EnvMarker)
			if masked == line || !strings.Contains(masked, EnvMarker) {
				t.Errorf("not masked (%d): %s", before, line)
			}
			for _, form := range Secrets([]string{basicWitness}) {
				if strings.Contains(masked, form) {
					t.Errorf("form %q survives in %q", form, masked)
				}
			}
		}
	}
}

// Le corps JSON écrit « & » en escape : la forme en clair n'y est pas vue.
func TestR_D3_9_TheJSONFormIsMasked(t *testing.T) {
	line := `{"password":"d3t/Zq+9&Wx=mR 4vK"}`
	if masked := Text(line, Secrets([]string{basicWitness}), EnvMarker); strings.Contains(masked, "Zq+9") {
		t.Fatalf("the JSON form is not masked: %s", masked)
	}
}

// Négatifs : un texte sans la valeur reste intact, une valeur courte ne se masque pas.
func TestR_D3_9_AnInnocentTextAndAShortValueAreLeftAlone(t *testing.T) {
	innocent := "Container app-1 Started " + base64.StdEncoding.EncodeToString([]byte("autre chose du tout"))
	if got := Text(innocent, Secrets([]string{basicWitness}), EnvMarker); got != innocent {
		t.Fatalf("an innocent text changed: %s", got)
	}
	if forms := Secrets([]string{"12345"}); len(forms) != 0 {
		t.Fatalf("a value under MinSecretBytes gives forms: %v", forms)
	}
}
