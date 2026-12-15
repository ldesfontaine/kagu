package untrusted

import (
	"slices"

	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

// Source dit d'où vient un texte que Kagu n'a pas écrit. La liste est
// fermée (R-A4-15) : chaque source a sa phrase dans le catalogue, à la clé
// « untrusted.why.<source> », et sa borne ici.
type Source string

const (
	ContainerLog  Source = "container_log"
	ContainerName Source = "container_name"
	HostName      Source = "host_name"
	LeaseName     Source = "lease_name"
	ProbeResponse Source = "probe_response"
	CommandOutput Source = "command_output"
	SystemdUnit   Source = "systemd_unit"
	FileName      Source = "file_name"
	ModelText     Source = "model_text"
	ReleaseLabel  Source = "release_label"
	TokenDeclared Source = "token_declared" // #nosec G101 -- un nom de source, pas un secret.
)

// known est la liste fermée, dans l'ordre de la fiche A4, avec la borne en
// octets du texte de chaque source : une ligne de journal ou de sortie est
// plus longue qu'un nom.
var known = []struct {
	source Source
	limit  int
}{
	{ContainerLog, 4096},
	{ContainerName, 256},
	{HostName, 256},
	{LeaseName, 256},
	{ProbeResponse, 2048},
	{CommandOutput, 4096},
	{SystemdUnit, 512},
	{FileName, 1024},
	{ModelText, 2048},
	{ReleaseLabel, 256},
	{TokenDeclared, 256},
}

// Sources rend la liste fermée.
func Sources() []Source {
	sources := make([]Source, 0, len(known))
	for _, entry := range known {
		sources = append(sources, entry.source)
	}
	return sources
}

// IsKnown dit si la source est de la liste fermée.
func (source Source) IsKnown() bool {
	return slices.Contains(Sources(), source)
}

// Limit est la borne en octets du texte de la source ; zéro pour une source
// inconnue.
func (source Source) Limit() int {
	for _, entry := range known {
		if entry.source == source {
			return entry.limit
		}
	}
	return 0
}

// WhyKey est la clé du catalogue qui dit d'où vient le texte et pourquoi
// s'en méfier.
func (source Source) WhyKey() string {
	return "untrusted.why." + string(source)
}

// Text est un texte venu d'ailleurs, sous la forme que reçoit un jeton :
// jamais une chaîne nue. Why est fixe par source ; le texte ne va que dans
// Text, jamais dans Why.
type Text struct {
	Untrusted bool   `json:"untrusted"` // toujours vrai
	Source    Source `json:"source"`
	Why       string `json:"why"`
	Text      string `json:"text"`
}

// Mark marque un texte : nettoyé par Strip, puis borné à limit octets. La
// phrase vient du catalogue, dans la langue qu'il porte.
func Mark(source Source, text string, limit int, catalog lang.Catalog) Text {
	clean, _ := Strip(text)
	return Text{
		Untrusted: true,
		Source:    source,
		Why:       catalog.Get(source.WhyKey()),
		Text:      Bound(clean, limit),
	}
}
