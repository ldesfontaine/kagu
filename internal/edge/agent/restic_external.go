package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La destination externe (droit restic.produce) : par destination, un dossier
// external/<id>/ de l'état restic (0700). Les identifiants de CETTE machine et le
// mot de passe de son dépôt, reçus dans le secret signé de
// restic.external.provision, y vivent chacun dans un fichier 0600 ; l'état
// (adresse, seau, chemin) n'a rien de secret et s'écrit en dernier : sans lui,
// la destination n'est pas mise à disposition. Rien de ce dossier ne quitte la
// machine. restic ne lit la clé d'accès et la clé secrète que dans son
// environnement : elles n'y passent que pour le processus fils (R-E3-5).
const (
	externalDir              = "external"
	externalStateFile        = "state.json"
	externalAccessKeyFile    = "access-key"
	externalSecretKeyFile    = "secret-key" // #nosec G101 -- un nom de fichier, pas une valeur.
	externalRepoPasswordFile = "repo-password"
	externalCacheDir         = "cache"
	maxExternalStateBytes    = 4 << 10
	// Provision, rétention et vérification tiennent sous MaxRunDuration (une heure).
	resticProvisionTimeout = 10 * time.Minute

	// Le plancher de la rétention externe (Q-T09-06-2, décision de Lucas) :
	// jamais moins des trois derniers instantanés, quoi que le serveur demande.
	// Une constante de l'agent : aucun fichier, aucun ordre ne l'abaisse, un
	// serveur pris ne vide donc pas un dépôt par une rétention de un.
	externalKeepLastFloor = 3
)

// externalState est ce que restic.external.provision a posé : rien de secret.
type externalState struct {
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint"`
	Bucket   string `json:"bucket"`
	Region   string `json:"region"`
	RepoPath string `json:"repo_path"`
}

// externalRepository est ce qu'une commande restic lit d'une destination :
// l'adresse avec les identifiants, et les chemins des fichiers qu'elle lit
// elle-même.
type externalRepository struct {
	s3           restic.S3Repository
	passwordFile string
	cacheDir     string
	// secrets sont les trois valeurs à masquer dans toute sortie.
	secrets []string
}

// openExternalDir ouvre (et crée) external/<id>/ ; l'identifiant est jugé par
// agentwire.IsDestinationID, un seul segment sans point.
func (s *resticSource) openExternalDir(id string) (*os.Root, error) {
	if !agentwire.IsDestinationID(id) {
		return nil, errors.New("restic destination id invalid")
	}
	return s.openStateSubdir(externalDir, id)
}

// isExternalProvisioned dit si la source a reçu les identifiants de cette
// destination : sans eux, elle ne sauvegarde pas.
func (s *resticSource) isExternalProvisioned(id string) bool {
	_, err := s.loadExternal(id)
	return err == nil
}

// loadExternal relit la destination : son état et ses trois secrets, que les
// fichiers privés seuls rendent. Un fichier lisible d'autres comptes, ou hors
// forme, est refusé.
func (s *resticSource) loadExternal(id string) (externalRepository, error) {
	dir, err := s.openExternalDir(id)
	if err != nil {
		return externalRepository{}, err
	}
	defer dir.Close()
	content, err := fsx.ReadPrivate(dir, externalStateFile, maxExternalStateBytes)
	if err != nil {
		return externalRepository{}, err
	}
	var state externalState
	if err := json.Unmarshal(content, &state); err != nil {
		return externalRepository{}, fmt.Errorf("parse external state: %w", err)
	}
	accessKey, err := readExternalSecret(dir, externalAccessKeyFile, agentwire.IsS3Credential)
	if err != nil {
		return externalRepository{}, err
	}
	secretKey, err := readExternalSecret(dir, externalSecretKeyFile, agentwire.IsS3Credential)
	if err != nil {
		return externalRepository{}, err
	}
	repoPassword, err := readExternalSecret(dir, externalRepoPasswordFile, agentwire.IsResticPassword)
	if err != nil {
		return externalRepository{}, err
	}
	base, err := absoluteStatePath(s.stateDir, resticDir, externalDir, id)
	if err != nil {
		return externalRepository{}, err
	}
	repository := externalRepository{
		s3: restic.S3Repository{
			Endpoint: state.Endpoint, Bucket: state.Bucket, Region: state.Region, Path: state.RepoPath,
			AccessKey: accessKey, SecretKey: secretKey,
		},
		passwordFile: filepath.Join(base, externalRepoPasswordFile),
		cacheDir:     filepath.Join(base, externalCacheDir),
		secrets:      []string{accessKey, secretKey, repoPassword},
	}
	if err := dir.Mkdir(externalCacheDir, resticDirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return externalRepository{}, fmt.Errorf("create cache dir: %w", err)
	}
	return repository, nil
}

func readExternalSecret(dir *os.Root, name string, isWellFormed func(string) bool) (string, error) {
	content, err := fsx.ReadPrivate(dir, name, maxSecretFileBytes)
	if err != nil {
		return "", err
	}
	if !isWellFormed(string(content)) {
		return "", fmt.Errorf("%s is not in its form", name)
	}
	return string(content), nil
}

// claimExternal réserve le dépôt d'une destination : jamais deux passages
// restic à la fois dessus (R-E3-8).
func (s *resticSource) claimExternal(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[id] {
		return false
	}
	s.busy[id] = true
	return true
}

func (s *resticSource) releaseExternal(id string) {
	s.mu.Lock()
	delete(s.busy, id)
	s.mu.Unlock()
}

// provisionExternal fait restic.external.provision : les trois secrets en
// fichiers privés, puis restic lit le dépôt ; absent, il le crée (init) et le
// relit. Réussi, l'état s'écrit en dernier. L'agent n'efface jamais rien du
// dépôt ici.
func (s *resticSource) provisionExternal(ctx context.Context, params agentwire.ResticExternalProvisionParams, secret agentwire.ResticExternalProvisionSecret, binary string) ([]agentwire.OutputLine, error) {
	if !s.claimExternal(params.DestinationID) {
		return nil, refuseWith(agentwire.ReasonBusy, errors.New("the repository is busy"))
	}
	defer s.releaseExternal(params.DestinationID)
	ctx, cancel := context.WithTimeout(ctx, resticProvisionTimeout)
	defer cancel()
	dir, err := s.openExternalDir(params.DestinationID)
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	defer dir.Close()
	for name, value := range map[string]string{
		externalAccessKeyFile: secret.AccessKey, externalSecretKeyFile: secret.SecretKey, externalRepoPasswordFile: secret.RepoPassword,
	} {
		if err := fsx.WriteAtomic(dir, name, []byte(value), resticFileMode); err != nil {
			return nil, failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("write %s: %w", name, err))
		}
	}
	base, err := absoluteStatePath(s.stateDir, resticDir, externalDir, params.DestinationID)
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	repository := restic.Repository{
		Path: restic.PathS3, PasswordFile: filepath.Join(base, externalRepoPasswordFile),
		S3: &restic.S3Repository{
			Endpoint: params.Endpoint, Bucket: params.Bucket, Region: params.Region, Path: params.RepoPath,
			AccessKey: secret.AccessKey, SecretKey: secret.SecretKey,
		},
	}
	secrets := []string{secret.AccessKey, secret.SecretKey, secret.RepoPassword}
	output, err := s.initAndRead(ctx, binary, repository, secrets)
	if err != nil {
		return output, err
	}
	state, err := json.Marshal(externalState{Kind: params.Kind, Endpoint: params.Endpoint, Bucket: params.Bucket, Region: params.Region, RepoPath: params.RepoPath})
	if err != nil {
		return output, fmt.Errorf("encode external state: %w", err)
	}
	if err := fsx.WriteAtomic(dir, externalStateFile, state, resticFileMode); err != nil {
		return output, failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("write %s: %w", externalStateFile, err))
	}
	return output, nil
}

// initAndRead est « Tester » : relire le dépôt ; absent, le créer puis le
// relire. Une relecture qui échoue après l'init (identifiants sans droit de
// lecture, mauvais mot de passe) échoue l'ordre.
func (s *resticSource) initAndRead(ctx context.Context, binary string, repository restic.Repository, secrets []string) ([]agentwire.OutputLine, error) {
	read, err := restic.ReadRepositoryConfig(binary, repository)
	if err != nil {
		return nil, failWith(agentwire.ReasonBadOrder, err)
	}
	outcome, code, err := s.execute(ctx, read)
	output := redactLines(outcome.lines, secrets, redactedSecret)
	if err != nil {
		return output, failWith(agentwire.ReasonResticFailed, fmt.Errorf("run restic cat config: %w", err))
	}
	if code == restic.ExitRepositoryMissing {
		init, err := restic.InitRepository(binary, repository)
		if err != nil {
			return output, failWith(agentwire.ReasonBadOrder, err)
		}
		outcome, code, err = s.execute(ctx, init)
		output = append(output, redactLines(outcome.lines, secrets, redactedSecret)...)
		if err != nil || code != 0 {
			return output, failWith(agentwire.ReasonResticFailed, fmt.Errorf("restic init exited with code %d: %v", code, err))
		}
		output = append(output, resticOutput("repository created"))
		outcome, code, err = s.execute(ctx, read)
		output = append(output, redactLines(outcome.lines, secrets, redactedSecret)...)
		if err != nil {
			return output, failWith(agentwire.ReasonResticFailed, fmt.Errorf("run restic cat config: %w", err))
		}
	}
	if code != 0 {
		return output, failWith(agentwire.ReasonResticFailed, fmt.Errorf("restic cat config exited with code %d", code))
	}
	return append(output, resticOutput("repository read back")), nil
}

// acceptResticExternalProvision juge l'ordre vite (forme, secret, restic
// présent), puis l'accepte : restic parle au stockage, c'est le travail du
// worker.
func (r *orderRunner) acceptResticExternalProvision(order judgedOrder) (agentwire.ActionResult, func(ctx context.Context)) {
	refused := func(state agentwire.ActionState, reason string) (agentwire.ActionResult, func(ctx context.Context)) {
		r.journal.notAccepted(order, reason)
		return agentwire.ActionResult{RunID: order.RunID, State: state, Reason: reason}, nil
	}
	params, ok := order.Params.(agentwire.ResticExternalProvisionParams)
	if !ok || params.Validate() != nil {
		return refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	secret, ok := order.Secret.(agentwire.ResticExternalProvisionSecret)
	if !ok || secret.Validate() != nil {
		return refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	binary, err := r.checks.findRestic()
	if err != nil {
		return refused(agentwire.ActionRefused, agentwire.ReasonResticMissing)
	}
	return accepted(order), func(ctx context.Context) {
		output, err := r.restic.source.provisionExternal(ctx, params, secret, binary)
		r.results.push(r.finishRestic(order, output, err))
	}
}

// judgeExternalRetain lit une rétention vers un dépôt externe et la refuse
// sans rien lancer si elle ne passe pas. Le plancher est ici : elle part
// bornée à externalKeepLastFloor instantanés au moins.
func (s *resticSource) judgeExternalRetain(order judgedOrder, checks hostChecks) (resticRetainJob, *agentwire.ActionResult) {
	refused := func(state agentwire.ActionState, reason string) *agentwire.ActionResult {
		return &agentwire.ActionResult{RunID: order.RunID, State: state, Reason: reason}
	}
	params, ok := order.Params.(agentwire.ResticRetainParams)
	if !ok || order.Secret != nil {
		return resticRetainJob{}, refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	if err := params.Validate(); err != nil {
		if errors.Is(err, agentwire.ErrResticRetentionInvalid) {
			return resticRetainJob{}, refused(agentwire.ActionRefused, agentwire.ReasonRetentionInvalid)
		}
		return resticRetainJob{}, refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	id, _ := agentwire.ExternalDestinationOf(params.Repo)
	binary, err := checks.findRestic()
	if err != nil {
		return resticRetainJob{}, refused(agentwire.ActionRefused, agentwire.ReasonResticMissing)
	}
	repository, err := s.loadExternal(id)
	if err != nil {
		return resticRetainJob{}, refused(agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
	}
	params.KeepLast = max(params.KeepLast, externalKeepLastFloor)
	return resticRetainJob{params: params, label: params.Repo, binary: binary, place: restic.S3Place(repository.s3)}, nil
}

// retainExternal lance restic forget --prune sur le dépôt de la source, avec
// ses propres identifiants (R-E3-6). Sur un stockage verrouillé, ce qu'elle
// efface laisse une version que la source ne peut pas lever ; sinon, ce
// qu'elle efface est perdu.
func (s *resticSource) retainExternal(ctx context.Context, job resticRetainJob) ([]agentwire.OutputLine, error) {
	id, _ := agentwire.ExternalDestinationOf(job.params.Repo)
	if !s.claimExternal(id) {
		return nil, refuseWith(agentwire.ReasonBusy, errors.New("the repository is busy"))
	}
	defer s.releaseExternal(id)
	repository, err := s.loadExternal(id)
	if err != nil {
		return nil, refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	ctx, cancel := context.WithTimeout(ctx, resticRetainTimeout)
	defer cancel()
	return forget(ctx, s.runner, job, repository.passwordFile, repository.secrets)
}

// judgeExternalVerify lit une vérification vers un dépôt externe.
func (s *resticSource) judgeExternalVerify(order judgedOrder, checks hostChecks) (resticVerifyJob, *agentwire.ActionResult) {
	refused := func(state agentwire.ActionState, reason string) *agentwire.ActionResult {
		return &agentwire.ActionResult{RunID: order.RunID, State: state, Reason: reason}
	}
	params, ok := order.Params.(agentwire.ResticVerifyParams)
	if !ok || params.Validate() != nil || order.Secret != nil {
		return resticVerifyJob{}, refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	id, _ := agentwire.ExternalDestinationOf(params.Repo)
	binary, err := checks.findRestic()
	if err != nil {
		return resticVerifyJob{}, refused(agentwire.ActionRefused, agentwire.ReasonResticMissing)
	}
	repository, err := s.loadExternal(id)
	if err != nil {
		return resticVerifyJob{}, refused(agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
	}
	return resticVerifyJob{label: params.Repo, binary: binary, place: restic.S3Place(repository.s3)}, nil
}

// verifyExternal vérifie le dépôt de la source chez sa destination, avec ses
// identifiants : la source n'a pas de cible qui le fasse (R-E3-19). Le droit
// est restic.produce, que « Gérer » pose ; restic.verify reste celui d'une cible.
func (s *resticSource) verifyExternal(ctx context.Context, job resticVerifyJob) (agentwire.ResticVerifyReport, []agentwire.OutputLine, error) {
	id, _ := agentwire.ExternalDestinationOf(job.label)
	if !s.claimExternal(id) {
		return agentwire.ResticVerifyReport{}, nil, refuseWith(agentwire.ReasonBusy, errors.New("the repository is busy"))
	}
	defer s.releaseExternal(id)
	repository, err := s.loadExternal(id)
	if err != nil {
		return agentwire.ResticVerifyReport{}, nil, refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	ctx, cancel := context.WithTimeout(ctx, resticVerifyTimeout)
	defer cancel()
	return verification{runner: s.runner, job: job, passwordFile: repository.passwordFile}.run(ctx, repository.secrets)
}
