package agentwire

import (
	"errors"
	"slices"
)

// Les deux essais de « Tester » (R-E3-14, R-E3-15), joués par chaque source
// avec SES identifiants, ceux que sa mise à disposition a laissés dans son
// état 0600. Aucun des deux ordres ne porte de secret : le serveur n'a aucun
// moyen d'y glisser d'autres clés, des clés d'administration du seau moins
// encore. L'agent rapporte une issue fermée ; le serveur juge.
const (
	// KindResticExternalWitness écrit l'objet témoin sous le dépôt de la
	// source, l'efface, cherche sa version, la relit, puis tente de l'effacer.
	KindResticExternalWitness Kind = "restic.external.witness"
	// KindResticExternalNeighbour liste, sans rien lire ni écrire, le dépôt de
	// chacune des autres sources de la destination.
	KindResticExternalNeighbour Kind = "restic.external.neighbour"
)

// Les issues du témoin. Seul un refus (403) de l'effacement de la version,
// après sa relecture réussie, est WitnessVersionProtected.
const (
	WitnessVersionProtected   = "version_protected"
	WitnessVersionDeletable   = "version_deletable"
	WitnessVersionsOff        = "versions_off"
	WitnessVersionsUnreadable = "versions_unreadable"
	WitnessWriteRefused       = "write_refused"
	WitnessInconclusive       = "inconclusive"
)

// Les issues du voisin : refusé partout, une liste qui répond quelque part, ou
// rien de concluant.
const (
	NeighbourRefused      = "refused"
	NeighbourListed       = "listed"
	NeighbourInconclusive = "inconclusive"
)

// maxNeighbourPaths borne les dépôts qu'un essai liste : une destination a
// une source par machine.
const maxNeighbourPaths = 64

var (
	errWitnessOutcome  = errors.New("restic external: witness outcome outside its list")
	errNeighbourPaths  = errors.New("restic external: neighbour paths invalid")
	errNeighbourResult = errors.New("restic external: neighbour outcome outside its list")
)

// ResticExternalWitnessParams : la destination, rien d'autre. Le chemin du
// dépôt et les identifiants sont ceux que la source a déjà.
type ResticExternalWitnessParams struct {
	DestinationID string `json:"destination_id"`
}

func (p ResticExternalWitnessParams) Validate() error {
	if !IsDestinationID(p.DestinationID) {
		return errExternalDestination
	}
	return nil
}

// ResticExternalNeighbourParams : les dépôts des autres sources, calculés par
// le serveur, chacun de la forme d'un chemin de dépôt (jamais une adresse).
type ResticExternalNeighbourParams struct {
	DestinationID  string   `json:"destination_id"`
	NeighbourPaths []string `json:"neighbour_paths"`
}

func (p ResticExternalNeighbourParams) Validate() error {
	if !IsDestinationID(p.DestinationID) {
		return errExternalDestination
	}
	if len(p.NeighbourPaths) == 0 || len(p.NeighbourPaths) > maxNeighbourPaths {
		return errNeighbourPaths
	}
	for index, path := range p.NeighbourPaths {
		if !IsExternalRepoPath(path) || slices.Contains(p.NeighbourPaths[:index], path) {
			return errNeighbourPaths
		}
	}
	return nil
}

// ExternalWitnessReport est tout ce que le serveur apprend du témoin : une
// issue de la liste, jamais le texte d'une réponse du fournisseur.
type ExternalWitnessReport struct {
	Outcome string `json:"outcome"`
}

func (r ExternalWitnessReport) Validate() error {
	switch r.Outcome {
	case WitnessVersionProtected, WitnessVersionDeletable, WitnessVersionsOff, WitnessVersionsUnreadable,
		WitnessWriteRefused, WitnessInconclusive:
		return nil
	}
	return errWitnessOutcome
}

// ExternalNeighbourReport est tout ce que le serveur apprend du voisin.
type ExternalNeighbourReport struct {
	Outcome string `json:"outcome"`
}

func (r ExternalNeighbourReport) Validate() error {
	switch r.Outcome {
	case NeighbourRefused, NeighbourListed, NeighbourInconclusive:
		return nil
	}
	return errNeighbourResult
}
