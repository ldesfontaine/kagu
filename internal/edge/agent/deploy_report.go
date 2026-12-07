package agent

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// deployTrail est ce qu'un déploiement rapporte en plus de sa sortie : ses
// étapes cochées (R-GESTE-4) et la section deploy du résultat (R-D2-1). Une
// montée le garde dans son marqueur : la reprise après un redémarrage de
// l'agent rend le parcours entier, pas seulement la santé.
type deployTrail struct {
	Steps  []step.Step            `json:"steps,omitempty"`
	Report agentwire.DeployReport `json:"report"`
}

// tick coche une étape : un nouvel état remplace celui de la même clé, une
// clé neuve vient à la suite.
func (t *deployTrail) tick(key step.Key, state step.State, at time.Time) {
	ticked := step.Step{Key: key, State: state, At: at}
	for index, reported := range t.Steps {
		if reported.Key == key {
			t.Steps[index] = ticked
			return
		}
	}
	t.Steps = append(t.Steps, ticked)
}

// stepStateOf : une étape finie est faite, ou en échec si elle a rendu une erreur.
func stepStateOf(err error) step.State {
	if err != nil {
		return step.StateFailed
	}
	return step.StateDone
}

// noteUp coche ce que « docker compose up -d --pull missing » fait d'un coup,
// tirer puis démarrer, et note ce que la version gardera : les noms de l'.env
// que Compose a lu et, si les conteneurs tournent, l'empreinte de leurs images.
func (t dockerTools) noteUp(ctx context.Context, trail *deployTrail, project, env string, upErr error) {
	state, at := stepStateOf(upErr), t.now()
	trail.tick(step.DeployImages, state, at)
	trail.tick(step.DeployStarted, state, at)
	trail.Report.EnvNames = envNamesOf(env)
	if upErr == nil {
		trail.Report.ImageDigests = t.imageDigestsOf(ctx, project)
	}
}

// imageDigestsOf lit l'empreinte tirée de l'image de chaque unité du projet,
// telle que Docker la note dans RepoDigests pour le dépôt que le conteneur
// nomme. L'identifiant local de l'image n'en est pas une. Une image construite
// sur la machine n'a pas d'empreinte tirée, une lecture qui échoue non plus :
// l'unité est absente, le service qui tourne n'échoue pas pour autant.
func (t dockerTools) imageDigestsOf(ctx context.Context, project string) agentwire.ImageDigests {
	containers, err := t.projectContainers(ctx, project)
	if err != nil {
		return nil
	}
	digests := agentwire.ImageDigests{}
	for _, container := range containers {
		unit := container.Config.Labels[dockerapi.LabelComposeService]
		reference, err := registry.Parse(container.Config.Image)
		if !shape.UnitName(unit) || err != nil || len(digests) == agentwire.MaxComposeUnits {
			continue
		}
		image, err := t.engine.InspectImage(ctx, container.Image)
		if err != nil {
			continue
		}
		// Une empreinte d'une autre forme ferait refuser le rapport entier.
		if digest := image.PulledDigest(reference.Familiar()); shape.Digest(digest) {
			digests[unit] = digest
		}
	}
	return digests
}

// envNamesOf rend les noms d'un .env, triés, MaxEnvNames au plus : la même
// lecture que le masque (envEntries). Un .env que dotenv refuse ne donne
// aucun nom (Compose le refuse aussi) ; un nom hors de la forme d'une variable
// ne part pas.
func envNamesOf(env string) []string {
	entries, err := envEntries(env)
	if err != nil {
		return nil
	}
	return envNamesFrom(entries)
}

// envNamesFrom rend les noms d'un .env déjà lu (envEntries), triés,
// MaxEnvNames au plus, chacun de la forme d'une variable.
func envNamesFrom(entries map[string]string) []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if agentwire.IsComposeEnvKey(name) && len(names) < agentwire.MaxEnvNames {
			names = append(names, name)
		}
	}
	return names
}

// judgedByOf dit ce qui a jugé une santé bonne : healthcheck quand chaque
// conteneur a le sien, stable dès qu'un seul a dû tenir sans (le critère le
// plus faible qui a servi).
func judgedByOf(judged []dockerapi.Container) string {
	for _, container := range judged {
		if !container.HasHealthcheck() {
			return agentwire.JudgedByStable
		}
	}
	return agentwire.JudgedByHealthcheck
}
