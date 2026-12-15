package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// tokenRead enveloppe une lecture ouverte aux jetons : la réponse à un jeton
// passe par l'encodeur, qui retire ce que la portée du jeton exclut (R-A4-17)
// et marque les champs de tiers que le registre liste (R-A4-15, R-GESTE-7).
// Pour la personne à l'écran, la réponse ne change pas. Le MCP servi par le
// serveur passe par le même encodeur (T11-20) : la marque ne se pose jamais
// côté client.
func (s *Server) tokenRead(reading verb.Reading, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, byToken := apiTokenFrom(r.Context())
		if !byToken {
			next(w, r)
			return
		}
		if !s.admitReadReach(w, r, token, reading) {
			return
		}
		held := &heldReply{header: http.Header{}}
		next(held, r)
		s.sendEncoded(w, r, token, reading, held)
	}
}

// admitReadReach juge, avant toute lecture, ce que la route nomme : une
// lecture que le serveur ne sait pas juger contre une portée limitée
// (Unscoped) n'est pas ouverte à un jeton limité, et l'objet que {id} nomme
// doit être dans sa portée. 403 out_of_scope dans les deux cas, comme pour un
// verbe : un 404 dirait à un jeton limité que l'objet existe ailleurs.
func (s *Server) admitReadReach(w http.ResponseWriter, r *http.Request, token apitoken.Token, reading verb.Reading) bool {
	if !token.Reach.IsLimited() {
		return true
	}
	if reading.Unscoped {
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenOutOfScope)
		return false
	}
	if reading.Subject == "" {
		return true
	}
	judge := s.newScopeJudge(r.Context(), token.Reach)
	named, err := judge.objectNamed(reading.Subject, r.PathValue("id"))
	if err != nil {
		s.apiInternalError(w, r, err)
		return false
	}
	inReach, err := judge.inReach(named)
	if err != nil {
		s.apiInternalError(w, r, err)
		return false
	}
	if !inReach {
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenOutOfScope)
	}
	return inReach
}

// heldReply garde la réponse d'un handler le temps de l'encoder.
type heldReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (h *heldReply) Header() http.Header { return h.header }

func (h *heldReply) WriteHeader(status int) {
	if h.status == 0 {
		h.status = status
	}
}

func (h *heldReply) Write(content []byte) (int, error) {
	h.WriteHeader(http.StatusOK)
	return h.body.Write(content)
}

// sendEncoded rend la réponse gardée, encodée pour le jeton. Une erreur du
// handler passe telle quelle : elle ne porte qu'une clé. Une réponse réussie
// que l'encodeur ne sait pas lire ne part pas (le doute ferme), sauf si la
// lecture n'a rien à y juger ni à y marquer.
func (s *Server) sendEncoded(w http.ResponseWriter, r *http.Request, token apitoken.Token, reading verb.Reading, held *heldReply) {
	status := max(held.status, http.StatusOK)
	if status < 200 || status > 299 || held.body.Len() == 0 {
		s.flushHeld(w, status, held, held.body.Bytes())
		return
	}
	encoded, absent, err := s.encodeFor(r, token, reading, held.body.Bytes())
	switch {
	case err != nil:
		s.apiInternalError(w, r, err)
	case absent:
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenOutOfScope)
	default:
		s.flushHeld(w, status, held, encoded)
		// Le compte se fait quand la lecture est servie (R-A4-18), pas à l'admission.
		if reading.Counted {
			s.apiTokens.NoteRead(token, reading.ID, printable(r.PathValue("id"), maxAuditedObjectRunes))
		}
	}
}

func (s *Server) flushHeld(w http.ResponseWriter, status int, held *heldReply, body []byte) {
	for name, values := range held.header {
		w.Header()[name] = values
	}
	w.Header().Del("Content-Length")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		s.logger.Warn("write token read", "error", err)
	}
}

// encodeFor est l'encodeur : il juge les lignes de la lecture contre la
// portée du jeton, puis marque chaque champ de tiers. absent dit qu'un objet
// seul est hors de la portée : la lecture se refuse (out_of_scope).
func (s *Server) encodeFor(r *http.Request, token apitoken.Token, reading verb.Reading, body []byte) (encoded []byte, absent bool, err error) {
	if len(reading.Rows) == 0 && len(reading.ThirdParty) == 0 {
		return body, false, nil
	}
	var tree any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&tree); err != nil {
		return nil, false, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, false, errTrailingJSON
	}
	judge := s.newScopeJudge(r.Context(), token.Reach)
	for _, rows := range reading.Rows {
		var gone bool
		if tree, gone, err = keepRowsInReach(tree, rows, judge); err != nil {
			return nil, false, err
		}
		if gone {
			return nil, true, nil
		}
	}
	if len(reading.ThirdParty) > 0 {
		code, err := s.language(r.Context())
		if err != nil {
			return nil, false, err
		}
		catalog := s.catalogs.For(code)
		for _, field := range reading.ThirdParty {
			markField(tree, nil, tree, pathSegments(field.Path), field, catalog)
		}
	}
	encoded, err = json.Marshal(tree)
	return append(encoded, '\n'), false, err
}

var errTrailingJSON = errors.New("token read: the response holds more than one JSON value")

// pathSegments découpe « runs[].output[].line » en ses clés et ses « [] ».
func pathSegments(path string) []string {
	spaced := strings.ReplaceAll(path, "[]", ".[]")
	return strings.Split(strings.TrimPrefix(spaced, "."), ".")
}

// markField remplace, au bout du chemin du champ, chaque texte par sa forme
// marquée, quand l'objet qui le porte remplit la condition du champ (Where).
// root est la réponse entière, pour une condition qui la lit.
// Une liste de textes (les étiquettes d'un conteneur) est marquée élément par
// élément ; ce qui n'est pas un texte (null, un nombre) reste tel quel.
func markField(root, owner, node any, segments []string, field verb.ThirdPartyField, catalog lang.Catalog) {
	if len(segments) == 0 {
		return
	}
	segment, rest := segments[0], segments[1:]
	switch current := node.(type) {
	case []any:
		if segment != "[]" {
			return
		}
		if len(rest) == 0 && !satisfies(root, owner, field.Where) {
			return
		}
		for index, element := range current {
			if len(rest) == 0 {
				current[index] = markedValue(element, field.Source, catalog)
				continue
			}
			markField(root, owner, element, rest, field, catalog)
		}
	case map[string]any:
		if len(rest) == 0 && !satisfies(root, current, field.Where) {
			return
		}
		for key, child := range current {
			if segment != "*" && segment != key {
				continue
			}
			if len(rest) == 0 {
				current[key] = markedValue(child, field.Source, catalog)
				continue
			}
			markField(root, current, child, rest, field, catalog)
		}
	}
}

// satisfies dit si l'objet remplit la condition « clé=valeur » d'un champ,
// lue sur l'objet qui porte le champ, ou sur la racine de la réponse quand la
// clé commence par « / » ; vide, elle l'est toujours.
func satisfies(root, owner any, where string) bool {
	if where == "" {
		return true
	}
	key, want, _ := strings.Cut(where, "=")
	object := owner
	if rooted, isRooted := strings.CutPrefix(key, "/"); isRooted {
		object, key = root, rooted
	}
	fields, _ := object.(map[string]any)
	got, _ := fields[key].(string)
	return got == want
}

// markedValue marque un texte, ou chaque texte d'une liste.
func markedValue(value any, source untrusted.Source, catalog lang.Catalog) any {
	switch current := value.(type) {
	case string:
		return untrusted.Mark(source, current, source.Limit(), catalog)
	case []any:
		for index, element := range current {
			current[index] = markedValue(element, source, catalog)
		}
	}
	return value
}

// keepRowsInReach retire les lignes hors de la portée du jeton. Un objet
// seul (Path vide) hors de la portée se dit par gone.
func keepRowsInReach(tree any, rows verb.Rows, judge *scopeJudge) (kept any, gone bool, err error) {
	if !judge.reach.IsLimited() {
		return tree, false, nil
	}
	if rows.Path == "" {
		inReach, err := rowInReach(tree, rows, judge)
		return tree, !inReach, err
	}
	segments := pathSegments(rows.Path)
	kept, err = filterListAt(tree, segments, func(row any) (bool, error) {
		return rowInReach(row, rows, judge)
	})
	return kept, false, err
}

// filterListAt descend jusqu'à la liste que le chemin désigne (le dernier
// « [] ») et ne garde que les lignes que keep admet.
func filterListAt(node any, segments []string, keep func(row any) (bool, error)) (any, error) {
	if len(segments) == 0 {
		return node, nil
	}
	segment, rest := segments[0], segments[1:]
	switch current := node.(type) {
	case []any:
		if segment != "[]" {
			return node, nil
		}
		if len(rest) == 0 {
			kept := make([]any, 0, len(current))
			for _, row := range current {
				admitted, err := keep(row)
				if err != nil {
					return nil, err
				}
				if admitted {
					kept = append(kept, row)
				}
			}
			return kept, nil
		}
		for index, element := range current {
			filtered, err := filterListAt(element, rest, keep)
			if err != nil {
				return nil, err
			}
			current[index] = filtered
		}
	case map[string]any:
		child, found := current[segment]
		if !found {
			return node, nil
		}
		filtered, err := filterListAt(child, rest, keep)
		if err != nil {
			return nil, err
		}
		current[segment] = filtered
	}
	return node, nil
}

// rowInReach lit les champs de rattachement de la ligne et la juge. Les
// champs que Rows déclare disent la manière : un champ de service ou
// d'environnement range la ligne par environnement, la machine seule la range
// par machine ; une ligne qui vise son objet par sorte et identifiant prend
// ce que cet objet est.
func rowInReach(row any, rows verb.Rows, judge *scopeJudge) (bool, error) {
	fields, isObject := row.(map[string]any)
	if !isObject {
		return false, nil
	}
	if rows.Kind != "" {
		named, err := judge.objectNamed(textAt(fields, rows.Kind), textAt(fields, rows.Object))
		if err != nil {
			return false, err
		}
		return judge.inReach(named)
	}
	return judge.inReach(reachedObject{
		machineID: textAt(fields, rows.Machine), serviceID: textAt(fields, rows.Service), environmentID: textAt(fields, rows.Environment),
		environmental: rows.Service != "" || rows.Environment != "",
	})
}
