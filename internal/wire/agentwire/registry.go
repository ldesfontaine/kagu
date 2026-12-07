package agentwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Spec est un genre d'ordre, déclaré une fois (R-A1-1) : le type de ses
// paramètres, le droit qu'il exige de l'agent, les ancres qui le bornent et
// les champs que le journal local en garde. Le serveur et l'agent lisent ce
// registre ; aucune autre table ne dit ces faits d'un genre.
type Spec struct {
	Kind Kind
	// Le numéro du genre, que l'agent annonce avec lui (« agent.ping@1 ») : un
	// genre qui s'élargit le monte, et le serveur ne l'envoie qu'à un agent
	// qui annonce ce numéro ou un plus haut (R-B2-8).
	Revision int
	// Le plus bas numéro auquel le serveur envoie encore ce genre quand
	// l'ordre n'emploie pas ce que Revision a ajouté ; 0 : Revision. Le
	// domaine refuse lui-même l'ordre qui l'emploie (FIX-ARB89-OLDAGENT).
	SentFrom int
	// Un nom de droit d'agentpolicy, toujours par sa constante (R-A1-14) ;
	// vide quand le genre calcule son droit (rightOf).
	Right string
	// rightOf calcule le droit sur les paramètres décodés (R-A1-1) ; vide :
	// l'ordre ne se lit pas. Nil : le droit est Right.
	rightOf func(params any) string
	// Vrai pour le seul genre que le serveur ne juge pas d'avance (ARB-1,
	// right.request) : il part même quand l'agent a rapporté ne pas tenir son
	// droit, et l'agent le juge seul. Les autres gardent le jugement d'avance
	// (R-DROIT-4).
	AgentJudgesAlone bool
	// Les ancres qui bornent ce genre, et la valeur de l'ordre que chacune juge.
	Anchors []AnchorCheck
	// Les champs des paramètres que le journal local retient : jamais un
	// secret, jamais un contenu (compose, certificat, clés). Vide : rien.
	Journal []string
	// decodeParams lit les paramètres dans leur type, strictement.
	decodeParams func(raw []byte) (any, error)
	// decodeSecret lit le champ secret dans son type ; nil : le genre n'en
	// porte pas.
	decodeSecret func(raw []byte) (any, error)
}

// AnchorCheck dit quelle valeur de l'ordre décodé un type d'ancre juge.
type AnchorCheck struct {
	Anchor string
	// value rend la valeur ; vide quand l'ordre n'en donne pas de lisible.
	value func(params any) string
	// applies dit si l'ancre borne cet ordre. Des paramètres
	// qui ne se lisent pas sont bornés : seul un ordre lu qui n'est pas du
	// ressort de l'ancre n'en présente aucune valeur.
	applies func(params any) bool
}

// Option complète la déclaration d'un genre.
type Option func(*Spec)

// Journal nomme les champs que le journal local retient.
func Journal(fields ...string) Option {
	return func(spec *Spec) { spec.Journal = fields }
}

// Anchored dit qu'un type d'ancre borne le genre, sur la valeur que value tire
// des paramètres décodés. P doit être le type des paramètres du genre : un
// autre type ne présente aucune valeur, et l'ordre sort de l'ancre.
func Anchored[P any](name string, value func(P) string) Option {
	return AnchoredWhen(name, func(P) bool { return true }, value)
}

// AnchoredWhen fait comme Anchored, mais l'ancre ne borne que les ordres pour
// lesquels applies est vrai (restic.backup : l'invité, pas le service). Pour
// les autres, l'ordre ne présente rien à cette ancre, pas même une valeur vide.
func AnchoredWhen[P any](name string, applies func(P) bool, value func(P) string) Option {
	check := AnchorCheck{
		Anchor: name,
		value: func(params any) string {
			typed, ok := params.(P)
			if !ok {
				return ""
			}
			return value(typed)
		},
		applies: func(params any) bool {
			typed, ok := params.(P)
			return !ok || applies(typed)
		},
	}
	return func(spec *Spec) { spec.Anchors = append(spec.Anchors, check) }
}

// JudgedByTheAgentAlone dit que le serveur ne juge pas le droit du genre
// avant de l'envoyer : l'exception d'ARB-1, déclarée ici et nulle part
// ailleurs.
func JudgedByTheAgentAlone() Option {
	return func(spec *Spec) { spec.AgentJudgesAlone = true }
}

// AtRevision pose le numéro d'un genre qui s'est élargi (R-B2-8) : le
// serveur ne l'envoie qu'à un agent qui annonce ce numéro.
func AtRevision(revision int) Option {
	return func(spec *Spec) { spec.Revision = revision }
}

// SentFromRevision abaisse le numéro à partir duquel le serveur envoie le
// genre : un ordre qui n'emploie pas le champ ajouté part encore vers un
// agent d'avant. Au domaine de refuser l'ordre qui l'emploie.
func SentFromRevision(revision int) Option {
	return func(spec *Spec) { spec.SentFrom = revision }
}

// MinimumRevision rend le numéro qu'un agent doit annoncer pour recevoir ce
// genre sans emploi du champ ajouté.
func (spec Spec) MinimumRevision() int {
	if spec.SentFrom != 0 {
		return spec.SentFrom
	}
	return spec.Revision
}

// WithSecret dit que le genre porte un champ secret, du type S.
func WithSecret[S any]() Option {
	return func(spec *Spec) {
		spec.decodeSecret = func(raw []byte) (any, error) {
			var secret S
			if err := StrictDecode(raw, &secret); err != nil {
				return nil, err
			}
			return secret, nil
		}
	}
}

// Define déclare un genre dont les paramètres sont du type P.
func Define[P any](kind Kind, right string, options ...Option) Spec {
	return newSpec(kind, right, decoderOf[P](), options)
}

// decoderOf lit des paramètres du type P, strictement.
func decoderOf[P any]() func(raw []byte) (any, error) {
	return func(raw []byte) (any, error) {
		var params P
		if err := StrictDecode(raw, &params); err != nil {
			return nil, err
		}
		return params, nil
	}
}

// DefineRightOf déclare un genre dont les paramètres sont du type P et dont
// le droit se calcule sur eux, décodés, par rightOf (R-A1-1).
func DefineRightOf[P any](kind Kind, rightOf func(P) string, options ...Option) Spec {
	spec := newSpec(kind, "", decoderOf[P](), options)
	spec.rightOf = func(params any) string {
		typed, ok := params.(P)
		if !ok {
			return ""
		}
		return rightOf(typed)
	}
	return spec
}

// DefineWithoutParams déclare un genre qui ne porte aucun paramètre.
func DefineWithoutParams(kind Kind, right string, options ...Option) Spec {
	decode := func(raw []byte) (any, error) {
		if len(raw) != 0 {
			return nil, ErrNotCanonical
		}
		return nil, nil
	}
	return newSpec(kind, right, decode, options)
}

func newSpec(kind Kind, right string, decode func([]byte) (any, error), options []Option) Spec {
	spec := Spec{Kind: kind, Revision: 1, Right: right, decodeParams: decode}
	for _, option := range options {
		option(&spec)
	}
	return spec
}

// registry est la liste des genres d'ordres, dans l'ordre où ils s'affichent.
// Les observations (logs, logs_stop, probes, image_checks, restic_relay) n'y
// sont pas : elles ne sont pas signées. agent.server_key n'y est plus : la clé
// du serveur ne change que par « agent trust », en root (R-A3-9).
var registry = []Spec{
	DefineWithoutParams(KindAgentPing, agentpolicy.CapabilityObserve),
	Define[AgentUpdateParams](KindAgentUpdate, agentpolicy.CapabilityAgentUpdate, Journal("version", "parcel")),
	DefineWithoutParams(KindAgentRollback, agentpolicy.CapabilityAgentUpdate),
	Define[BackupReceiveParams](KindBackupReceive, agentpolicy.CapabilityBackupReceive, Journal("parcel", "path")),
	Define[BackupPruneParams](KindBackupPrune, agentpolicy.CapabilityBackupReceive, Journal("path", "prefix", "keep")),
	Define[BackupProduceParams](KindBackupProduce, agentpolicy.CapabilityBackupProduce,
		Journal("producer", "target", "prefix", "recipient", "parcel"),
		Anchored(anchor.BackupRecipient, func(params BackupProduceParams) string { return params.Recipient }),
		Anchored(anchor.BackupGuest, func(params BackupProduceParams) string { return params.Target })),
	// @3 : l'ordre porte `files` (T06-31, FIX-ARB89-OLDAGENT) en plus du dossier
	// à part du projet Compose, @2 (R-D1-7, QA-33, ARB-40). Sans fichier, l'ordre
	// part dès @2 ; avec, le domaine exige @3 avant l'envoi.
	Define[DockerParams](KindDockerDeploy, agentpolicy.CapabilityDockerDeploy, Journal("service_id", "project", "folder"), WithSecret[DockerSecret](), AtRevision(DockerFilesRevision), SentFromRevision(DockerFolderRevision)),
	Define[DockerParams](KindDockerUpdate, agentpolicy.CapabilityDockerUpdate, Journal("service_id", "project", "folder"), WithSecret[DockerSecret](), AtRevision(DockerFilesRevision), SentFromRevision(DockerFolderRevision)),
	Define[DockerRollbackParams](KindDockerRollback, agentpolicy.CapabilityDockerUpdate, Journal("project")),
	Define[ServiceParams](KindDockerStop, agentpolicy.CapabilityDockerUpdate, Journal("service_id", "project", "folder")),
	Define[ServiceParams](KindDockerStart, agentpolicy.CapabilityDockerUpdate, Journal("service_id", "project", "folder")),
	Define[ServiceParams](KindDockerRemove, agentpolicy.CapabilityDockerUpdate, Journal("service_id", "project", "folder")),
	Define[ServiceParams](KindDockerPurge, agentpolicy.CapabilityDockerUpdate, Journal("service_id", "project", "folder")),
	Define[ProxmoxGuestParams](KindProxmoxStart, agentpolicy.CapabilityProxmoxPower, Journal("vmid", "type")),
	Define[ProxmoxGuestParams](KindProxmoxShutdown, agentpolicy.CapabilityProxmoxPower, Journal("vmid", "type")),
	Define[ProxmoxGuestParams](KindProxmoxSnapshot, agentpolicy.CapabilityProxmoxSnapshot, Journal("vmid", "type", "snapshot")),
	Define[ProxmoxGuestParams](KindProxmoxSnapshotDelete, agentpolicy.CapabilityProxmoxSnapshot, Journal("vmid", "type", "snapshot")),
	Define[ResticTargetSetupParams](KindResticTargetSetup, agentpolicy.CapabilityResticTarget, Journal("listen", "port")),
	Define[ResticUserAddParams](KindResticUserAdd, agentpolicy.CapabilityResticTarget, Journal("user"), WithSecret[ResticUserSecret]()),
	Define[ResticUserRemoveParams](KindResticUserRemove, agentpolicy.CapabilityResticTarget, Journal("user")),
	Define[ResticProvisionParams](KindResticProvision, agentpolicy.CapabilityResticProduce,
		Journal("target", "host", "port", "user"), WithSecret[ResticProvisionSecret](),
		Anchored(anchor.ResticTargetCert, func(params ResticProvisionParams) string { return PEMFingerprint(params.Certificate) })),
	// restic.external.provision : le dépôt d'une destination S3, identifiants et mot de passe dans le secret.
	// @2 : la sorte sftp ; un agent du numéro 1 ne reçoit aucune mise à disposition.
	Define[ResticExternalProvisionParams](KindResticExternalProvision, agentpolicy.CapabilityResticDatabase,
		Journal("destination_id", "kind", "endpoint", "bucket", "region", "repo_path", "sftp_user"), WithSecret[ResticExternalProvisionSecret](),
		AtRevision(ResticExternalSFTPRevision)),
	// Les deux essais de « Tester » : sans secret, l'agent essaie avec les identifiants de sa mise à disposition.
	Define[ResticExternalWitnessParams](KindResticExternalWitness, agentpolicy.CapabilityResticDatabase, Journal("destination_id")),
	Define[ResticExternalNeighbourParams](KindResticExternalNeighbour, agentpolicy.CapabilityResticDatabase, Journal("destination_id", "neighbour_paths")),
	// @2 : le dépôt peut être celui d'une destination externe (« external:<id> »).
	// @3 : la portée « database » (le dossier des sauvegardes de la base), au droit
	// restic.database ; les autres portées gardent restic.produce.
	DefineRightOf(KindResticBackup, backupRight,
		Journal("target", "scope", "vmid", "guest_type", "service", "force_relay"), AtRevision(ResticDatabaseRevision),
		AnchoredWhen(anchor.BackupGuest,
			func(params ResticBackupParams) bool { return params.Scope == ResticScopeVM },
			func(params ResticBackupParams) string { return strconv.Itoa(params.VMID) })),
	// @2 : la rétention et la vérification d'un dépôt externe se font à la source, au droit restic.database (restic.produce le couvre).
	DefineRightOf(KindResticRetain, func(params ResticRetainParams) string {
		return repositoryRight(params.Repo, agentpolicy.CapabilityResticTarget)
	}, Journal("user", "repo", "keep_last", "keep_daily", "keep_weekly", "keep_monthly", "keep_yearly"), WithSecret[ResticRetainSecret](), AtRevision(ResticExternalRevision)),
	DefineRightOf(KindResticVerify, func(params ResticVerifyParams) string {
		return repositoryRight(params.Repo, agentpolicy.CapabilityResticVerify)
	}, Journal("user", "repo"), WithSecret[ResticVerifySecret](), AtRevision(ResticExternalRevision)),
	Define[ResticBrowseParams](KindResticBrowse, agentpolicy.CapabilityResticBrowse, Journal("user", "snapshot", "path"), WithSecret[ResticBrowseSecret]()),
	Define[ResticRestoreParams](KindResticRestore, agentpolicy.CapabilityResticRestore, Journal("target", "snapshot", "path", "stamp")),
	DefineRightOf(KindRightRequest, requestedRight, Journal("right", "value"), JudgedByTheAgentAlone()),
}

// backupRight : le droit d'un restic.backup se lit sur sa portée.
func backupRight(params ResticBackupParams) string {
	return RightOfBackupScope(params.Scope)
}

// RightOfBackupScope : la base se sauvegarde au droit étroit restic.database
// (restic.produce le couvre), le reste au droit restic.produce. Le serveur
// juge avec cette fonction ce que l'agent juge à l'ordre.
func RightOfBackupScope(scope string) string {
	if scope == ResticScopeDatabase {
		return agentpolicy.CapabilityResticDatabase
	}
	return agentpolicy.CapabilityResticProduce
}

// AnnouncedKinds rend ce que cet agent annonce à l'ouverture de son flux :
// chaque genre du registre, à son numéro, et ce qu'il sait lire de l'enveloppe
// (le champ secret scellé ; le plancher et la co-signature s'y ajouteront
// quand il les saura).
func AnnouncedKinds() machine.OrderKinds {
	kinds := make(machine.OrderKinds, len(registry)+1)
	for _, spec := range registry {
		kinds[string(spec.Kind)] = spec.Revision
	}
	kinds[SealedSecretKind] = SealedSecretRevision
	return kinds
}

// SpecOf rend la déclaration d'un genre ; faux pour un genre hors du registre.
func SpecOf(kind Kind) (Spec, bool) {
	for _, spec := range registry {
		if spec.Kind == kind {
			return spec, true
		}
	}
	return Spec{}, false
}

// ErrNotCanonical : des octets qui ne sont pas ceux que json.Marshal écrit
// pour leur type (clé inconnue, répétée, d'une autre casse, espace, ordre des
// clés). L'agent refuse l'ordre bad_order.
var ErrNotCanonical = errors.New("not the canonical encoding of its type")

// StrictDecode lit raw dans into, puis exige que json.Marshal le réécrive
// octet pour octet (R-A1-2, R-A1-3) : ce que l'agent juge et exécute est
// alors exactement ce que le serveur a signé. Comme CheckCompose, on rend à
// nouveau et on compare.
func StrictDecode(raw []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return fmt.Errorf("%w: %w", ErrNotCanonical, err)
	}
	encoded, err := json.Marshal(into)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotCanonical, err)
	}
	if !bytes.Equal(encoded, raw) {
		return ErrNotCanonical
	}
	return nil
}

// ErrNotAnOrder : le genre n'est pas dans le registre.
var ErrNotAnOrder = errors.New("not an order kind")

// Order est un ordre lu : son genre, ses paramètres et son secret décodés
// dans leur type. Le juge, les ancres, le journal et l'exécuteur lisent cet
// objet-là, jamais les octets (R-A1-5).
type Order struct {
	Kind   Kind
	Params any
	// Nil quand l'ordre n'en porte pas.
	Secret any
	spec   Spec
}

// Decode lit les paramètres d'un ordre de ce genre, strictement.
func Decode(kind Kind, params json.RawMessage) (Order, error) {
	spec, known := SpecOf(kind)
	if !known {
		return Order{}, fmt.Errorf("%q: %w", kind, ErrNotAnOrder)
	}
	decoded, err := spec.decodeParams(params)
	if err != nil {
		return Order{}, fmt.Errorf("%s params: %w", kind, err)
	}
	return Order{Kind: kind, Params: decoded, spec: spec}, nil
}

// DecodeSecret lit le champ secret d'un ordre de ce genre, strictement
// (R-A1-4). Absent, il rend nil : l'exécuteur dit s'il le lui faut. Présent
// sur un genre qui n'en porte pas, il est refusé.
func DecodeSecret(kind Kind, secret json.RawMessage) (any, error) {
	spec, known := SpecOf(kind)
	switch {
	case !known:
		return nil, fmt.Errorf("%q: %w", kind, ErrNotAnOrder)
	case len(secret) == 0:
		return nil, nil
	case spec.decodeSecret == nil:
		return nil, fmt.Errorf("%s carries no secret: %w", kind, ErrNotCanonical)
	}
	decoded, err := spec.decodeSecret(secret)
	if err != nil {
		return nil, fmt.Errorf("%s secret: %w", kind, err)
	}
	return decoded, nil
}

// CarriesSecret dit si les ordres du genre portent un champ secret : il part
// scellé pour l'agent (R-D3-10), et seul un agent qui annonce sealed_secret@1
// en reçoit.
func (s Spec) CarriesSecret() bool {
	return s.decodeSecret != nil
}

// RightIsComputed dit si le droit du genre se calcule sur ses paramètres :
// il ne se lit qu'une fois l'ordre décodé (Order.Right).
func (s Spec) RightIsComputed() bool {
	return s.rightOf != nil
}

// Right rend le droit qu'exige l'ordre décodé : celui du genre, ou celui que
// le genre calcule sur ses paramètres ; vide si la demande ne se lit pas.
func (o Order) Right() string {
	if o.spec.rightOf == nil {
		return o.spec.Right
	}
	return o.spec.rightOf(o.Params)
}

// ErrOrderMalformed : un genre au droit calculé dont les paramètres ne se
// lisent pas n'a aucun droit à juger ; l'ordre ne part pas.
var ErrOrderMalformed = errors.New("order parameters do not read: no right to judge")

// RightOfParams rend le droit qu'exige un ordre de ce genre avec ces
// paramètres : celui du genre, ou celui que le genre calcule sur eux (R-A1-1).
// Un genre au droit calculé dont les paramètres ne se lisent pas, ou ne
// donnent aucun droit, rend ErrOrderMalformed : jamais un droit vide que le
// jugement prendrait pour rien à exiger.
func RightOfParams(kind Kind, params json.RawMessage) (string, error) {
	spec, known := SpecOf(kind)
	if !known {
		return "", fmt.Errorf("%q: %w", kind, ErrNotAnOrder)
	}
	if !spec.RightIsComputed() {
		return spec.Right, nil
	}
	order, err := Decode(kind, params)
	if err != nil || order.Right() == "" {
		return "", ErrOrderMalformed
	}
	return order.Right(), nil
}

// Presented rend, pour chaque ancre qui borne l'ordre, la valeur qu'il lui
// présente.
func (o Order) Presented() []anchor.Presented {
	return o.spec.presented(o.Params)
}

// PresentedOf fait comme Presented sur des paramètres encore en JSON (ceux
// d'un run gardé, ceux que le serveur va signer). Des paramètres qui ne se
// lisent pas ne présentent aucune valeur : l'ordre sort de chaque ancre qui
// borne son genre.
func PresentedOf(kind Kind, params json.RawMessage) []anchor.Presented {
	spec, known := SpecOf(kind)
	if !known {
		return nil
	}
	decoded, err := spec.decodeParams(params)
	if err != nil {
		decoded = nil
	}
	return spec.presented(decoded)
}

func (s Spec) presented(params any) []anchor.Presented {
	presented := make([]anchor.Presented, 0, len(s.Anchors))
	for _, check := range s.Anchors {
		if !check.applies(params) {
			continue
		}
		presented = append(presented, anchor.Presented{Name: check.Anchor, Value: check.value(params)})
	}
	return presented
}
