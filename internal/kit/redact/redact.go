// Package redact masque les valeurs d'un .env dans un texte : la seule
// définition des formes d'une valeur et de leur remplacement. L'agent s'en
// sert pour la sortie de Compose ; les bancs du serveur, pour la masquer
// comme lui.
package redact

import (
	"encoding/base64"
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
// en base64 et citée comme Compose la cite (%q). Une valeur sur plusieurs
// lignes compte entière et ligne par ligne, car Compose les cite séparément.
func Secrets(values []string) []string {
	var secrets []string
	add := func(value string) {
		if len(value) < MinSecretBytes {
			return
		}
		for _, form := range []string{
			value,
			url.QueryEscape(value),
			url.PathEscape(value),
			base64.StdEncoding.EncodeToString([]byte(value)),
			base64.URLEncoding.EncodeToString([]byte(value)),
			quotedWithoutQuotes(value),
		} {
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
