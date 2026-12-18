// Package activity est ce que les jetons d'API ont fait (G2, rubrique 9) :
// leurs gestes, leurs demandes et leurs refus, lus dans l'audit. Il ne garde
// rien et ne recalcule rien : chaque ligne est une ligne du journal, à
// laquelle s'ajoute l'adresse du dossier de diagnostic de l'objet touché.
package activity

import (
	"context"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/view/attention"
)

// Source est le journal.
type Source interface {
	ListAuditEvents(ctx context.Context, query audit.Query) ([]audit.Event, error)
}

// Line est une ligne du journal et, quand l'objet touché est une machine ou
// un service, l'adresse de son dossier de diagnostic (G1) et de sa fiche, où
// l'écran le montre ; vides sinon.
type Line struct {
	Event     audit.Event
	Diagnosis string
	Screen    string
}

// Page est une page d'activité, de la plus récente à la plus ancienne ;
// NextBefore reprend après elle, zéro quand elle n'était pas pleine.
type Page struct {
	Lines      []Line
	NextBefore int64
}

// List rend la page d'activité des jetons : toutes les lignes dont l'acteur
// est un jeton, ou celles du jeton demandé (son identifiant). Les lectures
// comptées en sont écartées : elles ne sont ni un geste, ni une demande, ni
// un refus.
func List(ctx context.Context, source Source, token string, before int64, limit int) (Page, error) {
	events, err := source.ListAuditEvents(ctx, audit.Query{
		Limit: limit, Before: before,
		ActorKind: audit.ActorAPI, ActorName: token, Except: audit.APITokenRead,
	})
	if err != nil {
		return Page{}, err
	}
	page := Page{Lines: make([]Line, 0, len(events))}
	for _, event := range events {
		objectType, objectID := touchedObject(event)
		page.Lines = append(page.Lines, Line{
			Event:     event,
			Diagnosis: attention.DiagnosisAddress(objectType, objectID),
			Screen:    attention.ScreenOf(objectType, objectID),
		})
	}
	if len(events) == limit {
		page.NextBefore = events[len(events)-1].ID
	}
	return page, nil
}

// touchedObject trouve la machine ou le service qu'une ligne touche : l'objet
// de la ligne ; pour un refus, la machine dite par ses détails ; pour une
// demande ou un refus de verbe, l'objet que la cible du verbe désigne. Vide
// quand la ligne ne touche ni l'un ni l'autre.
func touchedObject(event audit.Event) (objectType, objectID string) {
	switch event.ObjectKind {
	case audit.ObjectMachine:
		return attention.ObjectMachine, event.ObjectID
	case audit.ObjectService:
		return attention.ObjectService, event.ObjectID
	}
	if machineID := event.Details["machine"]; machineID != "" {
		return attention.ObjectMachine, machineID
	}
	gesture, known := verb.Default.Lookup(event.Details["verb"])
	if !known {
		return "", ""
	}
	switch gesture.Target {
	case verb.TargetMachine:
		return attention.ObjectMachine, event.Details["object_id"]
	case verb.TargetService:
		return attention.ObjectService, event.Details["object_id"]
	}
	return "", ""
}
