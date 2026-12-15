package apitoken

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// readKey est ce que l'audit agrège : un jeton, une lecture du registre, un
// objet (vide pour une lecture sans objet, comme l'export).
type readKey struct {
	tokenID string
	route   string
	object  string
}

// readCount est le compte d'une clé : le nom du jeton à la première lecture,
// pour que la ligne s'écrive même si le jeton est révoqué entre-temps.
type readCount struct {
	tokenName string
	count     int
	first     time.Time
	last      time.Time
}

// NoteRead compte une lecture tracée (R-A4-18), en mémoire seulement : un
// agent qui suit un journal en fait des milliers par heure, et une ligne
// d'audit par lecture emporterait les gestes à la purge. FlushReads les écrit.
func (s *Service) NoteRead(token Token, route, object string) {
	now := s.now()
	key := readKey{tokenID: token.ID, route: route, object: object}
	s.readsMu.Lock()
	defer s.readsMu.Unlock()
	noted, found := s.reads[key]
	if !found {
		noted = &readCount{tokenName: token.Name, first: now}
		s.reads[key] = noted
	}
	noted.count++
	noted.last = now
}

// FlushReads écrit une ligne api_token.read par compte non nul, puis remet
// les comptes à zéro. Un plantage perd au plus l'heure en cours, jamais un
// geste : les verbes s'écrivent à l'audit au moment où ils réussissent.
func (s *Service) FlushReads(ctx context.Context) {
	s.readsMu.Lock()
	flushed := s.reads
	s.reads = map[readKey]*readCount{}
	s.readsMu.Unlock()
	keys := make([]readKey, 0, len(flushed))
	for key := range flushed {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b readKey) int {
		return slices.Compare([]string{a.tokenID, a.route, a.object}, []string{b.tokenID, b.route, b.object})
	})
	for _, key := range keys {
		noted := flushed[key]
		s.auditor.Record(audit.WithActor(ctx, audit.API(key.tokenID, noted.tokenName, "")), audit.Event{
			Action: audit.APITokenRead, ObjectID: key.tokenID, ObjectName: noted.tokenName,
			Details: audit.Details{
				"route": key.route, "object": key.object, "count": strconv.Itoa(noted.count),
				"first_at": noted.first.UTC().Format(time.RFC3339), "last_at": noted.last.UTC().Format(time.RFC3339),
			},
		})
	}
}

// untilNextHour est la durée jusqu'à la prochaine heure pleine.
func untilNextHour(now time.Time) time.Duration {
	return now.Truncate(time.Hour).Add(time.Hour).Sub(now)
}
