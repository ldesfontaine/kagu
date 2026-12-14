// Package redact masque les valeurs d'un .env dans un texte : la seule
// définition des formes d'une valeur et de leur remplacement. L'agent s'en
// sert pour la sortie de Compose ; les bancs du serveur, pour la masquer
// comme lui.
package redact

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Une valeur plus courte que MinSecretBytes ne se masque pas : « true » ou
// « 8080 » effaceraient la moitié de la sortie, et ne sont pas des secrets.
const (
	MinSecretBytes = 6
	// EnvMarker est le texte mis à la place d'une valeur de l'.env.
	EnvMarker = "[.env]"
)

// Secrets rend les formes à masquer de ces valeurs, les plus longues
// d'abord. Une valeur d'au moins MinSecretBytes se masque en clair, en URL,
// en base64 entier, en cœur base64 (aux trois alignements, standard et URL :
// la valeur citée au milieu d'un texte ne tombe pas toujours sur une frontière
// de trois octets, « Basic base64("app:"+v) » par exemple), citée comme Compose
// la cite (%q) et telle qu'un corps JSON l'écrit. Une valeur sur plusieurs
// lignes compte entière et ligne par ligne, car Compose les cite séparément.
func Secrets(values []string) []string {
	var secrets []string
	add := func(value string) {
		if len(value) < MinSecretBytes {
			return
		}
		forms := []string{
			value,
			url.QueryEscape(value),
			url.PathEscape(value),
			base64.StdEncoding.EncodeToString([]byte(value)),
			base64.URLEncoding.EncodeToString([]byte(value)),
			quotedWithoutQuotes(value),
			jsonText(value),
		}
		for offset := range 3 {
			for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
				forms = append(forms, base64Core(encoding, offset, value))
			}
		}
		for _, form := range forms {
			if !slices.Contains(secrets, form) {
				secrets = append(secrets, form)
			}
		}
	}
	for _, value := range values {
		add(value)
		if strings.Contains(value, "\n") {
			for line := range strings.Lines(value) {
				add(strings.TrimRight(line, "\r\n"))
			}
		}
	}
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	return secrets
}

// Text remplace chaque secret par marker dans une ligne de texte : la seule
// définition du masquage, pour la sortie de Compose comme pour le journal
// d'une montée revenue en arrière.
func Text(text string, secrets []string, marker string) string {
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, marker)
	}
	return text
}

// quotedWithoutQuotes rend la valeur comme Compose la cite dans ses erreurs
// (%q), sans les guillemets extérieurs.
func quotedWithoutQuotes(value string) string {
	quoted := strconv.Quote(value)
	return quoted[1 : len(quoted)-1]
}

// jsonText est la valeur telle qu'un corps JSON l'écrit : « & » y devient
// &, et la forme en clair d'une réponse n'y serait pas vue.
func jsonText(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded[1 : len(encoded)-1])
}

// base64Core rend les caractères base64 de la valeur que le texte autour ne
// change pas : sans ceux qui mêlent ses bits à ceux d'un octet voisin.
func base64Core(encoding *base64.Encoding, offset int, value string) string {
	encoded := strings.TrimRight(encoding.EncodeToString([]byte(strings.Repeat("x", offset)+value)), "=")
	skipped := (offset*8 + 5) / 6
	return encoded[skipped : len(encoded)-1]
}
