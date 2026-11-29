package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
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
		declared, readable := declarationOf(r)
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

// declarationOf lit le corps d'une déclaration comme createDeclaredService et
// updateDeclaredService le liront (mêmes champs, aucun inconnu), sans le
// consommer ; la définition est complétée. readable est faux pour un corps
// que le handler refuserait.
func declarationOf(r *http.Request) (declared directory.ServiceDefinition, readable bool) {
	raw, err := peekBody(r)
	if err != nil {
		return directory.ServiceDefinition{}, false
	}
	return declarationIn(raw)
}

func declarationIn(raw []byte) (directory.ServiceDefinition, bool) {
	var request declaredServiceRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		return directory.ServiceDefinition{}, false
	}
	return declaredServiceDefinition(request).Complete(), true
}

// --- Le socle hors de portée ---

// admitDoor refuse tout verbe de jeton qui touche un service tenant la porte
// (R-A4-14, R-GESTE-6) : 403 protected_service, journalisé comme un refus de
// verbe (même limite de trace). Jugé à chaque requête et au rejeu d'une
// demande, sur le service tel qu'il est à cet instant, avant le niveau et
// quelle que soit la portée du jeton en base.
func (s *Server) admitDoor(w http.ResponseWriter, r *http.Request, token apitoken.Token, offered verb.Verb) bool {
	serviceID, holds, err := s.touchesTheDoor(r, offered)
	if err != nil {
		s.apiInternalError(w, r, err)
		return false
	}
	if !holds {
		return true
	}
	if s.verbDenyLimit.Allow(token.ID) {
		ctx := audit.WithActor(r.Context(), audit.API(token.ID, token.Name, onBehalfOf(r)))
		s.apiTokens.RecordProtected(ctx, token, offered.ID, printable(serviceID, maxAuditedMachineRunes))
	}
	s.apiRefuse(w, http.StatusForbidden, codeAPITokenProtected)
	return false
}

// touchesTheDoor dit si le verbe touche un service qui tient la porte : le
// service visé, tel qu'il est en base, le même que la portée juge
// (serviceTargeted : pour un lien, celui qui en dépend), et, pour une déclaration, le service
// tel que le corps le déclare (rangé dans « socle », ou qui fournirait le
// proxy ou le SSO). Un service inconnu ne la tient pas : la route répondra
// 404. Un corps illisible non plus : le handler le refuse, rien ne s'écrit.
func (s *Server) touchesTheDoor(r *http.Request, offered verb.Verb) (serviceID string, holds bool, err error) {
	if offered.Target != verb.TargetService && offered.ID != verb.DeclareService {
		return "", false, nil
	}
	projects, err := s.reader.ListProjects(r.Context())
	if err != nil {
		return "", false, err
	}
	if offered.Target == verb.TargetService {
		serviceID = objectOf(r, offered)
		found, err := s.serviceTargeted(r.Context(), offered, serviceID)
		if err != nil && !errors.Is(err, directory.ErrNotFound) {
			return "", false, err
		}
		if err == nil && found.Definition().HoldsTheDoor(projects) {
			return found.ID, true, nil
		}
	}
	if offered.ID == verb.DeclareService {
		declared, readable := declarationOf(r)
		return serviceID, readable && declared.HoldsTheDoor(projects), nil
	}
	return serviceID, false, nil
}

// --- Le diff d'une demande ---

// declarationFieldJSON est une différence de la déclaration demandée : le
// champ, nommé comme dans le corps, et ses deux valeurs, nettoyées et bornées
// (le corps vient du jeton).
type declarationFieldJSON struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// declarationJSON est ce qu'une demande service.declare changerait si elle
// était confirmée maintenant, contre la déclaration en base : Redefines, ce
// qui change ce que le service exécute, l'écran le montre en tête et en
// rouge ; Safe, le reste.
type declarationJSON struct {
	Redefines []declarationFieldJSON `json:"redefines"`
	Safe      []declarationFieldJSON `json:"safe"`
}

// declarationChanges classe la déclaration d'une demande contre celle que la
// confirmation remplacerait : celle de la base à l'instant de la lecture, ou
// aucune pour une création. nil pour une demande d'un autre verbe, ou dont le
// corps ne se lit pas : l'écran montre alors le corps brut.
func (s *Server) declarationChanges(ctx context.Context, request verbrequest.Request) (*declarationJSON, error) {
	if request.Verb != verb.DeclareService {
		return nil, nil
	}
	declared, readable := declarationIn([]byte(request.Body))
	if !readable {
		return nil, nil
	}
	before, found, err := s.declaredBefore(ctx, request.ObjectID())
	if err != nil {
		return nil, err
	}
	previous := directory.ServiceDefinition{}
	if found && before != nil {
		previous = before.Definition()
	}
	safe, redefines := directory.Classify(previous, declared)
	return &declarationJSON{Redefines: declarationFieldsJSON(redefines), Safe: declarationFieldsJSON(safe)}, nil
}

func declarationFieldsJSON(fields []directory.Field) []declarationFieldJSON {
	shown := make([]declarationFieldJSON, 0, len(fields))
	for _, field := range fields {
		shown = append(shown, declarationFieldJSON{Field: shownValue(field.Name), Before: shownValue(field.Before), After: shownValue(field.After)})
	}
	return shown
}

// shownValue est une valeur venue du jeton telle que l'écran la montre : sans
// caractère de contrôle ni de sens d'écriture, bornée.
func shownValue(text string) string {
	stripped, _ := untrusted.Strip(text)
	return untrusted.Bound(stripped, maxDeclarationValueBytes)
}
