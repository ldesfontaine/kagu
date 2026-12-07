package restic

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/recovery"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La destination externe (E3) : un stockage S3 ou SFTP loué où chaque machine
// source a SON dépôt restic, avec SES identifiants (chez SFTP : son compte et sa
// clé SSH, que la machine tire elle-même). Une destination n'est pas une
// machine : la source sauvegarde seule, purge seule et vérifie seule son
// dépôt, au droit restic.produce. Ce fichier tient ses types ; destination.go
// ses gestes, plan.go son plan d'office.

// Les sortes de destination qu'on sait faire.
const (
	DestinationKindS3   = agentwire.ExternalKindS3
	DestinationKindSFTP = agentwire.ExternalKindSFTP
)

// ExternalSecrets sont les trois secrets d'une source chez sa destination.
// Ils se masquent d'eux-mêmes dans un %v, un journal ou un JSON écrit par
// mégarde.
type ExternalSecrets struct {
	AccessKey    string
	SecretKey    string
	RepoPassword string
}

func (ExternalSecrets) String() string { return redactedSecrets }

func (ExternalSecrets) GoString() string { return redactedSecrets }

func (ExternalSecrets) LogValue() slog.Value { return slog.StringValue(redactedSecrets) }

func (ExternalSecrets) MarshalJSON() ([]byte, error) { return []byte(`"` + redactedSecrets + `"`), nil }

// isLost : la clé du serveur a été perdue (kagu secrets forget), la source n'a
// plus rien à recevoir. Chez SFTP, AccessKey est le compte (jamais secret en
// soi, mais scellé avec les autres) et SecretKey n'existe pas.
func (s ExternalSecrets) isLost(kind string) bool {
	if kind == DestinationKindSFTP {
		return s.AccessKey == "" || s.RepoPassword == ""
	}
	return s.AccessKey == "" || s.SecretKey == "" || s.RepoPassword == ""
}

// TestOutcome est le verdict de « Tester », celui de ses sources : l'état
// d'un ordre, une raison fermée.
type TestOutcome struct {
	State  string
	Reason string
	At     time.Time
}

// Verdict est ce que « Tester » a éprouvé (R-E3-14, R-E3-15) : nil tant
// qu'aucun test ne l'a établi, jamais « vrai » par défaut.
type Verdict struct {
	// Scoped : les identifiants de chaque source se sont vu refuser le dépôt
	// de chacune des autres.
	Scoped *bool
	// Locked : chaque source s'est vu refuser l'effacement de la version de
	// son objet témoin. La durée de rétention n'est pas éprouvée.
	Locked *bool
	// SingleMachine : les identifiants d'une source listent le dépôt d'une
	// autre ; la destination ne sert qu'une machine (R-SAUV-9).
	SingleMachine *bool
	// UnlockedReason : l'issue du témoin qui a manqué quand Locked est faux.
	UnlockedReason string
}

// Destination est un stockage externe déclaré. La clé de secours n'y figure
// pas : elle est montrée une fois, à la création, et ne se relit jamais.
type Destination struct {
	ID       string
	Name     string
	Kind     string
	Endpoint string
	Bucket   string
	Region   string
	// Le préfixe commun des dépôts de ses sources.
	Prefix string
	// SFTPHostKeyFP : l'empreinte de la clé de l'hôte SFTP, épinglée au
	// premier « Tester » et vérifiée ensuite ; vide avant, et pour S3.
	SFTPHostKeyFP string
	// Ce que chaque dépôt garde : jamais sous trois instantanés, plancher de
	// l'agent.
	Retention Retention
	// DatabaseIncluded : la base de Kagu part chez cette destination, par
	// l'agent de la machine Kagu (cochée d'avance, R-E3-2).
	DatabaseIncluded bool
	CreatedAt        time.Time
	Test             TestOutcome
	Verdict          Verdict
}

// ExternalSource est une machine source chez une destination : son dépôt, ses
// secrets (vides quand le store liste), et le dernier ordre de sa mise à
// disposition, de sa rétention et de sa vérification.
type ExternalSource struct {
	DestinationID string
	MachineID     string
	MachineName   string
	// Calculé une fois par le serveur, jamais décidé par la source : un
	// renommage de la machine ne change pas son dépôt.
	RepoPath string
	Secrets  ExternalSecrets
	// SFTPPublicKey : la clé publique que la machine a tirée pour cette
	// destination, à poser chez le fournisseur ; vide avant sa mise à
	// disposition, et pour S3. Rien de secret.
	SFTPPublicKey string
	// ProvisionedAt : la mise à disposition a réussi ; zéro avant. Sans elle,
	// la source ne sauvegarde pas.
	ProvisionedAt time.Time
	Provision     ProvisionOutcome
	Retain        RetainOutcome
	Verify        VerifyOutcome
	// Les deux essais du dernier « Tester » : l'objet témoin et le voisin.
	Witness   ProbeOutcome
	Neighbour ProbeOutcome
}

// ProvisionOutcome est le dernier restic.external.provision d'une source.
type ProvisionOutcome struct {
	RunID  string
	State  string
	Reason string
}

// TestProbe nomme l'un des deux essais de « Tester ».
type TestProbe string

const (
	TestProbeWitness   TestProbe = "witness"
	TestProbeNeighbour TestProbe = "neighbour"
)

// ProbeOutcome est le dernier ordre d'un essai : son état, sa raison d'échec,
// et l'issue fermée que l'agent a rapportée.
type ProbeOutcome struct {
	RunID   string
	State   string
	Reason  string
	Outcome string
}

func (s ExternalSource) repo() repoKey {
	return repoKey{source: s.MachineID, destination: s.DestinationID}
}

// Exclusion est un service sorti du plan d'une destination, par qui et quand.
type Exclusion struct {
	DestinationID string
	ServiceID     string
	CreatedBy     string
	CreatedAt     time.Time
}

// EnvironmentRef est un environnement tel que la page Sauvegardes le montre :
// sa case « sauvegarder cet environnement » (R-E3-18).
type EnvironmentRef struct {
	ID          string
	Name        string
	ProjectName string
	Main        bool
	Backup      bool
}

// SourceCredentials sont les identifiants qu'un opérateur saisit pour une
// machine source, bornés à son préfixe chez le fournisseur (R-E3-14). Chez
// SFTP, AccessKey est le compte de la machine et SecretKey reste vide : sa clé
// SSH, la machine la tire elle-même.
type SourceCredentials struct {
	MachineID string
	AccessKey string
	SecretKey string
}

func (SourceCredentials) String() string { return redactedSecrets }

func (SourceCredentials) GoString() string { return redactedSecrets }

func (SourceCredentials) LogValue() slog.Value { return slog.StringValue(redactedSecrets) }

// DestinationDefinition est ce que l'opérateur saisit pour créer une
// destination. Chez SFTP, Endpoint est « hôte[:port] » ; Bucket et Region
// restent vides.
type DestinationDefinition struct {
	// Vide : S3.
	Kind     string
	Name     string
	Endpoint string
	Bucket   string
	Region   string
	// Vide : le nom du produit.
	Prefix  string
	Sources []SourceCredentials
}

// CreatedDestination est ce que la création rend, une fois : la destination et
// sa clé de secours. Aucune route ne la rend une seconde fois.
type CreatedDestination struct {
	Destination Destination
	RecoveryKey recovery.Key
}

var (
	ErrDestinationNotFound = errors.New("external destination not found")
	// ErrHostKeyPinnedOther : l'empreinte d'hôte épinglée entre-temps n'est pas
	// celle de ce rapport ; rien n'est gardé.
	ErrHostKeyPinnedOther = errors.New("sftp host key pinned to another fingerprint")
	// ErrDestinationExists : le store le rend sur le nom pris.
	ErrDestinationExists = refusal.Conflict("restic.destination_exists", "an external destination already has this name")

	ErrDestinationNameInvalid     = refusal.Invalid("restic.destination_name_invalid", "the name must be 1 to 80 printable characters")
	ErrDestinationKindInvalid     = refusal.Invalid("restic.destination_kind_invalid", "a destination is an S3 bucket or an SFTP server")
	ErrDestinationEndpointInvalid = refusal.Invalid("restic.destination_endpoint_invalid", "the address is an https URL without a path, credentials or query")
	ErrDestinationSFTPAddress     = refusal.Invalid("restic.destination_sftp_address_invalid", "the address of an SFTP server is a host name or an IP address, with an optional port")
	ErrDestinationSFTPAccount     = refusal.Invalid("restic.destination_sftp_account_invalid", "an SFTP account is a lowercase login name, and a machine has no secret key there: it draws its own SSH key")
	ErrDestinationSFTPFields      = refusal.Invalid("restic.destination_sftp_fields", "an SFTP server has neither bucket nor region")
	ErrDestinationBucketInvalid   = refusal.Invalid("restic.destination_bucket_invalid", "the bucket is not a valid S3 bucket name")
	ErrDestinationRegionInvalid   = refusal.Invalid("restic.destination_region_invalid", "the region is lowercase letters, digits and dashes")
	ErrDestinationPrefixInvalid   = refusal.Invalid("restic.destination_prefix_invalid", "the prefix is lowercase letters, digits, dots, dashes, and slashes between segments")
	ErrDestinationNoSource        = refusal.Invalid("restic.destination_no_source", "a destination needs at least one source machine with its own credentials")
	ErrDestinationCredential      = refusal.Invalid("restic.destination_credential_invalid", "an access key and a secret key are 8 to 256 printable characters without a space")
	ErrDestinationSourceTwice     = refusal.Invalid("restic.destination_source_twice", "a machine has one repository on a destination")
	// R-E3-14 : une paire par machine, refusée à la saisie, avant qu'elle ne
	// parte vers un agent.
	ErrDestinationSameCredential = refusal.Invalid("restic.destination_same_credential", "two machines cannot share the same credentials")
	// R-SAUV-9 : des identifiants qui ouvrent le dépôt d'une autre machine ;
	// la destination ne sert qu'une machine, fermée si elle en a plusieurs.
	ErrDestinationSingleMachine = refusal.Conflict("restic.destination_single_machine", "these credentials open the repositories of other machines: this destination serves one machine only")
	// Les identifiants d'une source n'écrivent pas l'objet témoin sous son dépôt.
	ErrDestinationWriteRefused = refusal.Conflict("restic.destination_write_refused", "the credentials of a source cannot write under its own repository")
	// Supprimer une destination retape son nom.
	ErrDestinationConfirmName = refusal.Invalid("restic.destination_confirm_name", "deleting a destination asks for its name")
	// La source n'a pas la mise à disposition : « Tester » d'abord.
	ErrDestinationNotTested  = refusal.Conflict("restic.destination_not_tested", "the source has not been provisioned on this destination: test it first")
	ErrDestinationSecretLost = refusal.Conflict("restic.destination_secret_lost", "the credentials of this source were lost with the server key: enter them again")
	ErrExclusionUnknown      = refusal.Invalid("restic.exclusion_unknown", "the service is not a service the destination backs up")
)

// ExternalStore est ce que le composant attend de la base pour les
// destinations externes ; le paquet store le fournit.
type ExternalStore interface {
	// InsertExternalDestination écrit la destination, ses sources et la clé
	// de secours, scellée, d'un coup ; ErrDestinationExists sur le nom pris.
	InsertExternalDestination(ctx context.Context, destination Destination, key recovery.Key, sources []ExternalSource) error
	ListExternalDestinations(ctx context.Context) ([]Destination, error)
	GetExternalDestination(ctx context.Context, id string) (Destination, error)
	// DeleteExternalDestination efface la destination, ses sources, ses
	// exclusions et ses sauvegardes ; ErrDestinationNotFound.
	DeleteExternalDestination(ctx context.Context, id string) error
	NoteExternalTest(ctx context.Context, id string, outcome TestOutcome) error
	// NoteExternalVerdict écrit le verdict de « Tester », qui remplace le précédent.
	NoteExternalVerdict(ctx context.Context, id string, verdict Verdict) error
	// NoteExternalSFTP garde la clé publique de la source et épingle l'empreinte
	// de l'hôte, une fois : une empreinte déjà épinglée ne change jamais.
	NoteExternalSFTP(ctx context.Context, destinationID, machineID, publicKey, hostKeyFP string) error
	// ResetExternalTest efface le verdict et les essais des sources : un
	// test recommence.
	ResetExternalTest(ctx context.Context, id string) error
	// ExternalRecoveryKey rouvre la clé de secours : pour dériver le mot de
	// passe du dépôt d'une source ajoutée, jamais pour une route.
	ExternalRecoveryKey(ctx context.Context, id string) (recovery.Key, error)
	// AddExternalSource écrit une source de plus, ses secrets scellés pour sa
	// ligne. Dans la même transaction, il relit la destination et ses sources
	// et rend le refus de Destination.JudgeSources ; ErrDestinationSourceTwice
	// sur une machine déjà source. Le verdict et le test s'effacent : la
	// source ajoutée n'a pas été éprouvée.
	AddExternalSource(ctx context.Context, source ExternalSource) error
	// SetExternalDatabaseIncluded coche ou décoche la base ; ErrDestinationNotFound.
	SetExternalDatabaseIncluded(ctx context.Context, id string, included bool) error

	// ListExternalSources rend les sources, sans leurs secrets.
	ListExternalSources(ctx context.Context) ([]ExternalSource, error)
	// GetExternalSource rend la source, ses secrets ouverts : pour un ordre.
	GetExternalSource(ctx context.Context, destinationID, machineID string) (ExternalSource, error)
	// NoteExternalProvision écrit l'ordre de mise à disposition ; réussi, la
	// source est mise à disposition à cet instant.
	NoteExternalProvision(ctx context.Context, destinationID, machineID string, outcome ProvisionOutcome, at time.Time) error
	FindExternalSourceByProvisionRun(ctx context.Context, machineID, runID string) (ExternalSource, error)
	// NoteExternalProbe écrit le dernier ordre d'un essai d'une source.
	NoteExternalProbe(ctx context.Context, probe TestProbe, destinationID, machineID string, outcome ProbeOutcome) error
	FindExternalSourceByProbeRun(ctx context.Context, probe TestProbe, machineID, runID string) (ExternalSource, error)
	NoteExternalRetain(ctx context.Context, destinationID, machineID string, outcome RetainOutcome) error
	// NoteExternalVerify écrit la dernière vérification ; la dernière
	// réussite n'avance que sur une réussite.
	NoteExternalVerify(ctx context.Context, destinationID, machineID string, outcome VerifyOutcome) error
	FindExternalSourceByVerifyRun(ctx context.Context, machineID, runID string) (ExternalSource, error)

	ListExternalExclusions(ctx context.Context) ([]Exclusion, error)
	InsertExternalExclusion(ctx context.Context, exclusion Exclusion) error
	DeleteExternalExclusion(ctx context.Context, destinationID, serviceID string) error

	// ListResticEnvironments rend les environnements avec leur case.
	ListResticEnvironments(ctx context.Context) ([]EnvironmentRef, error)
}

// sourcesOfDestination rend, d'une liste, celles d'une destination.
func sourcesOfDestination(sources []ExternalSource, destinationID string) []ExternalSource {
	return slices.DeleteFunc(slices.Clone(sources), func(source ExternalSource) bool { return source.DestinationID != destinationID })
}
