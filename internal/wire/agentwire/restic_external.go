package agentwire

import (
	"errors"
	"log/slog"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess"
)

// KindResticExternalProvision met à disposition de la source le dépôt que sa
// destination externe lui réserve : l'adresse, le seau, le chemin du dépôt
// dans les paramètres, les identifiants et le mot de passe du dépôt dans le
// secret. Un secret n'est jamais un paramètre : l'audit et le journal de
// l'agent gardent les paramètres.
const KindResticExternalProvision Kind = "restic.external.provision"

// Les sortes de destination que l'ordre connaît : un seau S3, ou un serveur
// SFTP où la machine source se présente avec sa propre clé SSH.
const (
	ExternalKindS3   = "s3"
	ExternalKindSFTP = "sftp"
)

// ResticExternalRevision : le numéro de restic.backup, restic.retain et
// restic.verify dont l'ordre peut viser le dépôt d'une destination externe.
// Un agent qui ne l'annonce pas n'en reçoit aucun (R-B2-8).
const ResticExternalRevision = 2

// ResticExternalSFTPRevision : le numéro de restic.external.provision dont
// l'ordre peut viser un serveur SFTP (sorte, compte, empreinte, résultat). Le
// serveur ne l'exige que pour cette sorte : S3 reste servi à un agent du numéro 1.
const ResticExternalSFTPRevision = 2

// KnowsSFTPProvision dit si l'agent a annoncé restic.external.provision à ce numéro.
func KnowsSFTPProvision(announced machine.OrderKinds) bool {
	return announced.Announces(string(KindResticExternalProvision), ResticExternalSFTPRevision)
}

// ResticDatabaseRevision : le numéro de restic.backup dont la portée peut être
// « database ». Un agent qui ne l'annonce pas n'en reçoit aucun : le serveur
// le dit avant l'envoi (action.agent_outdated), au lieu d'un bad_order.
const ResticDatabaseRevision = 3

// externalRepoPrefix nomme, dans restic.backup, restic.retain et restic.verify,
// un dépôt qui n'est pas celui d'une cible : « external:<destination> ».
const externalRepoPrefix = "external:"

const (
	maxExternalFieldBytes = 256
	maxExternalPathBytes  = 200
	maxExternalKeyBytes   = 256
)

var (
	errExternalDestination = errors.New("restic external: destination id invalid")
	errExternalKind        = errors.New("restic external: kind not supported")
	errExternalEndpoint    = errors.New("restic external: endpoint invalid")
	errExternalBucket      = errors.New("restic external: bucket invalid")
	errExternalRegion      = errors.New("restic external: region invalid")
	errExternalRepoPath    = errors.New("restic external: repository path invalid")
	errExternalCredential  = errors.New("restic external: credential outside its form")
	errExternalRepository  = errors.New("restic external: name exactly one of user and repo")
)

// Les refus d'une destination SFTP.
var (
	errExternalSFTPAddress = errors.New("restic external: sftp address invalid")
	errExternalSFTPUser    = errors.New("restic external: sftp user invalid")
	errExternalHostKeyFP   = errors.New("restic external: host key fingerprint invalid")
	errExternalPublicKey   = errors.New("restic external: ssh public key invalid")
	errExternalFieldKind   = errors.New("restic external: field not for this kind")
)

var (
	destinationIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)
	bucketPattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionPattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	repoPathPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*){0,3}$`)
	credentialPattern    = regexp.MustCompile(`^[\x21-\x7e]{8,256}$`)
	// L'empreinte d'une clé d'hôte, comme ssh-keygen -l la rend : SHA256 en
	// base64 sans remplissage.
	hostKeyFPPattern = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
	// La clé publique que la source a tirée : ed25519, une ligne, sans commentaire.
	sshPublicKeyPattern = regexp.MustCompile(`^ssh-ed25519 AAAAC3NzaC1lZDI1NTE5[A-Za-z0-9+/]{48}$`)
)

// DefaultSFTPPort est le port d'un serveur SFTP quand l'adresse n'en dit pas.
const DefaultSFTPPort = sftpaccess.DefaultPort

// IsDestinationID dit si un texte a la forme de l'identifiant d'une
// destination externe (seize hexadécimaux, ident.New).
func IsDestinationID(id string) bool {
	return destinationIDPattern.MatchString(id)
}

// ExternalRepoFor rend le nom, dans un ordre, du dépôt d'une destination.
func ExternalRepoFor(destinationID string) string {
	return externalRepoPrefix + destinationID
}

// ExternalDestinationOf rend la destination qu'un nom de dépôt « external:… »
// vise ; faux pour tout autre texte.
func ExternalDestinationOf(repo string) (string, bool) {
	id, found := strings.CutPrefix(repo, externalRepoPrefix)
	return id, found && IsDestinationID(id)
}

// ParseS3Endpoint lit l'adresse d'un stockage S3 : https, un hôte, un port
// facultatif, rien d'autre. http n'est admis que vers la boucle locale (le
// MinIO des essais) : les identifiants ne traversent jamais un réseau en clair.
func ParseS3Endpoint(endpoint string) (*url.URL, error) {
	if len(endpoint) > maxExternalFieldBytes {
		return nil, errExternalEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.Hostname() == "" || !isResticHost(parsed.Hostname()) {
		return nil, errExternalEndpoint
	}
	if port := parsed.Port(); port != "" && !isPortText(port) {
		return nil, errExternalEndpoint
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		address, err := netip.ParseAddr(parsed.Hostname())
		if err != nil || !address.IsLoopback() {
			return nil, errExternalEndpoint
		}
	default:
		return nil, errExternalEndpoint
	}
	parsed.Path = ""
	return parsed, nil
}

func isPortText(port string) bool {
	number := 0
	for _, digit := range port {
		if digit < '0' || digit > '9' {
			return false
		}
		number = number*10 + int(digit-'0')
		if number > 65535 {
			return false
		}
	}
	return isPort(number)
}

// IsS3Bucket, IsS3Region et IsExternalRepoPath bornent ce que le serveur
// compose et que l'agent relit : le dépôt est calculé par le serveur, jamais
// choisi par la source.
func IsS3Bucket(bucket string) bool { return bucketPattern.MatchString(bucket) }

func IsS3Region(region string) bool { return regionPattern.MatchString(region) }

func IsExternalRepoPath(path string) bool {
	return len(path) <= maxExternalPathBytes && repoPathPattern.MatchString(path) && !strings.Contains(path, "..")
}

// IsS3Credential dit si une clé d'accès ou une clé secrète a la forme d'une
// clé S3 : imprimable, sans espace.
func IsS3Credential(credential string) bool {
	return len(credential) <= maxExternalKeyBytes && credentialPattern.MatchString(credential)
}

// ParseSFTPAddress lit l'adresse d'un serveur SFTP : « hôte » ou « hôte:port »,
// rien d'autre. Sans port, c'est le 22.
func ParseSFTPAddress(address string) (host string, port int, err error) {
	if len(address) > maxExternalFieldBytes {
		return "", 0, errExternalSFTPAddress
	}
	host, port = address, DefaultSFTPPort
	if name, text, found := strings.Cut(address, ":"); found {
		if !isPortText(text) {
			return "", 0, errExternalSFTPAddress
		}
		port, _ = strconv.Atoi(text)
		host = name
	}
	if !isResticHost(host) || strings.Contains(host, ":") {
		return "", 0, errExternalSFTPAddress
	}
	return host, port, nil
}

// IsHostKeyFP dit si un texte a la forme d'une empreinte de clé d'hôte.
func IsHostKeyFP(fingerprint string) bool { return hostKeyFPPattern.MatchString(fingerprint) }

// ResticExternalProvisionParams : où est le dépôt de la source chez la
// destination. Rien n'est secret. Pour SFTP, Endpoint est « hôte[:port] »,
// SFTPUser le compte de CETTE machine, HostKeyFP l'empreinte épinglée au
// premier « Tester » (vide au premier) ; Bucket et Region restent vides.
type ResticExternalProvisionParams struct {
	DestinationID string `json:"destination_id"`
	Kind          string `json:"kind"`
	Endpoint      string `json:"endpoint"`
	Bucket        string `json:"bucket,omitempty"`
	Region        string `json:"region,omitempty"`
	RepoPath      string `json:"repo_path"`
	SFTPUser      string `json:"sftp_user,omitempty"`
	HostKeyFP     string `json:"host_key_fp,omitempty"`
}

func (p ResticExternalProvisionParams) Validate() error {
	if !IsDestinationID(p.DestinationID) {
		return errExternalDestination
	}
	if !IsExternalRepoPath(p.RepoPath) {
		return errExternalRepoPath
	}
	switch p.Kind {
	case ExternalKindS3:
		return p.validateS3()
	case ExternalKindSFTP:
		return p.validateSFTP()
	}
	return errExternalKind
}

func (p ResticExternalProvisionParams) validateS3() error {
	if p.SFTPUser != "" || p.HostKeyFP != "" {
		return errExternalFieldKind
	}
	if _, err := ParseS3Endpoint(p.Endpoint); err != nil {
		return err
	}
	if !IsS3Bucket(p.Bucket) {
		return errExternalBucket
	}
	if !IsS3Region(p.Region) {
		return errExternalRegion
	}
	return nil
}

func (p ResticExternalProvisionParams) validateSFTP() error {
	if p.Bucket != "" || p.Region != "" {
		return errExternalFieldKind
	}
	if _, _, err := ParseSFTPAddress(p.Endpoint); err != nil {
		return err
	}
	if !agentpolicy.IsAccountName(p.SFTPUser) {
		return errExternalSFTPUser
	}
	if p.HostKeyFP != "" && !IsHostKeyFP(p.HostKeyFP) {
		return errExternalHostKeyFP
	}
	return nil
}

// ResticExternalProvisionSecret est le secret de restic.external.provision,
// scellé pour l'agent avec l'ordre : les identifiants de CETTE machine, bornés
// à son préfixe, et le mot de passe de son dépôt. La source les garde en 0600.
// Chez SFTP, la machine se présente avec sa clé SSH, qu'elle tire elle-même :
// l'ordre n'en porte aucune, seul le mot de passe du dépôt voyage.
type ResticExternalProvisionSecret struct {
	AccessKey    string `json:"access_key,omitempty"` // #nosec G117 -- le champ existe pour porter un secret, le temps d'un ordre.
	SecretKey    string `json:"secret_key,omitempty"` // #nosec G117 -- idem.
	RepoPassword string `json:"repo_password"`        // #nosec G117 -- idem.
}

// ValidateFor juge le secret de la sorte de destination de l'ordre.
func (s ResticExternalProvisionSecret) ValidateFor(kind string) error {
	switch kind {
	case ExternalKindS3:
		if !IsS3Credential(s.AccessKey) || !IsS3Credential(s.SecretKey) {
			return errExternalCredential
		}
	case ExternalKindSFTP:
		if s.AccessKey != "" || s.SecretKey != "" {
			return errExternalFieldKind
		}
	default:
		return errExternalKind
	}
	if !IsResticPassword(s.RepoPassword) {
		return errResticPassword
	}
	return nil
}

func (ResticExternalProvisionSecret) String() string { return redactedResticSecret }

// GoString : un %#v ne rend pas non plus les trois secrets.
func (ResticExternalProvisionSecret) GoString() string { return redactedResticSecret }

func (ResticExternalProvisionSecret) LogValue() slog.Value {
	return slog.StringValue(redactedResticSecret)
}

// ExternalSFTPReport est ce que la source rapporte de sa mise à disposition
// chez un serveur SFTP, réussie ou non : la clé PUBLIQUE qu'elle a tirée, à
// poser chez le fournisseur, et l'empreinte de la clé de l'hôte qu'elle a vue.
// La clé privée ne quitte jamais la machine.
type ExternalSFTPReport struct {
	PublicKey string `json:"public_key"`
	HostKeyFP string `json:"host_key_fp"`
}

func (r ExternalSFTPReport) Validate() error {
	if !sshPublicKeyPattern.MatchString(r.PublicKey) {
		return errExternalPublicKey
	}
	if !IsHostKeyFP(r.HostKeyFP) {
		return errExternalHostKeyFP
	}
	return nil
}

// validateRepository juge le couple user/repo de restic.retain et
// restic.verify : le dépôt d'une cible se nomme par son utilisateur, celui
// d'une destination par repo, jamais les deux, jamais aucun.
func validateRepository(user, repo string) error {
	switch {
	case user != "" && repo == "":
		if !IsResticUser(user) {
			return errResticUser
		}
	case user == "" && repo != "":
		if _, isExternal := ExternalDestinationOf(repo); !isExternal {
			return errExternalDestination
		}
	default:
		return errExternalRepository
	}
	return nil
}

// repositoryRight : le dépôt d'une destination est celui de la source elle-même,
// au droit restic.database, que restic.produce couvre ; celui d'une cible
// garde le droit du genre.
func repositoryRight(repo, targetRight string) string {
	if repo != "" {
		return agentpolicy.CapabilityResticDatabase
	}
	return targetRight
}
