package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/backup"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/recovery"
	"github.com/ldesfontaine/kagu/internal/kit/s3probe"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// kagu setup --restore (B1, E3 §3) : la machine Kagu perdue repart sur une
// machine neuve depuis sa destination externe. setup demande où est le
// stockage, ses identifiants et la clé de secours ; il trouve le dépôt de la
// machine Kagu (son identifiant, « local », finit son nom), en ramène la
// dernière archive de la base et la clé scellée, et l'extrait par le chemin de
// « backup restore » (backup.ExtractArchive). server.key n'est pas dans
// l'archive : serve en tire une neuve au démarrage, et l'agent local, enrôlé
// à neuf sur la base restaurée, l'épingle ; layPolicy la pose par « trust
// set » (R-A3-14). Puis setup joue « Remplacer par cette machine » pour la
// machine Kagu et imprime une ligne « trust set » par autre machine (R-E3-3).
// Rien de ce qui est tapé ne s'écrit dans setup.json.

// Les routes de contrôle du remplacement de la machine Kagu.
const (
	controlLocalReplacementPath = "/control/admin/local-enrollment/replacement"
	controlLocalReplacePath     = "/control/admin/local-machine/replace"
)

// restoreStorage est la destination S3 telle que l'opérateur l'a tapée.
type restoreStorage struct {
	endpoint  *url.URL
	bucket    string
	region    string
	prefix    string
	accessKey string
	secretKey string
}

// repository rend le dépôt repoPath chez cette destination.
func (s restoreStorage) repository(repoPath string) restic.S3Repository {
	return restic.S3Repository{
		Endpoint: s.endpoint.String(), Bucket: s.bucket, Region: s.region, Path: repoPath, AccessKey: s.accessKey, SecretKey: s.secretKey,
	}
}

// databaseFetcher joint la destination : ses dépôts, puis le dossier des
// sauvegardes de la base au dernier instantané d'un dépôt. Un test y met un
// faux stockage.
type databaseFetcher interface {
	Repositories(ctx context.Context, storage restoreStorage) ([]string, error)
	FetchDatabaseFolder(ctx context.Context, storage restoreStorage, repoPath, passwordFile, target string) error
}

var (
	errNoLocalRepository   = errors.New("no repository of the server machine")
	errNoDatabaseSnapshot  = errors.New("no snapshot of the database folder")
	errNoDatabaseArchive   = errors.New("no database archive in the snapshot")
	errDatabaseKeyRefused  = errors.New("no sealed key opens with this passphrase")
	errStorageAnswer       = errors.New("the storage refused the listing")
	errStorageAddressShape = errors.New("storage address not in its form")
)

// restoreSteps : celles de setup, la base restaurée avant le serveur, la
// machine Kagu remplacée après l'agent.
func (r *setupRun) restoreSteps() []setupStep {
	var steps []setupStep
	for _, current := range r.steps() {
		steps = append(steps, current)
		if current.key == step.SetupAccount {
			steps = append(steps, setupStep{step.SetupRestore, r.restoreDatabase})
		}
	}
	return append(steps, setupStep{step.SetupReplace, r.replaceLocalMachine})
}

// restoreDatabase pose la base et secret.key de la dernière sauvegarde
// externe dans le dossier d'état, à son compte. Faite, elle ne se refait
// pas ; une base déjà là sans elle est refusée : --restore ne recouvre
// jamais une installation vivante.
func (r *setupRun) restoreDatabase(ctx context.Context) (step.State, string, error) {
	if slices.ContainsFunc(r.state.Steps, func(done step.Step) bool {
		return done.Key == step.SetupRestore && done.State == step.StateDone
	}) {
		return step.StateDone, r.text.Get("setup.already_done"), nil
	}
	if err := requireNoDatabase(r.paths.stateDir); err != nil {
		return "", "", &stepFailure{reason: r.text.Format("setup.restore_database_present", r.paths.stateDir), todo: r.text.Get("setup.restore_database_present_todo")}
	}
	answers, err := r.askRestore()
	if err != nil {
		return "", "", err
	}
	// Sous le dossier d'état, pas sous /tmp : tmpfs sur Debian 13, trop petit
	// pour une archive, et même système de fichiers que la cible.
	work, err := os.MkdirTemp(r.paths.stateDir, ".restore-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(work)
	repoPath, archive, err := r.fetchDatabase(ctx, answers, work)
	if err != nil {
		return "", "", err
	}
	if err := r.extractDatabase(archive, answers); err != nil {
		return "", "", err
	}
	return step.StateDone, r.text.Format("setup.restore_detail", filepath.Base(archive.path), repoPath), nil
}

// requireNoDatabase refuse un dossier d'état qui porte déjà une base.
func requireNoDatabase(stateDir string) error {
	_, err := os.Stat(filepath.Join(stateDir, brand.DatabaseFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fs.ErrExist
}

// restoreAnswers : ce que l'opérateur a tapé, en mémoire seulement. secrets
// reste ouvert : la phrase de la base ne se demande qu'en dernier recours.
type restoreAnswers struct {
	storage  restoreStorage
	recovery recovery.Key
	secrets  *bufio.Reader
}

// askRestore pose les questions du stockage : l'adresse et la région sur le
// terminal, les clés sans écho. Sans terminal, rien ne se restaure.
func (r *setupRun) askRestore() (restoreAnswers, error) {
	terminal, err := r.openTerminal()
	if err != nil {
		return restoreAnswers{}, &refusal{message: r.text.Get("setup.restore_needs_terminal")}
	}
	defer terminal.Close()
	plain := bufio.NewReader(terminal)
	address := r.ask(plain, "setup.restore_address")
	storage, err := parseStorageAddress(address)
	if err != nil {
		return restoreAnswers{}, &refusal{message: r.text.Get("setup.restore_address_refused")}
	}
	storage.region = r.ask(plain, "setup.restore_region")
	storage.accessKey = r.ask(plain, "setup.restore_access_key")
	silent, err := r.openSecret()
	if err != nil {
		return restoreAnswers{}, &refusal{message: r.text.Get("setup.restore_needs_terminal")}
	}
	// Le terminal sans écho reste ouvert jusqu'à la fin de l'étape : la phrase
	// de la base peut encore s'y demander. Il se ferme avec le processus.
	secrets := bufio.NewReader(silent)
	storage.secretKey = r.ask(secrets, "setup.restore_secret_key")
	if !agentwire.IsS3Region(storage.region) || !agentwire.IsS3Credential(storage.accessKey) || !agentwire.IsS3Credential(storage.secretKey) {
		return restoreAnswers{}, &refusal{message: r.text.Get("setup.restore_address_refused")}
	}
	key, err := recovery.Parse(r.ask(secrets, "setup.restore_recovery_key"))
	if err != nil {
		return restoreAnswers{}, &refusal{message: r.text.Get("setup.restore_recovery_refused")}
	}
	return restoreAnswers{storage: storage, recovery: key, secrets: secrets}, nil
}

// ask imprime la question et rend la ligne tapée, sans ses blancs.
func (r *setupRun) ask(reader *bufio.Reader, key string) string {
	fmt.Fprint(r.out, r.text.Get(key))
	line, _ := reader.ReadString('\n')
	fmt.Fprintln(r.out)
	return strings.TrimSpace(line)
}

// parseStorageAddress lit « https://hôte/seau[/préfixe] » : l'hôte comme
// une destination le juge, le seau, puis le préfixe des dépôts, celui que
// Kagu pose par défaut s'il manque.
func parseStorageAddress(address string) (restoreStorage, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" {
		return restoreStorage{}, errStorageAddressShape
	}
	bucket, prefix, _ := strings.Cut(strings.Trim(parsed.Path, "/"), "/")
	if prefix == "" {
		prefix = brand.ID
	}
	endpoint, err := agentwire.ParseS3Endpoint(parsed.Scheme + "://" + parsed.Host)
	if err != nil || !agentwire.IsS3Bucket(bucket) || !agentwire.IsExternalRepoPath(prefix) {
		return restoreStorage{}, errStorageAddressShape
	}
	return restoreStorage{endpoint: endpoint, bucket: bucket, prefix: prefix}, nil
}

// fetchedArchive : la dernière archive de la base et les clés scellées
// déposées à côté, telles que le dépôt les rend.
type fetchedArchive struct {
	path string
	keys []string
}

// fetchDatabase liste les dépôts, prend celui de la machine Kagu, et ramène
// sous work le dossier des sauvegardes de la base de son dernier instantané.
func (r *setupRun) fetchDatabase(ctx context.Context, answers restoreAnswers, work string) (string, fetchedArchive, error) {
	repositories, err := r.fetcher.Repositories(ctx, answers.storage)
	if err != nil {
		return "", fetchedArchive{}, &stepFailure{reason: r.text.Format("setup.restore_storage_failed", err.Error()), todo: r.text.Get("setup.restore_storage_todo")}
	}
	for _, found := range repositories {
		fmt.Fprintln(r.out, r.text.Format("setup.restore_repository", found))
	}
	repoPath, err := localRepository(repositories)
	if err != nil {
		return "", fetchedArchive{}, &stepFailure{reason: r.text.Get("setup.restore_no_repository"), todo: r.text.Get("setup.restore_storage_todo")}
	}
	password, err := answers.recovery.Password(recovery.MachineLabel(machine.LocalID))
	if err != nil {
		return "", fetchedArchive{}, err
	}
	passwordFile := filepath.Join(work, "password")
	if err := os.WriteFile(passwordFile, []byte(password), 0o600); err != nil {
		return "", fetchedArchive{}, err
	}
	target := filepath.Join(work, "restored")
	if err := r.fetcher.FetchDatabaseFolder(ctx, answers.storage, repoPath, passwordFile, target); err != nil {
		return "", fetchedArchive{}, &stepFailure{reason: r.text.Format("setup.restore_fetch_failed", repoPath, err.Error()), todo: r.text.Get("setup.restore_storage_todo")}
	}
	archive, err := latestDatabaseArchive(filepath.Join(target, brand.AgentDatabaseBackupsDir))
	if err != nil {
		return "", fetchedArchive{}, &stepFailure{reason: r.text.Format("setup.restore_fetch_failed", repoPath, err.Error()), todo: r.text.Get("setup.restore_storage_todo")}
	}
	return repoPath, archive, nil
}

// localRepository rend le dépôt de la machine Kagu : son nom finit par son
// identifiant, « local » (repoPathOf). Un seul est admis.
func localRepository(repositories []string) (string, error) {
	var found []string
	for _, repoPath := range repositories {
		if strings.HasSuffix(repoPath, "-"+machine.LocalID) {
			found = append(found, repoPath)
		}
	}
	if len(found) != 1 {
		return "", errNoLocalRepository
	}
	return found[0], nil
}

// latestDatabaseArchive rend la plus récente archive de la base du dossier
// (l'instant de son nom se trie comme un texte) et les clés scellées.
func latestDatabaseArchive(folder string) (fetchedArchive, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return fetchedArchive{}, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	archive, keys, err := pickDatabaseFiles(names)
	if err != nil {
		return fetchedArchive{}, err
	}
	found := fetchedArchive{path: filepath.Join(folder, archive)}
	for _, key := range keys {
		found.keys = append(found.keys, filepath.Join(folder, key))
	}
	return found, nil
}

// pickDatabaseFiles choisit, parmi des noms de fichiers, la plus récente
// archive de la base et les clés scellées : seuls ceux-là se ramènent du dépôt.
func pickDatabaseFiles(names []string) (string, []string, error) {
	var archive string
	var keys []string
	for _, name := range names {
		switch {
		case agentwire.IsBackupFileOf(name, brand.ID) && name > archive:
			archive = name
		case agentwire.IsBackupKeyFile(name):
			keys = append(keys, name)
		}
	}
	if archive == "" || len(keys) == 0 {
		return "", nil, errNoDatabaseArchive
	}
	return archive, keys, nil
}

// extractDatabase ouvre une clé scellée par la phrase de la base, celle que
// la clé de secours donne d'abord (R-E3-4), sinon celle qu'on tape, puis
// extrait l'archive dans le dossier d'état et la donne au compte du serveur.
func (r *setupRun) extractDatabase(archive fetchedArchive, answers restoreAnswers) error {
	identities, err := openSealedKeys(archive.keys, answers.recovery)
	if errors.Is(err, errDatabaseKeyRefused) {
		fmt.Fprintln(r.out, r.text.Get("setup.restore_passphrase_needed"))
		identities, err = openSealedKeys(archive.keys, recovery.Key{}, r.ask(answers.secrets, "setup.restore_passphrase"))
	}
	if errors.Is(err, errDatabaseKeyRefused) {
		return &stepFailure{reason: r.text.Get("setup.restore_passphrase_refused"), todo: r.text.Get("setup.failed_todo")}
	}
	if err != nil {
		return err
	}
	stateDir, err := os.OpenRoot(r.paths.stateDir)
	if err != nil {
		return err
	}
	defer stateDir.Close()
	if err := extractWithAny(archive.path, identities, stateDir); err != nil {
		return &stepFailure{reason: r.text.Format("setup.restore_archive_refused", err.Error()), todo: r.text.Get("setup.failed_todo")}
	}
	_, server, _, err := r.accounts()
	if err != nil {
		return err
	}
	for _, name := range []string{brand.DatabaseFile, brand.SecretKeyFile} {
		if err := stateDir.Lchown(name, server.UID, server.GID); err != nil {
			return fmt.Errorf("give %s to the server account: %w", name, err)
		}
	}
	return nil
}

// openSealedKeys ouvre chaque clé scellée que la phrase ouvre : celle tapée,
// ou, sans elle, celle que la clé de secours dérive (« kagu/database »).
func openSealedKeys(paths []string, key recovery.Key, typed ...string) ([]backup.Identity, error) {
	passphrase := strings.Join(typed, "")
	if len(typed) == 0 {
		derived, err := key.Password(recovery.DatabaseLabel)
		if err != nil {
			return nil, err
		}
		passphrase = derived
	}
	var identities []backup.Identity
	for _, path := range paths {
		sealed, err := readBounded(path, maxSealedKeyFile)
		if err != nil {
			return nil, err
		}
		identity, err := backup.OpenIdentity(sealed, passphrase)
		if err == nil {
			identities = append(identities, identity)
		}
	}
	if len(identities) == 0 {
		return nil, errDatabaseKeyRefused
	}
	return identities, nil
}

// extractWithAny essaie chaque clé : l'archive ne dit pas laquelle l'a
// chiffrée. Une clé fausse échoue à l'en-tête, avant toute écriture.
func extractWithAny(path string, identities []backup.Identity, target *os.Root) error {
	var failures []error
	for _, identity := range identities {
		archive, err := os.Open(path) // #nosec G304 -- le fichier que restic vient de ramener dans le dossier de travail.
		if err != nil {
			return err
		}
		err = backup.ExtractArchive(archive, identity, target)
		_ = archive.Close()
		if err == nil {
			return nil
		}
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// replaceLocalMachine joue « Remplacer par cette machine » pour la machine
// Kagu, puis imprime la ligne « trust set » de chaque autre machine. Avec une
// seule machine, il n'y en a aucune (B1).
func (r *setupRun) replaceLocalMachine(ctx context.Context) (step.State, string, error) {
	status, body, err := r.control.post(ctx, controlLocalReplacePath, struct{}{}, controlTimeout)
	if err != nil {
		return "", "", err
	}
	if status != http.StatusAccepted {
		return "", "", serverRefusal(status, body)
	}
	var replaced struct {
		Subjects    map[string]string `json:"subjects"`
		NotRestored []string          `json:"not_restored"`
		TrustLines  []struct {
			MachineName string `json:"machine_name"`
			Line        string `json:"line"`
		} `json:"trust_lines"`
	}
	if err := json.Unmarshal(body, &replaced); err != nil {
		return "", "", fmt.Errorf("read the replacement: %w", err)
	}
	detail := r.text.Format("setup.replace_detail", len(replaced.Subjects))
	if len(replaced.TrustLines) == 0 {
		return step.StateDone, detail, nil
	}
	fmt.Fprintln(r.out, r.text.Get("setup.replace_trust"))
	for _, trust := range replaced.TrustLines {
		fmt.Fprintln(r.out, r.text.Format("setup.replace_trust_line", trust.MachineName, trust.Line))
	}
	fmt.Fprintln(r.out, r.text.Get("setup.replace_trust_compare"))
	return step.StateDone, detail, nil
}

// resticFetcher est la vraie destination : la liste par S3, l'instantané par
// le binaire de restic que setup vient de poser.
type resticFetcher struct {
	binary string
}

func (f resticFetcher) Repositories(ctx context.Context, storage restoreStorage) ([]string, error) {
	client := s3probe.New(storage.endpoint, storage.bucket, storage.region, storage.accessKey, storage.secretKey)
	folders, status, err := client.ListFolders(ctx, storage.prefix+"/")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("%w: %d", errStorageAnswer, status)
	}
	repositories := make([]string, 0, len(folders))
	for _, folder := range folders {
		repoPath := strings.TrimSuffix(folder, "/")
		if agentwire.IsExternalRepoPath(repoPath) {
			repositories = append(repositories, repoPath)
		}
	}
	return repositories, nil
}

func (f resticFetcher) FetchDatabaseFolder(ctx context.Context, storage restoreStorage, repoPath, passwordFile, target string) error {
	repository := storage.repository(repoPath)
	list, err := restic.LatestSnapshotsOf(f.binary, restic.S3Place(repository), passwordFile, brand.AgentDatabaseBackupsDir)
	if err != nil {
		return err
	}
	output, err := runRestic(ctx, list)
	if err != nil {
		return err
	}
	snapshots, err := restic.ParseSnapshots(output, 1)
	if err != nil {
		return err
	}
	if len(snapshots) == 0 {
		return errNoDatabaseSnapshot
	}
	listing, err := restic.ListSnapshot(f.binary, restic.S3Place(repository), passwordFile, snapshots[0].ID)
	if err != nil {
		return err
	}
	output, err = runRestic(ctx, listing)
	if err != nil {
		return err
	}
	wanted, err := databaseFilesIn(output)
	if err != nil {
		return err
	}
	restore, err := restic.RestoreSnapshot(f.binary, restic.Repository{Path: restic.PathS3, S3: &repository, PasswordFile: passwordFile},
		snapshots[0].ID, target, wanted...)
	if err != nil {
		return err
	}
	_, err = runRestic(ctx, restore)
	return err
}

// databaseFilesIn lit la liste d'un instantané (restic ls --json) et rend les
// chemins de la dernière archive de la base et des clés scellées, seuls à
// ramener : le dossier peut porter des archives de 64 Gio chacune.
func databaseFilesIn(listing []byte) ([]string, error) {
	var names []string
	for _, line := range bytes.Split(listing, []byte("\n")) {
		node, isFile := restic.ParseNode(line)
		if isFile && filepath.Dir(node.Path) == brand.AgentDatabaseBackupsDir {
			names = append(names, filepath.Base(node.Path))
		}
	}
	archive, keys, err := pickDatabaseFiles(names)
	if err != nil {
		return nil, err
	}
	wanted := []string{filepath.Join(brand.AgentDatabaseBackupsDir, archive)}
	for _, key := range keys {
		wanted = append(wanted, filepath.Join(brand.AgentDatabaseBackupsDir, key))
	}
	return wanted, nil
}

// runRestic lance la commande telle que restic la compose, sans shell, et
// rend sa sortie : la liste d'un instantané, le résumé d'une restauration.
// En échec, la dernière ligne de sa sortie d'erreur (que Go borne) dit
// pourquoi.
func runRestic(ctx context.Context, command restic.Command) ([]byte, error) {
	process := exec.CommandContext(ctx, command.Binary, command.Args...) // #nosec G204 -- binaire et arguments composés par restic.Command.
	process.Env = command.Env
	process.Dir = "/"
	output, err := process.Output()
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return nil, fmt.Errorf("%w: %s", err, lastLine(string(exited.Stderr)))
	}
	return output, err
}
