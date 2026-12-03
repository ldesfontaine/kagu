package restic

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// L'environnement de restic : remplacé, jamais hérité. Les secrets passent
// par des fichiers 0600 que restic lit lui-même ; aucun ne figure dans un
// argument (visible de tous dans ps). La seule exception est celle de S3 :
// restic ne lit la clé d'accès et la clé secrète que dans l'environnement,
// qui est celui du seul processus fils (S3Repository).
const (
	commandPath        = "PATH=/usr/sbin:/usr/bin:/sbin:/bin"
	commandLocale      = "LC_ALL=C"
	envRepository      = "RESTIC_REPOSITORY"
	envRepositoryFile  = "RESTIC_REPOSITORY_FILE"
	envPasswordFile    = "RESTIC_PASSWORD_FILE"
	envCACert          = "RESTIC_CACERT"
	envAccessKey       = "AWS_ACCESS_KEY_ID"
	envSecretKey       = "AWS_SECRET_ACCESS_KEY" // #nosec G101 -- le nom de la variable, pas une valeur.
	envRegion          = "AWS_DEFAULT_REGION"
	maxStdinNameBytes  = 160
	maxProducerArgs    = 32
	maxProducerArgSize = 4 << 10
)

var (
	errCommandRepository = errors.New("restic command: repository incomplete for its path")
	errCommandBinary     = errors.New("restic command: binary path not absolute")
	errCommandDirectory  = errors.New("restic command: directory not absolute and clean")
	errCommandStdinName  = errors.New("restic command: stdin file name invalid")
	errCommandProducer   = errors.New("restic command: producer invalid")
	errRepositoryURL     = errors.New("restic repository: host, port or user invalid")
)

// Repository dit où restic écrit et avec quels fichiers. En direct, l'URL du
// dépôt porte le mot de passe REST : elle vit dans RepositoryFile (0600), que
// restic lit par RESTIC_REPOSITORY_FILE. Par le relais, l'URL est celle du
// mandataire local, sans mot de passe.
type Repository struct {
	Path           string
	RepositoryFile string
	CACertFile     string
	ProxyURL       string
	// S3 ou SFTP : le dépôt chez une destination externe (Path = PathS3 ou
	// PathSFTP).
	S3           *S3Repository
	SFTP         *SFTPRepository
	PasswordFile string
	CacheDir     string
}

// PathS3 est le chemin d'un dépôt chez une destination externe : ni direct ni
// relayé (agentwire.ResticPath*), la source parle seule au stockage.
const PathS3 = "s3"

// S3Repository est le dépôt de la source chez une destination S3, avec les
// identifiants de CETTE machine : les clés ne vivent que dans l'environnement
// du processus fils, et ce type ne s'imprime nulle part.
type S3Repository struct {
	Endpoint  string
	Bucket    string
	Region    string
	Path      string
	AccessKey string
	SecretKey string
}

// url rend l'adresse du dépôt, sans identifiant : « s3:https://hôte/seau/chemin ».
func (r S3Repository) url() (string, error) {
	endpoint, err := agentwire.ParseS3Endpoint(r.Endpoint)
	if err != nil || !agentwire.IsS3Bucket(r.Bucket) || !agentwire.IsS3Region(r.Region) || !agentwire.IsExternalRepoPath(r.Path) ||
		!agentwire.IsS3Credential(r.AccessKey) || !agentwire.IsS3Credential(r.SecretKey) {
		return "", errCommandRepository
	}
	return "s3:" + endpoint.Scheme + "://" + endpoint.Host + "/" + r.Bucket + "/" + r.Path, nil
}

// environment rend les variables des identifiants : les seules d'un dépôt S3
// que restic ne lit pas dans un fichier.
func (r S3Repository) environment() ([]string, error) {
	if _, err := r.url(); err != nil {
		return nil, err
	}
	return []string{envAccessKey + "=" + r.AccessKey, envSecretKey + "=" + r.SecretKey, envRegion + "=" + r.Region}, nil
}

// PathSFTP est le chemin d'un dépôt chez un serveur SFTP : comme PathS3, la
// source parle seule au stockage.
const PathSFTP = "sftp"

// SFTPRepository est le dépôt de la source chez un serveur SFTP. Elle s'y
// présente avec SA clé SSH, un fichier 0600 de son état ; l'hôte est celui que
// le fichier known_hosts épingle, et lui seul : une autre clé est refusée par
// ssh. Aucun secret ne passe par l'environnement ni par un argument, seulement
// des chemins de fichiers.
type SFTPRepository struct {
	// Address : « hôte » ou « hôte:port ».
	Address        string
	User           string
	Path           string
	KeyFile        string
	KnownHostsFile string
}

// url rend l'adresse du dépôt, sans identifiant : « sftp://compte@hôte:port/chemin ».
// Le chemin est relatif au dossier du compte : un compte enfermé le voit
// comme sa racine (R-E3-14).
func (r SFTPRepository) url() (string, error) {
	host, port, err := agentwire.ParseSFTPAddress(r.Address)
	// Les chemins entrent dans les arguments de ssh, que restic découpe comme
	// un shell : ni espace ni guillemet n'y passent (shape.DataPath).
	if err != nil || !agentpolicy.IsAccountName(r.User) || !agentwire.IsExternalRepoPath(r.Path) ||
		!shape.DataPath(r.KeyFile) || !shape.DataPath(r.KnownHostsFile) {
		return "", errCommandRepository
	}
	return "sftp://" + r.User + "@" + net.JoinHostPort(host, strconv.Itoa(port)) + "/" + r.Path, nil
}

// options rend les arguments de ssh que restic lance : la clé de cette
// machine seule, l'hôte épinglé seul, jamais de mot de passe, rien de la
// configuration ni des hôtes connus de la machine.
func (r SFTPRepository) options() ([]string, error) {
	if _, err := r.url(); err != nil {
		return nil, err
	}
	args := []string{
		"-F", "/dev/null", "-i", r.KeyFile, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "UserKnownHostsFile=" + r.KnownHostsFile, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "StrictHostKeyChecking=yes", "-o", "PasswordAuthentication=no",
	}
	return []string{"-o", "sftp.args=" + strings.Join(args, " ")}, nil
}

// Place est le dépôt d'une commande d'entretien (rétention, vérification) : le
// dossier d'une source sur la cible, ou le dépôt de la source chez sa
// destination (S3 ou SFTP).
type Place struct {
	Dir  string
	S3   *S3Repository
	SFTP *SFTPRepository
}

// LocalPlace : un dépôt sous le dossier de la cible.
func LocalPlace(dir string) Place { return Place{Dir: dir} }

// S3Place : le dépôt de la source chez sa destination S3.
func S3Place(repository S3Repository) Place { return Place{S3: &repository} }

// SFTPPlace : le dépôt de la source chez son serveur SFTP.
func SFTPPlace(repository SFTPRepository) Place { return Place{SFTP: &repository} }

// resolve rend l'argument -r de restic, les variables propres au dépôt, au
// delà du mot de passe que restic lit dans un fichier, et les options -o qui
// précèdent la sous-commande.
func (p Place) resolve() (location string, env, options []string, err error) {
	switch {
	case p.S3 != nil && p.Dir == "" && p.SFTP == nil:
		if location, err = p.S3.url(); err != nil {
			return "", nil, nil, err
		}
		env, err = p.S3.environment()
		return location, env, nil, err
	case p.SFTP != nil && p.Dir == "" && p.S3 == nil:
		if location, err = p.SFTP.url(); err != nil {
			return "", nil, nil, err
		}
		options, err = p.SFTP.options()
		return location, nil, options, err
	case p.S3 != nil || p.SFTP != nil:
		return "", nil, nil, errCommandRepository
	}
	if !filepath.IsAbs(p.Dir) || filepath.Clean(p.Dir) != p.Dir {
		return "", nil, nil, errCommandDirectory
	}
	return p.Dir, nil, nil, nil
}

// Command est une commande restic prête à lancer, sans shell : le binaire,
// ses arguments et son environnement complet. Inherited sont les fichiers
// ouverts que restic reçoit à partir du descripteur 3, dans l'ordre.
type Command struct {
	Binary    string
	Args      []string
	Env       []string
	Inherited []*os.File
}

// String rend la commande pour un journal : les arguments, et les seuls noms
// des variables. Rien d'un fichier de secret n'y entre.
func (c Command) String() string {
	names := make([]string, 0, len(c.Env))
	for _, variable := range c.Env {
		name, _, _ := strings.Cut(variable, "=")
		names = append(names, name)
	}
	return c.Binary + " " + strings.Join(c.Args, " ") + " [env " + strings.Join(names, " ") + "]"
}

// DirectRepositoryURL rend l'URL du dépôt sur la cible, mot de passe REST
// compris : à écrire dans le fichier du dépôt, jamais ailleurs. Avec
// --private-repos, le dépôt est sous le nom de l'utilisateur. Une erreur ne
// reprend aucune valeur.
func DirectRepositoryURL(host string, port int, user, restPassword string) (string, error) {
	if host == "" || strings.ContainsAny(host, "/@[]") || port < 1 || port > 65535 || !agentwire.IsResticUser(user) {
		return "", errRepositoryURL
	}
	location := url.URL{
		Scheme: "https",
		User:   url.UserPassword(user, restPassword),
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		Path:   "/" + user + "/",
	}
	return "rest:" + location.String(), nil
}

// BackupDirectory sauvegarde un dossier.
func BackupDirectory(binary string, repository Repository, directory string) (Command, error) {
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory {
		return Command{}, errCommandDirectory
	}
	return backupCommand(binary, repository, []string{"--", directory})
}

var stdinNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// BackupStream sauvegarde la sortie d'un producteur (vzdump --stdout) sous
// un nom de fichier. restic lance le producteur lui-même : s'il échoue, aucun
// instantané n'est créé (vérifié par l'essai).
func BackupStream(binary string, repository Repository, filename string, producer []string) (Command, error) {
	if len(filename) > maxStdinNameBytes || !stdinNamePattern.MatchString(filename) {
		return Command{}, errCommandStdinName
	}
	if err := validateProducer(producer); err != nil {
		return Command{}, err
	}
	args := []string{"--stdin-from-command", "--stdin-filename", filename, "--"}
	return backupCommand(binary, repository, append(args, producer...))
}

// validateProducer : un binaire absolu, des arguments bornés ; jamais le
// shell de l'hôte (seul le script fixe d'un moteur tourne sous sh, dans son
// conteneur : DatabaseProducer).
func validateProducer(producer []string) error {
	if len(producer) == 0 || len(producer) > maxProducerArgs || !filepath.IsAbs(producer[0]) {
		return errCommandProducer
	}
	for _, arg := range producer {
		if len(arg) > maxProducerArgSize || strings.ContainsRune(arg, 0) {
			return errCommandProducer
		}
	}
	return nil
}

// ExitRepositoryMissing est le code de sortie de restic (0.17 et après)
// quand le dépôt n'existe pas encore : la première sauvegarde d'une source.
const ExitRepositoryMissing = 10

// InitRepository crée le dépôt, une fois, avant la première sauvegarde. En
// écriture seule, rest-server l'accepte (POST /?create=true, puis config et
// clé) ; un second init est refusé, le dépôt n'est jamais écrasé.
func InitRepository(binary string, repository Repository) (Command, error) {
	if !filepath.IsAbs(binary) {
		return Command{}, errCommandBinary
	}
	env, options, err := repository.access()
	if err != nil {
		return Command{}, err
	}
	return Command{Binary: binary, Args: append(options, "init", "--json", "--quiet"), Env: env}, nil
}

// ReadRepositoryConfig relit la configuration du dépôt (restic cat config) :
// elle ouvre le dépôt avec ses identifiants et son mot de passe, sans rien
// écrire. Le dépôt absent sort en ExitRepositoryMissing. C'est la relecture de
// « Tester ».
func ReadRepositoryConfig(binary string, repository Repository) (Command, error) {
	if !filepath.IsAbs(binary) {
		return Command{}, errCommandBinary
	}
	env, options, err := repository.access()
	if err != nil {
		return Command{}, err
	}
	return Command{Binary: binary, Args: append(options, "--no-cache", "cat", "config"), Env: env}, nil
}

func backupCommand(binary string, repository Repository, tail []string) (Command, error) {
	if !filepath.IsAbs(binary) {
		return Command{}, errCommandBinary
	}
	env, options, err := repository.access()
	if err != nil {
		return Command{}, err
	}
	// --json --quiet : une seule ligne de résumé, lue par ParseBackupSummary.
	args := append(options, "backup", "--json", "--quiet")
	if repository.CacheDir != "" {
		args = append(args, "--cache-dir", repository.CacheDir)
	} else {
		args = append(args, "--no-cache")
	}
	return Command{Binary: binary, Args: append(args, tail...), Env: env}, nil
}

// access rend ce qu'une commande ajoute pour joindre le dépôt : les variables
// du processus fils et les options -o qui précèdent la sous-commande.
func (r Repository) access() (env, options []string, err error) {
	if env, err = r.environment(); err != nil {
		return nil, nil, err
	}
	if r.Path == PathSFTP {
		options, err = r.SFTP.options()
	}
	return env, options, err
}

// environment rend les variables du seul processus fils ; elles nomment des
// fichiers, sauf l'URL du mandataire, qui n'a pas de mot de passe, et les
// identifiants S3, que restic ne lit que là.
func (r Repository) environment() ([]string, error) {
	if !filepath.IsAbs(r.PasswordFile) {
		return nil, errCommandRepository
	}
	env := []string{commandPath, commandLocale, envPasswordFile + "=" + r.PasswordFile}
	switch r.Path {
	case agentwire.ResticPathDirect:
		if !filepath.IsAbs(r.RepositoryFile) || !filepath.IsAbs(r.CACertFile) || r.ProxyURL != "" {
			return nil, errCommandRepository
		}
		return append(env, envRepositoryFile+"="+r.RepositoryFile, envCACert+"="+r.CACertFile), nil
	case agentwire.ResticPathRelay:
		if !strings.HasPrefix(r.ProxyURL, "rest:http://127.0.0.1:") || r.RepositoryFile != "" {
			return nil, errCommandRepository
		}
		return append(env, envRepository+"="+r.ProxyURL), nil
	case PathS3:
		if r.S3 == nil || r.RepositoryFile != "" || r.ProxyURL != "" {
			return nil, errCommandRepository
		}
		location, err := r.S3.url()
		if err != nil {
			return nil, err
		}
		keys, err := r.S3.environment()
		if err != nil {
			return nil, err
		}
		return append(append(env, envRepository+"="+location), keys...), nil
	case PathSFTP:
		if r.SFTP == nil || r.RepositoryFile != "" || r.ProxyURL != "" || r.S3 != nil {
			return nil, errCommandRepository
		}
		location, err := r.SFTP.url()
		if err != nil {
			return nil, err
		}
		return append(env, envRepository+"="+location), nil
	}
	return nil, errCommandRepository
}

// La rétention se juge par hôte et par chemins : jamais un instantané d'une
// portée n'en fait oublier un d'une autre.
const forgetGroupBy = "host,paths"

// ForgetRepository applique une rétention sur un dépôt : celui de la cible
// (un dossier local) ou celui de la source chez sa destination (S3) :
// restic forget --prune, l'instantané le plus récent de chaque fenêtre gardé.
// Le mot de passe est un fichier que restic lit lui-même. Un compte nul n'est
// pas passé ; ce que restic n'a pas reçu, il ne l'applique pas.
func ForgetRepository(binary string, place Place, passwordFile string, retention agentwire.ResticRetainParams) (Command, error) {
	if !filepath.IsAbs(binary) {
		return Command{}, errCommandBinary
	}
	location, placeEnv, options, err := place.resolve()
	if err != nil {
		return Command{}, err
	}
	if !filepath.IsAbs(passwordFile) {
		return Command{}, errCommandRepository
	}
	if err := retention.Validate(); err != nil {
		return Command{}, err
	}
	args := append(options, "-r", location, "--no-cache", "forget", "--prune", "--group-by", forgetGroupBy)
	args = appendKeep(args, "--keep-last", retention.KeepLast)
	args = appendKeep(args, "--keep-daily", retention.KeepDaily)
	args = appendKeep(args, "--keep-weekly", retention.KeepWeekly)
	args = appendKeep(args, "--keep-monthly", retention.KeepMonthly)
	args = appendKeep(args, "--keep-yearly", retention.KeepYearly)
	env := append([]string{commandPath, commandLocale, envPasswordFile + "=" + passwordFile}, placeEnv...)
	return Command{Binary: binary, Args: args, Env: env}, nil
}

func appendKeep(args []string, flag string, count int) []string {
	if count == 0 {
		return args
	}
	return append(args, flag, strconv.Itoa(count))
}

// BackupSummary est ce que le résumé JSON de restic backup dit d'utile.
type BackupSummary struct {
	SnapshotID      string  `json:"snapshot_id"`
	DataAdded       int64   `json:"data_added"`
	DurationSeconds float64 `json:"total_duration"`
}

// ParseBackupSummary lit une ligne de la sortie de restic backup --json ;
// faux si ce n'est pas le résumé.
func ParseBackupSummary(line []byte) (BackupSummary, bool) {
	var message struct {
		MessageType string `json:"message_type"`
		BackupSummary
	}
	if err := json.Unmarshal(line, &message); err != nil || message.MessageType != "summary" {
		return BackupSummary{}, false
	}
	return message.BackupSummary, true
}
