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
	ToVersion   string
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
				UnitID: unit.ID, UnitName: unit.Name, FromVersion: beforeDefinition.Units[index].Version, ToVersion: unit.Version,
			})
		}
	}
	if len(changes) != 1 {
		return VersionChange{}, false, nil
	}
	return changes[0], true, nil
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

// releaseDraft prépare la version que l'ordre écrit avec son run :
// l'instantané de ce qui part, l'empreinte du compose.yml envoyé, l'auteur.
func releaseDraft(service directory.Service, compose string) (*action.ReleaseDraft, error) {
	snapshot, err := SnapshotOf(service.Definition())
	if err != nil {
		return nil, err
	}
	return &action.ReleaseDraft{Snapshot: snapshot, ComposeSHA256: agentpolicy.Digest([]byte(compose))}, nil
}
