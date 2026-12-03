package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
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

// Release est une version d'un service : une tentative envoyée (R-VIE-1).
// Number est le rang, la seule façon de la viser ; il ne s'affiche pas
// (R-D2-12). Snapshot fige la déclaration à l'envoi (R-D2-1) ; RunID est vide
// une fois le run purgé.
type Release struct {
	ServiceID     string
	Number        int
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
	RequestedAt   time.Time
	SettledAt     time.Time
}

// Releases est ce que le composant lit des versions.
type Releases interface {
	// ListServiceReleases rend les versions du service, du rang le plus haut
	// au plus bas.
	ListServiceReleases(ctx context.Context, serviceID string) ([]Release, error)
	// GetServiceRelease rend une version ; ErrReleaseNotFound si ce service
	// n'a pas ce rang.
	GetServiceRelease(ctx context.Context, serviceID string, number int) (Release, error)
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
	case action.StateRefused:
		return ReleaseRefused, true
	case action.StateFailed, action.StateExpired:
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
// entière, telle que l'édition la remplace. Aucune valeur de secret n'y est :
// la déclaration n'en porte pas.
func SnapshotOf(definition directory.ServiceDefinition) (json.RawMessage, error) {
	snapshot, err := json.Marshal(definition)
	if err != nil {
		return nil, fmt.Errorf("encode release snapshot: %w", err)
	}
	return snapshot, nil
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
// ancienne (superseded) seulement. Une version en échec ou refusée n'a jamais
// tenu ; l'active tourne déjà ; une version en cours n'est pas jugée.
func CheckRevertTarget(release Release) error {
	switch release.State {
	case ReleaseSuperseded:
		return nil
	case ReleaseFailed, ReleaseRefused:
		return ErrReleaseFailed
	}
	return ErrReleaseNotSuperseded
}

// CheckRevertible dit si on peut revenir à cette version : son état
// (CheckRevertTarget) puis l'empreinte de chaque unité de son instantané
// (R-D2-3). Revert et l'API la jugent d'ici : l'écran sait d'avance ce que
// le retour refusera.
func CheckRevertible(release Release) error {
	if err := CheckRevertTarget(release); err != nil {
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

// RevertedService rend la déclaration que revenir à une version écrit
// (R-D2-3) : son instantané, entier, sauf ce qui range le service (machine,
// nom, environnement, projet Compose), qui n'est pas à la version. La remise
// se juge comme celle d'un retour de l'agent (directory.RestoredService). Le
// composant l'appelle pour rendre ce qui part ; le magasin, pour l'écrire
// dans la transaction du run.
func RevertedService(current directory.Service, release Release, at time.Time) (directory.Service, error) {
	definition, err := DefinitionOf(release.Snapshot)
	if err != nil {
		return directory.Service{}, err
	}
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

// Releases rend les versions d'un service, la plus récente d'abord ;
// directory.ErrNotFound pour un service inconnu.
func (s *Service) Releases(ctx context.Context, serviceID string) ([]Release, error) {
	if _, err := s.services.GetDeclaredService(ctx, serviceID); err != nil {
		return nil, err
	}
	return s.releases.ListServiceReleases(ctx, serviceID)
}

// Release rend la version de ce rang d'un service.
func (s *Service) Release(ctx context.Context, serviceID string, number int) (Release, error) {
	return s.releases.GetServiceRelease(ctx, serviceID, number)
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

// releaseDraft prépare la version que l'ordre écrit avec son run :
// l'instantané de ce qui part, l'empreinte du compose.yml envoyé, l'auteur.
// Un retour (revertsNumber) laisse l'instantané au magasin : c'est la
// déclaration qu'il réécrit dans la transaction du run.
func releaseDraft(service directory.Service, compose string, revertsNumber int) (*action.ReleaseDraft, error) {
	draft := &action.ReleaseDraft{ComposeSHA256: agentpolicy.Digest([]byte(compose)), RevertsNumber: revertsNumber}
	if revertsNumber > 0 {
		return draft, nil
	}
	snapshot, err := SnapshotOf(service.Definition())
	if err != nil {
		return nil, err
	}
	draft.Snapshot = snapshot
	return draft, nil
}
