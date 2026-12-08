package agentwire

import (
	"errors"
	"slices"

	imageref "github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Les parties d'une sauvegarde de service : son dossier Compose, un volume
// nommé de Docker, la sortie d'un outil de dump d'une base. Chacune devient
// son propre instantané restic, sous un nom stable.
const (
	ResticPartFolder   = "folder"
	ResticPartVolume   = "volume"
	ResticPartDatabase = "database"
)

// Le résultat d'une partie : ok, échouée (les autres parties partent
// quand même), ou ignorée (rien à sauvegarder là : conteneur ou volume absent).
const (
	ResticPartOK      = "ok"
	ResticPartFailed  = "failed"
	ResticPartSkipped = "skipped"
)

// Les moteurs de base dont l'agent sait lancer le dump dans le conteneur ;
// la table des images (shape) les définit.
const (
	EnginePostgres = shape.EnginePostgres
	EngineMariaDB  = shape.EngineMariaDB
	EngineMySQL    = shape.EngineMySQL
	EngineMongo    = shape.EngineMongo
)

var errResticPart = errors.New("restic: backup part invalid")

// IsDockerName dit si un nom peut être celui d'un conteneur ou d'un volume
// Docker : jamais de « / », d'espace ni de « : » (il resterait un seul
// argument, sans interprétation).
func IsDockerName(name string) bool {
	return shape.PlainName(name)
}

// DatabaseEngine rend le moteur que l'image d'un conteneur désigne, lu dans
// la table des images (shape) par son nom court, vide si rien n'est à
// exporter (redis est une base, sans dump). « docker.io/library/postgres:16 »
// et « postgres » sont le même moteur ; « my-postgres-ui » n'en est pas un.
// Une image que registry.Parse refuse (des majuscules) n'a pas de moteur.
func DatabaseEngine(image string) string {
	reference, err := imageref.Parse(image)
	if err != nil {
		return ""
	}
	facts, _ := shape.FactsOfImage(reference.Repository, reference.ShortName())
	return facts.Engine
}

// ResticPartReport est ce qu'une partie d'un service a donné. Name est le nom
// du volume ou du conteneur, jamais un chemin ni un texte de l'agent ;
// Reason, un mot de la liste fermée des raisons (vide si ok).
type ResticPartReport struct {
	Kind       string `json:"kind"`
	Name       string `json:"name,omitempty"`
	State      string `json:"state"`
	Reason     string `json:"reason,omitempty"`
	BytesAdded int64  `json:"bytes_added"`
	// L'instantané de cette partie, rapporté pour qu'on la restaure sans
	// chercher « le dernier » ; vide pour un passage d'avant ce champ, ou une
	// partie qui n'a pas réussi.
	SnapshotID string `json:"snapshot_id,omitempty"`
}

func (p ResticPartReport) Validate() error {
	if !slices.Contains([]string{ResticPartFolder, ResticPartVolume, ResticPartDatabase}, p.Kind) {
		return errResticPart
	}
	if !slices.Contains([]string{ResticPartOK, ResticPartFailed, ResticPartSkipped}, p.State) {
		return errResticPart
	}
	if p.Kind == ResticPartFolder {
		if p.Name != "" {
			return errResticPart
		}
	} else if !IsDockerName(p.Name) {
		return errResticPart
	}
	if p.Reason != "" && !slices.Contains(RefusalReasons(), p.Reason) {
		return errResticPart
	}
	if p.BytesAdded < 0 {
		return errResticNegative
	}
	if p.SnapshotID != "" && !shape.Hex64(p.SnapshotID) {
		return errResticSnapshot
	}
	return nil
}
