package verb

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Verb est un geste inscrit au registre, avec son niveau (A4). Route est le
// motif enregistré de la route d'opérateur qu'il ouvre, « POST /api/... » ;
// Label et Summary sont des clés de catalogue (fr et en). Params sont les
// segments {…} du chemin, dans l'ordre ; Target dit ce que le verbe vise,
// pour juger la portée d'un jeton : l'objet que nomme le segment {id}, ou,
// pour une route sans {id}, le champ du corps TargetField ; Body les champs
// JSON que la route attend. Ils sont déclarés et non déduits : le client d'un
// jeton les lit tels quels, sans parser de texte.
//
// Level dit ce qu'un jeton en fait (R-A4-2) : au niveau 1 il agit, et Reverse
// nomme le verbe qui le défait ; au niveau 2 il dépose une demande que
// l'opérateur confirme dans l'interface (internal/gesture/verbrequest), et le
// geste n'a pas d'inverse ; aux niveaux 3 et 4, il est refusé : Token est
// faux, et Reason dit pourquoi (une clé de catalogue). Order est le genre
// d'ordre que le geste envoie, Right le droit d'agent qu'il exige (celui du
// genre), vides si le geste n'envoie rien. Audit est l'action sous laquelle
// le geste, mené à son terme, s'écrit ; une route qui ne fait que le préparer
// (une demande de niveau 2, le plan d'apply) nomme la même action. Ces
// trois-là se croisent avec agentwire et audit dans
// TestRegistry_ThreeListsAgree (internal/edge/server).
//
// Also porte les autres routes du même geste (service.declare crée par un
// POST et modifie par un PUT) ; Bounded dit que le niveau 1 ne vaut que pour
// ce qui se défait : le serveur juge chaque requête d'un jeton, et fait du
// reste une demande, comme au niveau 2 (R-A4-13).
type Verb struct {
	ID     string
	Route  string
	Params []string
	Target Target
	// TargetField : le champ de Body qui nomme l'objet visé, pour une route
	// sans {id} ; vide sinon.
	TargetField string
	// ThroughLink : le segment {id} nomme un lien, et l'objet visé, un
	// service, est celui de son extrémité from (link.remove). Seule la cible
	// service le porte.
	ThroughLink bool
	Body        []string
	Label       string
	Summary     string
	Reverse     string
	Level       int
	Token       bool
	Reason      string
	Order       agentwire.Kind
	Right       string
	Audit       audit.Action
	Also        []Form
	Bounded     bool
	// VersionsOnly : un champ du corps que Body ne déclare pas n'est pas un
	// corps illisible (400), c'est un corps qui demande plus que des versions :
	// le handler du verbe le refuse 422 (R-D8-12), après la portée.
	VersionsOnly bool
	// Into : là où le verbe range son objet, nommé par le corps (service.move
	// range un service dans un environnement) ; vide sinon. Une portée juge
	// le départ, Target, et l'arrivée.
	Into Target
	// Erases : le geste retire ou supprime ce qu'il vise ; la demande d'un
	// jeton qui l'appelle a sa couleur à l'écran de l'opérateur.
	Erases bool
	// Egress dit que le verbe fait partir du serveur une requête vers une
	// destination que le jeton ne choisit pas : un dépôt déjà déclaré
	// (R-A4-20).
	Egress bool
}

// Field est un champ du corps d'un verbe avec son libellé, une clé de
// catalogue : la demande d'un jeton le montre à la personne qui confirme
// (R-A4-7). Les noms restent ceux de Body, que GET /api/token/verbs rend tels
// quels.
type Field struct {
	Name  string
	Label string
}

// FieldLabelKey est la clé de catalogue du libellé d'un champ, la même pour
// tout verbe qui le porte.
func FieldLabelKey(name string) string {
	return "verb_field." + name
}

// BodyFields rend les champs du corps, chacun avec son libellé, dans l'ordre
// de Body.
func (v Verb) BodyFields() []Field {
	fields := make([]Field, 0, len(v.Body))
	for _, name := range v.Body {
		fields = append(fields, Field{Name: name, Label: FieldLabelKey(name)})
	}
	return fields
}

// Form est une autre route d'un geste : son chemin, ses segments, ce qu'elle
// vise, par son segment {id}, et l'action d'audit qu'elle écrit. Niveau,
// corps et inverse sont ceux du verbe ; deux
// routes d'un verbe n'ont pas les mêmes segments, c'est par eux qu'une
// demande retrouve la sienne (ByParams).
type Form struct {
	Route  string
	Params []string
	Target Target
	Audit  audit.Action
}

// Les verbes du rangement (C1) : leurs identifiants servent aussi d'inverse.
const (
	MoveService   = "service.move"
	CreateProject = "project.create"
	UpdateProject = "project.update"
	DeleteProject = "project.delete"
	// Ajouter un environnement vide à un projet, ou le retirer (C2) : le
	// principal ne se retire pas.
	CreateEnvironment = "environment.create"
	DeleteEnvironment = "environment.delete"
	// Copier un environnement : déclare les mêmes services sous un autre nom
	// d'environnement, sans rien déployer (C2, R-C2-11).
	CopyEnvironment = "environment.copy"
	// Arrêter et relancer un service déployé, inverses l'un de l'autre.
	StopService  = "service.stop"
	StartService = "service.start"
	// Prendre en main un service lancé à la main (T06-14) : ouvrir la page,
	// confirmer, rendre la main.
	ProposeAdoption = "service.adopt.propose"
	AdoptService    = "service.adopt"
	UnadoptService  = "service.unadopt"
)

// AddServiceAddress ajoute une adresse à un service : le serveur la juge
// (internal/domain/directory, JudgeAddress) avant de déposer la demande d'un
// jeton.
const AddServiceAddress = "service.address.add"

// RemoveServiceAddress retire une adresse d'un service ; il défait l'ajout.
const RemoveServiceAddress = "service.address.remove"

// RestoreResticBackup restaure à côté de l'original, ou à l'essai (trial) :
// niveau 2. La restauration en place est un autre verbe
// (restic.backup.restore_in_place, niveau 3).
const RestoreResticBackup = "restic.backup.restore"

// DeclareService crée et modifie la déclaration d'un service, sans la
// déployer : un verbe borné, que le serveur juge par la déclaration
// (internal/domain/directory, Classify).
const DeclareService = "service.declare"

// RevertService revient à une version d'un service : borné, le serveur le
// juge par la même différence, de la version active à la visée
// (internal/domain/deploy, RevertChangesOf).
const RevertService = "service.revert"

// DeployService déploie un service : sa déclaration telle quelle, ou après
// avoir changé la version et l'empreinte d'unités déjà déclarées (D8).
// Niveau 1 : le corps d'un jeton ne porte que des versions (R-D8-12).
const DeployService = "service.deploy"

// Routes rend le verbe tel que chacune de ses routes le voit : la première,
// puis celles de Also, chacune avec ses segments et sa cible, nommée par {id}
// et non par le corps.
func (v Verb) Routes() []Verb {
	routes := []Verb{v}
	for _, form := range v.Also {
		through := v
		through.Route, through.Params, through.Target, through.TargetField = form.Route, form.Params, form.Target, ""
		through.Audit = form.Audit
		routes = append(routes, through)
	}
	return routes
}

// AsksConfirmation dit si un jeton qui appelle le geste dépose une demande
// au lieu d'agir : c'est le niveau 2.
func (v Verb) AsksConfirmation() bool {
	return v.Level == 2
}

// AsksReauth dit si le geste exige, en native, un mot de passe redonné depuis
// peu (R-A2-7) : c'est le niveau 4.
func (v Verb) AsksReauth() bool {
	return v.Level == 4
}

// Target dit ce que le verbe vise (A4 §5) : la machine dont l'agent reçoit
// l'ordre, ou une sonde ou une tâche, qu'on rattache à sa machine, ou un dépôt
// restic : {id} est la source et l'ordre part aussi à la cible du dépôt, jugée
// comme la source. Un verbe de Proxmox vise en plus l'invité du segment
// {vmid}. Un service, un environnement, un projet, une suite ou un plan de
// sauvegarde sont des objets de l'annuaire et des sauvegardes. TargetNone dit
// qu'il n'y a pas d'objet : le geste en crée un ; aucune portée limitée ne le
// contient, un jeton limité est refusé. Target ne sert qu'à juger la portée d'un jeton : un geste des
// niveaux 3 et 4, qu'aucun jeton ne porte, peut ne pas en avoir.
type Target string

const (
	TargetMachine Target = "machine"
	TargetProbe   Target = "probe"
	TargetJob     Target = "job"
	// TargetResticLink : la machine du chemin est la source du dépôt ; sa
	// cible reçoit aussi un ordre.
	TargetResticLink  Target = "restic_link"
	TargetService     Target = "service"
	TargetEnvironment Target = "environment"
	TargetProject     Target = "project"
	TargetSuite       Target = "suite"
	TargetPlan        Target = "plan"
	TargetNone        Target = "none"
)

// targetsWithAnObject sont les cibles qui nomment un objet, par {id} ou par
// TargetField.
var targetsWithAnObject = []Target{
	TargetMachine, TargetProbe, TargetJob, TargetResticLink,
	TargetService, TargetEnvironment, TargetProject, TargetSuite, TargetPlan,
}

// targetsToConfirm sont les cibles dont le serveur sait nommer l'objet dans
// une demande ; une autre s'ajoute avec le premier verbe à confirmer qui la
// vise.
var targetsToConfirm = []Target{TargetMachine, TargetService, TargetEnvironment, TargetProject}

// TargetsGuest dit si le verbe vise un invité Proxmox, en plus de sa machine.
func (v Verb) TargetsGuest() bool {
	return slices.Contains(v.Params, "vmid")
}

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

var pathParamPattern = regexp.MustCompile(`\{([a-z]+)\}`)

// PathParams rend les segments {…} du chemin d'une route, dans l'ordre.
func PathParams(route string) []string {
	params := []string{}
	for _, match := range pathParamPattern.FindAllStringSubmatch(route, -1) {
		params = append(params, match[1])
	}
	return params
}

var (
	ErrIDInvalid      = errors.New("verb: id invalid")
	ErrRouteInvalid   = errors.New("verb: route must be a POST, PUT or DELETE on /api/")
	ErrCatalogMissing = errors.New("verb: label and summary keys are required")
	ErrLevelInvalid   = errors.New("verb: level must be 1, 2, 3 or 4")
	ErrTokenLevel     = errors.New("verb: a gesture of level 3 or 4 is never open to a token")
	ErrReasonMissing  = errors.New("verb: a gesture of level 3 or 4 says why it is closed to tokens")
	ErrNoReverse      = errors.New("verb: a verb of level 1 names its reverse")
	ErrConfirmReverse = errors.New("verb: a gesture above level 1 has no reverse")
	ErrParamsMismatch = errors.New("verb: params do not match the route path")
	ErrTargetInvalid  = errors.New("verb: target must be one of the ten of A4, its object named by {id} or by a body field, and none names no object; only a gesture closed to tokens may lack one")
	ErrDuplicate      = errors.New("verb: already registered")
	ErrConfirmTarget  = errors.New("verb: a verb to confirm must target a machine, a service, an environment or a project named by its own {id}")
	ErrUnknownReverse = errors.New("verb: reverse is not registered")
)

// Les refus d'un verbe à plusieurs routes, ou borné.
var (
	ErrFormsAmbiguous = errors.New("verb: two routes of a verb have the same params")
	ErrBoundedLevel   = errors.New("verb: only a verb of level 1 open to tokens is bounded")
	ErrValueField     = errors.New("verb: a body never has a field for a value")
)

// Aucun agent IA ne pose une valeur (R-SEC-4, R-D3-4) ; aucun verbe n'a donc
// de champ pour elle, une demande à confirmer non plus (son corps est celui
// du verbe). Les noms se comparent sans la casse : encoding/json lit
// « Variables » dans le champ variables.
var valueFields = []string{"variables", "env", "value"}

// IsValueField dit si un champ de corps porterait une valeur : le registre
// n'en déclare aucun, la porte des jetons le refuse par son nom.
func IsValueField(name string) bool {
	return slices.ContainsFunc(valueFields, func(reserved string) bool { return strings.EqualFold(name, reserved) })
}

// Registry est la liste des verbes. L'ordre d'enregistrement est celui de
// l'interface.
type Registry struct {
	verbs    []Verb
	readings []Reading
}

// Register ajoute un geste. Il ne vérifie pas que l'inverse existe déjà :
// deux verbes se répondent, l'un des deux vient forcément en premier. C'est
// Check qui le tranche, une fois tout enregistré. Chaque route du geste est
// jugée comme la première.
func (r *Registry) Register(v Verb) error {
	if !idPattern.MatchString(v.ID) {
		return fmt.Errorf("%w: %q", ErrIDInvalid, v.ID)
	}
	if err := checkLevel(v); err != nil {
		return fmt.Errorf("%w: %s", err, v.ID)
	}
	if v.Bounded && (v.Level != 1 || !v.Token) {
		return fmt.Errorf("%w: %s", ErrBoundedLevel, v.ID)
	}
	if v.Into != "" && !slices.Contains(targetsWithAnObject, v.Into) {
		return fmt.Errorf("%w: %s", ErrTargetInvalid, v.ID)
	}
	if slices.ContainsFunc(v.Body, IsValueField) {
		return fmt.Errorf("%w: %s", ErrValueField, v.ID)
	}
	if v.Label == "" || v.Summary == "" {
		return fmt.Errorf("%w: %s", ErrCatalogMissing, v.ID)
	}
	if _, found := r.Lookup(v.ID); found {
		return fmt.Errorf("%w: %s", ErrDuplicate, v.ID)
	}
	if _, found := r.LookupRead(v.ID); found {
		return fmt.Errorf("%w: %s", ErrDuplicate, v.ID)
	}
	routes := v.Routes()
	for index, route := range routes {
		if err := r.checkRoute(route); err != nil {
			return err
		}
		if slices.ContainsFunc(routes[:index], func(other Verb) bool { return sameParams(other.Params, route.Params) }) {
			return fmt.Errorf("%w: %s", ErrFormsAmbiguous, v.ID)
		}
	}
	r.verbs = append(r.verbs, v)
	return nil
}

// checkRoute juge une route d'un geste : sa méthode, ses segments, sa cible,
// et qu'aucun autre geste ni aucune lecture ne l'ouvre déjà.
func (r *Registry) checkRoute(v Verb) error {
	if !routeAllowed(v) {
		return fmt.Errorf("%w: %q", ErrRouteInvalid, v.Route)
	}
	if v.AsksConfirmation() && (!slices.Contains(targetsToConfirm, v.Target) || v.TargetField != "" || v.ThroughLink) {
		return fmt.Errorf("%w: %s", ErrConfirmTarget, v.ID)
	}
	if !slices.Equal(v.Params, PathParams(v.Route)) {
		return fmt.Errorf("%w: %s", ErrParamsMismatch, v.ID)
	}
	if !targetAllowed(v) {
		return fmt.Errorf("%w: %s", ErrTargetInvalid, v.ID)
	}
	if _, found := r.ByRoute(v.Route); found {
		return fmt.Errorf("%w: route %s", ErrDuplicate, v.Route)
	}
	if _, found := r.ReadByRoute(v.Route); found {
		return fmt.Errorf("%w: route %s", ErrDuplicate, v.Route)
	}
	return nil
}

// sameParams compare deux listes de segments comme des ensembles.
func sameParams(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// checkLevel juge le niveau et ce qu'il exige (R-A4-2, R-A4-4) : le niveau 1
// nomme son inverse, les autres n'en ont pas ; les niveaux 3 et 4 sont fermés
// aux jetons et disent pourquoi. Le niveau 0 est une lecture, pas un geste du
// registre : comme un niveau absent, il est refusé.
func checkLevel(v Verb) error {
	switch {
	case v.Level < 1 || v.Level > 4:
		return ErrLevelInvalid
	case v.Level >= 3 && v.Token:
		return ErrTokenLevel
	case v.Level >= 3 && v.Reason == "":
		return ErrReasonMissing
	case v.Level == 1 && v.Reverse == "":
		return ErrNoReverse
	case v.Level > 1 && v.Reverse != "":
		return ErrConfirmReverse
	}
	return nil
}

// targetAllowed : un geste ouvert aux jetons vise une cible connue. Son objet
// est nommé soit par le segment {id}, soit, pour une route sans {id}, par un
// champ déclaré de son corps ; TargetNone ne nomme rien. Un {id} qui nomme un
// lien (ThroughLink) vise le service qui en dépend. Un geste des niveaux 3 et
// 4 peut ne viser rien.
func targetAllowed(v Verb) bool {
	byPath := slices.Contains(v.Params, "id")
	switch {
	case v.ThroughLink:
		return v.Target == TargetService && byPath && v.TargetField == ""
	case v.Target == "":
		return v.Level >= 3 && v.TargetField == ""
	case v.Target == TargetNone:
		return !byPath && v.TargetField == ""
	case !slices.Contains(targetsWithAnObject, v.Target):
		return false
	case byPath:
		return v.TargetField == ""
	default:
		return v.TargetField != "" && slices.Contains(v.Body, v.TargetField)
	}
}

// MustRegister est Register pour le câblage au démarrage : une erreur est
// un défaut du code, pas une entrée à refuser.
func (r *Registry) MustRegister(v Verb) {
	if err := r.Register(v); err != nil {
		panic(err)
	}
}

// routeAllowed dit si la route est un POST, un PUT ou un DELETE sur /api/ :
// une écriture, à tout niveau (link.remove, de niveau 1, est un DELETE).
func routeAllowed(v Verb) bool {
	return slices.ContainsFunc([]string{"POST", "PUT", "DELETE"}, func(method string) bool {
		return strings.HasPrefix(v.Route, method+" /api/")
	})
}

// Check vérifie que l'inverse de chaque verbe de niveau 1 est un verbe
// enregistré (R-A4-4) ; il peut être de niveau 2. Au-dessus, il n'y en a pas.
func (r *Registry) Check() error {
	for _, v := range r.verbs {
		if v.Level != 1 {
			continue
		}
		if _, found := r.Lookup(v.Reverse); !found {
			return fmt.Errorf("%w: %s -> %s", ErrUnknownReverse, v.ID, v.Reverse)
		}
	}
	return nil
}

func (r *Registry) Lookup(id string) (Verb, bool) {
	index := slices.IndexFunc(r.verbs, func(v Verb) bool { return v.ID == id })
	if index < 0 {
		return Verb{}, false
	}
	return r.verbs[index], true
}

// ByRoute rend le verbe qui ouvre cette route d'opérateur, tel que cette
// route le voit (Routes).
func (r *Registry) ByRoute(route string) (Verb, bool) {
	for _, v := range r.verbs {
		for _, through := range v.Routes() {
			if through.Route == route {
				return through, true
			}
		}
	}
	return Verb{}, false
}

// ByParams rend le verbe tel que le voit celle de ses routes qui a ces
// segments : une demande garde ses segments, pas sa route.
func (r *Registry) ByParams(id string, params []string) (Verb, bool) {
	v, found := r.Lookup(id)
	if !found {
		return Verb{}, false
	}
	for _, through := range v.Routes() {
		if sameParams(through.Params, params) {
			return through, true
		}
	}
	return Verb{}, false
}

// OpenToTokens rend les verbes qu'un jeton peut porter, dans l'ordre
// d'enregistrement : ceux des niveaux 1 et 2 ouverts aux jetons.
func (r *Registry) OpenToTokens() []Verb {
	var open []Verb
	for _, v := range r.verbs {
		if v.Token {
			open = append(open, v)
		}
	}
	return open
}

// All rend une copie, dans l'ordre d'enregistrement.
func (r *Registry) All() []Verb {
	return slices.Clone(r.verbs)
}
