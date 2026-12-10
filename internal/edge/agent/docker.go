package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/sirupsen/logrus"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	// Le seul programme que l'agent lance pour déployer : un chemin constant.
	dockerBinary = machine.DockerBinary
	// Compose met de l'ordre dans les images à tirer : dix minutes, au-delà
	// l'ordre échoue (le serveur lui laisse une heure).
	composeUpTimeout = 10 * time.Minute
	versionTimeout   = 20 * time.Second
	composeFileName  = "compose.yml"
	envFileName      = ".env"
	dataDirName      = "data"
	// Le dossier d'un service n'est traversé que par le compte de l'agent
	// (R-D1-14) : une image root dans son conteneur peut poser un setuid dans
	// data/, qu'un autre compte de la machine ne doit pas pouvoir atteindre.
	// La racine et les dossiers de données restent lisibles de tous ; le
	// compose aussi ; l'.env n'est lisible que du compte de l'agent.
	serviceDirMode  = 0o700
	openDirMode     = 0o755
	composeFileMode = 0o644
	envFileMode     = 0o600

	// La sortie de Compose garde ses dernières lignes : un résultat en porte
	// au plus MaxOutputLines, dont quelques-unes sont celles de l'agent.
	agentSummaryLines = 6
	composeTailLines  = agentwire.MaxOutputLines - agentSummaryLines
)

// composeEnvironment est l'environnement de Compose, remplacé et non hérité : le
// PATH minimal, une langue fixe, et le HOME du compte de l'agent, où Docker
// garde les identifiants des registres. Sans dossier personnel connu, pas de
// HOME : Compose ne trouve pas d'identifiants, il ne cherche pas ceux d'un autre.
// Le DOCKER_CONFIG de l'agent, s'il est posé, passe aussi : Compose lit alors le
// même trousseau que la vérification des images (registry.ConfigPath).
func composeEnvironment(home, dockerConfig string) []string {
	environment := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	if home != "" {
		environment = append(environment, "HOME="+home)
	}
	if dockerConfig != "" {
		environment = append(environment, "DOCKER_CONFIG="+dockerConfig)
	}
	return environment
}

// Compose 2.24 est la première version qui sait ignorer un env_file absent
// (required: false).
var minComposeVersion = [3]int{2, 24, 0}

var composeVersionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// errDockerMissing : le programme n'est pas là, ou pas exécutable.
var errDockerMissing = errors.New("docker is not installed")

// composeRunner est ce que l'agent demande à Docker Compose : sa version, et
// de lancer, arrêter, relancer ou retirer le projet d'un dossier ; et à
// Docker, d'effacer ce qu'un conteneur root a laissé dans un dossier. Les
// tests le remplacent : aucun test ne lance Docker. Chaque geste rend les
// dernières lignes de sa sortie, même quand il échoue.
type composeRunner interface {
	Version(ctx context.Context) (string, error)
	// Up lance le projet du dossier, sous son nom.
	Up(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error)
	Stop(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error)
	Start(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error)
	// Down retire les conteneurs et les réseaux du projet, jamais ses volumes
	// ni ses images (R-VIE-6).
	Down(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error)
	// EraseAsRoot vide dir par un conteneur jetable (purgeImage) qui ne monte
	// que lui.
	EraseAsRoot(ctx context.Context, dir string) ([]agentwire.OutputLine, error)
	// Run lance une commande dans un conteneur jetable d'une unité du projet,
	// sur l'image que le compose du dossier décrit (R-D2-6, R-D2-15).
	// startDependencies faux : les dépendances de l'unité ne sont ni
	// démarrées ni recréées (--no-deps).
	Run(ctx context.Context, dir, project, unit string, startDependencies bool, command []string) ([]agentwire.OutputLine, error)
	// CreateProxyNetwork crée kagu-proxy, le réseau du proxy seul (R-D5-15).
	CreateProxyNetwork(ctx context.Context) ([]agentwire.OutputLine, error)
	// RemoveProxyNetwork le retire, s'il est celui que l'agent a créé.
	RemoveProxyNetwork(ctx context.Context) ([]agentwire.OutputLine, error)
	// CreateServiceNetwork crée le réseau d'un service avec le proxy,
	// interne, sur sa /28 (R-D5-15) ; RemoveServiceNetwork le retire.
	CreateServiceNetwork(ctx context.Context, serviceID, subnet string) ([]agentwire.OutputLine, error)
	RemoveServiceNetwork(ctx context.Context, serviceID string) ([]agentwire.OutputLine, error)
	// LinkProxy et UnlinkProxy relient ou délient le conteneur du proxy
	// (l'unité « proxy » de proxyProject) à un réseau de service.
	LinkProxy(ctx context.Context, network, proxyProject string) ([]agentwire.OutputLine, error)
	UnlinkProxy(ctx context.Context, network, proxyProject string) ([]agentwire.OutputLine, error)
}

// dockerTools est ce que le déploiement de l'agent touche hors du dossier du
// service : Compose, le disque, et ce que la machine laisse faire au compte de
// l'agent.
type dockerTools struct {
	compose composeRunner
	// checks juge la socket de Docker et la racine des services, avant toute
	// écriture.
	checks hostChecks
	// freeBytes rend l'espace libre sous un chemin, même s'il n'existe pas
	// encore.
	freeBytes func(path string) (uint64, error)
	// writeFiles écrit le contenu du dossier du service ; un test le remplace
	// pour faire échouer l'écriture.
	writeFiles func(dir *os.Root, job dockerJob) ([]agentwire.OutputLine, error)
	// Le filet d'une montée de version (service_update.go) : Docker pour juger
	// la santé, l'état de l'agent pour le marqueur, les fenêtres ouvertes, et
	// l'horloge que les tests avancent à la main.
	engine   dockerEngine
	stateDir *os.Root
	watches  *updateWatches
	now      func() time.Time
	pause    func(ctx context.Context, duration time.Duration) error
	// logger note le .env que dotenv refuse, sans aucune valeur.
	logger *slog.Logger
}

// dotenv journalise par logrus (un WARN par variable non définie, sur stderr) :
// l'agent n'a rien à en dire, la sortie reste la sienne.
func init() { logrus.SetOutput(io.Discard) }

func newDockerTools(checks hostChecks, stateDir *os.Root, dockerSocket string, logger *slog.Logger) dockerTools {
	return dockerTools{logger: logger,
		compose: execCompose{path: dockerBinary, environment: composeEnvironment(homeDir(), os.Getenv("DOCKER_CONFIG"))},
		checks:  checks, freeBytes: fsx.FreeBytesUnder, writeFiles: writeServiceFiles,
		engine: engineClient{dockerapi.New(dockerSocket)}, stateDir: stateDir, watches: &updateWatches{}, now: time.Now, pause: sleepContext,
	}
}

// sleepContext attend, ou rend l'erreur du contexte s'il est annulé avant.
func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// dockerJob est un déploiement jugé : tout ce que l'exécution lira de
// l'ordre. La racine vient du fichier de l'agent, jamais de l'ordre, qui ne
// porte que le dossier relatif à elle.
type dockerJob struct {
	params agentwire.DockerParams
	// set : les variables que l'ordre pose dans l'.env (le secret), vide si
	// l'ordre ne change pas l'.env de la machine.
	set map[string]string
	// passwords : les mots de passe des adresses, par utilisateur ; ils ne
	// vivent que le temps de l'ordre, seule leur empreinte s'écrit.
	passwords []agentwire.AddressPassword
	update    bool
	// claimsSeat : le compose réclame la place du proxy ; l'agent l'a jugée
	// permise par la forme de l'ordre, la note de l'agent juge le reste.
	claimsSeat bool
	root       string
	runID      string
	// Les étapes et le rapport que l'exécution remplit, à rendre au serveur.
	trail *deployTrail
}

// readDockerOrder juge l'ordre avant de l'accepter : un ordre mal formé est
// refusé tout de suite. Le secret, s'il y en a un, porte les valeurs de env_change.set.
func readDockerOrder(order judgedOrder, root string, update bool) (dockerJob, *agentwire.ActionResult) {
	bad := &agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonBadOrder}
	params, ok := order.Params.(agentwire.DockerParams)
	if !ok || !isDeployable(params) {
		return dockerJob{}, bad
	}
	// Un service neuf prend le projet Compose de son dossier ; un service
	// déployé avant R-D1-7 garde son dossier à un étage, qui est son projet.
	if !update && params.Project != agentwire.ComposeProjectOf(params.Folder) {
		return dockerJob{}, bad
	}
	claims, allowed := claimsProxySeat(params)
	if !allowed {
		return dockerJob{}, bad
	}
	job := dockerJob{params: params, update: update, claimsSeat: claims, root: root, runID: order.RunID, trail: &deployTrail{}}
	// Préparer n'est que le premier déploiement d'un service pris en main,
	// sans secret : le .env se pose à la main (D1 §3). Rien n'y démarre :
	// ni commande, ni filet, ni route.
	if params.Prepare && (update || params.EnvChange != nil || len(params.PreDeploy) > 0 || params.FirstStart != nil || params.Route != "") {
		return dockerJob{}, bad
	}
	// Le filet se pose sur une montée, avec des bornes que l'agent juge ; sur
	// un premier déploiement, seulement pour juger la santé avant la commande
	// de premier démarrage (R-D2-15) ou avant la route (R-D5-4), qui
	// l'exigent.
	rollback := job.params.Rollback
	judgedFirst := params.FirstStart != nil || params.Route != ""
	if rollback != nil && (!rollback.IsValid() || (!update && !judgedFirst)) {
		return dockerJob{}, bad
	}
	if judgedFirst && rollback == nil {
		return dockerJob{}, bad
	}
	// Les clés du secret sont exactement env_change.set (R-SEC-2) ; chaque nom
	// et chaque valeur est rejugé, l'ordre fût-il signé.
	var secret *agentwire.DockerSecret
	if order.Secret != nil {
		typed, ok := order.Secret.(agentwire.DockerSecret)
		if !ok {
			return dockerJob{}, bad
		}
		secret = &typed
	}
	if !isDockerSecretOf(params, secret) {
		return dockerJob{}, bad
	}
	if secret != nil {
		job.set, job.passwords = secret.Set, secret.Passwords
	}
	return job, nil
}

// isDockerSecretOf : le secret porte ce que l'ordre annonce, rien de plus.
// Les valeurs de env_change.set, s'il en pose (agentwire.CheckEnvChange) ;
// des mots de passe, s'ils sont annoncés, pour les utilisateurs des adresses
// d'un ordre qui porte une route (agentwire.CheckPasswords). Un secret qui
// ne porte rien est refusé.
func isDockerSecretOf(params agentwire.DockerParams, secret *agentwire.DockerSecret) bool {
	if secret == nil {
		return agentwire.CheckEnvChange(params.EnvChange, nil) && !params.PasswordsSent
	}
	var values *agentwire.DockerSecret
	if secret.Set != nil {
		values = &agentwire.DockerSecret{Set: secret.Set}
	}
	if !agentwire.CheckEnvChange(params.EnvChange, values) {
		return false
	}
	if !params.PasswordsSent {
		return len(secret.Passwords) == 0 && values != nil
	}
	return params.Route != "" && agentwire.CheckPasswords(secret.Passwords, params.Addresses) == nil
}

// isDeployable : le dossier et les noms d'unité servent de noms de dossier,
// l'agent les rejuge, avec le projet Compose ; le compose est du texte de la
// taille d'un ordre, et exactement celui que le serveur rend de l'annuaire
// (agentwire.CheckCompose) : un ordre signé ne fait pas monter autre chose
// que ses dossiers sous data/ et, en lecture seule, les fichiers déclarés de
// sa liste, chacun d'un contenu dont l'empreinte est recalculée
// (agentwire.CheckFiles). Sa route est celle que ses adresses rendent
// (agentwire.CheckOrderRoute).
func isDeployable(params agentwire.DockerParams) bool {
	if !agentwire.IsComposeProject(params.Project) || !agentwire.IsServiceFolder(params.Folder) {
		return false
	}
	if params.Compose == "" || len(params.Compose) > agentwire.MaxComposeBytes || !agentwire.IsTextWithoutNul(params.Compose) {
		return false
	}
	if len(params.DataDirs) > agentwire.MaxDataDirs {
		return false
	}
	seen := map[string]bool{}
	for _, name := range params.DataDirs {
		if !agentwire.IsDataDirName(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	if agentwire.CheckFiles(params.Files) != nil {
		return false
	}
	if agentwire.CheckCompose(params.Compose, params.Project, params.ServiceID, params.DataDirs, params.Files) != nil {
		return false
	}
	return agentwire.CheckOrderCommands(params) == nil && agentwire.CheckOrderRoute(params) == nil &&
		agentwire.CheckOrderProxySubnet(params) == nil
}

// deployService écrit le dossier du service sous la racine de l'agent, puis
// lance Compose. Dans l'ordre : la racine (rien n'y est à moi tant qu'elle
// n'est ni vide ni marquée), le dossier du service (il n'existe pas pour un
// déploiement, il existe pour un redéploiement), les prérequis, les écritures,
// Compose. Les refus d'avant les écritures ne laissent rien derrière eux ; un
// échec entre la création du dossier et Compose le retire.
func (t dockerTools) deployService(ctx context.Context, job dockerJob) (output []agentwire.OutputLine, window *healthWindow, err error) {
	if !agentpolicy.ValidCapabilityPath(job.root) {
		return nil, nil, failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("services root %q is not a clean absolute path", job.root))
	}
	// Avant tout : le compte de l'agent a-t-il la socket et la racine ? Sinon
	// rien n'est ouvert ni écrit, et la raison se lit sur le run.
	if err := t.checkAccount(ctx, job.root); err != nil {
		return nil, nil, err
	}
	base, err := judgeRoot(job.root)
	if err != nil {
		return nil, nil, err
	}
	if base != nil {
		defer base.Close()
	}
	prepared, refused, err := judgeServiceDir(base, &job)
	if err != nil {
		return refused, nil, err
	}
	if err := t.refuseReservedHost(job); err != nil {
		return nil, nil, err
	}
	summary, err := t.checkPrerequisites(ctx, job.root)
	if err != nil {
		return summary, nil, err
	}
	if base == nil {
		if base, err = createRoot(job.root); err != nil {
			return summary, nil, err
		}
		defer base.Close()
	}
	if err := ensureWitness(base); err != nil {
		return summary, nil, err
	}
	if job.claimsSeat {
		created, err := t.holdProxySeat(ctx, job.params.ServiceID, job.params.Folder)
		summary = append(summary, created...)
		if err != nil {
			return summary, nil, err
		}
	}
	// Le réseau du service avec le proxy existe avant up, qui le rejoint
	// (external). Un dossier préparé ne lance rien : le déploiement qui le suit crée le réseau.
	if job.params.ProxySubnet != "" && !job.params.Prepare {
		created, err := t.compose.CreateServiceNetwork(ctx, job.params.ServiceID, job.params.ProxySubnet)
		summary = append(summary, created...)
		if err != nil {
			return summary, nil, refuseWith(agentwire.ReasonComposeFailed, err)
		}
	}
	stages := sealStages
	// Un dossier préparé (prise en main) porte déjà les données copiées : un
	// échec ne le retire jamais.
	if !job.update && !prepared {
		stages = createStages
		// Un échec avant Compose retire le dossier du service, pour que le
		// déploiement suivant ne se heurte pas à lui.
		defer func() {
			if err != nil && !isComposeFailure(err) {
				_ = removeServiceDir(base, job.params.Folder)
			}
		}()
	}
	dir, err := serviceDir(base, job.params.Folder, stages)
	if err != nil {
		return summary, nil, err
	}
	if dir == nil {
		return summary, nil, failWith(agentwire.ReasonServiceDirMissing, fmt.Errorf("%s vanished", job.params.Folder))
	}
	defer dir.Close()
	if job.params.Rollback != nil {
		return t.safeUpdate(ctx, dir, job, summary)
	}
	output, err = t.writeAndUp(ctx, dir, job, summary)
	return output, nil, err
}

// checkAccount refuse un ordre que le compte de l'agent ne peut pas exercer :
// la socket de Docker lui est fermée (docker_denied), le programme manque
// (docker_missing), la racine des services n'est pas à lui (path_denied) ou
// l'unité ne l'ouvre pas (path_unwritable). Les mêmes questions que le rapport
// des droits indisponibles.
func (t dockerTools) checkAccount(ctx context.Context, root string) error {
	if reason := t.checks.docker(ctx); reason != "" {
		return refuseWith(reason, errors.New("docker is not usable by the agent account"))
	}
	if reason := t.checks.writable(root); reason != "" {
		return refuseWith(reason, fmt.Errorf("%s cannot be written by the agent account", root))
	}
	return nil
}

// judgeRoot ouvre la racine : nil si elle n'existe pas encore (elle sera
// créée), refusée si elle existe, n'est pas vide et ne porte pas le témoin.
func judgeRoot(root string) (*os.Root, error) {
	base, err := os.OpenRoot(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	entries, err := fs.ReadDir(base.FS(), ".")
	if err != nil {
		_ = base.Close()
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	if len(entries) > 0 && !hasWitness(base) {
		_ = base.Close()
		return nil, failWith(agentwire.ReasonRootNotOurs, fmt.Errorf("%s is not empty and holds no %s", root, brand.WorkspaceMarker))
	}
	return base, nil
}

// hasWitness : le fichier témoin que l'agent pose à la création de la racine.
func hasWitness(base *os.Root) bool {
	info, err := base.Lstat(brand.WorkspaceMarker)
	return err == nil && info.Mode().IsRegular()
}

// createRoot crée la racine, en 0755 : les dossiers dessous sont lisibles de
// tous, c'est l'.env qui est privé.
func createRoot(root string) (*os.Root, error) {
	if err := os.MkdirAll(root, openDirMode); err != nil { // #nosec G301 G304 G703 -- la racine est celle de la politique (d'identity.json sur une machine d'avant elle), jugée par ValidCapabilityPath, jamais celle d'un ordre ; 0755 voulu : les dossiers des services sont lisibles.
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	return base, nil
}

// judgeServiceDir : un déploiement veut un dossier neuf, ou le dossier que
// l'agent a lui-même préparé (prepared, prise en main) ; un redéploiement le
// dossier de son déploiement. Il juge aussi les secrets à tirer (judgeSecrets)
// et les noms que les fichiers citent (judgeFileRefs) :
// ce qu'ils disent de refus part dans refused, rien n'est écrit.
func judgeServiceDir(base *os.Root, job *dockerJob) (prepared bool, refused []agentwire.OutputLine, err error) {
	folder := job.params.Folder
	var dir *os.Root
	if base != nil {
		if dir, err = serviceDir(base, folder, openStages); err != nil {
			return false, nil, err
		}
	}
	if dir == nil {
		if job.update {
			return false, nil, failWith(agentwire.ReasonServiceDirMissing, fmt.Errorf("%s does not exist", folder))
		}
		if refused, err = judgeSecrets(nil, job, false); err != nil {
			return false, refused, err
		}
		refused, err = judgeFileRefs(nil, *job)
		return false, refused, err
	}
	defer dir.Close()
	if !job.update && !isPreparedByUs(dir, job.params.ServiceID) {
		return false, nil, failWith(agentwire.ReasonServiceDirExists, fmt.Errorf("%s already exists", folder))
	}
	dataFull, err := judgeDataDirs(dir, *job)
	if err != nil {
		return !job.update, nil, err
	}
	if refused, err = judgeSecrets(dir, job, dataFull); err != nil {
		return !job.update, refused, err
	}
	if refused, err = judgeFileRefs(dir, *job); err != nil {
		return !job.update, refused, err
	}
	return !job.update, nil, judgeConfFiles(dir, *job)
}

// isPreparedByUs : le dossier porte le témoin que l'agent pose en le
// préparant (S-1, S-2), un fichier ordinaire à lui, jamais un lien, et dont
// le contenu est l'identifiant du service de l'ordre : un dossier préparé
// pour un autre service (rendu depuis par service.unadopt) ne s'ouvre pas.
func isPreparedByUs(dir *os.Root, serviceID string) bool {
	info, err := dir.Lstat(brand.PreparedMarker)
	if err != nil || !info.Mode().IsRegular() || serviceID == "" || info.Size() != int64(len(serviceID)) {
		return false
	}
	owner, err := ownerOf(info, brand.PreparedMarker)
	if err != nil || owner != uint32(os.Geteuid()) { // #nosec G115 -- un uid Linux tient dans 32 bits.
		return false
	}
	content, err := dir.ReadFile(brand.PreparedMarker)
	return err == nil && string(content) == serviceID
}

// stageAction dit ce que serviceDir fait de chaque étage du dossier.
type stageAction int

const (
	// openStages ouvre le dossier tel qu'il est.
	openStages stageAction = iota
	// sealStages remet chaque étage en 0700 (R-D1-14) : un dossier posé en
	// 0755 par une version d'avant se referme. Lui seul, jamais son contenu :
	// l'application règle les droits de ses fichiers.
	sealStages
	// createStages fait comme sealStages, et crée d'abord les étages absents.
	createStages
)

// serviceDir ouvre le dossier d'un service sous la racine, un étage après
// l'autre (le projet, puis le service) : os.Root suit un lien qui reste sous
// la racine, chaque étage se juge donc par Lstat avant d'être ouvert. Il rend
// nil, sans erreur, si un étage manque et que stages ne le crée pas.
func serviceDir(base *os.Root, folder string, stages stageAction) (*os.Root, error) {
	parent := base
	for _, stage := range strings.Split(folder, agentwire.FolderSeparator) {
		dir, err := openStage(parent, stage, stages)
		if parent != base {
			_ = parent.Close()
		}
		if dir == nil || err != nil {
			return nil, err
		}
		parent = dir
	}
	return parent, nil
}

// openStage juge un étage dans son parent, le crée ou le referme selon
// stages, puis l'ouvre ; nil s'il manque et reste absent.
func openStage(parent *os.Root, stage string, stages stageAction) (*os.Root, error) {
	exists, err := judgeDirEntry(parent, stage)
	if err != nil {
		return nil, err
	}
	if !exists && stages != createStages {
		return nil, nil
	}
	if !exists {
		if err := parent.Mkdir(stage, serviceDirMode); err != nil {
			return nil, failWith(agentwire.ReasonPathUnwritable, err)
		}
	}
	// Le Chmod suit aussi le Mkdir, que l'umask a pu ouvrir moins.
	if stages != openStages {
		if err := parent.Chmod(stage, serviceDirMode); err != nil {
			return nil, failWith(agentwire.ReasonPathUnwritable, err)
		}
	}
	dir, err := parent.OpenRoot(stage)
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	return dir, nil
}

// removeServiceDir retire le dossier d'un service par son parent ouvert
// étage par étage, jamais celui du projet, qui peut porter d'autres services.
// Un parent absent : rien à retirer.
func removeServiceDir(base *os.Root, folder string) error {
	project := path.Dir(folder)
	if project == "." {
		return base.RemoveAll(folder)
	}
	parent, err := serviceDir(base, project, openStages)
	if parent == nil || err != nil {
		return err
	}
	defer parent.Close()
	return parent.RemoveAll(path.Base(folder))
}

// judgeDirEntry juge un dossier attendu dans dir, sans suivre de lien :
// exists faux s'il manque ; un lien symbolique ou un fichier à sa place est
// refusé.
func judgeDirEntry(dir *os.Root, name string) (exists bool, err error) {
	info, err := dir.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, failWith(agentwire.ReasonPathUnwritable, err)
	case info.Mode()&fs.ModeSymlink != 0:
		return false, failWith(agentwire.ReasonPathOutsideRight, fmt.Errorf("%s is a symbolic link", name))
	case !info.IsDir():
		return false, failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("%s is not a directory", name))
	}
	return true, nil
}

// judgeDataDirs lit, avant toute écriture, les dossiers de données d'un
// service déjà déployé : un lien symbolique à leur place refuse le
// redéploiement, plutôt que de le voir échouer à moitié. full dit si l'un des
// dossiers de l'ordre (data/<unité>) a déjà une entrée : la base y garde ce
// qu'on lui a donné (R-D3-5).
func judgeDataDirs(dir *os.Root, job dockerJob) (full bool, err error) {
	if len(job.params.DataDirs) == 0 {
		return false, nil
	}
	for _, name := range append([]string{dataDirName}, prefixed(dataDirName, job.params.DataDirs)...) {
		exists, err := judgeDirEntry(dir, name)
		if err != nil {
			return false, err
		}
		if exists && name != dataDirName {
			filled, err := hasEntry(dir, name)
			if err != nil {
				return false, failWith(agentwire.ReasonPathUnwritable, err)
			}
			full = full || filled
		}
	}
	return full, nil
}

// hasEntry dit si le dossier name de dir a au moins une entrée.
func hasEntry(dir *os.Root, name string) (bool, error) {
	folder, err := dir.Open(name)
	if err != nil {
		return false, err
	}
	defer folder.Close()
	entries, err := folder.ReadDir(1)
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	return len(entries) > 0, err
}

func prefixed(dir string, names []string) []string {
	joined := make([]string, 0, len(names))
	for _, name := range names {
		joined = append(joined, path.Join(dir, name))
	}
	return joined
}

// checkPrerequisites : Docker, une version de Compose qui sait ce que le
// fichier dit, de la place. Ni le processeur ni la mémoire ne se vérifient.
// Il rend la ligne de version, que le résultat garde.
func (t dockerTools) checkPrerequisites(ctx context.Context, root string) ([]agentwire.OutputLine, error) {
	versionCtx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	version, err := t.compose.Version(versionCtx)
	if errors.Is(err, errDockerMissing) {
		return nil, failWith(agentwire.ReasonDockerMissing, err)
	}
	if err != nil {
		// docker est là, mais pas son greffon compose (ou il ne répond pas).
		return nil, failWith(agentwire.ReasonComposeTooOld, err)
	}
	summary := []agentwire.OutputLine{stdout("compose " + version)}
	if !isComposeNewEnough(version) {
		return summary, failWith(agentwire.ReasonComposeTooOld, fmt.Errorf("compose %s is older than %d.%d.%d", version, minComposeVersion[0], minComposeVersion[1], minComposeVersion[2]))
	}
	free, err := t.freeBytes(root)
	if err != nil {
		return summary, failWith(agentwire.ReasonPathUnwritable, err)
	}
	if free < agentwire.MinFreeDiskBytes {
		return summary, failWith(agentwire.ReasonDiskFull, fmt.Errorf("%d bytes free under %s", free, root))
	}
	return summary, nil
}

func isComposeNewEnough(version string) bool {
	match := composeVersionPattern.FindStringSubmatch(strings.TrimSpace(version))
	if match == nil {
		return false
	}
	for index, minimum := range minComposeVersion {
		number, err := strconv.Atoi(match[index+1])
		if err != nil {
			return false
		}
		if number != minimum {
			return number > minimum
		}
	}
	return true
}

// writeAndUp écrit le dossier du service, ouvert par deployService, lance
// les commandes d'avant puis Compose. Rien ne juge la santé : l'étape est
// sautée. Une commande ratée arrête avant up ; au premier déploiement,
// deployService retire alors le dossier.
func (t dockerTools) writeAndUp(ctx context.Context, dir *os.Root, job dockerJob, summary []agentwire.OutputLine) ([]agentwire.OutputLine, error) {
	written, err := t.writeFiles(dir, job)
	summary = append(summary, written...)
	job.trail.tick(step.DeployFiles, stepStateOf(err), t.now())
	if err != nil {
		return summary, err
	}
	if job.params.Prepare {
		return summary, markPrepared(dir, job.params.ServiceID)
	}
	ran, err := t.runPreDeploy(ctx, dir, job)
	if err != nil {
		return withLastLines(summary, ran), err
	}
	env := envOf(dir)
	lines, upErr := t.compose.Up(ctx, path.Join(job.root, job.params.Folder), job.params.Project)
	// Compose a tourné dans le dossier : il n'est plus « préparé », c'est le
	// sien. Un témoin qui ne part pas laisserait un redéploiement le prendre
	// pour un dossier neuf, rien de plus : l'échec ne compte pas.
	_ = dir.Remove(brand.PreparedMarker)
	t.noteUp(ctx, job.trail, job.params.Project, env, upErr)
	// Compose cite parfois une ligne de l'.env (une erreur de syntaxe) : ses
	// valeurs sont masquées avant de partir au serveur.
	lines = redactLines(lines, envSecrets(env, t.logger), redactedText)
	output := append(summary, lines[max(len(lines)-(agentwire.MaxOutputLines-len(summary)), 0):]...)
	if upErr != nil {
		return output, failWith(agentwire.ReasonComposeFailed, upErr)
	}
	job.trail.tick(step.DeployHealth, step.StateSkipped, t.now())
	// Sans filet, l'ordre n'a pas de route (readDockerOrder) : celle d'une
	// version d'avant se retire, il n'y a pas de santé à attendre pour cela.
	return withLastLines(output, t.settleRoute(ctx, job.root, job.params.ServiceID, nil, "", nil)), nil
}

// markPrepared pose le témoin d'un dossier préparé : rien n'est lancé, le
// « Démarrer » du même service l'accepte (judgeServiceDir) : le témoin porte
// l'identifiant du service.
func markPrepared(dir *os.Root, serviceID string) error {
	if err := fsx.WriteAtomic(dir, brand.PreparedMarker, []byte(serviceID), composeFileMode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	return nil
}

func isComposeFailure(err error) bool {
	var failed *orderError
	return errors.As(err, &failed) && failed.reason == agentwire.ReasonComposeFailed
}

// ensureWitness pose le fichier témoin si la racine n'en a pas : une racine
// vide ou neuve devient la nôtre.
func ensureWitness(base *os.Root) error {
	if hasWitness(base) {
		return nil
	}
	if err := fsx.WriteAtomic(base, brand.WorkspaceMarker, nil, composeFileMode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	return nil
}

// writeServiceFiles écrit, dans le dossier du service, le compose.yml (0644),
// l'.env fusionné s'il change (0600), les dossiers de données (0755), le dossier
// des routes du proxy (ensureRoutesDir) et les fichiers déclarés sous conf/
// (writeConfFiles). Chaque
// fichier est écrit à côté puis renommé : un lecteur voit l'ancien ou le
// nouveau, jamais la moitié.
func writeServiceFiles(dir *os.Root, job dockerJob) ([]agentwire.OutputLine, error) {
	var written []agentwire.OutputLine
	if err := fsx.WriteAtomic(dir, composeFileName, []byte(job.params.Compose), composeFileMode); err != nil {
		return written, failWith(agentwire.ReasonPathUnwritable, err)
	}
	written = append(written, stdout("written "+composeFileName))
	if len(job.set) > 0 {
		if err := mergeEnvFile(dir, job.set); err != nil {
			return written, err
		}
		written = append(written, stdout("written "+envFileName))
	}
	if len(job.params.DataDirs) > 0 {
		if err := ensureDir(dir, dataDirName, openDirMode); err != nil {
			return written, err
		}
		for _, name := range prefixed(dataDirName, job.params.DataDirs) {
			if err := ensureDir(dir, name, openDirMode); err != nil {
				return written, err
			}
		}
		written = append(written, stdout("data "+strings.Join(job.params.DataDirs, " ")))
	}
	if job.claimsSeat {
		if err := ensureRoutesDir(dir); err != nil {
			return written, err
		}
	}
	// Après la fusion : les valeurs sont celles que Compose va lire.
	files, err := filledFiles(dir, job.params.Files)
	if err != nil {
		return written, err
	}
	digests, err := writeConfFiles(dir, files)
	if err != nil {
		return written, err
	}
	if len(job.params.Files) > 0 {
		job.trail.Report.Files = digests
		written = append(written, stdout("conf "+strconv.Itoa(len(job.params.Files))))
	}
	return written, nil
}

// ensureDir crée un dossier en mode s'il manque. Un dossier qui existe garde
// son mode et son propriétaire (l'UID du conteneur le règle à la main) ; un
// lien symbolique ou un fichier à sa place est refusé.
func ensureDir(dir *os.Root, name string, mode fs.FileMode) error {
	exists, err := judgeDirEntry(dir, name)
	if exists || err != nil {
		return err
	}
	if err := dir.Mkdir(name, mode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	if err := dir.Chmod(name, mode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	return nil
}

// Le masquage de l'.env dans la sortie de Compose. Une valeur plus courte que
// minSecretBytes ne se masque pas : « true » ou « 8080 » effaceraient la
// moitié de la sortie, et ne sont pas des secrets.
const (
	minSecretBytes = 6
	redactedText   = "[.env]"
	// Un .env relu sur la machine pour le masquage : la taille d'un secret
	// d'ordre, avec de la marge.
	maxEnvReadBytes = 2 * agentwire.MaxSecretBytes
)

// envOf rend l'.env que Compose lit : celui de la machine, fusionné par
// l'ordre s'il en change. Vide s'il n'y en a pas, ou s'il ne se lit pas comme
// un fichier ordinaire de taille raisonnable.
func envOf(dir *os.Root) string {
	info, err := dir.Lstat(envFileName)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxEnvReadBytes {
		return ""
	}
	content, err := dir.ReadFile(envFileName)
	if err != nil {
		return ""
	}
	return string(content)
}

// envSecrets rend les valeurs d'un .env, les plus longues d'abord. Compose les
// lit avec la bibliothèque dotenv, l'agent aussi : la valeur est celle que
// Compose voit (commentaire coupé, guillemets ôtés, ${A} interpolé). Une valeur
// sur plusieurs lignes compte entière et ligne par ligne, car la sortie de
// Compose les cite séparément. Chaque valeur d'au moins minSecretBytes se
// masque aussi en URL, en base64 et citée comme Compose la cite (%q).
//
// Si dotenv refuse le fichier, Compose le refusera aussi en citant ses lignes :
// la lecture prudente masque tout ce qui suit le « = » de chaque ligne.
func envSecrets(env string, logger *slog.Logger) []string {
	var secrets []string
	add := func(value string) {
		if len(value) < minSecretBytes {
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
	var values []string
	parsed, err := envEntries(env)
	if err != nil {
		logger.Warn("env file refused by the dotenv reader, masking every value on a cautious read")
		values = cautiousEnvValues(env)
	}
	for _, value := range parsed {
		values = append(values, value)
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

// envEntries lit un .env comme Compose le lit, avec sa bibliothèque dotenv :
// la seule lecture d'un .env de l'agent. Le masque (envSecrets) en prend les
// valeurs, le rapport d'un déploiement les noms (envNamesOf), la fusion d'un
// changement (envStatements) le découpage.
func envEntries(env string) (map[string]string, error) {
	// L'agent n'a pas l'environnement de l'opérateur : rien n'en sort.
	noEnvironment := func(string) (string, bool) { return "", false }
	return readDotenv(env, noEnvironment)
}

func readDotenv(env string, lookup dotenv.LookupFn) (map[string]string, error) {
	return dotenv.UnmarshalBytesWithLookup([]byte(env), lookup)
}

// quotedWithoutQuotes rend la valeur comme Compose la cite dans ses erreurs
// (%q), sans les guillemets extérieurs.
func quotedWithoutQuotes(value string) string {
	quoted := strconv.Quote(value)
	return quoted[1 : len(quoted)-1]
}

// cautiousEnvValues lit un .env que dotenv refuse : tout ce qui suit le
// premier « = » de chaque ligne, brut (rien n'est coupé comme commentaire), avec
// et sans guillemets. Une ligne sans « = » compte entière, Compose la cite
// dans son erreur.
func cautiousEnvValues(env string) []string {
	var values []string
	for line := range strings.Lines(env) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if _, after, found := strings.Cut(line, "="); found {
			line = strings.TrimSpace(after)
		}
		values = append(values, line, strings.Trim(line, `"'`))
	}
	return values
}

// redactText remplace chaque secret par marker dans une ligne de texte : la
// seule définition du masquage, pour la sortie de Compose comme pour le
// journal d'une montée revenue en arrière.
func redactText(text string, secrets []string, marker string) string {
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, marker)
	}
	return text
}

// redactLines remplace chaque secret (une valeur de l'.env, un mot de passe
// restic) par marker dans la sortie.
func redactLines(lines []agentwire.OutputLine, secrets []string, marker string) []agentwire.OutputLine {
	if len(secrets) == 0 {
		return lines
	}
	redacted := make([]agentwire.OutputLine, 0, len(lines))
	for _, line := range lines {
		line.Line = redactText(line.Line, secrets, marker)
		redacted = append(redacted, line)
	}
	return redacted
}

// dockerResultOf rend ce que le serveur lira d'un déploiement fini, ses
// étapes et sa section deploy comprises. Ce que l'agent a refusé avant
// d'écrire est « refusé » (rien n'a changé) ; Compose qui échoue, ou une
// écriture qui manque, est « échoué ».
func dockerResultOf(runID string, output []agentwire.OutputLine, trail deployTrail, err error) agentwire.ActionResult {
	result := resultOf(runID, output, err)
	result.Steps = trail.Steps
	if !trail.Report.IsEmpty() {
		result.Deploy = &trail.Report
	}
	var failed *orderError
	if errors.As(err, &failed) {
		result.Journal = failed.journal
	}
	if result.State == agentwire.ActionFailed && (isRefusedBeforeWriting(result.Reason) || isUntouched(err)) {
		result.State = agentwire.ActionRefused
	}
	return result
}

// isUntouched : l'échec dit lui-même que rien n'a été écrit (refuseWith). C'est
// le cas de path_unwritable jugé avant toute écriture, que le même mot, venu
// d'une écriture ratée, ne doit pas faire passer pour un refus.
func isUntouched(err error) bool {
	var failed *orderError
	return errors.As(err, &failed) && failed.untouched
}

func isRefusedBeforeWriting(reason string) bool {
	switch reason {
	case agentwire.ReasonServiceDirExists, agentwire.ReasonServiceDirMissing, agentwire.ReasonRootNotOurs,
		agentwire.ReasonDockerMissing, agentwire.ReasonComposeTooOld, agentwire.ReasonDiskFull,
		agentwire.ReasonPathOutsideRight, agentwire.ReasonSecretWouldOrphanData, agentwire.ReasonVariableMissing, agentwire.ReasonFileFilledTooLarge:
		return true
	}
	return false
}

// execCompose lance le vrai Docker.
type execCompose struct {
	path string
	// L'environnement de Compose (composeEnvironment).
	environment []string
}

// env rend l'environnement de Compose. Un environnement jamais fixé n'est pas
// celui de l'agent (exec hérite d'un Env nul) : il tombe sur le minimum, sans HOME.
func (c execCompose) env() []string {
	if c.environment == nil {
		return composeEnvironment("", "")
	}
	return c.environment
}

func (c execCompose) Version(ctx context.Context) (string, error) {
	// bounded: le programme est une constante de l'agent, les arguments sont fixes.
	command := exec.CommandContext(ctx, c.path, "compose", "version", "--short") // #nosec G204 -- bounded: chemin constant, arguments constants.
	command.Env = c.env()
	var out bytes.Buffer
	command.Stdout = &out
	if err := command.Run(); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			return "", errDockerMissing
		}
		return "", fmt.Errorf("docker compose version: %w", err)
	}
	return strings.TrimSpace(out.String()), nil
}

func (c execCompose) Up(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error) {
	return c.project(ctx, dir, project, "up", "-d", "--remove-orphans", "--pull", "missing")
}

func (c execCompose) Stop(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error) {
	return c.project(ctx, dir, project, "stop")
}

func (c execCompose) Start(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error) {
	return c.project(ctx, dir, project, "start")
}

// Run lance « docker compose run --rm -T [--no-deps] <unité> <arguments> » :
// après l'unité, Compose ne lit plus d'option (tout est la commande du
// conteneur), et rien n'est interprété par un shell de l'hôte. Sans
// --no-deps, Compose recrée une dépendance dont l'image a changé avant la
// commande, et elle le reste si la commande échoue (ARB-102). Le conteneur
// jetable porte le label « oneoff » : le jugement de la santé ne le voit pas
// (projectContainers). bounded: l'unité est une unité du compose
// (CheckOrderCommands), la commande une liste jugée (IsUnitCommand).
func (c execCompose) Run(ctx context.Context, dir, project, unit string, startDependencies bool, command []string) ([]agentwire.OutputLine, error) {
	gesture := []string{"run", "--rm", "-T"}
	if !startDependencies {
		gesture = append(gesture, "--no-deps")
	}
	return c.project(ctx, dir, project, slices.Concat(gesture, []string{unit}, command)...)
}

// Down sans -v ni --rmi : les volumes nommés et les images restent, comme
// data/, conf/ et l'.env du dossier (R-VIE-6).
func (c execCompose) Down(ctx context.Context, dir, project string) ([]agentwire.OutputLine, error) {
	return c.project(ctx, dir, project, "down", "--remove-orphans")
}

// project lance un geste de Compose sur le projet d'un dossier.
func (c execCompose) project(ctx context.Context, dir, project string, gesture ...string) ([]agentwire.OutputLine, error) {
	// bounded: le programme est une constante de l'agent ; dir est
	// <racine du fichier de l'agent>/<dossier>, le dossier rejugé par
	// IsServiceFolder et le projet par IsComposeProject (ni l'un ni l'autre ne
	// commence par « - ») ; le geste est une constante de l'agent. -p fixe le
	// nom du projet : un COMPOSE_PROJECT_NAME de l'.env ne fait pas viser (ni
	// --remove-orphans nettoyer) un autre projet. L'.env et le compose sont
	// des fichiers, jamais des arguments.
	arguments := append([]string{"compose", "--project-directory", dir, "-f", path.Join(dir, composeFileName), "-p", project}, gesture...)
	return c.run(ctx, "docker compose "+gesture[0], arguments)
}

// EraseAsRoot lance le conteneur jetable de la purge (D1 §11) : l'image fixée
// par empreinte, sans réseau, avec dir pour seul montage. find -xdev ne
// traverse pas un système de fichiers monté dans le dossier : la purge
// échoue alors, rien hors du dossier ne bouge (ARB-50). --mount refuse une
// source absente, là où -v la créerait. dir est la racine de l'agent
// (ValidCapabilityPath) et un dossier jugé : ni virgule ni guillemet ne
// changent la spécification du montage.
func (c execCompose) EraseAsRoot(ctx context.Context, dir string) ([]agentwire.OutputLine, error) {
	arguments := []string{"run", "--rm", "--network", "none", "--mount", "type=bind,source=" + dir + ",target=" + purgeMount,
		purgeImage, "find", purgeMount, "-xdev", "-mindepth", "1", "-delete"}
	return c.run(ctx, "docker run "+purgeImage, arguments)
}

// run lance le programme de Docker, borné par composeUpTimeout, et garde la
// fin de sa sortie.
func (c execCompose) run(ctx context.Context, what string, arguments []string) ([]agentwire.OutputLine, error) {
	ctx, cancel := context.WithTimeout(ctx, composeUpTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, c.path, arguments...) // #nosec G204 -- bounded: chemin constant, arguments jugés par les appelants.
	command.Env = c.env()
	command.WaitDelay = 5 * time.Second
	tail := newLineTail(composeTailLines)
	command.Stdout = tail.writer("stdout")
	command.Stderr = tail.writer("stderr")
	err := command.Run()
	tail.flush()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%s: %w", what, ctx.Err())
	}
	return tail.lines(), err
}

// lineTail garde les dernières lignes de deux flux, dans l'ordre où elles
// arrivent : la fin d'une sortie de Compose dit pourquoi il a échoué.
type lineTail struct {
	mu    sync.Mutex
	max   int
	kept  []agentwire.OutputLine
	parts []*tailWriter
}

func newLineTail(max int) *lineTail {
	return &lineTail{max: max}
}

func (t *lineTail) writer(stream string) *tailWriter {
	w := &tailWriter{tail: t, stream: stream}
	t.parts = append(t.parts, w)
	return w
}

// flush pousse les lignes que le dernier octet n'a pas terminées.
func (t *lineTail) flush() {
	for _, w := range t.parts {
		w.flush()
	}
}

func (t *lineTail) lines() []agentwire.OutputLine {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]agentwire.OutputLine(nil), t.kept...)
}

func (t *lineTail) push(stream, line string) {
	line = cleanLine(line)
	if line == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.kept = append(t.kept, agentwire.OutputLine{Stream: stream, Line: line})
	if len(t.kept) > t.max {
		t.kept = append(t.kept[:0], t.kept[len(t.kept)-t.max:]...)
	}
}

// tailWriter découpe un flux en lignes (le retour chariot des barres de
// progression en est un aussi) ; une ligne trop longue part en morceaux.
type tailWriter struct {
	tail    *lineTail
	stream  string
	partial []byte
}

func (w *tailWriter) Write(data []byte) (int, error) {
	for _, b := range data {
		if b == '\n' || b == '\r' {
			w.flush()
			continue
		}
		w.partial = append(w.partial, b)
		if len(w.partial) >= agentwire.MaxOutputLineBytes {
			w.flush()
		}
	}
	return len(data), nil
}

func (w *tailWriter) flush() {
	if len(w.partial) == 0 {
		return
	}
	w.tail.push(w.stream, string(w.partial))
	w.partial = w.partial[:0]
}

// cleanLine rend une ligne que le serveur acceptera : de l'UTF-8 valide, sans
// caractère de contrôle, d'au plus MaxOutputLineBytes octets.
func cleanLine(line string) string {
	line = strings.ToValidUTF8(line, "�")
	line = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' || r == 0x7f {
			return ' '
		}
		return r
	}, line)
	line = strings.TrimSpace(line)
	if len(line) <= agentwire.MaxOutputLineBytes {
		return line
	}
	// Couper entre deux octets d'un même caractère rendrait la ligne invalide.
	cut := agentwire.MaxOutputLineBytes
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut]
}
