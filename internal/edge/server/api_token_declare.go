package server

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La plus longue valeur qu'un champ du diff d'une déclaration montre : une
// adresse publique, la plus longue que l'annuaire accepte.
const maxDeclarationValueBytes = directory.MaxPublicURLLength

// --- Le niveau d'une déclaration ---

// boundedVerb calcule à chaque requête d'un jeton le niveau d'un verbe borné
// (R-A4-13) : au niveau 1, il s'exécute et répond comme tout verbe ; sinon
// la demande est déposée, comme au niveau 2, et l'annuaire ne change pas.
// L'opérateur passe par le handler tel quel. Un verbe borné que le serveur ne
// sait pas juger est un défaut du câblage : le démarrage s'arrête.
func (s *Server) boundedVerb(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	if offered.ID != verb.DeclareService {
		panic("verb " + offered.ID + " is bounded, but the server has no level for it")
	}
	acts := s.shapeVerbReply(offered.ID, next)
	return func(w http.ResponseWriter, r *http.Request) {
		token, byToken := apiTokenFrom(r.Context())
		if !byToken {
			next(w, r)
			return
		}
		request, readable := declaredRequestIn(verbBodyOf(r).canonical)
		if !readable {
			s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
			return
		}
		before, found, err := s.declaredBefore(r.Context(), r.PathValue("id"))
		if s.failed(w, r, err, nil) {
			return
		}
		if !found {
			s.apiNotFound(w)
			return
		}
		// Avant toute demande déposée : un refus ne se confirme pas.
		if s.failed(w, r, publicURLRefusal(request, before), nil) {
			return
		}
		declared := keepingApplyFields(before, declaredServiceDefinition(request)).Complete()
		if s.failed(w, r, s.checkRegistries(r, before, declared, false), nil) {
			return
		}
		if !runsSomethingNew(before, declared) {
			acts(w, r)
			return
		}
		s.askDeclaration(w, r, offered, token, before, declared)
	}
}

// declaredBefore rend la déclaration que la requête remplace : aucune pour
// une création (sans {id}), celle de la base sinon ; found faux pour un
// service inconnu.
func (s *Server) declaredBefore(ctx context.Context, id string) (before *directory.Service, found bool, err error) {
	if id == "" {
		return nil, true, nil
	}
	service, err := s.reader.GetDeclaredService(ctx, id)
	if errors.Is(err, directory.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &service, true, nil
}

// checkRegistries juge l'hôte du registre de chaque image nouvelle
// (directory.CheckRegistries) contre la déclaration before, aucune pour une
// création. Le handler dit qui déclare ; le composant juge.
func (s *Server) checkRegistries(r *http.Request, before *directory.Service, declared directory.ServiceDefinition, confirmed bool) error {
	return s.directory.CheckRegistries(r.Context(), definitionOf(before), declared, declarantOf(r, confirmed))
}

// declarantOf dit qui déclare : un jeton, à l'aller (où boundedVerb le juge
// avant toute demande) comme au rejeu de sa demande, qui passe par le handler
// avec le jeton dans le contexte ; sinon la personne, qui confirme par
// local_registry. Un jeton ne confirme jamais, même s'il l'écrit.
func declarantOf(r *http.Request, confirmed bool) directory.Declarant {
	if _, byToken := apiTokenFrom(r.Context()); byToken {
		return directory.DeclaredByToken
	}
	if confirmed {
		return directory.ConfirmedByPerson
	}
	return directory.DeclaredByPerson
}

// keepingApplyFields : une déclaration reçue par l'API garde les fichiers des
// unités gardées de before quand elle n'en dit rien (directory.KeepingFilesOf),
// et ce que seul apply pose (directory.KeepingApplyFieldsOf) ; rien pour une création. À poser avant Complete, qui efface la différence
// entre une clé absente et une liste vide.
func keepingApplyFields(before *directory.Service, declared directory.ServiceDefinition) directory.ServiceDefinition {
	if before == nil {
		return declared
	}
	return declared.KeepingApplyFieldsOf(*before)
}

// definitionOf rend la déclaration d'un service lu par declaredBefore ;
// vide pour une création.
func definitionOf(before *directory.Service) directory.ServiceDefinition {
	if before == nil {
		return directory.ServiceDefinition{}
	}
	return before.Definition()
}

// runsSomethingNew dit si la déclaration d'un jeton change ce que le service
// exécute (R-A4-13) : une création, toujours ; une modification, dès qu'une
// différence n'est pas sûre (directory.Classify).
func runsSomethingNew(before *directory.Service, declared directory.ServiceDefinition) bool {
	if before == nil {
		return true
	}
	_, redefines := directory.Classify(before.Definition(), declared)
	return len(redefines) > 0
}

// askDeclaration dépose la demande d'une déclaration, jugée d'abord comme
// l'écriture la jugera (directory.CheckDeclaration) : une déclaration que la
// confirmation refuserait n'encombre pas l'écran de l'opérateur, et le nom
// montré est un nom court valide.
func (s *Server) askDeclaration(w http.ResponseWriter, r *http.Request, offered verb.Verb, token apitoken.Token, before *directory.Service, declared directory.ServiceDefinition) {
	name, beforeName := declared.Name, ""
	if before != nil {
		name, beforeName = before.Name, before.Name
	}
	if s.failed(w, r, directory.CheckDeclaration(declared, beforeName), nil) {
		return
	}
	body, params, ok := s.requestParts(w, r, offered)
	if !ok {
		return
	}
	s.submitRequest(w, r, offered, token, verbrequest.Submission{ObjectName: name, Params: params, Body: body})
}

// declarationOf lit la déclaration du corps lu à l'admission (readVerbBody)
// comme createDeclaredService et updateDeclaredService la liront (mêmes
// champs, aucun inconnu) ; la définition est complétée. readable est faux
// pour un corps que le handler refuserait.
func declarationOf(r *http.Request) (declared directory.ServiceDefinition, readable bool) {
	return declarationIn(verbBodyOf(r).canonical)
}

func declarationIn(body string) (directory.ServiceDefinition, bool) {
	request, readable := declaredRequestIn(body)
	if !readable {
		return directory.ServiceDefinition{}, false
	}
	return declaredServiceDefinition(request).Complete(), true
}

func declaredRequestIn(body string) (declaredServiceRequest, bool) {
	var request declaredServiceRequest
	readable := (verbBody{canonical: body}).decode(&request)
	return request, readable
}

// --- Le socle hors de portée ---

// admitDoor refuse tout verbe de jeton qui touche la porte (R-A4-14,
// R-GESTE-6) : 403 protected_service, journalisé comme un refus de verbe
// (même limite de trace). Jugé à chaque requête et au rejeu d'une demande,
// sur l'objet tel qu'il est à cet instant, avant le niveau (aucune demande
// déposée) et quelle que soit la portée du jeton en base.
func (s *Server) admitDoor(w http.ResponseWriter, r *http.Request, token apitoken.Token, offered verb.Verb) bool {
	objectID, holds, err := s.touchesTheDoor(r, offered)
	if err != nil {
		s.apiInternalError(w, r, err)
		return false
	}
	if !holds {
		return true
	}
	if s.verbDenyLimit.Allow(token.ID) {
		ctx := audit.WithActor(r.Context(), audit.API(token.ID, token.Name, onBehalfOf(r)))
		s.apiTokens.RecordProtected(ctx, token, offered.ID, printable(objectID, maxAuditedMachineRunes))
	}
	s.apiRefuse(w, http.StatusForbidden, codeAPITokenProtected)
	return false
}

// targetsAtTheDoor sont les cibles des verbes de l'annuaire, les seuls qui
// peuvent toucher la porte ; un verbe sans objet (none) y crée un projet.
var targetsAtTheDoor = []verb.Target{verb.TargetService, verb.TargetEnvironment, verb.TargetProject, verb.TargetNone}

// touchesTheDoor dit si le verbe touche la porte, et l'objet à journaliser :
// l'objet visé (objectOf), tel qu'il est en base, est un service qui tient la
// porte (serviceAtTheDoor) ou le socle lui-même ; ou le corps fait entrer
// quelque chose dans le socle (entersTheBase). Qui est du socle, seul
// internal/domain/directory le dit (door.go).
func (s *Server) touchesTheDoor(r *http.Request, offered verb.Verb) (objectID string, holds bool, err error) {
	if !slices.Contains(targetsAtTheDoor, offered.Target) {
		return "", false, nil
	}
	projects, err := s.reader.ListProjects(r.Context())
	if err != nil {
		return "", false, err
	}
	objectID = objectOf(r, offered)
	switch offered.Target {
	case verb.TargetService:
		objectID, holds, err = s.serviceAtTheDoor(r.Context(), offered, objectID, projects)
	case verb.TargetProject:
		holds = slices.ContainsFunc(projects, func(project directory.Project) bool {
			return project.ID == objectID && project.IsTheBase()
		})
	case verb.TargetEnvironment:
		holds, err = s.environmentAtTheDoor(r.Context(), offered, objectID, projects)
	}
	if err != nil || holds {
		return objectID, holds, err
	}
	if offered.ID == verb.InstallCatalog {
		holds, err = s.installEntersTheBase(r, projects)
		return objectID, holds, err
	}
	return objectID, entersTheBase(r, offered, projects), nil
}

// environmentAtTheDoor juge l'environnement visé : du socle, ou qui contient
// un service qui tient la porte (copie, retrait : R-A4-14, R-C2-11). Un verbe
// qui nomme l'environnement par un champ du corps (TargetField) y range un
// service, il n'agit pas sur lui : le service déclaré est jugé par ailleurs.
// Une lecture en erreur ferme (refus 500, rien d'écrit).
func (s *Server) environmentAtTheDoor(ctx context.Context, offered verb.Verb, environmentID string, projects []directory.Project) (bool, error) {
	if offered.TargetField != "" {
		return directory.EnvironmentOfTheBase(projects, environmentID), nil
	}
	inside, err := s.reader.ListDeclaredServices(ctx, directory.Filter{EnvironmentID: environmentID})
	if err != nil {
		return false, err
	}
	return directory.EnvironmentHoldsTheDoor(projects, inside, environmentID), nil
}

// serviceAtTheDoor juge le service visé, le même que la portée juge
// (serviceTargeted : pour un lien, celui qui en dépend), et rend son
// identifiant. Le doute ferme : une requête qui ne nomme aucun service (champ
// absent, pas une chaîne), ou un lien qu'aucun service déclaré ne porte, est
// refusée comme si elle touchait la porte. Un identifiant inconnu ne la
// touche pas : la route répondra 404.
func (s *Server) serviceAtTheDoor(ctx context.Context, offered verb.Verb, id string, projects []directory.Project) (objectID string, holds bool, err error) {
	if id == "" {
		return "", true, nil
	}
	found, err := s.serviceTargeted(ctx, offered, id)
	switch {
	case errors.Is(err, directory.ErrLinkUnattached):
		return id, true, nil
	case errors.Is(err, directory.ErrNotFound):
		return id, false, nil
	case err != nil:
		return "", false, err
	}
	return found.ID, found.Definition().HoldsTheDoor(projects), nil
}

// entersTheBase dit si le corps fait entrer quelque chose dans le socle,
// lu comme le handler le lira (verbBody.decode) : une déclaration qui
// tiendrait la porte (rangée dans le socle, ou qui fournirait le proxy ou le
// SSO), un service rangé dans un environnement du socle ou dans un projet de
// ce nom (Into, lu comme service.move le lit), un projet créé ou renommé
// sous ce nom. Un corps que le handler refusera n'y fait rien entrer : il
// répondra 400 et rien ne s'écrit.
func entersTheBase(r *http.Request, offered verb.Verb, projects []directory.Project) bool {
	body := verbBodyOf(r)
	switch {
	case offered.ID == verb.DeclareService:
		declared, readable := declarationOf(r)
		return readable && declared.HoldsTheDoor(projects)
	case offered.Into != "":
		var destination moveRequest
		if !body.decode(&destination) {
			return false
		}
		into := destination.EnvironmentID != nil && directory.EnvironmentOfTheBase(projects, *destination.EnvironmentID)
		return into || directory.NamesTheBase(destination.ProjectName)
	case offered.ID == verb.CreateProject || offered.ID == verb.UpdateProject:
		var project projectRequest
		return body.decode(&project) && directory.NamesTheBase(project.Name)
	}
	return false
}

// --- Le diff d'une demande ---

// declarationFieldJSON est une différence de la déclaration demandée : le
// champ, nommé comme dans le corps, et ses deux valeurs, nettoyées et bornées
// (le corps vient du jeton).
type declarationFieldJSON struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
	// BeforeCut et AfterCut sont les octets que la borne a cachés : l'écran
	// le dit au lieu de couper en silence.
	BeforeCut int `json:"before_cut,omitempty"`
	AfterCut  int `json:"after_cut,omitempty"`
}

// declarationJSON est ce qu'une demande service.declare ou service.revert
// changerait si elle était confirmée maintenant : Redefines, ce
// qui change ce que le service exécute, l'écran le montre en tête et en
// rouge ; Safe, le reste.
type declarationJSON struct {
	Redefines []declarationFieldJSON `json:"redefines"`
	Safe      []declarationFieldJSON `json:"safe"`
	Files     []declarationFileJSON  `json:"files"`
}

// declarationFileJSON est un fichier que la demande ajoute, change ou retire :
// ses deux contenus entiers, nettoyés ligne à ligne (untrusted.StripLines) et
// bornés par la taille d'un fichier déclaré, et les noms qu'il cite (Refs,
// ceux du contenu qui reste : celui d'avant pour un fichier retiré). La
// différence ligne à ligne se calcule à l'écran.
type declarationFileJSON struct {
	Unit   string   `json:"unit"`
	Name   string   `json:"name"`
	Path   string   `json:"path"`
	Change string   `json:"change"`
	Before string   `json:"before"`
	After  string   `json:"after"`
	Refs   []string `json:"refs"`
}

// declarationChanges rend ce que la confirmation d'une demande changerait
// à ce que le service exécute : une déclaration (declaredChanges) ou un
// retour (revertChanges). nil pour une demande d'un autre verbe, ou dont le
// corps ne se lit pas : l'écran montre alors le corps brut.
func (s *Server) declarationChanges(ctx context.Context, request verbrequest.Request) (*declarationJSON, error) {
	switch request.Verb {
	case verb.DeclareService:
		return s.declaredChanges(ctx, request)
	case verb.RevertService:
		return s.revertChanges(ctx, request)
	}
	return nil, nil
}

// declaredChanges classe la déclaration d'une demande contre celle que la
// confirmation remplacerait : celle de la base à l'instant de la lecture, ou
// aucune pour une création.
func (s *Server) declaredChanges(ctx context.Context, request verbrequest.Request) (*declarationJSON, error) {
	asked, readable := declaredRequestIn(request.Body)
	if !readable {
		return nil, nil
	}
	before, _, err := s.declaredBefore(ctx, request.ObjectID())
	if err != nil {
		return nil, err
	}
	declared := keepingApplyFields(before, declaredServiceDefinition(asked)).Complete()
	safe, redefines := directory.Classify(definitionOf(before), declared)
	return &declarationJSON{
		Redefines: declarationFieldsJSON(redefines), Safe: declarationFieldsJSON(safe),
		Files: declarationFilesJSON(directory.FileChanges(definitionOf(before), declared)),
	}, nil
}

func changesJSON(safe, redefines []directory.Field) *declarationJSON {
	return &declarationJSON{Redefines: declarationFieldsJSON(redefines), Safe: declarationFieldsJSON(safe)}
}

func declarationFilesJSON(changes []directory.FileChange) []declarationFileJSON {
	shown := make([]declarationFileJSON, 0, len(changes))
	for _, change := range changes {
		kept := change.After
		if change.Kind == directory.FileRemoved {
			kept = change.Before
		}
		before, _ := untrusted.StripLines(untrusted.Bound(change.Before, agentwire.MaxConfFileBytes))
		after, _ := untrusted.StripLines(untrusted.Bound(change.After, agentwire.MaxConfFileBytes))
		shown = append(shown, declarationFileJSON{
			Unit: shownName(change.Unit), Name: shownName(change.Name), Path: shownName(change.Path), Change: string(change.Kind),
			Before: before, After: after, Refs: agentwire.FileRefs(kept),
		})
	}
	return shown
}

func declarationFieldsJSON(fields []directory.Field) []declarationFieldJSON {
	shown := make([]declarationFieldJSON, 0, len(fields))
	for _, field := range fields {
		before, beforeCut := shownValue(field.Before)
		after, afterCut := shownValue(field.After)
		shown = append(shown, declarationFieldJSON{Field: shownName(field.Name), Before: before, After: after, BeforeCut: beforeCut, AfterCut: afterCut})
	}
	return shown
}

// shownValue est une valeur venue du jeton telle que l'écran la montre : sans
// caractère de contrôle ni de sens d'écriture, bornée ; le second résultat
// compte les octets que la borne cache.
func shownValue(text string) (string, int) {
	stripped, _ := untrusted.Strip(text)
	bounded := untrusted.Bound(stripped, maxDeclarationValueBytes)
	return bounded, len(stripped) - len(bounded)
}

// shownName est un nom (champ, unité, fichier, chemin) : sa forme est déjà
// bornée bien en deçà de la borne d'affichage.
func shownName(text string) string {
	shown, _ := shownValue(text)
	return shown
}
