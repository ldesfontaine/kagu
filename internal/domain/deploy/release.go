package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// ReleaseState est l'état d'une version (R-D2-9) : la liste de D2 §5, la
// seule.
type ReleaseState string

const (
	// L'ordre est parti, l'agent n'a pas encore dit ce qu'il en a fait.
	ReleasePending ReleaseState = "pending"
	// Celle qui tourne : une au plus par service.
	ReleaseActive ReleaseState = "active"
	// A été active ; on peut y revenir.
	ReleaseSuperseded ReleaseState = "superseded"
	// En échec : Compose en échec, ordre jamais arrivé, coupé, revenu.
	ReleaseFailed ReleaseState = "failed"
	// Santé mauvaise après des commandes d'avant (R-VIE-4).
	ReleaseAwaitingDecision ReleaseState = "awaiting_decision"
	// L'agent a refusé avant toute écriture sur la machine.
	ReleaseRefused ReleaseState = "refused"
)

// ReleaseStates rend la liste des états, dans l'ordre de D2 §5 ; le CHECK de
// la migration 069 est la même.
func ReleaseStates() []ReleaseState {
	return []ReleaseState{ReleasePending, ReleaseActive, ReleaseSuperseded, ReleaseFailed, ReleaseAwaitingDecision, ReleaseRefused}
}

// Ce qui a jugé la santé d'une version, en plus de ce que l'agent rapporte
// (agentwire.JudgedByHealthcheck, JudgedByStable). JudgedByNone : rien (la
// version 1 de la migration, un premier déploiement sans filet).
// JudgedByProbes : le veto du serveur, une sonde liée tombée pendant la
// fenêtre (R-VIE-3) ; jamais rapporté par un agent.
const (
	JudgedByNone   = "none"
	JudgedByProbes = "probes"
)

// MaxReleases : les versions gardées par service (R-D2-7).
const MaxReleases = 50

// ErrReleaseNotFound : aucune version de ce rang pour ce service.
var ErrReleaseNotFound = errors.New("release not found")

// MaxReleaseLabel : la borne du nom d'une version, en caractères (D2 §5) ; le
// CHECK de la migration 076 est la même.
const MaxReleaseLabel = 64

// ErrReleaseLabelInvalid : un nom donné trop long, ou qui porte un caractère
// de contrôle, de sens d'écriture ou de l'UTF-8 cassé (R-D2-12).
var ErrReleaseLabelInvalid = refusal.Invalid("deploy.release_label_invalid", "the release name must hold at most 64 characters, without a control character")

// Release est une version d'un service : une tentative envoyée (R-VIE-1).
// Number est le rang, la seule façon de la viser ; il ne s'affiche pas
// (R-D2-12) : l'écran montre Label, le nom de l'outil. Snapshot fige la
// déclaration à l'envoi (R-D2-1) ; RunID est vide une fois le run purgé.
type Release struct {
	ServiceID     string
	Number        int
	Label         string
	State         ReleaseState
	Snapshot      json.RawMessage
	ComposeSHA256 string
	// L'empreinte tirée de chaque unité, du rapport qui a clos la version ;
	// nil si l'ordre n'en a rapporté aucune (R-D2-1).
	ImageDigests agentwire.ImageDigests
	JudgedBy     string
	Reason       string
	RunID        string
	ActorKind    string
	ActorName    string
	// Le rang de la version que celle-ci reprend (R-D2-3) ; 0 si ce n'est
	// pas un retour.
	RevertsNumber int
	// L'agent a lancé les commandes d'avant, d'après son rapport (R-D2-5).
	PreDeployRan bool
	RequestedAt  time.Time
	SettledAt    time.Time
}

// Releases est ce que le composant lit des versions, et le rapport tardif
// qu'il y note.
type Releases interface {
	// ListServiceReleases rend les versions du service, du rang le plus haut
	// au plus bas.
	ListServiceReleases(ctx context.Context, serviceID string) ([]Release, error)
	// GetServiceRelease rend une version ; ErrReleaseNotFound si ce service
	// n'a pas ce rang.
	GetServiceRelease(ctx context.Context, serviceID string, number int) (Release, error)
	// NoteLateReport pose la raison d'un rapport arrivé après la coupure du
	// run sur sa version, déjà en échec : seulement si le serveur l'a close
	// lui-même (expirée, ou action.ReasonTimeout). Faux sinon : un rapport
	// rejoué, ou une version que l'agent a close à temps, ne change rien.
	NoteLateReport(ctx context.Context, runID, reason string) (bool, error)
	// RenameServiceRelease change le nom de la version de ce rang de ce
	// service, rien d'autre ; ErrReleaseNotFound s'il n'a pas ce rang.
	RenameServiceRelease(ctx context.Context, serviceID string, number int, label string) error
	// KeepAwaitingRelease passe la dernière version, si elle attend une
	// décision, à l'active, l'active d'avant en superseded, et rend son rang ;
	// ErrNoDecisionAwaits sinon.
	KeepAwaitingRelease(ctx context.Context, serviceID string, at time.Time) (int, error)
	// FillReleaseFiles rend à chaque fichier d'un instantané son texte :
	// l'instantané ne le porte pas (R-D2-1). directory.ErrFileContentMissing
	// si un texte n'est plus là.
	FillReleaseFiles(ctx context.Context, definition directory.ServiceDefinition) error
}

// ReleaseStateOf est la seule table de traduction run -> version (R-D2-9) :
// l'état que la fin d'un run donne à sa version. Faux pour un run encore
// ouvert, ou d'un genre qui n'écrit pas le dossier (le veto, un ping) : il
// n'a pas de version.
func ReleaseStateOf(run action.Run) (ReleaseState, bool) {
	if !slices.Contains(DeploymentKinds(), run.Kind) {
		return "", false
	}
	switch run.State {
	case action.StateSucceeded:
		return ReleaseActive, true
	case action.StateFailed:
		if run.Kind == agentwire.KindDockerUpdate && run.Reason == agentwire.ReasonUnhealthyKept {
			return ReleaseAwaitingDecision, true
		}
		return ReleaseFailed, true
	case action.StateRefused:
		return ReleaseRefused, true
	case action.StateExpired:
		return ReleaseFailed, true
	}
	return "", false
}

// WentBack dit qu'un docker.update a vu une santé mauvaise et que l'agent est
// revenu à la version d'avant, ou l'a tenté (R-D2-4).
func WentBack(run action.Run) bool {
	return run.Kind == agentwire.KindDockerUpdate && run.State == action.StateFailed &&
		(run.Reason == agentwire.ReasonRolledBackVersion || run.Reason == agentwire.ReasonRollbackFailed)
}

// vetoOfWindow dit que veto, le dernier docker.rollback du service, a été
// demandé pendant la fenêtre de update : un veto par fenêtre (R-VIE-3).
func vetoOfWindow(update, veto action.Run) bool {
	return veto.ServiceID == update.ServiceID && !veto.RequestedAt.Before(update.RequestedAt)
}

// JudgedByOf rend ce qui a jugé la version d'un run fini : les sondes quand
// l'agent est revenu après le veto de sa fenêtre, pris par l'agent
// (succeeded) ; sinon ce que l'agent a rapporté. veto est le dernier
// docker.rollback du service, hasVeto faux s'il n'y en a aucun. Un veto
// refusé (la fenêtre venait de se fermer) ne juge rien.
func JudgedByOf(run action.Run, reported string, veto action.Run, hasVeto bool) string {
	if WentBack(run) && hasVeto && veto.State == action.StateSucceeded && vetoOfWindow(run, veto) {
		return JudgedByProbes
	}
	return reported
}

// ReleasesToDrop rend les rangs à effacer pour qu'un service garde au plus
// MaxReleases versions (R-D2-7), les plus vieilles d'abord. Ne partent jamais
// l'active, celle vers laquelle elle reviendrait (la dernière superseded
// avant elle), une pending ou une awaiting_decision.
func ReleasesToDrop(releases []Release) []int {
	excess := len(releases) - MaxReleases
	if excess <= 0 {
		return nil
	}
	kept := keptReleases(releases)
	oldestFirst := slices.SortedFunc(slices.Values(releases), func(a, b Release) int { return a.Number - b.Number })
	var dropped []int
	for _, release := range oldestFirst {
		if len(dropped) == excess {
			break
		}
		if !kept[release.Number] {
			dropped = append(dropped, release.Number)
		}
	}
	return dropped
}

// keptReleases : les rangs que la purge ne touche jamais.
func keptReleases(releases []Release) map[int]bool {
	kept := map[int]bool{}
	active := 0
	for _, release := range releases {
		switch release.State {
		case ReleaseActive:
			active = release.Number
			kept[release.Number] = true
		case ReleasePending, ReleaseAwaitingDecision:
			kept[release.Number] = true
		}
	}
	returnsTo := 0
	for _, release := range releases {
		if release.State == ReleaseSuperseded && release.Number < active && release.Number > returnsTo {
			returnsTo = release.Number
		}
	}
	if returnsTo > 0 {
		kept[returnsTo] = true
	}
	return kept
}

// SnapshotOf fige la déclaration d'un service (R-D2-1) : sa définition
// entière, telle que l'édition la remplace, et les adresses que la version
// route (R-D5-12), sous « addresses », absent sans adresse. Aucune valeur de
// secret n'y est : ni la déclaration ni une adresse n'en portent.
func SnapshotOf(definition directory.ServiceDefinition, addresses []agentwire.RouteAddress) (json.RawMessage, error) {
	snapshot, err := json.Marshal(releaseSnapshot{ServiceDefinition: definition, Addresses: addresses})
	if err != nil {
		return nil, fmt.Errorf("encode release snapshot: %w", err)
	}
	return snapshot, nil
}

// ProtectionPendingOf dit, pour chaque adresse, si ce qu'elle demande devant
// son service (le SSO, l'utilisateur du mot de passe) diffère de ce que la
// route de la version active porte (R-D5-21) : la protection n'est posée
// qu'au déploiement. Une adresse que Kagu ne route pas n'a rien à porter ;
// sans version active, rien n'a été posé sur la machine et rien n'attend.
// Le résultat suit l'ordre de addresses.
func ProtectionPendingOf(releases []Release, addresses []directory.Address) ([]bool, error) {
	pending := make([]bool, len(addresses))
	active, found := activeOf(releases)
	if !found {
		return pending, nil
	}
	var held releaseSnapshot
	if err := json.Unmarshal(active.Snapshot, &held); err != nil {
		return nil, fmt.Errorf("decode release snapshot: %w", err)
	}
	for index, address := range addresses {
		if address.Kind != directory.AddressRouted {
			continue
		}
		routed := agentwire.RouteAddress{}
		if at := slices.IndexFunc(held.Addresses, func(candidate agentwire.RouteAddress) bool {
			return candidate.Host == address.Host && candidate.Path == address.Path
		}); at >= 0 {
			routed = held.Addresses[at]
		}
		pending[index] = (routed.SSO != nil) != address.SSO || routed.BasicUser != address.BasicUser
	}
	return pending, nil
}

// releaseSnapshot est la forme de l'instantané : la déclaration à plat, puis
// les adresses.
type releaseSnapshot struct {
	directory.ServiceDefinition
	Addresses []agentwire.RouteAddress `json:"addresses,omitempty"`
}

// DefinitionOf relit la déclaration figée par SnapshotOf.
func DefinitionOf(snapshot json.RawMessage) (directory.ServiceDefinition, error) {
	var definition directory.ServiceDefinition
	if err := json.Unmarshal(snapshot, &definition); err != nil {
		return directory.ServiceDefinition{}, fmt.Errorf("decode release snapshot: %w", err)
	}
	return definition, nil
}

// CheckRevertTarget dit si on peut revenir à cette version (R-D2-9) : une
// ancienne (superseded), ou l'active quand la dernière attend une décision
// (R-VIE-4 : « Revenir à » l'active, ce qui tourne n'étant plus elle). Une
// version en échec ou refusée n'a jamais tenu ; l'active tourne déjà
// sinon ; une version en cours n'est pas jugée.
func CheckRevertTarget(release Release, decisionAwaits bool) error {
	switch release.State {
	case ReleaseSuperseded:
		return nil
	case ReleaseActive:
		if decisionAwaits {
			return nil
		}
	case ReleaseFailed, ReleaseRefused:
		return ErrReleaseFailed
	}
	return ErrReleaseNotSuperseded
}

// CheckRevertible dit si on peut revenir à cette version : son état
// (CheckRevertTarget) puis l'empreinte de chaque unité de son instantané
// (R-D2-3). Revert et l'API la jugent d'ici : l'écran sait d'avance ce que
// le retour refusera.
func CheckRevertible(release Release, decisionAwaits bool) error {
	if err := CheckRevertTarget(release, decisionAwaits); err != nil {
		return err
	}
	definition, err := DefinitionOf(release.Snapshot)
	if err != nil {
		return err
	}
	for _, unit := range definition.Units {
		if _, found := release.ImageDigests[unit.Name]; !found {
			return ErrReleaseUnpinned
		}
	}
	return nil
}

// RevertRefusalShown rend la clé du refus que l'écran montre à côté d'une
// version, vide s'il n'en montre aucun : on peut y revenir, ou ce n'est pas
// une ancienne version (l'active, une en cours, une en échec n'offrent pas
// « Revenir »). Seule une ancienne version qu'on ne peut reprendre dit
// pourquoi (R-D2-9, G-9). L'écran l'affiche tel quel, sans juger l'état.
func RevertRefusalShown(release Release) string {
	if release.State != ReleaseSuperseded {
		return ""
	}
	key, _ := refusal.KeyOf(CheckRevertible(release, false))
	return key
}

// DecisionAwaits dit que la dernière version d'un service attend une
// décision (R-VIE-4) : « Garder » ou « Revenir à » l'active. releases est
// la liste du rang le plus haut au plus bas.
func DecisionAwaits(releases []Release) bool {
	return len(releases) > 0 && releases[0].State == ReleaseAwaitingDecision
}

// Keep garde la version qui attend une décision (service.keep, R-VIE-4) :
// elle devient l'active, l'ancienne active passe superseded, le service est
// en marche. Rien ne part vers la machine : la version tourne déjà.
// ErrNoDecisionAwaits si la dernière version n'attend rien.
func (s *Service) Keep(ctx context.Context, serviceID string) error {
	if _, err := s.services.GetDeclaredService(ctx, serviceID); err != nil {
		return err
	}
	number, err := s.releases.KeepAwaitingRelease(ctx, serviceID, s.now())
	if err != nil {
		return err
	}
	if err := s.declarations.SetServiceLife(ctx, serviceID, directory.LifeRunning); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{Action: audit.ServiceKeep, ObjectID: serviceID, Details: audit.Details{"number": strconv.Itoa(number)}})
	return nil
}

// MissingVariablesError est le refus ErrVariableMissing avec les noms qui
// manquent : errors.Is le reconnaît, l'API les rend avec la clé.
type MissingVariablesError struct {
	Names []string
}

func (e *MissingVariablesError) Error() string {
	return fmt.Sprintf("%s: %s", ErrVariableMissing.Error(), strings.Join(e.Names, ", "))
}

func (e *MissingVariablesError) Unwrap() error { return ErrVariableMissing }

// Named rend les noms qui manquent (refusal.Named).
func (e *MissingVariablesError) Named() []string { return e.Names }

// MissingVariablesOf rend les noms des variables que la version attend et
// que l'.env de la machine n'a plus (D2 §5, D3 §5) : obligatoires, saisies,
// dont le nom n'est pas parmi ceux que l'agent a vus posés
// (directory.ServiceVariable.IsMissingRequired). set : les noms que le geste
// pose lui-même (R-D3-8), comptés comme présents. Les noms rendus sont triés.
func MissingVariablesOf(definition directory.ServiceDefinition, rows []directory.ServiceVariable, set []string) []string {
	known := map[string]bool{}
	for _, name := range set {
		known[name] = true
	}
	for _, row := range rows {
		if row.Present {
			known[row.Name] = true
		}
	}
	var missing []string
	for _, variable := range definition.Variables {
		row := directory.ServiceVariable{Variable: variable, Declared: true, Seen: true, Present: known[variable.Name]}
		if row.IsMissingRequired() {
			missing = append(missing, variable.Name)
		}
	}
	slices.Sort(missing)
	return missing
}

// RevertedService rend la déclaration que revenir à une version écrit
// (R-D2-3) : son instantané, entier, sauf ce qui range le service (machine,
// nom, environnement, projet Compose), qui n'est pas à la version. La remise
// se juge comme celle d'un retour de l'agent (directory.RestoredService).
// definition est l'instantané lu (DefinitionOf), ses fichiers déjà remplis de
// leur texte. Le composant l'appelle pour rendre ce qui part ; le magasin,
// pour l'écrire dans la transaction du run.
func RevertedService(current directory.Service, definition directory.ServiceDefinition, at time.Time) (directory.Service, error) {
	definition.MachineID, definition.Name = current.MachineID, current.Name
	definition.EnvironmentID, definition.ComposeProject = current.EnvironmentID, current.ComposeProject
	return directory.RestoredService(current, definition, at)
}

// pinnedTo rend le service dont chaque unité porte l'empreinte tirée par la
// version (R-D2-3) : un tag déplacé depuis ne rend pas une autre image. Seul
// le rendu la porte, jamais la déclaration. Une unité sans empreinte (version
// d'avant T06-17) est refusée. L'original n'est pas touché.
func pinnedTo(service directory.Service, digests agentwire.ImageDigests) (directory.Service, error) {
	service.Units = slices.Clone(service.Units)
	for index, unit := range service.Units {
		digest, found := digests[unit.Name]
		if !found {
			return directory.Service{}, ErrReleaseUnpinned
		}
		service.Units[index].Digest = digest
	}
	return service, nil
}

// PendingChanges rend les champs de la déclaration d'aujourd'hui qui
// diffèrent de l'instantané d'une version : ce qu'attend le prochain
// déploiement. La différence est celle de service.declare
// (directory.Classify), champ par champ.
func PendingChanges(snapshot json.RawMessage, service directory.Service) ([]directory.Field, error) {
	deployed, err := DefinitionOf(snapshot)
	if err != nil {
		return nil, err
	}
	safe, redefines := directory.Classify(deployed, service.Definition())
	return append(safe, redefines...), nil
}

// VersionChange est une montée de version : l'unité dont l'image change de
// version, de quelle version à quelle autre.
type VersionChange struct {
	UnitID      string
	UnitName    string
	FromVersion string
	// L'empreinte d'avant, vide pour une unité qui n'était pas épinglée :
	// remettre la version d'avant remet aussi son empreinte.
	FromDigest string
	ToVersion  string
}

// VersionChangeOf rend la montée qu'une version porte par rapport à celle
// qui tournait avant elle : la seule unité, présente dans les deux
// instantanés, dont la version diffère. Faux si aucune ne diffère, ou
// plusieurs : un redéploiement, pas une montée (R-D2-8, aucun autre
// historique ne le dit).
func VersionChangeOf(tried, before Release) (VersionChange, bool, error) {
	triedDefinition, err := DefinitionOf(tried.Snapshot)
	if err != nil {
		return VersionChange{}, false, err
	}
	beforeDefinition, err := DefinitionOf(before.Snapshot)
	if err != nil {
		return VersionChange{}, false, err
	}
	var changes []VersionChange
	for _, unit := range triedDefinition.Units {
		index := slices.IndexFunc(beforeDefinition.Units, func(old directory.UnitDefinition) bool { return old.Name == unit.Name })
		if index >= 0 && beforeDefinition.Units[index].Version != unit.Version {
			changes = append(changes, VersionChange{
				UnitID: unit.ID, UnitName: unit.Name, FromVersion: beforeDefinition.Units[index].Version,
				FromDigest: beforeDefinition.Units[index].Digest, ToVersion: unit.Version,
			})
		}
	}
	if len(changes) != 1 {
		return VersionChange{}, false, nil
	}
	return changes[0], true, nil
}

// NeverArrived dit qu'un ordre n'est jamais arrivé à l'agent : expiré avant
// qu'il le prenne, ou parti sans être livré (D8 §5). Ses images écrites avec
// le run n'ont tourné nulle part.
func NeverArrived(run action.Run) bool {
	return run.State == action.StateExpired || (run.State == action.StateFailed && run.Reason == action.ReasonUndelivered)
}

// ImagesBefore rend les images que la version tentée a changées, telles
// qu'elles étaient dans la version qui tournait avant elle : chaque unité des
// deux instantanés dont la version ou l'empreinte diffère, toutes (D8 §5).
// Rien sans version d'avant (le premier déploiement a raté). C'est la seule
// remise des images d'un ordre qui n'a pas pris.
func ImagesBefore(releases []Release, tried Release) ([]container.UnitImage, error) {
	before, found := ranBefore(releases, tried)
	if !found {
		return nil, nil
	}
	triedDefinition, err := DefinitionOf(tried.Snapshot)
	if err != nil {
		return nil, err
	}
	beforeDefinition, err := DefinitionOf(before.Snapshot)
	if err != nil {
		return nil, err
	}
	var images []container.UnitImage
	for _, unit := range triedDefinition.Units {
		index := slices.IndexFunc(beforeDefinition.Units, func(old directory.UnitDefinition) bool { return old.Name == unit.Name })
		if index < 0 {
			continue
		}
		old := beforeDefinition.Units[index]
		if old.Version != unit.Version || old.Digest != unit.Digest {
			images = append(images, container.UnitImage{UnitID: unit.ID, Version: old.Version, Digest: old.Digest})
		}
	}
	return images, nil
}

// ranBefore rend la version qui tournait quand celle-ci est partie : la plus
// haute active ou superseded en dessous d'elle. Sans aucune (le premier
// déploiement a raté), la plus haute en dessous d'elle : la déclaration
// d'où la montée est partie. Faux s'il n'y a rien en dessous.
func ranBefore(releases []Release, tried Release) (Release, bool) {
	var before, below Release
	for _, release := range releases {
		if release.Number >= tried.Number {
			continue
		}
		if release.Number > below.Number {
			below = release
		}
		if (release.State == ReleaseActive || release.State == ReleaseSuperseded) && release.Number > before.Number {
			before = release
		}
	}
	if before.Number > 0 {
		return before, true
	}
	return below, below.Number > 0
}

// changeOfRelease rend la montée que porte cette version du service
// (VersionChangeOf contre ranBefore) ; faux si elle n'en est pas une.
func changeOfRelease(releases []Release, tried Release) (VersionChange, bool, error) {
	before, found := ranBefore(releases, tried)
	if !found {
		return VersionChange{}, false, nil
	}
	return VersionChangeOf(tried, before)
}

// RevertDefinitions rend les deux déclarations qu'un retour à la version de
// ce rang compare (R-D2-13) : l'instantané de la version active, ce qui
// tourne, et celui de la visée. Jamais la dernière version : après un retour
// automatique, elle est en échec et l'active tourne. Sans version active,
// rien ne tourne : la visée se compare à une déclaration vide, comme une
// création. Un instantané ne garde que l'empreinte de ses fichiers : la
// comparaison exige leur texte (Service.revertDefinitionsOf).
// ErrReleaseNotFound pour un rang inconnu ; un instantané illisible est une
// erreur.
func RevertDefinitions(releases []Release, number int) (running, target directory.ServiceDefinition, err error) {
	visited, err := ReleaseNumbered(releases, number)
	if err != nil {
		return running, target, err
	}
	if target, err = DefinitionOf(visited.Snapshot); err != nil {
		return running, target, err
	}
	if active, found := activeOf(releases); found {
		if running, err = DefinitionOf(active.Snapshot); err != nil {
			return running, target, err
		}
	}
	return running, target, nil
}

// RevertChangesOf classe ce que revenir à la version de ce rang du service
// changerait à ce qui tourne, par la différence de service.declare
// (directory.Classify), une fois la version visée jugée comme le retour la
// jugera (CheckRevertible) : un retour refusé n'a pas de différence.
// directory.ErrNotFound pour un service inconnu.
func (s *Service) RevertChangesOf(ctx context.Context, serviceID string, number int) (safe, redefines []directory.Field, err error) {
	running, target, err := s.revertDefinitionsOf(ctx, serviceID, number)
	if err != nil {
		return nil, nil, err
	}
	safe, redefines = directory.Classify(running, target)
	return safe, redefines, nil
}

// RevertFileChangesOf rend les fichiers que revenir à la version de ce rang
// ajouterait, changerait ou retirerait à ce qui tourne (R-D4-8), avec leurs
// deux contenus : la différence de service.declare (directory.FileChanges)
// entre les mêmes déclarations que RevertChangesOf, mêmes refus.
func (s *Service) RevertFileChangesOf(ctx context.Context, serviceID string, number int) ([]directory.FileChange, error) {
	running, target, err := s.revertDefinitionsOf(ctx, serviceID, number)
	if err != nil {
		return nil, err
	}
	return directory.FileChanges(running, target), nil
}

// RevertAsksPerson dit si un retour demandé par un jeton se confirme (R-D2-13,
// R-A4-12) : une décision attend, quel que soit le diff, ou le retour
// redéfinit ce qui tourne (RevertChangesOf). La visée se juge d'abord comme le
// retour la jugera : un retour refusé n'a pas de réponse, il a son refus.
func (s *Service) RevertAsksPerson(ctx context.Context, serviceID string, number int) (bool, error) {
	releases, _, err := s.revertableRelease(ctx, serviceID, number)
	if err != nil {
		return false, err
	}
	if DecisionAwaits(releases) {
		return true, nil
	}
	_, redefines, err := s.RevertChangesOf(ctx, serviceID, number)
	return len(redefines) > 0, err
}

// revertableRelease rend les versions du service et celle de ce rang, jugée
// comme le retour la jugera (CheckRevertible).
func (s *Service) revertableRelease(ctx context.Context, serviceID string, number int) ([]Release, Release, error) {
	releases, err := s.Releases(ctx, serviceID)
	if err != nil {
		return nil, Release{}, err
	}
	visited, err := ReleaseNumbered(releases, number)
	if err != nil {
		return nil, Release{}, err
	}
	if err := CheckRevertible(visited, DecisionAwaits(releases)); err != nil {
		return nil, Release{}, err
	}
	return releases, visited, nil
}

// revertDefinitionsOf rend les deux déclarations d'un retour
// (RevertDefinitions), la visée jugée d'abord (revertableRelease), leurs
// fichiers relus par empreinte : sans leur texte, Complete recalculerait
// l'empreinte d'un fichier vide, et deux contenus différents se
// classeraient pareils.
func (s *Service) revertDefinitionsOf(ctx context.Context, serviceID string, number int) (running, target directory.ServiceDefinition, err error) {
	releases, _, err := s.revertableRelease(ctx, serviceID, number)
	if err != nil {
		return running, target, err
	}
	if running, target, err = RevertDefinitions(releases, number); err != nil {
		return running, target, err
	}
	for _, definition := range []directory.ServiceDefinition{running, target} {
		if err := s.releases.FillReleaseFiles(ctx, definition); err != nil {
			return running, target, err
		}
	}
	return running, target, nil
}

// ReleaseNumbered rend la version de ce rang d'une liste ;
// ErrReleaseNotFound si aucune ne le porte.
func ReleaseNumbered(releases []Release, number int) (Release, error) {
	index := slices.IndexFunc(releases, func(release Release) bool { return release.Number == number })
	if index < 0 {
		return Release{}, ErrReleaseNotFound
	}
	return releases[index], nil
}

// Releases rend les versions d'un service, la plus récente d'abord ;
// directory.ErrNotFound pour un service inconnu.
func (s *Service) Releases(ctx context.Context, serviceID string) ([]Release, error) {
	if _, err := s.services.GetDeclaredService(ctx, serviceID); err != nil {
		return nil, err
	}
	return s.releases.ListServiceReleases(ctx, serviceID)
}

// ReleasePendingChanges rend ce qui attend le prochain déploiement : la
// déclaration comparée à l'instantané de la version active. Sans version
// active, rien n'attend : rien n'a encore tourné.
func (s *Service) ReleasePendingChanges(ctx context.Context, serviceID string, releases []Release) ([]directory.Field, error) {
	active, found := activeOf(releases)
	if !found {
		return nil, nil
	}
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	return PendingChanges(active.Snapshot, service)
}

// ReleasePendingFiles rend les fichiers déclarés que le prochain déploiement
// ajoutera ou changera : la déclaration comparée à l'instantané de la version
// active (directory.FileChanges). Sans version active, tout fichier attend :
// rien n'a encore été posé sur la machine.
func (s *Service) ReleasePendingFiles(ctx context.Context, serviceID string, releases []Release) ([]directory.FileChange, error) {
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	var deployed directory.ServiceDefinition
	if active, found := activeOf(releases); found {
		if deployed, err = DefinitionOf(active.Snapshot); err != nil {
			return nil, err
		}
		// Sans leur texte, Complete recalculerait l'empreinte d'un fichier vide.
		if err := s.releases.FillReleaseFiles(ctx, deployed); err != nil {
			return nil, err
		}
	}
	return directory.FileChanges(deployed, service.Definition()), nil
}

// FailureBand est la bande d'un déploiement raté sur la fiche du service
// (R-D2-11) ; vide : pas de bande. Elle parle toujours de la dernière
// version.
type FailureBand string

const (
	FailureBandNone FailureBand = ""
	// Revenu à la version d'avant : la machine porte l'active.
	FailureBandRolledBack FailureBand = "rolled_back"
	// En échec sans version active : la première n'a pas tenu.
	FailureBandFirstFailed FailureBand = "first_failed"
	// En échec avec une active : la raison du run dit pourquoi.
	FailureBandFailed FailureBand = "failed"
)

// FailureBandOf dit la bande de la fiche, de la vie du service et de ses
// versions, la plus récente d'abord : seulement quand la dernière a raté.
func FailureBandOf(life directory.Life, releases []Release) FailureBand {
	if len(releases) == 0 || releases[0].State != ReleaseFailed {
		return FailureBandNone
	}
	switch life {
	case directory.LifeRolledBack:
		return FailureBandRolledBack
	case directory.LifeFailed:
		if _, hasActive := activeOf(releases); hasActive {
			return FailureBandFailed
		}
		return FailureBandFirstFailed
	}
	return FailureBandNone
}

// ReleaseFailureBand rend la bande de la fiche (FailureBandOf) pour ces
// versions du service.
func (s *Service) ReleaseFailureBand(ctx context.Context, serviceID string, releases []Release) (FailureBand, error) {
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return FailureBandNone, err
	}
	return FailureBandOf(service.Life, releases), nil
}

// activeOf rend la version active d'une liste : une au plus par service.
func activeOf(releases []Release) (Release, bool) {
	index := slices.IndexFunc(releases, func(release Release) bool { return release.State == ReleaseActive })
	if index < 0 {
		return Release{}, false
	}
	return releases[index], true
}

// activeRelease lit la version active d'un service ; faux s'il n'en a pas
// (jamais déployé avec succès), ou sans lecteur de versions.
func (s *Service) activeRelease(ctx context.Context, serviceID string) (Release, bool, error) {
	if s.releases == nil {
		return Release{}, false, nil
	}
	releases, err := s.releases.ListServiceReleases(ctx, serviceID)
	if err != nil {
		return Release{}, false, fmt.Errorf("read releases: %w", err)
	}
	active, found := activeOf(releases)
	return active, found, nil
}

// planReleases pose dans le plan la version active, la dernière et la montée
// qu'elle porte : un service sans run depuis 100 jours garde sa version
// active (D2 §8). Sans lecteur de versions, rien.
func (s *Service) planReleases(ctx context.Context, plan *Plan) error {
	if s.releases == nil {
		return nil
	}
	releases, err := s.releases.ListServiceReleases(ctx, plan.Service.ID)
	if err != nil {
		return fmt.Errorf("read releases: %w", err)
	}
	if active, found := activeOf(releases); found {
		plan.ActiveRelease = &active
	}
	if len(releases) == 0 {
		return nil
	}
	latest := releases[0]
	plan.LatestRelease = &latest
	plan.DecisionAwaits = DecisionAwaits(releases)
	change, isUpgrade, err := changeOfRelease(releases, latest)
	if err != nil {
		return err
	}
	if isUpgrade {
		plan.LatestChange = &change
	}
	return nil
}

// announceRestoredDeclaration dit la déclaration que la transaction du run
// a remise à l'instantané de la version active (le magasin, par
// directory.RestoredService) : l'audit service.update sous l'acteur
// « deploy », la déclaration remplacée étant l'instantané de la version
// ratée. Si l'annuaire a refusé la remise (run.RestoreRefused), le refus se
// dit à la place. Faux sans version active : rien n'a été remis.
func (s *Service) announceRestoredDeclaration(ctx context.Context, run action.Run) (bool, error) {
	if s.releases == nil {
		return false, nil
	}
	if run.RestoreRefused != "" {
		// Rien n'a été remis : le refus se dit, la déclaration reste.
		err := s.declarations.AnnounceRestoreRefused(audit.WithActor(ctx, audit.Rule("deploy")), run.ServiceID, run.RestoreRefused, run.ID)
		return true, err
	}
	releases, err := s.releases.ListServiceReleases(ctx, run.ServiceID)
	if err != nil {
		return false, fmt.Errorf("read releases: %w", err)
	}
	if _, found := activeOf(releases); !found {
		return false, nil
	}
	tried := slices.IndexFunc(releases, func(release Release) bool { return release.RunID == run.ID })
	if tried < 0 {
		return true, nil
	}
	before, err := DefinitionOf(releases[tried].Snapshot)
	if err != nil {
		return true, err
	}
	return true, s.declarations.AnnounceRestored(audit.WithActor(ctx, audit.Rule("deploy")), run.ServiceID, before)
}

// RenameRelease change le nom de la version de ce rang de ce service
// (service.release.label) : jamais son rang, son état ni son instantané. Un
// nom refusé au déploiement l'est ici ; un nom vide aussi, rien ne le
// remplace. ErrReleaseNotFound si ce service n'a pas ce rang.
func (s *Service) RenameRelease(ctx context.Context, serviceID string, number int, label string) error {
	named := strings.TrimSpace(label)
	if shape.Label(named, MaxReleaseLabel) != nil {
		return ErrReleaseLabelInvalid
	}
	before, err := s.releases.GetServiceRelease(ctx, serviceID, number)
	if err != nil {
		return err
	}
	if err := s.releases.RenameServiceRelease(ctx, serviceID, number, named); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{
		Action: audit.ServiceReleaseLabel, ObjectID: serviceID,
		Details: audit.Details{"number": strconv.Itoa(number), "label": named, "previous_label": before.Label},
	})
	return nil
}

// releaseDraft prépare la version que l'ordre écrit avec son run :
// l'instantané de ce qui part, adresses comprises, l'empreinte du compose.yml
// envoyé, son nom, l'auteur. Un retour (revertsNumber) laisse l'instantané au
// magasin : c'est la déclaration qu'il réécrit dans la transaction du run,
// avec les adresses envoyées.
func releaseDraft(service directory.Service, compose, label string, revertsNumber int, addresses []agentwire.RouteAddress) (*action.ReleaseDraft, error) {
	draft := &action.ReleaseDraft{ComposeSHA256: agentpolicy.Digest([]byte(compose)), Label: label, RevertsNumber: revertsNumber, Addresses: addresses}
	if revertsNumber > 0 {
		return draft, nil
	}
	snapshot, err := SnapshotOf(service.Definition(), addresses)
	if err != nil {
		return nil, err
	}
	draft.Snapshot = snapshot
	return draft, nil
}

// MainUnitTag rend l'étiquette de l'unité principale d'une déclaration :
// celle que vise la première adresse (addressUnit), sinon la première unité
// (D2 §5). C'est la version déclarée, déjà jugée (directory.CheckVersion),
// jamais l'image relue ; vide pour une unité épinglée par empreinte seule.
// Une étiquette plus longue que le nom admis est coupée : elle n'a que des
// caractères ASCII.
func MainUnitTag(definition directory.ServiceDefinition, addressUnit string) string {
	if len(definition.Units) == 0 {
		return ""
	}
	tag := definition.Units[0].Version
	for _, unit := range definition.Units {
		if addressUnit != "" && unit.Name == addressUnit {
			tag = unit.Version
		}
	}
	if runes := []rune(tag); len(runes) > MaxReleaseLabel {
		tag = string(runes[:MaxReleaseLabel])
	}
	return tag
}

// ReleaseLabelOf rend le nom que la version gardera : le nom donné, coupé
// de ses espaces et jugé (R-D2-12), ou, s'il est blanc, l'étiquette de
// l'unité principale. Un nom refusé l'est avant toute écriture.
func ReleaseLabelOf(given string, definition directory.ServiceDefinition, addressUnit string) (string, error) {
	named := strings.TrimSpace(given)
	if named == "" {
		return MainUnitTag(definition, addressUnit), nil
	}
	if shape.Label(named, MaxReleaseLabel) != nil {
		return "", ErrReleaseLabelInvalid
	}
	return named, nil
}

// ReleaseWording : de quoi écrire « réglages du 12 nov. » — la langue de
// l'interface et le fuseau de la machine Kagu.
type ReleaseWording struct {
	Catalog  lang.Catalog
	Location *time.Location
}

// ShownLabels rend, par rang, le nom que l'écran montre (R-D2-12, R-VIE-9) :
// le nom seul, ou « 5.96 · réglages du 12 nov. » quand une version plus
// ancienne porte le même nom et d'autres réglages. Les versions d'un même nom
// et des mêmes réglages forment un groupe, daté par sa première version : un
// « Réessayer » sans changement garde le nom de celle qu'il rejoue, et le
// groupe le plus ancien garde le nom seul. Deux groupes datés du même jour
// prennent l'heure en plus. Le rang ne départage jamais.
func ShownLabels(releases []Release, wording ReleaseWording) map[int]string {
	oldestFirst := slices.SortedFunc(slices.Values(releases), func(a, b Release) int { return a.Number - b.Number })
	firstOf := firstOfGroups(oldestFirst)
	var dated []Release
	for _, release := range oldestFirst {
		if firstOf[release.Number].Number == release.Number && hasOlderOfSameLabel(oldestFirst, release) {
			dated = append(dated, release)
		}
	}
	shown := make(map[int]string, len(releases))
	for _, release := range oldestFirst {
		first := firstOf[release.Number]
		if slices.ContainsFunc(dated, func(group Release) bool { return group.Number == first.Number }) {
			shown[release.Number] = wording.settingsOf(first, sharesItsDay(dated, first, wording.Location))
		} else {
			shown[release.Number] = release.Label
		}
	}
	return shown
}

// firstOfGroups rend, par rang, la première version du groupe de chacune :
// la plus ancienne du même nom et des mêmes réglages, au sens de
// service.declare (directory.Classify). Un instantané illisible fait groupe
// seul : la date se montre plutôt qu'un nom qui confondrait deux versions.
func firstOfGroups(oldestFirst []Release) map[int]Release {
	definitions := make(map[int]directory.ServiceDefinition, len(oldestFirst))
	for _, release := range oldestFirst {
		var definition directory.ServiceDefinition
		if json.Unmarshal(release.Snapshot, &definition) == nil {
			definitions[release.Number] = definition
		}
	}
	sameSettings := func(a, b Release) bool {
		before, readable := definitions[a.Number]
		after, alsoReadable := definitions[b.Number]
		if !readable || !alsoReadable {
			return false
		}
		safe, redefines := directory.Classify(before, after)
		return len(safe) == 0 && len(redefines) == 0
	}
	firstOf := make(map[int]Release, len(oldestFirst))
	for _, release := range oldestFirst {
		index := slices.IndexFunc(oldestFirst, func(older Release) bool {
			return older.Label == release.Label && (older.Number == release.Number || sameSettings(older, release))
		})
		firstOf[release.Number] = oldestFirst[index]
	}
	return firstOf
}

// hasOlderOfSameLabel : une version plus ancienne porte le même nom.
func hasOlderOfSameLabel(oldestFirst []Release, release Release) bool {
	return slices.ContainsFunc(oldestFirst, func(older Release) bool {
		return older.Number < release.Number && older.Label == release.Label
	})
}

// sharesItsDay : un autre groupe daté du même nom tombe le même jour.
func sharesItsDay(dated []Release, group Release, location *time.Location) bool {
	day := group.RequestedAt.In(location).Format(time.DateOnly)
	return slices.ContainsFunc(dated, func(other Release) bool {
		return other.Number != group.Number && other.Label == group.Label && other.RequestedAt.In(location).Format(time.DateOnly) == day
	})
}

// settingsOf écrit « 5.96 · réglages du 12 nov. », l'heure en plus quand la
// date ne départage pas.
func (w ReleaseWording) settingsOf(group Release, withHour bool) string {
	at := group.RequestedAt.In(w.Location)
	date := w.Catalog.Format("time.day_of_month_"+strconv.Itoa(int(at.Month())), at.Day())
	if withHour {
		date = w.Catalog.Format("time.day_at", date, at.Format("15:04"))
	}
	return w.Catalog.Format("release.same_tool_version", group.Label, date)
}
