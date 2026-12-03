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

// La destination externe (E3) : un stockage S3 loué où chaque machine source a
// SON dépôt restic, avec SES identifiants. Une destination n'est pas une
// machine : la source sauvegarde seule, purge seule et vérifie seule son
// dépôt, au droit restic.produce. Ce fichier tient ses types ; destination.go
// ses gestes, plan.go son plan d'office.

// DestinationKindS3 est la seule sorte de destination qu'on sait faire.
const DestinationKindS3 = agentwire.ExternalKindS3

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
// plus rien à recevoir.
func (s ExternalSecrets) isLost() bool {
	return s.AccessKey == "" || s.SecretKey == "" || s.RepoPassword == ""
}

// TestOutcome est le verdict de « Tester », celui de ses sources : l'état
// d'un ordre, une raison fermée.
type TestOutcome struct {
	State  string
	Reason string
	At     time.Time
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
	// Ce que chaque dépôt garde : jamais sous trois instantanés, plancher de
	// l'agent.
	Retention Retention
	// DatabaseIncluded : la base de Kagu part chez cette destination, par
	// l'agent de la machine Kagu (cochée d'avance, R-E3-2).
	DatabaseIncluded bool
	CreatedAt        time.Time
	Test             TestOutcome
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
	// ProvisionedAt : la mise à disposition a réussi ; zéro avant. Sans elle,
	// la source ne sauvegarde pas.
	ProvisionedAt time.Time
	Provision     ProvisionOutcome
	Retain        RetainOutcome
	Verify        VerifyOutcome
}

// ProvisionOutcome est le dernier restic.external.provision d'une source.
type ProvisionOutcome struct {
	RunID  string
	State  string
	Reason string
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
// machine source, bornés à son préfixe chez le fournisseur (R-E3-14).
type SourceCredentials struct {
	MachineID string
	AccessKey string
	SecretKey string
}

func (SourceCredentials) String() string { return redactedSecrets }

func (SourceCredentials) GoString() string { return redactedSecrets }

func (SourceCredentials) LogValue() slog.Value { return slog.StringValue(redactedSecrets) }

// DestinationDefinition est ce que l'opérateur saisit pour créer une destination.
type DestinationDefinition struct {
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
	// ErrDestinationExists : le store le rend sur le nom pris.
	ErrDestinationExists = refusal.Conflict("restic.destination_exists", "an external destination already has this name")

	ErrDestinationNameInvalid     = refusal.Invalid("restic.destination_name_invalid", "the name must be 1 to 80 printable characters")
	ErrDestinationEndpointInvalid = refusal.Invalid("restic.destination_endpoint_invalid", "the address is an https URL without a path, credentials or query")
	ErrDestinationBucketInvalid   = refusal.Invalid("restic.destination_bucket_invalid", "the bucket is not a valid S3 bucket name")
	ErrDestinationRegionInvalid   = refusal.Invalid("restic.destination_region_invalid", "the region is lowercase letters, digits and dashes")
	ErrDestinationPrefixInvalid   = refusal.Invalid("restic.destination_prefix_invalid", "the prefix is lowercase letters, digits, dots, dashes, and slashes between segments")
	ErrDestinationNoSource        = refusal.Invalid("restic.destination_no_source", "a destination needs at least one source machine with its own credentials")
	ErrDestinationCredential      = refusal.Invalid("restic.destination_credential_invalid", "an access key and a secret key are 8 to 256 printable characters without a space")
	ErrDestinationSourceTwice     = refusal.Invalid("restic.destination_source_twice", "a machine has one repository on a destination")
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
