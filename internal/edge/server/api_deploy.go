package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les valeurs d'un déploiement tiennent dans le secret d'un ordre (64 KiB) ;
// le corps d'un déploiement a sa propre borne, plus large que celle d'un
// formulaire : ce secret, et la marge du nom de la version.
const maxDeployBody = agentwire.MaxSecretBytes + 1<<10

// Un jeton ne pose aucune valeur (R-D3-4) : variables, direct ou rejoué après
// confirmation, est refusé 403 avant tout envoi. Clé de catalogue, pas un
// secret.
const codeVariablesFromToken = "deploy.variables_from_token" // #nosec G101

// Ce que l'opérateur lit avant de déployer ; voir deploy.Plan.
type deployPlanJSON struct {
	ServiceID   string `json:"service_id"`
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	// La racine que l'agent a dite (vide tant qu'il ne l'a pas dite), et le
	// dossier du service dessous.
	RootDir string `json:"root_dir"`
	Path    string `json:"path"`
	// Vrai quand un déploiement a écrit le dossier : le geste est alors
	// « redéployer ».
	Deployed bool `json:"deployed"`
	// Le droit du prochain geste : ok, missing, unavailable ou unknown. Avec
	// unavailable, right_reason dit pourquoi le compte de l'agent ne peut pas
	// l'exercer ; le geste reste permis, l'agent refusera avec la raison.
	Right       string   `json:"right"`
	RightReason string   `json:"right_reason,omitempty"`
	Compose     string   `json:"compose"`
	DataDirs    []string `json:"data_dirs"`
	// Les noms des autres services déclarés qui partagent le projet Compose :
	// tant qu'il y en a, déployer est refusé (deploy.project_shared).
	SharedWith []string `json:"shared_with"`
	// Les variables saisies, obligatoires, que la machine n'a pas : la fenêtre
	// « Déployer » en demande la valeur (deploy.variable_missing sinon).
	MissingVariables []string `json:"missing_variables"`
	// L'état du service tel que l'annuaire le rend ; « in_progress » quand un
	// geste tient son verrou : la fiche grise « Redéployer » d'après lui. Vide
	// quand rien ne dit l'état.
	State string `json:"state"`
	// Vrai quand un geste tient le verrou du service, même si sa machine ne
	// signale plus et que state se tait : la fiche et la carte Mise à jour
	// grisent d'après lui, avec la raison deploy.service_busy.
	ServiceBusy bool `json:"service_busy"`
	// Le dernier ordre du service (déployer, redéployer, ou un geste), null
	// s'il n'y en a pas ou plus : une purge en échec y dit sa raison.
	LastRun *actionRunJSON `json:"last_run"`
	// Les gestes que la vie du service permet : stop, start, remove, purge
	// (deploy.Plan.Gestures). L'écran montre leurs boutons d'après elle.
	Gestures []deploy.Gesture `json:"gestures"`
	// Vrai quand l'agent sait revenir seul à la version d'avant ; faux, la
	// montée de version est refusée (deploy.rollback_unavailable).
	RollbackCapable bool `json:"rollback_capable"`
	// La version active du service et la dernière, quel que soit son état,
	// null sans version (R-D2-8) ; latest_change, la montée que porte la
	// dernière (deploy.VersionChangeOf), null si elle n'en est pas une.
	ActiveRelease *releaseJSON       `json:"active_release"`
	LatestRelease *releaseJSON       `json:"latest_release"`
	LatestChange  *versionChangeJSON `json:"latest_change"`
	// Le nom que prend la prochaine version quand l'opérateur n'en donne pas :
	// l'étiquette de l'unité principale (deploy.MainUnitTag).
	DefaultLabel string `json:"default_label"`
	// La sauvegarde d'avant (R-SAUV-7, restic.BeforeDeploy) : « backup »
	// (elle part d'abord), « no_destination » (l'écran prévient), vide : rien.
	BackupBefore string `json:"backup_before"`
	// La dernière sauvegarde d'avant, ratée, quand aucun ordre du dossier
	// n'est parti depuis : l'écran dit sa raison et offre « Déployer sans
	// sauvegarde » ; null sinon.
	BackupBeforeFailed *actionRunJSON `json:"backup_before_failed"`
}

// Une montée de version : l'unité, de quelle version à quelle autre.
type versionChangeJSON struct {
	UnitName    string `json:"unit_name"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
}

// Les valeurs saisies partent dans ce corps et nulle part ailleurs : le
// serveur ne les garde que le temps de signer l'ordre (variables, nom →
// valeur). Absentes ou vides, l'.env de la machine reste tel quel. label est le nom de la version ; absent ou blanc,
// celui de l'outil. without_backup : « Déployer sans sauvegarde », la
// sauvegarde d'avant ne part pas (R-SAUV-7).
type deployRequest struct {
	Variables     deployVariables `json:"variables"`
	Label         string          `json:"label"`
	WithoutBackup bool            `json:"without_backup"`
}

// deployVariables garde ce que variables porte et dit si le champ était là,
// même nul ou vide : pour un jeton, sa seule présence est refusée.
type deployVariables struct {
	sent   bool
	values map[string]string
}

func (variables *deployVariables) UnmarshalJSON(raw []byte) error {
	variables.sent = true
	return json.Unmarshal(raw, &variables.values)
}

// Renommer une version : le nom seul. Le rang est dans le chemin, jamais
// dans le corps.
type releaseLabelRequest struct {
	Label string `json:"label"`
}

// Revenir à une version : son rang, rien d'autre (ni son nom, ni .env).
type revertRequest struct {
	Number int `json:"number"`
}

// Revenir à une version et aux données d'avant (niveau 3) : son rang, et le
// nom du service retapé.
type revertWithDataRequest struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

// Passer une unité à la version que l'agent propose : le tag, rien d'autre.
type unitUpgradeRequest struct {
	Version string `json:"version"`
}

func deployPlanToJSON(ctx context.Context, plan deploy.Plan, shown map[int]string, dataRefusals map[int]string) deployPlanJSON {
	out := deployPlanJSON{
		ServiceID: plan.Service.ID, MachineID: plan.Service.MachineID, MachineName: plan.MachineName,
		RootDir: plan.RootDir, Path: plan.Path, Deployed: plan.Deployed, Right: string(plan.Right),
		RightReason: plan.RightReason, Compose: plan.Compose, DataDirs: orEmpty(plan.DataDirs), SharedWith: orEmpty(plan.SharedWith), MissingVariables: orEmpty(plan.MissingVariables),
		DefaultLabel: deploy.MainUnitTag(plan.Service.Definition(), plan.AddressUnit),
	}
	out.RollbackCapable = plan.CanRollBack
	out.Gestures = orEmpty(plan.Gestures)
	if plan.LastRun != nil {
		converted := actionRunToJSON(ctx, *plan.LastRun)
		out.LastRun = &converted
	}
	out.BackupBefore = plan.BackupBefore.Plan
	if plan.BackupBeforeFailed != nil {
		converted := actionRunToJSON(ctx, *plan.BackupBeforeFailed)
		out.BackupBeforeFailed = &converted
	}
	if plan.ActiveRelease != nil {
		converted := releaseToJSON(*plan.ActiveRelease, shown[plan.ActiveRelease.Number], plan.DecisionAwaits, dataRefusals[plan.ActiveRelease.Number])
		out.ActiveRelease = &converted
	}
	if plan.LatestRelease != nil {
		converted := releaseToJSON(*plan.LatestRelease, shown[plan.LatestRelease.Number], plan.DecisionAwaits, dataRefusals[plan.LatestRelease.Number])
		out.LatestRelease = &converted
	}
	if plan.LatestChange != nil {
		out.LatestChange = &versionChangeJSON{
			UnitName: plan.LatestChange.UnitName, FromVersion: plan.LatestChange.FromVersion, ToVersion: plan.LatestChange.ToVersion,
		}
	}
	return out
}

// Ce que le serveur attend du composant deploy : le plan d'un déploiement,
// les ordres qui l'exécutent, les versions qu'ils ont écrites, et les gestes
// sur un service déployé.
type Deployer interface {
	Plan(ctx context.Context, serviceID string) (deploy.Plan, error)
	Deploy(ctx context.Context, serviceID string, variables map[string]string, label string, withoutBackup bool) (action.Run, error)
	Redeploy(ctx context.Context, serviceID string, variables map[string]string, label string, withoutBackup bool) (action.Run, error)
	// DeployDeclared déploie la déclaration telle quelle ; DeployImages change
	// d'abord la version et l'empreinte d'unités (service.deploy, D8).
	DeployDeclared(ctx context.Context, serviceID, label string) (action.Run, error)
	DeployImages(ctx context.Context, serviceID string, images map[string]deploy.Image, label string, origin audit.Actor) (action.Run, error)
	// ProtectAddress pose le SSO ou le mot de passe d'une adresse ; un mot de
	// passe part dans le secret d'un redéploiement (run non nul).
	ProtectAddress(ctx context.Context, serviceID, addressID string, protection directory.AddressProtection, password string) (*action.Run, error)
	Upgrade(ctx context.Context, unitID, version string) (action.Run, error)
	Revert(ctx context.Context, serviceID string, number int) (action.Run, error)
	Keep(ctx context.Context, serviceID string) error
	RevertWithData(ctx context.Context, serviceID string, number int, typedName string) (deploy.RevertStarted, error)
	RevertDataRefusals(ctx context.Context, serviceID string, releases []deploy.Release, numbers []int) (map[int]string, error)
	RevertAsksPerson(ctx context.Context, serviceID string, number int) (bool, error)
	RevertChangesOf(ctx context.Context, serviceID string, number int) (safe, redefines []directory.Field, err error)
	RevertFileChangesOf(ctx context.Context, serviceID string, number int) ([]directory.FileChange, error)
	Stop(ctx context.Context, serviceID string) (action.Run, error)
	Start(ctx context.Context, serviceID string) (action.Run, error)
	Remove(ctx context.Context, serviceID string) (action.Run, error)
	Purge(ctx context.Context, serviceID string) (action.Run, error)
	Releases(ctx context.Context, serviceID string) ([]deploy.Release, error)
	RenameRelease(ctx context.Context, serviceID string, number int, label string) error
	ReleasePendingChanges(ctx context.Context, serviceID string, releases []deploy.Release) ([]directory.Field, error)
	ReleasePendingFiles(ctx context.Context, serviceID string, releases []deploy.Release) ([]directory.FileChange, error)
	// ProposeAdoption ouvre la page « Prendre en main » (noms du .env lus par
	// l'agent) ; Adopt la confirme et prépare le dossier (T06-14).
	ProposeAdoption(ctx context.Context, serviceID string) (deploy.Adoption, error)
	Adopt(ctx context.Context, serviceID string, to directory.Destination) (directory.Service, action.Run, error)
	ReleaseFailureBand(ctx context.Context, serviceID string, releases []deploy.Release) (deploy.FailureBand, error)
}

// Une version d'un service (D2 §5). number est le rang : la seule façon de
// la viser, jamais affiché (R-D2-12). label est le nom gardé, shown_label
// celui que l'écran montre, tel quel (deploy.ShownLabels). run_id est null
// une fois le run purgé ; image_digests est null si l'ordre n'a rapporté
// aucune empreinte.
type releaseJSON struct {
	Number        int                    `json:"number"`
	Label         string                 `json:"label"`
	ShownLabel    string                 `json:"shown_label"`
	State         string                 `json:"state"`
	ImageDigests  agentwire.ImageDigests `json:"image_digests"`
	JudgedBy      string                 `json:"judged_by"`
	Reason        string                 `json:"reason"`
	RunID         *string                `json:"run_id"`
	ActorKind     string                 `json:"actor_kind"`
	ActorName     string                 `json:"actor_name"`
	ComposeSHA256 string                 `json:"compose_sha256"`
	Snapshot      json.RawMessage        `json:"snapshot"`
	RequestedAt   time.Time              `json:"requested_at"`
	SettledAt     *time.Time             `json:"settled_at"`
	// Le rang de la version reprise, null si ce n'est pas un retour.
	RevertsNumber *int `json:"reverts_number"`
	// L'ordre a lancé des commandes d'avant (R-D2-5).
	PreDeployRan bool `json:"pre_deploy_ran"`
	// On peut y revenir (deploy.CheckRevertible) : l'écran ne le juge pas.
	// Quand la dernière version attend une décision, l'active l'est aussi.
	Revertible bool `json:"revertible"`
	// La clé du refus que l'écran montre (deploy.RevertRefusalShown), vide si
	// revertible ou si la ligne n'offre pas « Revenir » ; l'écran l'affiche tel quel.
	RevertRefusal string `json:"revert_refusal"`
	// La clé du refus qui grise « Revenir aussi aux données d'avant »
	// (deploy.RevertDataRefusals), vide si ce choix est ouvert ou si la
	// version n'offre pas « Revenir ».
	RevertDataRefusal string `json:"revert_data_refusal"`
}

// Les versions d'un service, la plus récente d'abord, les champs de la
// déclaration qui attendent le prochain déploiement (comparés à l'instantané
// de l'active) et la bande d'un déploiement raté (deploy.FailureBandOf, null
// sans bande ; elle parle de la première version) : l'écran les lit, il ne
// compare rien.
type releasesJSON struct {
	Releases       []releaseJSON `json:"releases"`
	PendingChanges []string      `json:"pending_changes"`
	FailureBand    *string       `json:"failure_band"`
	// Les jetons d'agent IA qui couvrent le service (agentCoverOf), si le
	// service tient la porte, et sa référence. Nul pour un jeton : il ne voit
	// pas les autres jetons.
	Agents *agentCover `json:"agents"`
}

// releaseToJSON rend une version ; decisionAwaits dit que la dernière du
// service attend une décision (deploy.DecisionAwaits).
func releaseToJSON(release deploy.Release, shown string, decisionAwaits bool, dataRefusal string) releaseJSON {
	out := releaseJSON{
		Number: release.Number, Label: release.Label, ShownLabel: shown, State: string(release.State), ImageDigests: release.ImageDigests, JudgedBy: release.JudgedBy, Reason: release.Reason,
		ActorKind: release.ActorKind, ActorName: release.ActorName, ComposeSHA256: release.ComposeSHA256, PreDeployRan: release.PreDeployRan,
		Snapshot: release.Snapshot, RequestedAt: release.RequestedAt.UTC(), SettledAt: httpx.TimeOrNil(release.SettledAt),
	}
	if release.RunID != "" {
		out.RunID = &release.RunID
	}
	if release.RevertsNumber > 0 {
		out.RevertsNumber = &release.RevertsNumber
	}
	out.Revertible = deploy.CheckRevertible(release, decisionAwaits) == nil
	out.RevertRefusal = deploy.RevertRefusalShown(release)
	out.RevertDataRefusal = dataRefusal
	return out
}

// revertDataRefusals rend, par rang, la clé qui grise « Revenir aussi aux
// données d'avant » pour ces versions, l'historique lu une fois ; vide si le
// choix est ouvert, ou si la version n'offre pas « Revenir » (rien à dire).
func (s *Server) revertDataRefusals(ctx context.Context, serviceID string, releases []deploy.Release, asked []deploy.Release) (map[int]string, error) {
	awaits := deploy.DecisionAwaits(releases)
	var numbers []int
	for _, release := range asked {
		if deploy.CheckRevertible(release, awaits) == nil {
			numbers = append(numbers, release.Number)
		}
	}
	return s.deploy.RevertDataRefusals(ctx, serviceID, releases, numbers)
}

// listReleases rend les versions d'un service (lecture, niveau 0).
func (s *Server) listReleases(w http.ResponseWriter, r *http.Request) {
	serviceID := r.PathValue("id")
	releases, err := s.deploy.Releases(r.Context(), serviceID)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	pending, err := s.deploy.ReleasePendingChanges(r.Context(), serviceID, releases)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	band, err := s.deploy.ReleaseFailureBand(r.Context(), serviceID, releases)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	shown, err := s.shownReleaseLabels(r.Context(), releases)
	if s.failed(w, r, err, nil) {
		return
	}
	out := releasesJSON{Releases: make([]releaseJSON, 0, len(releases)), PendingChanges: make([]string, 0, len(pending))}
	if band != deploy.FailureBandNone {
		text := string(band)
		out.FailureBand = &text
	}
	refusals, err := s.revertDataRefusals(r.Context(), serviceID, releases, releases)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	if _, byToken := apiTokenFrom(r.Context()); !byToken {
		cover, err := s.agentCoverOf(r.Context(), serviceID)
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		out.Agents = &cover
	}
	for _, release := range releases {
		out.Releases = append(out.Releases, releaseToJSON(release, shown[release.Number], deploy.DecisionAwaits(releases), refusals[release.Number]))
	}
	for _, field := range pending {
		out.PendingChanges = append(out.PendingChanges, field.Name)
	}
	s.writeAPI(w, http.StatusOK, out)
}

// getRelease rend une version par son rang.
func (s *Server) getRelease(w http.ResponseWriter, r *http.Request) {
	number, ok := releaseNumberOf(r)
	if !ok {
		s.apiNotFound(w)
		return
	}
	s.writeRelease(w, r, r.PathValue("id"), number)
}

// writeRelease répond la version de ce rang, avec son nom montré : il dépend
// des autres versions du service.
func (s *Server) writeRelease(w http.ResponseWriter, r *http.Request, serviceID string, number int) {
	releases, err := s.deploy.Releases(r.Context(), serviceID)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	release, err := deploy.ReleaseNumbered(releases, number)
	if s.failed(w, r, err, deploy.ErrReleaseNotFound) {
		return
	}
	shown, err := s.shownReleaseLabels(r.Context(), releases)
	if s.failed(w, r, err, nil) {
		return
	}
	refusals, err := s.revertDataRefusals(r.Context(), serviceID, releases, []deploy.Release{release})
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, releaseToJSON(release, shown[number], deploy.DecisionAwaits(releases), refusals[number]))
}

// renameRelease change le nom de la version de ce rang (service.release.label,
// niveau 1) ; la réponse est la version, avec son nouveau nom montré.
func (s *Server) renameRelease(w http.ResponseWriter, r *http.Request) {
	number, ok := releaseNumberOf(r)
	if !ok {
		s.apiNotFound(w)
		return
	}
	var request releaseLabelRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	serviceID := r.PathValue("id")
	if err := s.deploy.RenameRelease(r.Context(), serviceID, number, request.Label); s.failed(w, r, err, deploy.ErrReleaseNotFound) {
		return
	}
	s.writeRelease(w, r, serviceID, number)
}

// releaseNumberOf lit le rang du chemin. Un rang qui n'est pas écrit sous sa
// forme décimale exacte (« 01 », « +1 », « 1.0 ») n'en vise aucun, ni un nom
// de version : deux versions peuvent le porter.
func releaseNumberOf(r *http.Request) (int, bool) {
	text := r.PathValue("number")
	number, err := strconv.Atoi(text)
	if err != nil || number < 1 || strconv.Itoa(number) != text {
		return 0, false
	}
	return number, true
}

// shownReleaseLabels rend le nom montré de chaque version, dans la langue de
// l'interface, à l'heure de la machine Kagu.
func (s *Server) shownReleaseLabels(ctx context.Context, releases []deploy.Release) (map[int]string, error) {
	code, err := s.language(ctx)
	if err != nil {
		return nil, err
	}
	return deploy.ShownLabels(releases, deploy.ReleaseWording{Catalog: s.catalogs.For(code), Location: time.Local}), nil
}

// getDeployPlan montre ce que le prochain déploiement ferait, sans rien
// envoyer.
func (s *Server) getDeployPlan(w http.ResponseWriter, r *http.Request) {
	plan, err := s.deploy.Plan(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	busy, err := s.reader.ServicesWithOpenRun(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	shown, err := s.shownStates(r.Context(), []directory.Service{plan.Service}, busy)
	if s.failed(w, r, err, nil) {
		return
	}
	releases, err := s.deploy.Releases(r.Context(), plan.Service.ID)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	shownLabels, err := s.shownReleaseLabels(r.Context(), releases)
	if s.failed(w, r, err, nil) {
		return
	}
	var shownReleases []deploy.Release
	for _, release := range []*deploy.Release{plan.ActiveRelease, plan.LatestRelease} {
		if release != nil {
			shownReleases = append(shownReleases, *release)
		}
	}
	dataRefusals, err := s.revertDataRefusals(r.Context(), plan.Service.ID, releases, shownReleases)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	written := deployPlanToJSON(r.Context(), plan, shownLabels, dataRefusals)
	written.ServiceBusy = busy[plan.Service.ID]
	if state := shown[plan.Service.ID]; state.Known {
		written.State = string(state.State)
	}
	s.writeAPI(w, http.StatusOK, written)
}

// deployService envoie docker.deploy ; redeployService, docker.update. La
// réponse est l'ordre, dont l'état avance ensuite par le direct ; quand la
// sauvegarde d'avant part d'abord (R-SAUV-7), c'est elle.
func (s *Server) deployService(w http.ResponseWriter, r *http.Request) {
	s.sendDeployment(w, r, s.deploy.Deploy)
}

func (s *Server) redeployService(w http.ResponseWriter, r *http.Request) {
	s.sendDeployment(w, r, s.deploy.Redeploy)
}

// upgradeUnit change la version déclarée d'une unité et redéploie son service
// en un geste. Comme un redéploiement, la réponse est l'ordre.
func (s *Server) upgradeUnit(w http.ResponseWriter, r *http.Request) {
	var request unitUpgradeRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	run, err := s.deploy.Upgrade(r.Context(), r.PathValue("id"), request.Version)
	if errors.Is(err, directory.ErrUnitNotFound) {
		s.apiRefuse(w, http.StatusNotFound, "directory.unit_not_found")
		return
	}
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

// revertService revient à la version de ce rang (R-D2-3). Un rang qu'aucune
// version du service ne porte n'en vise aucune : 404. Comme un
// redéploiement, la réponse est l'ordre.
func (s *Server) revertService(w http.ResponseWriter, r *http.Request) {
	var request revertRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	run, err := s.deploy.Revert(r.Context(), r.PathValue("id"), request.Number)
	if errors.Is(err, deploy.ErrReleaseNotFound) {
		s.apiNotFound(w)
		return
	}
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

// revertServiceWithData revient à la version de ce rang et aux données d'avant
// son remplacement (R-VIE-10, niveau 3 : interface seule, le nom du service
// retapé). Rend la restauration en place que la chaîne mène : ses étapes se
// lisent comme les siennes (resticRestoreSteps).
func (s *Server) revertServiceWithData(w http.ResponseWriter, r *http.Request) {
	var request revertWithDataRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	started, err := s.deploy.RevertWithData(r.Context(), r.PathValue("id"), request.Number, request.Name)
	if errors.Is(err, deploy.ErrReleaseNotFound) {
		s.apiNotFound(w)
		return
	}
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusAccepted, revertStartedJSON{MachineID: started.MachineID, BackupID: started.BackupID, Subject: started.Subject})
}

// revertStartedJSON : ce que l'écran suit d'un retour aux données d'avant, la
// restauration en place qu'il mène.
type revertStartedJSON struct {
	MachineID string `json:"machine_id"`
	BackupID  string `json:"backup_id"`
	Subject   string `json:"subject"`
}

// keepService garde la version qui attend une décision (service.keep, niveau
// 2, R-VIE-4) : elle devient l'active, rien ne part vers la machine. La
// réponse est la liste des versions.
func (s *Server) keepService(w http.ResponseWriter, r *http.Request) {
	if err := s.deploy.Keep(r.Context(), r.PathValue("id")); s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.listReleases(w, r)
}

// refuseVariablesFromToken est le refus, une fois : la porte des jetons
// (readVerbBody) et le handler le répondent par lui. Il ne répète rien.
func (s *Server) refuseVariablesFromToken(w http.ResponseWriter) {
	s.apiRefuse(w, http.StatusForbidden, codeVariablesFromToken)
}

func (s *Server) sendDeployment(w http.ResponseWriter, r *http.Request, send func(context.Context, string, map[string]string, string, bool) (action.Run, error)) {
	var request deployRequest
	if !readBounded(w, r, &request, maxDeployBody) {
		s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
		return
	}
	// Le jeton se juge sur apiTokenFrom, jamais sur l'acteur : au rejeu,
	// l'acteur est la personne qui confirme.
	if _, byToken := apiTokenFrom(r.Context()); byToken && request.Variables.sent {
		s.refuseVariablesFromToken(w)
		return
	}
	run, err := send(r.Context(), r.PathValue("id"), request.Variables.values, request.Label, request.WithoutBackup)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

// stopService, startService, removeService et purgeService envoient le geste
// sur le dossier du service (R-VIE-6). La réponse est l'ordre ; la vie, et
// pour une purge la déclaration, suivent le rapport de l'agent.
func (s *Server) stopService(w http.ResponseWriter, r *http.Request) {
	s.sendServiceGesture(w, r, s.deploy.Stop)
}

func (s *Server) startService(w http.ResponseWriter, r *http.Request) {
	s.sendServiceGesture(w, r, s.deploy.Start)
}

func (s *Server) removeService(w http.ResponseWriter, r *http.Request) {
	s.sendServiceGesture(w, r, s.deploy.Remove)
}

func (s *Server) purgeService(w http.ResponseWriter, r *http.Request) {
	s.sendServiceGesture(w, r, s.deploy.Purge)
}

func (s *Server) sendServiceGesture(w http.ResponseWriter, r *http.Request, send func(context.Context, string) (action.Run, error)) {
	run, err := send(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}
