package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Services est ce que le composant lit de l'annuaire ; directory.ErrNotFound
// pour un service qui n'existe pas.
type Services interface {
	GetDeclaredService(ctx context.Context, id string) (directory.Service, error)
	// ListDeclaredServices : les services d'une machine, pour savoir si un
	// autre partage le projet Compose du dossier.
	ListDeclaredServices(ctx context.Context, filter directory.Filter) ([]directory.Service, error)
	// GetUnit rend une unité, directory.ErrUnitNotFound si elle n'existe plus.
	GetUnit(ctx context.Context, id string) (directory.Unit, error)
	// ListAddresses : les adresses d'un service, la première par hôte et chemin.
	ListAddresses(ctx context.Context, serviceID string) ([]directory.Address, error)
	// LatestSample : le dernier relevé de la machine, dont sa mémoire ;
	// resource.ErrNoSample si elle n'a encore rien relevé.
	LatestSample(ctx context.Context, machineID string) (resource.Sample, error)
	// ListContainers : les fiches des conteneurs d'une machine, archivées
	// comprises, chacune avec le service déclaré qui la porte.
	ListContainers(ctx context.Context, machineID string) ([]container.Container, error)
	// MachineProxySubnets : la plage réservée de la machine et les /28 que
	// ses services y tiennent (R-D5-15).
	MachineProxySubnets(ctx context.Context, machineID string) (servicesRange string, taken []string, err error)
}

// Declarations est ce que le composant demande à l'annuaire, et qui passe par
// son composant (rapprochement, audit, direct) : changer la version d'une
// unité (la version que l'agent propose, puis l'écriture de son image), et prendre un
// service en main avant son premier déploiement (son dossier se fige).
type Declarations interface {
	OfferedVersion(ctx context.Context, unitID string) (version, digest string, offered bool, err error)
	SetUnitImage(ctx context.Context, unitID, version, digest string) error
	// AnnounceImages dit les images qu'un ordre a écrites avec son run : la
	// déclaration d'avant est before, via le geste qui l'a demandé.
	AnnounceImages(ctx context.Context, serviceID string, before directory.Service, via directory.ImageVia) error
	ManageService(ctx context.Context, serviceID string, trigger directory.ManageTrigger) (directory.Service, error)
	// Adoption lit la proposition de prise en main d'un service, AdoptService
	// la confirme : rangé et pris en main d'un geste (T06-14).
	Adoption(ctx context.Context, serviceID, root string) (directory.Adoption, error)
	AdoptService(ctx context.Context, serviceID string, to directory.Destination, root string) (directory.Service, error)
	// SetServiceLife pose la vie d'un service géré ou libre (R-D1-1).
	SetServiceLife(ctx context.Context, serviceID string, life directory.Life) error
	// PurgeService efface la déclaration d'un service retiré, son dossier
	// effacé (R-D1-8).
	PurgeService(ctx context.Context, serviceID string) error
	// AnnounceRestored dit la déclaration remise à l'instantané d'une
	// version (R-D2-4) par la transaction qui clôt la version ratée ; before
	// est la déclaration remplacée.
	AnnounceRestored(ctx context.Context, serviceID string, before directory.ServiceDefinition) error
	// AnnounceRestoreRefused dit la remise que l'annuaire a refusée (key) : la
	// version et le run sont clos, la déclaration est restée telle quelle.
	AnnounceRestoreRefused(ctx context.Context, serviceID, key, runID string) error
	// JudgeAddressProtection juge sans écrire ce que ProtectAddress écrirait,
	// et rend l'adresse d'avant.
	JudgeAddressProtection(ctx context.Context, serviceID, addressID string, protection directory.AddressProtection, password string) (directory.Service, directory.Address, error)
	// ProtectAddress juge et écrit le SSO ou l'utilisateur d'une adresse ;
	// le mot de passe n'y est que jugé.
	ProtectAddress(ctx context.Context, serviceID, addressID string, protection directory.AddressProtection, password string) (directory.Address, error)
	// HoldProxySubnet garde la /28 tirée pour le réseau du service avec le
	// proxy (R-D5-15), avant que l'ordre parte.
	HoldProxySubnet(ctx context.Context, serviceID, subnet string) error
}

// Machines est ce que le composant lit des machines : leur agent, ses droits
// et sa racine.
type Machines interface {
	Get(ctx context.Context, id string) (machine.Status, error)
}

// Runs est ce que le composant lit des ordres déjà envoyés pour un service.
type Runs interface {
	// LastServiceRun rend le dernier ordre de ces genres, quel que soit son
	// état.
	LastServiceRun(ctx context.Context, serviceID string, kinds []agentwire.Kind) (action.Run, bool, error)
	// FindActionRun rend un ordre ; faux s'il n'existe plus (la purge des
	// ordres l'a emporté).
	FindActionRun(ctx context.Context, runID string) (action.Run, bool, error)
	// ChainStepsOfRun rend les étapes de l'enchaînement d'ordres
	// (action.Chain) dont ce run est un maillon ; vide s'il n'est d'aucun.
	ChainStepsOfRun(ctx context.Context, runID string) ([]action.LinkStep, error)
}

// Sender envoie un ordre signé à l'agent d'une machine : le composant action.
type Sender interface {
	SendForService(ctx context.Context, order action.ServiceOrder) (action.Run, error)
	// SendAndAwait envoie un ordre de lecture et attend son résultat, que rien
	// ne garde (docker.env_names).
	SendAndAwait(ctx context.Context, order action.ServiceOrder, wait time.Duration) (action.Result, error)
}

// Backups est ce que le composant demande à la sauvegarde : ce qui précède le
// déploiement d'un service, et lancer sa sauvegarde d'avant (R-SAUV-7). Le
// composant restic.
type Backups interface {
	BeforeDeploy(ctx context.Context, serviceID string) (restic.BeforeDeploy, error)
	RunBeforeDeploy(ctx context.Context, backupID string) (action.Run, error)
	// RestorePointBefore rend la sauvegarde du service d'avant un déploiement
	// (son run de sauvegarde d'avant, sinon finie avant cet instant),
	// PrepareRestoreInPlace juge qu'elle se restaure en place et rend les
	// maillons qui la remettent (R-VIE-10).
	RestorePointBefore(ctx context.Context, serviceID string, before time.Time, backupRunID string) (restic.RestorePoint, error)
	// RestorePointsBefore : plusieurs demandes d'un service, l'historique lu une fois.
	RestorePointsBefore(ctx context.Context, serviceID string, queries []restic.RestoreQuery) ([]restic.RestoreOutcome, error)
	PrepareRestoreInPlace(ctx context.Context, point restic.RestorePoint) (restic.InPlaceRestore, error)
}

// Chainer mène des ordres l'un après l'autre, chacun attendu et jugé (B-2) :
// le composant action.
type Chainer interface {
	Chain(ctx context.Context, subject string, links []action.Link) error
}

// Service déploie. L'audit d'un déploiement est celui de l'ordre
// (action.order) : il porte le service, le genre, et les noms posés dans l'.env
// (env_set) quand un .env change. Le renommage d'une version écrit le sien.
type Service struct {
	services     Services
	declarations Declarations
	machines     Machines
	runs         Runs
	releases     Releases
	sender       Sender
	probes       ProbePauser
	backups      Backups
	chain        Chainer
	lifetime     context.Context
	background   sync.WaitGroup
	auditor      *audit.Recorder
	logger       *slog.Logger
	now          func() time.Time
	// vetoing tient lire-puis-envoyer le veto d'un seul tenant (ProbeFailed).
	vetoing sync.Mutex
	// chaining tient les chaînes de déploiement en vie (chainNote), par service.
	chaining sync.Mutex
	chains   map[string]chainNote
}

func New(services Services, declarations Declarations, machines Machines, runs Runs, releases Releases, sender Sender, logger *slog.Logger) *Service {
	return &Service{services: services, declarations: declarations, machines: machines, runs: runs, releases: releases, sender: sender, logger: logger, now: time.Now}
}

// ProbePauser met en pause la sonde qu'une version prive de sa cible : le
// composant sonde.
type ProbePauser interface {
	PauseForTargetChange(ctx context.Context, id string) error
}

// SetProbes branche la pause des sondes dont la version change la cible
// (ProbeFailed) ; nil est toléré, le veto part alors comme pour toute sonde.
func (s *Service) SetProbes(probes ProbePauser) {
	s.probes = probes
}

// SetBackupBefore branche la sauvegarde d'avant un déploiement (R-SAUV-7) et
// l'enchaînement qui la mène avant l'ordre, derrière la requête, pour la vie
// de serve (lifetime). Sans eux, aucun déploiement ne sauvegarde d'abord.
func (s *Service) SetBackupBefore(backups Backups, chain Chainer, lifetime context.Context) {
	s.backups, s.chain, s.lifetime = backups, chain, lifetime
}

// WaitBackground attend la fin des déploiements menés derrière leur requête.
func (s *Service) WaitBackground() {
	s.background.Wait()
}

// SetAuditor branche le journal d'audit du renommage d'une version ; nil est
// toléré.
func (s *Service) SetAuditor(auditor *audit.Recorder) {
	s.auditor = auditor
}

// DeploymentKinds : les ordres qui écrivent le dossier d'un service.
func DeploymentKinds() []agentwire.Kind {
	return []agentwire.Kind{agentwire.KindDockerDeploy, agentwire.KindDockerUpdate}
}

// ServiceKinds : les ordres qui visent le dossier d'un service, ceux qui
// l'écrivent puis les gestes.
func ServiceKinds() []agentwire.Kind {
	return slices.Concat(DeploymentKinds(), GestureKinds())
}

// Plan dit ce que déployer ce service ferait. Il refuse ce qui ne peut pas
// l'être (le service, sa machine), mais pas un droit qui manque : le plan le
// montre. Ordre des contrôles : le service, son origine et ses unités, sa
// machine et son agent.
func (s *Service) Plan(ctx context.Context, serviceID string) (Plan, error) {
	declared, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return Plan{}, err
	}
	// Le projet Compose est celui qui se déduit du dossier (R-D1-7) : le
	// fichier rendu et le projet partagé se jugent avec lui.
	folder, placed := declared.PlannedFolder()
	service := declared
	if placed {
		service.ComposeProject = agentwire.ComposeProjectOf(folder)
	}
	addresses, err := s.services.ListAddresses(ctx, serviceID)
	if err != nil {
		return Plan{}, fmt.Errorf("list addresses: %w", err)
	}
	address, addressUnit := "", ""
	if len(addresses) > 0 {
		address, addressUnit = addresses[0].Host, addresses[0].UnitName
	}
	// La /28 se tire avant le rendu, qui la cite : rien ne part sans elle
	// (address.proxy_range_full).
	if err := s.drawProxySubnet(ctx, &service); err != nil {
		return Plan{}, err
	}
	compose, dataDirs, err := Render(service, address)
	if err != nil {
		return Plan{}, err
	}
	if err := s.checkMachineMemory(ctx, service); err != nil {
		return Plan{}, err
	}
	sharedWith, err := s.servicesSharingProject(ctx, service)
	if err != nil {
		return Plan{}, err
	}
	target, err := s.machines.Get(ctx, service.MachineID)
	if err != nil {
		return Plan{}, fmt.Errorf("get machine: %w", err)
	}
	if !target.Agent.IsActive() {
		return Plan{}, machine.ErrNoAgent
	}
	deployed := isDeployed(service)
	last, hasLast, err := s.runs.LastServiceRun(ctx, serviceID, ServiceKinds())
	if err != nil {
		return Plan{}, fmt.Errorf("read last deployment: %w", err)
	}
	root := rootOf(target)
	needed := neededRight(deployed)
	right := target.Agent.Fit(needed, "", action.OrderEnd(s.now()))
	plan := Plan{
		Service: service, Address: address, AddressUnit: addressUnit, MachineName: target.Name, RootDir: root, Folder: folder,
		Deployed: deployed, MachineOnline: target.Online, NeededRight: needed, Right: right.State, RightReason: right.Reason, Compose: string(compose), DataDirs: dataDirs,
		SharedWith: sharedWith, CanRollBack: target.Agent.CanRollBackService(), KnowsDockerOrders: agentwire.AnnouncesCurrentDockerOrders(target.Agent.OrderKinds),
		Gestures: gesturesFrom(service), MissingVariables: MissingVariablesOf(service.Definition(), service.Variables, nil),
	}
	if placed {
		plan.Path = path.Join(root, folder)
	}
	if hasLast {
		plan.LastRun = &last
	}
	if err := s.planBackupBefore(ctx, &plan); err != nil {
		return Plan{}, err
	}
	if err := s.planReleases(ctx, &plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// planBackupBefore dit au plan ce que la sauvegarde d'avant fera
// (restic.BeforeDeploy), et la dernière sauvegarde d'avant ratée quand aucun
// ordre du dossier n'est parti depuis : le déploiement qu'elle précédait n'est
// pas parti, l'écran dit sa raison et offre de déployer sans elle. Seule une
// sauvegarde qui porte une base compte : celle d'avant n'existe que pour un
// service qui en a une (BeforeDeploy), alors que l'instantané de sûreté d'une
// restauration en place, aussi un restic.backup du service, n'en a pas (R-D2-10).
func (s *Service) planBackupBefore(ctx context.Context, plan *Plan) error {
	if s.backups == nil {
		return nil
	}
	before, err := s.backups.BeforeDeploy(ctx, plan.Service.ID)
	if err != nil {
		return fmt.Errorf("read backup before deploy: %w", err)
	}
	plan.BackupBefore = before
	backup, found, err := s.runs.LastServiceRun(ctx, plan.Service.ID, []agentwire.Kind{agentwire.KindResticBackup})
	if err != nil {
		return fmt.Errorf("read last backup before deploy: %w", err)
	}
	isLater := plan.LastRun == nil || backup.RequestedAt.After(plan.LastRun.RequestedAt)
	if found && isLater && carriesDatabase(backup) && backup.State.IsFinished() && backup.State != action.StateSucceeded {
		plan.BackupBeforeFailed = &backup
	}
	return nil
}

// carriesDatabase dit si l'ordre de sauvegarde envoyé porte une base ; un
// ordre illisible ne compte pas comme la sauvegarde d'avant.
func carriesDatabase(backup action.Run) bool {
	var params agentwire.ResticBackupParams
	if err := json.Unmarshal(backup.Params, &params); err != nil {
		return false
	}
	return len(params.Databases) > 0
}

// rootOf rend la racine des services de l'agent d'une machine ; celle par
// défaut tant qu'il ne l'a pas dite.
func rootOf(target machine.Status) string {
	if target.Agent.RootDir == "" {
		return brand.WorkspaceRoot
	}
	return target.Agent.RootDir
}

// checkMachineMemory juge la limite de mémoire de chaque unité contre la
// mémoire de la machine, au dernier relevé (directory.CheckMemoryLimit). Une
// machine qui n'a rien relevé ne garde que la borne d'1 Tio, que le rendu
// et l'agent jugent.
func (s *Service) checkMachineMemory(ctx context.Context, service directory.Service) error {
	var machineBytes int64
	sample, err := s.services.LatestSample(ctx, service.MachineID)
	switch {
	case err == nil:
		machineBytes = sample.MemTotal
	case !errors.Is(err, resource.ErrNoSample):
		return fmt.Errorf("read machine memory: %w", err)
	}
	for _, unit := range service.Units {
		if err := directory.CheckMemoryLimit(unit.MemoryLimitMB, machineBytes); err != nil {
			return err
		}
	}
	return nil
}

// servicesSharingProject lit les services de la machine et rend ceux qui
// partagent le projet Compose de service (directory.ServicesSharingProject).
// Le plan le dit ; c'est l'écriture (send, Upgrade) qui refuse.
func (s *Service) servicesSharingProject(ctx context.Context, service directory.Service) ([]string, error) {
	onMachine, err := s.services.ListDeclaredServices(ctx, directory.Filter{MachineID: service.MachineID})
	if err != nil {
		return nil, fmt.Errorf("list machine services: %w", err)
	}
	return directory.ServicesSharingProject(service, onMachine), nil
}

// Deploy est le premier geste : le dossier du service n'existe pas encore sur
// la machine. variables sont les valeurs saisies que l'ordre pose dans l'.env
// de la machine (secretOf) ; aucune, l'.env de la machine reste tel quel.
// label est le nom de la version ; vide, celui de l'outil (ReleaseLabelOf).
// withoutBackup : « Déployer sans sauvegarde », la sauvegarde d'avant ne part
// pas (R-SAUV-7).
func (s *Service) Deploy(ctx context.Context, serviceID string, variables map[string]string, label string, withoutBackup bool) (action.Run, error) {
	return s.send(ctx, serviceID, orderSecret{variables: variables}, label, false, withoutBackup, nil)
}

// DeployDeclared déploie la déclaration telle quelle (R-D8-1) : le premier
// geste pour un service jamais déployé, le redéploiement sinon. Le geste est
// rejugé par send ; l'.env de la machine reste. label est le nom de la version
// (R-D8-10) ; vide, celui de l'outil.
func (s *Service) DeployDeclared(ctx context.Context, serviceID, label string) (action.Run, error) {
	declared, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return action.Run{}, err
	}
	if isDeployed(declared) {
		return s.Redeploy(ctx, serviceID, nil, label, false)
	}
	return s.Deploy(ctx, serviceID, nil, label, false)
}

// Redeploy réécrit le compose.yml et relance Compose : les versions ont
// changé. Sans variables, l'.env de la machine reste où il est.
func (s *Service) Redeploy(ctx context.Context, serviceID string, variables map[string]string, label string, withoutBackup bool) (action.Run, error) {
	return s.send(ctx, serviceID, orderSecret{variables: variables}, label, true, withoutBackup, nil)
}

// ProtectAddress pose le SSO ou l'utilisateur d'une adresse (R-D5-21,
// niveau 3), jugé et écrit par l'annuaire. Un mot de passe n'est jamais
// écrit au serveur : il part aussitôt dans le secret d'un redéploiement du
// service, et l'agent n'en écrit que l'empreinte, avec la route, une fois la
// santé bonne. Le service doit déjà tourner (deploy.not_deployed), jugé
// avant toute écriture. Avec un mot de passe, l'utilisateur n'est écrit en
// base qu'une fois l'ordre parti : un ordre refusé ou une chaîne arrêtée sur
// la sauvegarde d'avant ne laisse pas une route qui demande un mot de passe
// que la machine n'a jamais reçu. Sans mot de passe, rien ne part : la route
// suit au prochain déploiement. run est nil quand rien n'est envoyé.
func (s *Service) ProtectAddress(ctx context.Context, serviceID, addressID string, protection directory.AddressProtection, password string) (*action.Run, error) {
	if password == "" {
		if _, err := s.declarations.ProtectAddress(ctx, serviceID, addressID, protection, ""); err != nil {
			return nil, err
		}
		return nil, nil
	}
	plan, err := s.Plan(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	if !plan.Deployed {
		return nil, ErrNotDeployed
	}
	_, address, err := s.declarations.JudgeAddressProtection(ctx, serviceID, addressID, protection, password)
	if err != nil {
		return nil, err
	}
	address.SSO, address.BasicUser = protection.SSO, protection.BasicUser
	sending := orderSecret{
		passwords: []agentwire.AddressPassword{{User: protection.BasicUser, Password: password}},
		protecting: &addressProtecting{address: address, write: func(ctx context.Context) error {
			_, err := s.declarations.ProtectAddress(ctx, serviceID, addressID, protection, password)
			return err
		}},
	}
	run, err := s.send(ctx, serviceID, sending, "", true, false, nil)
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// neededRight est le droit du prochain geste : docker.update pour un service
// déployé, docker.deploy sinon.
func neededRight(deployed bool) string {
	if deployed {
		return agentpolicy.CapabilityDockerUpdate
	}
	return agentpolicy.CapabilityDockerDeploy
}

// JudgeRedeployOn refuse d'avance ce que le redéploiement du service par
// target refuserait : le droit du prochain geste et les genres docker du jour.
// « Remplacer par cette machine » l'appelle avant que le service change de
// machine (R-B2-8) : une chaîne refuse avant son premier maillon.
func (s *Service) JudgeRedeployOn(ctx context.Context, serviceID string, target machine.Status) error {
	declared, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return err
	}
	needed := neededRight(isDeployed(declared))
	if target.Agent.Fit(needed, "", action.OrderEnd(s.now())).State == agentpolicy.FitMissing {
		return refusal.Missing(ErrRightMissing, needed, target.ID)
	}
	if !agentwire.AnnouncesCurrentDockerOrders(target.Agent.OrderKinds) {
		return ErrAgentTooOld
	}
	return nil
}

// Image est l'image qu'une unité prend : sa version et son empreinte, que
// DeployImages écrit ensemble. Une empreinte vide dit une unité sans épingle.
type Image struct {
	Version string
	Digest  string
}

// Upgrade passe une unité d'un service déployé à la version que l'agent
// propose (égalité stricte) : c'est le geste de DeployImages, appelé avec
// l'offre. Une unité épinglée par empreinte prend l'empreinte que l'agent a
// lue au registre pour ce tag ; sans elle, elle est refusée : l'épingle d'un
// tag ne se pose pas sur un autre.
func (s *Service) Upgrade(ctx context.Context, unitID, version string) (action.Run, error) {
	unit, err := s.services.GetUnit(ctx, unitID)
	if err != nil {
		return action.Run{}, err
	}
	if unit.Kind != directory.UnitContainer {
		return action.Run{}, directory.ErrUnitNotContainer
	}
	offered, offeredDigest, isOffered, err := s.declarations.OfferedVersion(ctx, unitID)
	if err != nil {
		return action.Run{}, err
	}
	// Égalité stricte : pas de version « proche » de celle qui est offerte.
	if !isOffered || version != offered {
		return action.Run{}, ErrVersionNotOffered
	}
	image := Image{Version: version}
	if unit.Digest != "" {
		if offeredDigest == "" {
			return action.Run{}, ErrUnitPinnedDigest
		}
		image.Digest = offeredDigest
	}
	return s.deployImages(ctx, unit.ServiceID, map[string]Image{unitID: image}, "", audit.ActorFrom(ctx), directory.ViaUpgrade)
}

// DeployImages fait prendre à des unités d'un service déployé une version et
// une empreinte, en un geste : le service est redéployé (l'.env de la machine
// reste). Toute version de la forme d'un tag est admise (directory.CheckImage),
// l'offre de l'agent n'y joue rien. Tout se juge avant la première écriture :
// un refus ne change rien, une machine hors ligne non plus (R-D2-2). La
// déclaration et la version pending s'écrivent avec le run, dans une seule
// transaction, sous le verrou du service (R-D1-6) ; un ordre qui n'arrive
// jamais finit sa version en échec et remet les images d'avant. Rejouer les
// mêmes images pendant que la version est en cours ou active rend son run
// (R-D8-5) : le nom de la version n'y compte pas, mais un nom refusé l'est
// d'abord (R-D8-10). label est le nom de la version ; vide, celui de l'outil.
// origin est qui demande
// (l'opérateur, un jeton) : il devient l'acteur du geste, que la version
// recopie comme auteur et que le journal nomme. L'audit dit « service.deploy »
// (Upgrade, lui, dit « upgrade »).
func (s *Service) DeployImages(ctx context.Context, serviceID string, images map[string]Image, label string, origin audit.Actor) (action.Run, error) {
	return s.deployImages(ctx, serviceID, images, label, origin, directory.ViaServiceDeploy)
}

// deployImages est le geste de DeployImages ; via est ce que l'audit en dit.
func (s *Service) deployImages(ctx context.Context, serviceID string, images map[string]Image, label string, origin audit.Actor, via directory.ImageVia) (action.Run, error) {
	ctx = audit.WithActor(ctx, origin)
	plan, err := s.judgeImagesDeploy(ctx, serviceID)
	if err != nil {
		return action.Run{}, err
	}
	pins, err := imagePinsOf(plan.Service, images)
	if err != nil {
		return action.Run{}, err
	}
	// Le compose des nouvelles images se rend d'abord : un tag que le rendu
	// refuse ne doit pas avoir été écrit. L'annuaire n'a pas encore les
	// images : c'est ce rendu qui part.
	upgraded := withImages(plan.Service, pins)
	compose, dataDirs, err := Render(upgraded, plan.Address)
	if err != nil {
		return action.Run{}, err
	}
	// Un nom refusé l'est avant le rejeu : le rejeu ne le lit pas, mais un
	// appel au nom invalide ne rend aucun run.
	if _, err := ReleaseLabelOf(label, upgraded.Definition(), plan.AddressUnit); err != nil {
		return action.Run{}, err
	}
	replayed, isReplay, err := s.runOfSameImages(ctx, upgraded)
	if err != nil || isReplay {
		return replayed, err
	}
	if !plan.MachineOnline {
		return action.Run{}, action.ErrMachineOffline
	}
	return s.send(ctx, plan.Service.ID, orderSecret{}, label, true, false, &replacement{
		compose: compose, dataDirs: dataDirs, sent: upgraded, images: pins, afterSent: s.settleImages(plan.Service, via),
	})
}

// judgeImagesDeploy rend le plan d'un service dont on peut changer les
// images : déployé, seul de son projet, que l'agent peut redéployer.
func (s *Service) judgeImagesDeploy(ctx context.Context, serviceID string) (Plan, error) {
	plan, err := s.Plan(ctx, serviceID)
	if err != nil {
		return Plan{}, err
	}
	if len(plan.SharedWith) > 0 {
		return Plan{}, directory.ErrProjectShared
	}
	if !plan.Deployed {
		return Plan{}, ErrNotDeployed
	}
	if plan.Right == agentpolicy.FitMissing {
		return Plan{}, refusal.Missing(ErrRightMissing, plan.NeededRight, plan.Service.MachineID)
	}
	if !plan.KnowsDockerOrders {
		return Plan{}, ErrAgentTooOld
	}
	return plan, nil
}

// ImagesOfUnitNames traduit des images données par nom d'unité (le corps d'un
// jeton, D8) en images par identifiant d'unité, celles que DeployImages
// prend. Un nom que le service ne déclare pas est ErrUnitUnknown.
func ImagesOfUnitNames(service directory.Service, byName map[string]Image) (map[string]Image, error) {
	byID := make(map[string]Image, len(byName))
	for name, image := range byName {
		index := slices.IndexFunc(service.Units, func(unit directory.Unit) bool { return unit.Name == name })
		if index < 0 {
			return nil, ErrUnitUnknown
		}
		byID[service.Units[index].ID] = image
	}
	return byID, nil
}

// imagePinsOf juge les images demandées et les rend dans l'ordre des unités
// du service : une unité du service, conteneur, et une image de la forme que
// l'annuaire admet (directory.CheckImage). Rien à changer est une erreur de
// forme : un geste sans unité ne déploie rien.
func imagePinsOf(service directory.Service, images map[string]Image) ([]container.UnitImage, error) {
	if len(images) == 0 {
		return nil, directory.ErrVersionInvalid
	}
	var pins []container.UnitImage
	for _, unit := range service.Units {
		image, asked := images[unit.ID]
		if !asked {
			continue
		}
		if unit.Kind != directory.UnitContainer {
			return nil, directory.ErrUnitNotContainer
		}
		if err := directory.CheckImage(image.Version, image.Digest); err != nil {
			return nil, err
		}
		pins = append(pins, container.UnitImage{UnitID: unit.ID, Version: image.Version, Digest: image.Digest})
	}
	if len(pins) != len(images) {
		return nil, ErrUnitUnknown
	}
	return pins, nil
}

// runOfSameImages rend le run de la version en cours ou active quand elle
// figeait déjà cette déclaration, adresses comprises : seul le contenu compte
// (R-D8-5). Pendant la sauvegarde d'avant, c'est le run de la sauvegarde. Faux sans version de ce contenu, ou si son run a été purgé.
func (s *Service) runOfSameImages(ctx context.Context, upgraded directory.Service) (action.Run, bool, error) {
	if s.releases == nil {
		return action.Run{}, false, nil
	}
	addresses, err := s.sentAddresses(ctx, upgraded, nil, nil)
	if err != nil {
		return action.Run{}, false, err
	}
	snapshot, err := SnapshotOf(upgraded.Definition(), addresses)
	if err != nil {
		return action.Run{}, false, err
	}
	// Pendant la sauvegarde d'avant, aucune version n'est écrite : la chaîne
	// en vie est consultée avant elles.
	if run, found := s.chainRunOfSnapshot(upgraded.ID, snapshot); found {
		return run, true, nil
	}
	releases, err := s.releases.ListServiceReleases(ctx, upgraded.ID)
	if err != nil {
		return action.Run{}, false, fmt.Errorf("read releases: %w", err)
	}
	for _, release := range releases {
		if (release.State != ReleasePending && release.State != ReleaseActive) || !bytes.Equal(release.Snapshot, snapshot) {
			continue
		}
		run, found, err := s.runs.FindActionRun(ctx, release.RunID)
		if err != nil {
			return action.Run{}, false, fmt.Errorf("read run of release: %w", err)
		}
		return run, found, nil
	}
	return action.Run{}, false, nil
}

// settleImages est ce que DeployImages écrit une fois l'ordre parti : la
// déclaration changée se dit comme une édition. Un ordre jamais livré
// (undelivered) ne la dit pas : le magasin a clos sa version et remis les
// images d'avant dans la transaction du run (ImagesBefore).
func (s *Service) settleImages(before directory.Service, via directory.ImageVia) func(context.Context, action.Run) {
	return func(ctx context.Context, run action.Run) {
		if NeverArrived(run) {
			return
		}
		if err := s.declarations.AnnounceImages(ctx, before.ID, before, via); err != nil {
			s.logger.Error("announce deployed images", "run_id", run.ID, "service_id", before.ID, "error", err)
		}
	}
}

// Revert revient à la version de ce rang (R-D2-3, R-VIE-2) : la déclaration
// est réécrite depuis son instantané (RevertedService) dans la transaction
// qui écrit le run, puis docker.update part avec chaque image épinglée à
// l'empreinte que la version a tirée, ses adresses (VersionAddresses), et le
// filet. L'.env de la machine
// reste, avec ses valeurs d'aujourd'hui ; data/ n'est pas touché. Seule une
// ancienne version, dont chaque unité a son empreinte, se vise (CheckRevertible). Tout se juge avant la
// première écriture : un refus ne change rien. La déclaration réécrite se dit
// ensuite comme une édition (directory.AnnounceRestored), sous l'acteur de la
// demande. Une variable que la version attend et que l'.env n'a plus
// (MissingVariablesOf) refuse avant l'envoi, avec son nom.
func (s *Service) Revert(ctx context.Context, serviceID string, number int) (action.Run, error) {
	prepared, err := s.prepareRevert(ctx, serviceID, number)
	if err != nil {
		return action.Run{}, err
	}
	return s.dispatch(ctx, prepared, false)
}

// prepareRevert juge un retour de bout en bout et rend l'ordre prêt à partir,
// sans rien écrire que la /28 gardée : Revert l'envoie, RevertWithData le mène derrière ses
// maillons.
func (s *Service) prepareRevert(ctx context.Context, serviceID string, number int) (preparedOrder, error) {
	before, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return preparedOrder{}, err
	}
	plan, err := s.Plan(ctx, serviceID)
	if err != nil {
		return preparedOrder{}, err
	}
	target, err := s.releases.GetServiceRelease(ctx, serviceID, number)
	if err != nil {
		return preparedOrder{}, err
	}
	releases, err := s.releases.ListServiceReleases(ctx, serviceID)
	if err != nil {
		return preparedOrder{}, fmt.Errorf("read releases: %w", err)
	}
	if err := CheckRevertible(target, DecisionAwaits(releases)); err != nil {
		return preparedOrder{}, err
	}
	definition, err := DefinitionOf(target.Snapshot)
	if err != nil {
		return preparedOrder{}, err
	}
	if missing := MissingVariablesOf(definition, before.Variables, nil); len(missing) > 0 {
		return preparedOrder{}, &MissingVariablesError{Names: missing}
	}
	if err := s.releases.FillReleaseFiles(ctx, definition); err != nil {
		return preparedOrder{}, err
	}
	reverted, err := RevertedService(plan.Service, definition, s.now())
	if err != nil {
		return preparedOrder{}, err
	}
	// La version reprise peut rejoindre le réseau du proxy quand la
	// déclaration d'aujourd'hui ne le fait plus.
	if err := s.drawProxySubnet(ctx, &reverted); err != nil {
		return preparedOrder{}, err
	}
	pinned, err := pinnedTo(reverted, target.ImageDigests)
	if err != nil {
		return preparedOrder{}, err
	}
	compose, dataDirs, err := Render(pinned, plan.Address)
	if err != nil {
		return preparedOrder{}, err
	}
	// L'ordre est parti : un échec de l'annonce se dit au journal sans
	// l'annuler.
	announce := func(ctx context.Context, run action.Run) {
		if err := s.declarations.AnnounceRestored(ctx, serviceID, before.Definition()); err != nil {
			s.logger.Error("announce reverted declaration", "run_id", run.ID, "service_id", serviceID, "error", err)
		}
	}
	return s.prepareOrder(ctx, serviceID, orderSecret{}, target.Label, true, &replacement{compose: compose, dataDirs: dataDirs, sent: reverted, revertsNumber: number, snapshot: target.Snapshot, afterSent: announce})
}

// replacement est un redéploiement qui n'envoie pas la déclaration
// d'aujourd'hui : le compose déjà rendu, ses dossiers de données, le service
// qu'il décrit, et ce que l'ordre écrit de plus : les images qu'une montée
// fait prendre aux unités, ou le rang que reprend un retour. Il part toujours
// avec le filet.
type replacement struct {
	compose       []byte
	dataDirs      []string
	sent          directory.Service
	images        []container.UnitImage
	revertsNumber int
	// snapshot : l'instantané de la version que reprend un retour ; ses
	// adresses partent avec lui (sentAddresses).
	snapshot json.RawMessage
	// afterSent est ce que le geste écrit une fois l'ordre parti (la montée,
	// la déclaration remise), après la sauvegarde d'avant s'il y en a une.
	afterSent func(ctx context.Context, run action.Run)
}

// withImages rend le service avec l'image de certaines de ses unités
// changée ; l'original n'est pas touché.
func withImages(service directory.Service, pins []container.UnitImage) directory.Service {
	service.Units = slices.Clone(service.Units)
	for index := range service.Units {
		for _, pin := range pins {
			if service.Units[index].ID == pin.UnitID {
				service.Units[index].Version, service.Units[index].Digest = pin.Version, pin.Digest
			}
		}
	}
	return service
}

// send juge, puis envoie. replaced porte ce qui part à la place de la
// déclaration (une montée, un retour) ; nil : un (re)déploiement de la
// déclaration. C'est le seul chemin de Deploy, Redeploy, DeployImages et Revert
// vers l'ordre : la version (R-VIE-1) part d'ici, écrite avec le run, et son
// filet (safetyNet). Ordre des contrôles : le plan, le rangement, le projet
// partagé, le droit, l'agent, déjà déployé ou non, l'.env, le nom de la
// version, le filet ; puis la prise en main d'un service qui n'a pas encore
// de dossier. Tout est jugé avant la sauvegarde d'avant (R-SAUV-7) : quand
// elle s'impose, le geste est une chaîne qui la mène avant l'ordre
// (chainAfterBackup) ; withoutBackup la saute.
func (s *Service) send(ctx context.Context, serviceID string, sending orderSecret, label string, redeploy, withoutBackup bool, replaced *replacement) (action.Run, error) {
	prepared, err := s.prepareOrder(ctx, serviceID, sending, label, redeploy, replaced)
	if err != nil {
		return action.Run{}, err
	}
	return s.dispatch(ctx, prepared, withoutBackup)
}

// preparedOrder est l'ordre d'un déploiement jugé de bout en bout, prêt à
// partir : l'ordre, ce que le geste écrit une fois parti (afterSent, nil :
// rien), et ce que la sauvegarde d'avant fera.
type preparedOrder struct {
	order        action.ServiceOrder
	afterSent    func(context.Context, action.Run)
	backupBefore restic.BeforeDeploy
}

// prepareOrder juge, sans rien envoyer ; dispatch envoie.
func (s *Service) prepareOrder(ctx context.Context, serviceID string, sending orderSecret, label string, redeploy bool, replaced *replacement) (preparedOrder, error) {
	plan, err := s.Plan(ctx, serviceID)
	if err != nil {
		return preparedOrder{}, err
	}
	if plan.Folder == "" {
		return preparedOrder{}, ErrUnplaced
	}
	if len(plan.SharedWith) > 0 {
		return preparedOrder{}, directory.ErrProjectShared
	}
	if plan.Right == agentpolicy.FitMissing {
		return preparedOrder{}, refusal.Missing(ErrRightMissing, plan.NeededRight, plan.Service.MachineID)
	}
	if !plan.KnowsDockerOrders {
		return preparedOrder{}, ErrAgentTooOld
	}
	if redeploy && !plan.Deployed {
		return preparedOrder{}, ErrNotDeployed
	}
	if !redeploy && plan.Deployed {
		return preparedOrder{}, ErrAlreadyDeployed
	}
	if !redeploy {
		if err := s.checkFormerStopped(ctx, plan.Service); err != nil {
			return preparedOrder{}, err
		}
	}
	sent := plan.Service
	if replaced != nil {
		sent = replaced.sent
	}
	// Une variable retirée après l'enregistrement d'un fichier qui la cite :
	// rien ne part, et la montée n'a pas encore écrit sa version (D3 §5).
	if err := sent.Definition().CheckFileRefs(); err != nil {
		return preparedOrder{}, err
	}
	change, secret, err := secretOf(sending, generateOf(sent.Definition().Variables))
	if err != nil {
		return preparedOrder{}, err
	}
	if replaced == nil {
		missing := MissingVariablesOf(plan.Service.Definition(), plan.Service.Variables, slices.Sorted(maps.Keys(sending.variables)))
		if len(missing) > 0 {
			return preparedOrder{}, &MissingVariablesError{Names: missing}
		}
	}
	named, err := ReleaseLabelOf(label, sent.Definition(), plan.AddressUnit)
	if err != nil {
		return preparedOrder{}, err
	}
	reverts := replaced != nil && replaced.revertsNumber > 0
	commands := commandsOf(sent, reverts)
	addresses, err := s.sentAddresses(ctx, plan.Service, replaced, sending.protecting)
	if err != nil {
		return preparedOrder{}, err
	}
	route, err := routeOf(sent, addresses)
	if err != nil {
		return preparedOrder{}, err
	}
	// Une route n'est posée qu'après la santé (R-D5-4) : l'ordre qui en porte
	// une est jugé, premier déploiement compris.
	safety, err := s.safetyNet(ctx, plan, redeploy, replaced != nil, commands.FirstStart != nil || route != "")
	if err != nil {
		return preparedOrder{}, err
	}
	if err := s.holdProxySubnet(ctx, sent); err != nil {
		return preparedOrder{}, err
	}
	// Le dossier se fige avant l'envoi : rien ne part vers une machine hors
	// ligne, rien ne se fige pour elle.
	if !plan.Service.HasFolder() {
		if !plan.MachineOnline {
			return preparedOrder{}, action.ErrMachineOffline
		}
		if _, err := s.declarations.ManageService(ctx, serviceID, directory.ManagedByDeploy); err != nil {
			return preparedOrder{}, err
		}
	}
	compose, dataDirs, revertsNumber := plan.Compose, plan.DataDirs, 0
	if replaced != nil {
		compose, dataDirs, revertsNumber = string(replaced.compose), replaced.dataDirs, replaced.revertsNumber
	}
	release, err := releaseDraft(sent, compose, named, revertsNumber, addresses)
	if err != nil {
		return preparedOrder{}, err
	}
	params, err := json.Marshal(agentwire.DockerParams{
		ServiceID: serviceID, Project: plan.Service.ComposeProject, Folder: plan.Folder, Compose: compose,
		DataDirs: dataDirs, Files: orderFilesOf(sent), EnvChange: change, Rollback: safety,
		PreDeploy: commands.PreDeploy, MigratesOnStart: commands.MigratesOnStart, FirstStart: commands.FirstStart,
		Addresses: addresses, Route: route, PasswordsSent: len(sending.passwords) > 0,
		ProxySubnet: proxySubnetOf(sent),
	})
	if err != nil {
		return preparedOrder{}, fmt.Errorf("encode params: %w", err)
	}
	order := action.ServiceOrder{
		MachineID: plan.Service.MachineID, ServiceID: serviceID, Kind: agentwire.KindDockerDeploy, Params: params, Release: release,
	}
	if redeploy {
		order.Kind = agentwire.KindDockerUpdate
	}
	order.Secret, order.SecretLabel = secret, sending.label()
	if replaced != nil {
		release.Images = replaced.images
	}
	order.AuditDetails = audit.Details{}
	if change != nil && len(change.Set) > 0 {
		// Les noms posés, jamais une valeur : le journal dit « NOM posée »
		// (actionLabel, web/src/lib/audit.ts).
		order.AuditDetails["env_set"] = strings.Join(change.Set, ",")
	}
	if revertsNumber > 0 {
		order.AuditDetails["reverts_number"] = strconv.Itoa(revertsNumber)
	}
	var afterSent func(context.Context, action.Run)
	if replaced != nil {
		afterSent = replaced.afterSent
	}
	if sending.protecting != nil {
		// L'ordre porte déjà l'utilisateur : un échec d'écriture est dit au
		// journal, il ne défait rien.
		afterSent = func(ctx context.Context, run action.Run) {
			if err := sending.protecting.write(ctx); err != nil {
				s.logger.Error("address protection not written after its order was sent", "service_id", serviceID, "run_id", run.ID, "error", err)
			}
		}
	}
	return preparedOrder{order: order, afterSent: afterSent, backupBefore: plan.BackupBefore}, nil
}

// dispatch envoie un ordre jugé. Quand la sauvegarde d'avant s'impose, le
// geste est une chaîne qui la mène avant l'ordre (chainAfterBackup) ;
// withoutBackup la saute.
func (s *Service) dispatch(ctx context.Context, prepared preparedOrder, withoutBackup bool) (action.Run, error) {
	if prepared.backupBefore.Plan != restic.BeforeDeployBackup {
		return s.sendOrder(ctx, prepared.order, prepared.afterSent)
	}
	if withoutBackup {
		skipBackupBefore(&prepared.order)
		return s.sendOrder(ctx, prepared.order, prepared.afterSent)
	}
	return s.chainAfterBackup(ctx, prepared.backupBefore.BackupID, prepared.order, prepared.afterSent)
}

// skipBackupBefore : l'audit de l'ordre garde que la sauvegarde d'avant ne
// part pas (« Déployer sans sauvegarde », ou un retour aux données d'avant
// qui a son instantané de sûreté).
func skipBackupBefore(order *action.ServiceOrder) {
	order.AuditDetails["backup_before"] = "skipped"
}

// sendOrder envoie l'ordre du déploiement, puis ce que le geste écrit une fois
// l'ordre parti (afterSent, nil : rien).
func (s *Service) sendOrder(ctx context.Context, order action.ServiceOrder, afterSent func(context.Context, action.Run)) (action.Run, error) {
	run, err := s.sender.SendForService(ctx, order)
	if err != nil {
		return action.Run{}, err
	}
	s.logger.Info("deployment sent", "service_id", order.ServiceID, "run_id", run.ID, "kind", string(run.Kind), "secret_sent", order.Secret != nil)
	if afterSent != nil {
		afterSent(ctx, run)
	}
	return run, nil
}

// sentAddresses rend les adresses que l'ordre route : celles que le service
// tient en base, lues au moment d'envoyer, avec le SSO de sa machine ; pour
// un retour, celles de la version visée qu'il tient encore
// (VersionAddresses).
func (s *Service) sentAddresses(ctx context.Context, service directory.Service, replaced *replacement, protecting *addressProtecting) ([]agentwire.RouteAddress, error) {
	listed, err := s.services.ListAddresses(ctx, service.ID)
	if err != nil {
		return nil, fmt.Errorf("list addresses: %w", err)
	}
	if protecting != nil {
		// La protection demandée part avec l'ordre ; la base ne la garde
		// qu'après (addressProtecting).
		index := slices.IndexFunc(listed, func(own directory.Address) bool { return own.ID == protecting.address.ID })
		if index >= 0 {
			listed[index] = protecting.address
		}
	}
	machineServices, err := s.services.ListDeclaredServices(ctx, directory.Filter{MachineID: service.MachineID})
	if err != nil {
		return nil, fmt.Errorf("list machine services: %w", err)
	}
	held, err := RouteAddressesOf(listed, directory.SSOOf(machineServices))
	if err != nil {
		return nil, err
	}
	if replaced == nil || replaced.revertsNumber == 0 {
		return held, nil
	}
	return VersionAddresses(replaced.snapshot, held)
}

// deploymentChainPrefix : le sujet d'un geste de déploiement qui commence par
// sa sauvegarde d'avant, suivi du service et d'un identifiant frais (une
// exécution, jamais un objet stable : ARB-21).
const deploymentChainPrefix = "deploy:"

// linkStart est ce que l'envoi du premier maillon a rendu : la requête
// l'attend, la chaîne continue derrière elle.
type linkStart struct {
	run action.Run
	err error
}

// chainNote est ce que le service retient d'une chaîne de déploiement, de
// l'envoi de sa sauvegarde à celui de son ordre :
// son sujet, l'instantané que son ordre écrira, et le run que la requête a
// reçu (celui de la sauvegarde). Rejouer les mêmes images pendant la chaîne
// rend ce run (R-D8-5), tant que la version pending n'est pas écrite.
type chainNote struct {
	subject  string
	snapshot json.RawMessage
	run      action.Run
}

// noteChain retient la chaîne d'un service ; forgetChain l'oublie, à l'envoi
// de l'ordre ou à l'arrêt de la chaîne.
func (s *Service) noteChain(serviceID string, note chainNote) {
	s.chaining.Lock()
	defer s.chaining.Unlock()
	if s.chains == nil {
		s.chains = map[string]chainNote{}
	}
	s.chains[serviceID] = note
}

func (s *Service) forgetChain(serviceID, subject string) {
	s.chaining.Lock()
	defer s.chaining.Unlock()
	if s.chains[serviceID].subject == subject {
		delete(s.chains, serviceID)
	}
}

// chainRunOfSnapshot rend le run de la chaîne de ce service quand son
// ordre écrira cet instantané.
func (s *Service) chainRunOfSnapshot(serviceID string, snapshot json.RawMessage) (action.Run, bool) {
	s.chaining.Lock()
	defer s.chaining.Unlock()
	note, found := s.chains[serviceID]
	if !found || !bytes.Equal(note.snapshot, snapshot) {
		return action.Run{}, false
	}
	return note.run, true
}

// chainAfterBackup mène le geste de déploiement qui commence par la sauvegarde
// d'avant (R-SAUV-7, R-E3-13, brique B-2), écrit ici une fois : le premier
// maillon lance restic.backup du service et attend son issue, le second
// envoie l'ordre ; une sauvegarde qui n'a pas réussi arrête la chaîne avant
// tout ordre. Les deux runs portent le service : son verrou tient la chaîne
// (ARB-93). La chaîne suit la vie de serve derrière la requête, qui rend le
// run de la sauvegarde, ou le refus de son envoi.
func (s *Service) chainAfterBackup(ctx context.Context, backupID string, order action.ServiceOrder, afterSent func(context.Context, action.Run)) (action.Run, error) {
	id, err := ident.New()
	if err != nil {
		return action.Run{}, fmt.Errorf("new deployment chain id: %w", err)
	}
	subject := deploymentChainPrefix + order.ServiceID + ":" + id
	started := make(chan linkStart, 1)
	noted := func(run action.Run) {
		s.noteChain(order.ServiceID, chainNote{subject: subject, snapshot: order.Release.Snapshot, run: run})
	}
	ordered := func() { s.forgetChain(order.ServiceID, subject) }
	links := s.deploymentLinks(backupID, order, afterSent, started, noted, ordered)
	// La requête finie, son contexte l'est aussi : la chaîne garde l'acteur.
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer s.forgetChain(order.ServiceID, subject)
		err := s.chain.Chain(followCtx, subject, links)
		if err != nil {
			s.logger.Warn("deployment chain stopped", "service_id", order.ServiceID, "subject", subject, "error", err)
		}
		// Une chaîne arrêtée avant l'envoi de la sauvegarde le dit à la
		// requête ; après, la requête a déjà sa réponse.
		select {
		case started <- linkStart{err: err}:
		default:
		}
	}()
	first := <-started
	return first.run, first.err
}

// deploymentLinks : la sauvegarde d'avant, puis l'ordre. Le maillon de l'ordre
// porte la première étape de l'ordre (« Fichiers écrits ») : la frise du geste
// se lit sans clé de plus. started reçoit l'envoi de la sauvegarde, une fois ;
// noted retient son run jusqu'à l'envoi de l'ordre (ordered), qui écrit la
// version pending : elle rend ensuite son propre run.
func (s *Service) deploymentLinks(backupID string, order action.ServiceOrder, afterSent func(context.Context, action.Run), started chan<- linkStart, noted func(action.Run), ordered func()) []action.Link {
	return []action.Link{{
		Key: step.DeployBackupBefore,
		Send: func(ctx context.Context) (action.Run, error) {
			run, err := s.backups.RunBeforeDeploy(ctx, backupID)
			if err == nil {
				noted(run)
			}
			started <- linkStart{run: run, err: err}
			return run, err
		},
		Judge: succeededLink,
	}, {
		Key: step.DeployFiles,
		Send: func(ctx context.Context) (action.Run, error) {
			run, err := s.sendOrder(ctx, order, afterSent)
			ordered()
			return run, err
		},
		Judge: succeededLink,
	}}
}

// succeededLink : un maillon passe quand son ordre a réussi.
func succeededLink(run action.Run) error {
	if run.State == action.StateSucceeded {
		return nil
	}
	return fmt.Errorf("%s %s: %s", run.Kind, run.State, run.Reason)
}

// safetyNet rend le filet d'un ordre (R-D2-4, R-VIE-3) : une montée ou un
// retour (replaces), et tout redéploiement d'un service qui a une version
// active, sont jugés ; l'agent
// revient seul à l'active si la santé est mauvaise. Un agent qui ne sait pas
// revenir est refusé : la version deviendrait active sans jugement. Un ordre
// qui porte la commande de premier démarrage ou une route (judged) est
// toujours jugé, premier déploiement compris : elles n'arrivent qu'après la
// santé (R-D2-15, R-D5-4).
// nil : un premier déploiement, ou aucune version active à retrouver.
func (s *Service) safetyNet(ctx context.Context, plan Plan, redeploy, replaces, judged bool) (*agentwire.ServiceRollback, error) {
	if !redeploy && !judged {
		return nil, nil
	}
	if !replaces && !judged {
		_, hasActive, err := s.activeRelease(ctx, plan.Service.ID)
		if err != nil || !hasActive {
			return nil, err
		}
	}
	if !plan.CanRollBack {
		return nil, ErrRollbackUnavailable
	}
	net := agentwire.DefaultServiceRollback()
	return &net, nil
}

// commandsOf rend les commandes que l'ordre porte (D2 §5) : les commandes
// d'avant de chaque unité, dans l'ordre des unités, et les unités qui
// migrent au démarrage ; la commande de premier démarrage tant que le
// premier démarrage sain n'a pas eu lieu (R-D2-15). Un retour ne lance ni
// l'une ni l'autre (R-D2-3) ; ses unités qui migrent au démarrage restent
// dites : la base a pu changer, l'agent ne revient pas seul.
func commandsOf(service directory.Service, reverts bool) agentwire.DockerParams {
	var commands agentwire.DockerParams
	for _, unit := range service.Units {
		if unit.MigratesOnStart {
			commands.MigratesOnStart = append(commands.MigratesOnStart, unit.Name)
		}
		if reverts {
			continue
		}
		for _, command := range unit.PreDeploy {
			commands.PreDeploy = append(commands.PreDeploy, agentwire.UnitCommand{Unit: unit.Name, Command: slices.Clone(command)})
		}
	}
	if !reverts && !service.FirstStartDone && service.FirstStart != nil {
		commands.FirstStart = &agentwire.UnitCommand{Unit: service.FirstStart.Unit, Command: slices.Clone(service.FirstStart.Command)}
	}
	return commands
}

// orderSecret est ce que le secret d'un ordre de déploiement porte : les
// variables saisies que l'ordre pose dans l'.env de la machine (aucune :
// l'.env en place reste), les mots de passe des adresses par utilisateur
// (R-D5-21).
type orderSecret struct {
	variables map[string]string
	passwords []agentwire.AddressPassword
	// protecting : l'adresse que l'ordre route avec sa protection demandée,
	// écrite en base une fois l'ordre parti (nil : aucune).
	protecting *addressProtecting
}

// addressProtecting est une protection d'adresse qui part avant d'être
// écrite : address est l'adresse telle que la route la portera, write
// l'écrit en base (par son composant, qui la rejuge).
type addressProtecting struct {
	address directory.Address
	write   func(context.Context) error
}

// label nomme dans l'audit les mots de passe envoyés, jamais leur valeur.
func (o orderSecret) label() string {
	if len(o.passwords) > 0 {
		return "passwords"
	}
	return ""
}

// secretOf prépare le changement d'.env de l'ordre et son secret : les noms
// posés (les paramètres, journalisables) triés, les secrets que l'agent tire
// (generate, sans valeur : R-D3-3), et le secret qui porte les valeurs posées
// et les mots de passe des adresses. Rien quand il n'y a rien à poser, à
// tirer ni à envoyer. Chaque nom et chaque valeur est jugé ici, à la saisie,
// par la même règle que l'agent rejuge ; un refus ne répète jamais la valeur.
// La limite est celle du secret signé avec l'ordre, une fois écrit en JSON.
func secretOf(sending orderSecret, generate []agentwire.GeneratedVariable) (*agentwire.EnvChange, json.RawMessage, error) {
	var change *agentwire.EnvChange
	var values *agentwire.DockerSecret
	if len(sending.variables) > 0 || len(generate) > 0 {
		change = &agentwire.EnvChange{Set: slices.Sorted(maps.Keys(sending.variables)), Generate: generate}
	}
	if len(sending.variables) > 0 {
		values = &agentwire.DockerSecret{Set: sending.variables}
	}
	if !agentwire.CheckEnvChange(change, values) {
		return nil, nil, ErrVariableInvalid
	}
	if values == nil && len(sending.passwords) == 0 {
		return change, nil, nil
	}
	encoded, err := json.Marshal(agentwire.DockerSecret{Set: sending.variables, Passwords: sending.passwords})
	if err != nil {
		return nil, nil, fmt.Errorf("encode secret: %w", err)
	}
	if len(encoded) > agentwire.MaxSecretBytes {
		return nil, nil, ErrVariablesTooLarge
	}
	return change, encoded, nil
}

// generateOf rend les secrets que l'agent tire : chaque variable déclarée
// « tirée sur la machine », triée par nom. Nil quand il n'y en a aucune.
func generateOf(declared []directory.Variable) []agentwire.GeneratedVariable {
	var generate []agentwire.GeneratedVariable
	for _, variable := range declared {
		if variable.Birth == directory.BirthGenerated {
			generate = append(generate, agentwire.GeneratedVariable{
				Name: variable.Name, Aliases: slices.Clone(variable.Aliases), Generator: string(variable.Generator), Length: variable.Length,
			})
		}
	}
	slices.SortFunc(generate, func(a, b agentwire.GeneratedVariable) int { return strings.Compare(a.Name, b.Name) })
	return generate
}

// LifeAfter rend la vie que le résultat d'un ordre donne au service (R-D1-1,
// ARB-18). Un ordre qui écrit le dossier (DeploymentKinds) : le dossier écrit
// et Compose lancé, running ; santé mauvaise et l'agent revenu à la version
// d'avant, rolled_back ; santé mauvaise sans retour sur un redéploiement
// (unhealthy_kept, R-VIE-4), awaiting_decision ; Compose en échec, l'ordre
// coupé (le dossier a pu être écrit, l'agent ne retire pas un dossier qu'il
// n'a pas fini), le retour lui-même en échec, un premier déploiement
// malsain (gardé ou non) ou la commande de premier démarrage en échec, failed ; une
// commande d'avant ratée ne change rien (rien n'a été lancé, R-D2-6) ; l'agent a regardé et le dossier manque,
// declared. Un geste (lifeGestures) : la vie qu'il pose, s'il a réussi. Faux : le résultat ne
// dit rien du dossier, la vie ne change pas.
func LifeAfter(run action.Run) (directory.Life, bool) {
	if life, settles, isGesture := lifeAfterGesture(run); isGesture {
		return life, settles
	}
	switch {
	case !slices.Contains(DeploymentKinds(), run.Kind):
		return "", false
	case isPrepare(run):
		// Un dossier préparé n'a rien lancé (prise en main) : le service reste
		// déclaré, et rien d'autre ne se dit du dossier.
		return directory.LifeDeclared, run.State == action.StateSucceeded
	case run.State == action.StateSucceeded:
		return directory.LifeRunning, true
	case run.State == action.StateFailed && run.Reason == agentwire.ReasonRolledBackVersion:
		return directory.LifeRolledBack, true
	case run.State == action.StateFailed && run.Reason == agentwire.ReasonUnhealthyKept && run.Kind == agentwire.KindDockerUpdate:
		return directory.LifeAwaitingDecision, true
	case run.State == action.StateFailed && (run.Reason == agentwire.ReasonComposeFailed || run.Reason == action.ReasonTimeout ||
		run.Reason == agentwire.ReasonRollbackFailed || run.Reason == agentwire.ReasonUnhealthyKept || run.Reason == agentwire.ReasonFirstStartFailed ||
		run.Reason == agentwire.ReasonFirstDeployUnhealthy):
		return directory.LifeFailed, true
	case run.State == action.StateRefused && run.Reason == agentwire.ReasonServiceDirMissing:
		return directory.LifeDeclared, true
	}
	return "", false
}

// SettleServiceLife pose la vie du service que vise un ordre fini (LifeAfter) ;
// l'annuaire ne touche qu'un service géré ou libre. Une purge réussie efface
// la déclaration (settlePurge), seul lieu où elle part (R-D1-8).
func (s *Service) SettleServiceLife(ctx context.Context, run action.Run) error {
	if run.ServiceID == "" {
		return nil
	}
	if run.Kind == agentwire.KindDockerPurge {
		return s.settlePurge(ctx, run)
	}
	life, settles := LifeAfter(run)
	if !settles {
		return nil
	}
	return s.declarations.SetServiceLife(ctx, run.ServiceID, life)
}

// Deployed est le prédicat des migrations 061 (QA-24) et 062, lu une fois
// dans les runs : le dernier ordre qui a dit quelque chose du dossier laisse
// le service ailleurs que « declared » (LifeAfter). Aucun ordre : jamais
// déployé. En marche, c'est la vie du service qui le dit.
func Deployed(lastFolderRun action.Run, found bool) bool {
	life, settles := LifeAfter(lastFolderRun)
	return found && settles && life != directory.LifeDeclared
}

func jsonOf(value any) (json.RawMessage, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode params: %w", err)
	}
	return encoded, nil
}

// JudgeInstallOn dit si un service installé du catalogue pourra se déployer
// sur cette machine : l'agent porte docker.deploy, Docker s'y trouve et
// l'agent annonce le genre docker.deploy au numéro courant. Un droit absent
// rend le refus avec de quoi le lever (refusal.Fix) ; une machine qui n'a pas
// encore rapporté ses droits n'est pas refusée : l'agent le fera, avec sa
// raison, au moment de l'ordre. L'assistant grise la machine par ce refus
// (R-D6-6) et l'installation le rejuge.
func JudgeInstallOn(target machine.Status, at time.Time) error {
	fit := target.Agent.Fit(agentpolicy.CapabilityDockerDeploy, "", action.OrderEnd(at))
	switch fit.State {
	case agentpolicy.FitMissing:
		return refusal.Missing(ErrRightMissing, agentpolicy.CapabilityDockerDeploy, target.ID)
	case agentpolicy.FitUnavailable:
		return ErrDockerUnavailable
	}
	if !agentwire.AnnouncesCurrentDockerOrders(target.Agent.OrderKinds) {
		return ErrAgentTooOld
	}
	return nil
}
