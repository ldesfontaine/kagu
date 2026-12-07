package manifest

import (
	"context"
	"errors"
	"fmt"
	"math/bits"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Level dit où en est une ressource demandée par rapport à ce que la machine
// a : le serveur le juge, l'écran en choisit la couleur (R-D6-9).
type Level string

const (
	// LevelNone : le modèle ne dit rien de cette ressource.
	LevelNone Level = "none"
	// LevelFits : jusqu'à 70 % du libre inclus.
	LevelFits Level = "fits"
	// LevelTight : orange, au-delà de 70 % du libre, jusqu'au libre inclus.
	LevelTight Level = "tight"
	// LevelOver : rouge, au-delà du libre.
	LevelOver Level = "over"
	// LevelUnknown : la machine ne mesure plus.
	LevelUnknown Level = "unknown"
)

// MachineFacts est ce que le serveur sait d'une machine au moment de la
// demande ; WhatItAdds n'en lit rien lui-même. Un pointeur nil dit « pas
// lu » : jamais un zéro qui passerait pour une mesure.
type MachineFacts struct {
	// Fresh : la machine a un échantillon de moins de resource.StaleAfter.
	Fresh bool
	// LowestFree : le plus bas libre de la mémoire sur 24 h, lu dans le brut.
	LowestFree *int64
	// FreeDisk : la place libre du dernier échantillon.
	FreeDisk *int64
	// ProxyServes dit qu'un proxy sert la machine ; sinon le service n'est
	// joignable que par son port (R-ADR-3).
	ProxyServes bool
	// BaseDomain : le domaine de base de la machine, vide quand elle n'en a
	// pas ; l'adresse s'en déduit avec le rangement que le plan donne.
	BaseDomain string
	// ProposedPort : le premier port libre à partir de 8081.
	ProposedPort int
}

// Judgment est le verdict mémoire et disque d'un modèle sur une machine.
type Judgment struct {
	Memory Level
	// Blocked : seul le disque bloque ; Reason est alors celle de l'agent.
	Blocked bool
	Reason  string
}

// Judge juge ce que le modèle demande contre ce que la machine a. La mémoire
// avertit, jamais ne bloque ; le disque sous le plancher de l'agent bloque,
// pour la même raison que l'agent refusera (R-D6-9). Sans échantillon frais,
// la mémoire est « inconnue » et rien ne bloque : l'agent jugera.
func Judge(neededMemory int64, facts MachineFacts) Judgment {
	judgment := Judgment{Memory: judgeMemory(neededMemory, facts)}
	if facts.Fresh && facts.FreeDisk != nil && *facts.FreeDisk < agentwire.MinFreeDiskBytes {
		judgment.Blocked, judgment.Reason = true, agentwire.ReasonDiskFull
	}
	return judgment
}

func judgeMemory(needed int64, facts MachineFacts) Level {
	switch {
	case needed <= 0:
		return LevelNone
	case !facts.Fresh || facts.LowestFree == nil:
		return LevelUnknown
	}
	free := *facts.LowestFree
	switch {
	case needed > free:
		return LevelOver
	case exceedsSevenTenths(needed, free):
		return LevelTight
	}
	return LevelFits
}

// exceedsSevenTenths dit si needed dépasse 70 % de free, sans débordement :
// needed*10 > free*7, comparé sur 128 bits.
func exceedsSevenTenths(needed, free int64) bool {
	if needed <= 0 {
		return false
	}
	if free <= 0 {
		return true
	}
	neededHigh, neededLow := bits.Mul64(uint64(needed), 10)
	freeHigh, freeLow := bits.Mul64(uint64(free), 7)
	return neededHigh > freeHigh || neededHigh == freeHigh && neededLow > freeLow
}

// AddedUnit est une unité que le modèle ajoute.
type AddedUnit struct {
	Name    string
	Image   string
	Version string
}

// MemoryLine et DiskLine sont les lignes de la fiche qui dépendent d'une
// machine ; Needed vaut 0 quand le modèle ne dit rien.
type MemoryLine struct {
	Needed     int64
	LowestFree *int64
	Level      Level
}

type DiskLine struct {
	Needed  int64
	Free    *int64
	Blocked bool
	Reason  string
}

// AddressKind dit par où le service sera joignable.
type AddressKind string

const (
	// AddressURL : l'adresse proposée, derrière le proxy.
	AddressURL AddressKind = "url"
	// AddressPort : pas de proxy, le premier port libre de la machine.
	AddressPort AddressKind = "port"
	// AddressNone : un proxy sert la machine, mais elle n'a pas de domaine de
	// base : aucune adresse n'est proposée.
	AddressNone AddressKind = "none"
)

type AddressLine struct {
	Kind AddressKind
	Host string
	Port int
}

// Backup dit si le service entrerait dans un plan de sauvegarde.
type Backup string

const (
	// BackupNone : aucune destination n'existe, « sans sauvegarde » (R-SAUV-5).
	BackupNone Backup = "none"
	// BackupPlanned : une destination existe, le service y entre d'office.
	BackupPlanned Backup = "planned"
)

// VariablesLine : les variables que le modèle fait tirer (secrets générés) et
// celles que l'opérateur saisit. Le modèle n'a pas encore de `variables:` : les
// deux listes sont vides, et la fiche le dit.
type VariablesLine struct {
	Drawn []string
	Asked []string
}

// Adds est « Ce que ça ajoute » : ce que le plan d'apply écrirait pour ce
// modèle sur cette machine. Memory, Disk et Address ne sont là qu'avec une
// machine. Refusal est la clé du premier refus du plan (un port pris, un nom
// pris) : la fiche reste rendue, ses lignes de plan sont alors vides.
type Adds struct {
	Units     []AddedUnit
	Folders   []string
	Ports     []directory.PublishedPort
	Variables VariablesLine
	Memory    *MemoryLine
	Disk      *DiskLine
	Address   *AddressLine
	Backup    Backup
	Refusal   string
}

// WhatItAdds demande au plan d'apply ce que le modèle déclarerait sur la
// machine (la machine Kagu quand elle est vide), sans rien écrire, et y joint
// ce que la machine a (facts, nil sans machine choisie) et le nombre de
// destinations de sauvegarde qui existent.
func (m *Manifest) WhatItAdds(ctx context.Context, row catalog.Model, machineID string, facts *MachineFacts, destinations int) (Adds, error) {
	model, problems := ParseModel([]byte(row.Fragment))
	if len(problems) > 0 {
		return Adds{}, fmt.Errorf("%w: %s", ErrModelInvalid, problems[0].Key)
	}
	if machineID == "" {
		machineID = machine.LocalID
	}
	names, err := m.deps.Reader.MachineNames(ctx)
	if err != nil {
		return Adds{}, fmt.Errorf("read machine names: %w", err)
	}
	machineName, known := names[machineID]
	if !known {
		return Adds{}, machine.ErrNotFound
	}
	project, environment := model.Placement()
	data, err := Encode(model.Declare(machineName, model.Name, project, environment), Annotations{})
	if err != nil {
		return Adds{}, err
	}
	plan, err := m.Plan(ctx, Request{File: data})
	if err != nil {
		return Adds{}, err
	}
	adds := Adds{Backup: BackupNone}
	if destinations > 0 {
		adds.Backup = BackupPlanned
	}
	if !plan.Applicable() {
		adds.Refusal = plan.Problems[0].Key
		if facts != nil {
			adds.addMachineLines(row, model, *facts)
		}
		return adds, nil
	}
	wanted, found := plan.createdService()
	if !found {
		return Adds{}, errors.New("the apply plan creates no service for the model")
	}
	adds.Folders, adds.Ports = wanted.FreshDataDirs(), wanted.PublishedPorts()
	for _, unit := range wanted.Units {
		adds.Units = append(adds.Units, AddedUnit{Name: unit.Name, Image: unit.Image, Version: unit.Version})
	}
	if facts != nil {
		adds.addMachineLines(row, model, *facts)
	}
	return adds, nil
}

func (adds *Adds) addMachineLines(row catalog.Model, model Model, facts MachineFacts) {
	neededMemory, _ := shape.ByteSize(row.NeedsMemory)
	neededDisk, _ := shape.ByteSize(row.NeedsDisk)
	judgment := Judge(neededMemory, facts)
	adds.Memory = &MemoryLine{Needed: neededMemory, LowestFree: facts.LowestFree, Level: judgment.Memory}
	adds.Disk = &DiskLine{Needed: neededDisk, Free: facts.FreeDisk, Blocked: judgment.Blocked, Reason: judgment.Reason}
	adds.Address = addressOf(model, facts)
}

// addressOf donne l'adresse du service tel que le plan le range : le même
// placement que WhatItAdds a passé à Declare, pas une seconde règle.
func addressOf(model Model, facts MachineFacts) *AddressLine {
	if !facts.ProxyServes {
		return &AddressLine{Kind: AddressPort, Port: facts.ProposedPort}
	}
	project, environment := model.Placement()
	host, proposed := directory.ProposeAddress(facts.BaseDomain, model.Name, project, environment, environment == directory.MainEnvironmentName)
	if !proposed {
		return &AddressLine{Kind: AddressNone}
	}
	return &AddressLine{Kind: AddressURL, Host: host}
}

// createdService rend la définition du service que le plan crée.
func (p Plan) createdService() (directory.ServiceDefinition, bool) {
	for _, step := range p.steps {
		if step.change.Kind == KindService && step.change.Action == ActionCreate {
			return step.service.Wanted, true
		}
	}
	return directory.ServiceDefinition{}, false
}
