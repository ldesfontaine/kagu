package manifest_test

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// Les cas de adds_test.go se disent en octets et en booléens ; judgeBridge les
// traduit vers manifest.Judge, la fonction pure du jugement mémoire et disque.

// machineFacts : ce que le serveur sait de la machine au moment de la demande.
type machineFacts struct {
	// Fresh : la machine a un échantillon de moins de resource.StaleAfter
	// (resource.Current.Available).
	Fresh bool
	// LowestFreeKnown : la lecture du plus bas libre sur 24 h a rendu une
	// valeur (pas ErrNoSample).
	LowestFreeKnown  bool
	LowestFreeMemory int64
	DiskKnown        bool
	FreeDisk         int64
}

// addsLevel : le niveau d'une ligne, tel que l'API le rend ; le front choisit
// la couleur (ok, orange, rouge, grisé) et ne recalcule rien.
type addsLevel string

const (
	levelNone    addsLevel = "none"    // le modèle ne dit rien de cette ressource
	levelFits    addsLevel = "fits"    // jusqu'à 70 % du libre inclus
	levelTight   addsLevel = "tight"   // orange : au-delà de 70 % du libre, jusqu'au libre inclus
	levelOver    addsLevel = "over"    // rouge : au-delà du libre
	levelUnknown addsLevel = "unknown" // « inconnu » : la machine ne mesure plus
)

// addsJudgment : le verdict mémoire et disque.
type addsJudgment struct {
	Memory addsLevel
	// Blocked : seul le disque bloque ; Reason est alors la raison de
	// l'agent (agentwire.ReasonDiskFull), jamais une copie sous une autre clé.
	Blocked bool
	Reason  string
}

func judgeBridge(t *testing.T, neededMemory, neededDisk int64, facts machineFacts) addsJudgment {
	t.Helper()
	wanted := manifest.MachineFacts{Fresh: facts.Fresh}
	if facts.LowestFreeKnown {
		wanted.LowestFree = &facts.LowestFreeMemory
	}
	if facts.DiskKnown {
		wanted.FreeDisk = &facts.FreeDisk
	}
	got := manifest.Judge(neededMemory, wanted)
	return addsJudgment{Memory: addsLevel(got.Memory), Blocked: got.Blocked, Reason: got.Reason}
}
