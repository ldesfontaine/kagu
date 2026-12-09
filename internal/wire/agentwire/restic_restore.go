package agentwire

import (
	"errors"
	"regexp"
	"strings"
)

// KindResticRestore : la machine SOURCE d'une sauvegarde restaure d'un
// instantané. L'ordre classique rend un fichier ou un dossier À CÔTÉ de
// l'original : <chemin>.restaure-<horodatage>, jamais par-dessus, jamais de
// suppression ; si la destination existe, l'ordre est refusé. L'ordre d'un
// service (Parts) restaure ses parties, chacune par l'identifiant complet de
// son instantané : en place (Mode in_place, après l'instantané de sûreté que
// le serveur a pris) ou à l'essai (Trial : à côté, contrôlé, puis effacé).
// L'ordre ne porte aucun secret : la source relit le mot de passe du dépôt
// dans le fichier de son lien (0600), qu'elle détient déjà pour sauvegarder ;
// il ne voyage donc pas, et ne peut fuir ni de l'ordre, ni de l'audit, ni
// d'une réponse.
const KindResticRestore Kind = "restic.restore"

// ResticRestoreRevision : le numéro de restic.restore qui porte le mode, l'essai
// et les parties d'un service. Un agent qui ne l'annonce pas n'en reçoit aucun
// (R-B2-8) : il ne lirait pas Mode et restaurerait à côté sans le dire.
const ResticRestoreRevision = 2

// ResticRestoreReplaceRevision : le numéro qui porte le mode « replace ». Un
// agent d'avant le refuserait au premier maillon de « Remplacer par cette
// machine » ; le serveur le refuse avant (R-B2-8).
const ResticRestoreReplaceRevision = 3

// Le suffixe que prend la destination, avant l'horodatage.
const RestoreSuffix = ".restaure-"

// Les modes d'un ordre de service. En place remplace ce qui est là : le
// dossier du service et les exports des bases, pas un chemin libre. Replace
// pose le dossier d'un service venu d'une machine perdue (R-E3-11) : il est
// absent, et l'agent refuse s'il ne l'est pas ; jamais par-dessus.
const (
	RestoreModeBeside  = "beside"
	RestoreModeInPlace = "in_place"
	RestoreModeReplace = "replace"
)

var (
	errResticRestore = errors.New("restic restore: request outside its form")
	stampPattern     = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}$`)
	// Le nom d'un export dans l'instantané, tel que restic.DatabaseFileName
	// et VolumeFileName l'écrivent.
	databaseExportPattern = regexp.MustCompile(`^/database-([A-Za-z0-9][A-Za-z0-9._-]*)\.(sql|archive)$`)
	volumeExportPattern   = regexp.MustCompile(`^/volume-([A-Za-z0-9][A-Za-z0-9._-]*)\.tar$`)
)

// RestorePart est une partie d'un service à restaurer : son genre, son nom
// (celui du volume ou du conteneur), l'identifiant COMPLET de son instantané
// (jamais « latest » : l'instantané de sûreté pris juste avant serait le
// dernier) et, pour un volume ou une base, le nom de son export dans
// l'instantané. Le dossier n'a pas de chemin : l'agent le déduit du service.
type RestorePart struct {
	Kind     string `json:"kind"`
	Name     string `json:"name,omitempty"`
	Snapshot string `json:"snapshot"`
	Path     string `json:"path,omitempty"`
}

func (p RestorePart) validate() error {
	if !IsSnapshotID(p.Snapshot) {
		return errResticRestore
	}
	switch p.Kind {
	case ResticPartFolder:
		if p.Name != "" || p.Path != "" {
			return errResticRestore
		}
	case ResticPartDatabase:
		if !IsDockerName(p.Name) || !exportNamed(databaseExportPattern, p.Path, p.Name) {
			return errResticRestore
		}
	case ResticPartVolume:
		if !IsDockerName(p.Name) || !exportNamed(volumeExportPattern, p.Path, p.Name) {
			return errResticRestore
		}
	default:
		return errResticRestore
	}
	return nil
}

func exportNamed(pattern *regexp.Regexp, path, name string) bool {
	found := pattern.FindStringSubmatch(path)
	return found != nil && found[1] == name
}

// ResticRestoreParams : la cible du lien (le dépôt : un utilisateur de cible
// ou « external:<id> »), puis soit un chemin d'un instantané et l'horodatage
// AAAAMMJJ-HHMMSS que prend la destination (l'écran l'affiche avant de
// confirmer : le chemin exact est connu d'avance), soit un service, son mode
// et ses parties.
type ResticRestoreParams struct {
	Target   string `json:"target"`
	Snapshot string `json:"snapshot,omitempty"`
	Path     string `json:"path,omitempty"`
	Stamp    string `json:"stamp,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Trial    bool   `json:"trial,omitempty"`
	// Le dossier du service : l'agent en déduit où restaurer, jamais un chemin
	// de l'ordre.
	Service string        `json:"service,omitempty"`
	Parts   []RestorePart `json:"parts,omitempty"`
}

func (p ResticRestoreParams) Validate() error {
	if _, isExternal := ExternalDestinationOf(p.Target); !isExternal && !IsResticUser(p.Target) {
		return errResticTarget
	}
	if len(p.Parts) > 0 || p.Service != "" {
		return p.validateService()
	}
	if p.Mode != "" && p.Mode != RestoreModeBeside || p.Trial {
		return errResticRestore
	}
	if !IsSnapshotID(p.Snapshot) || p.Path == "/" || !IsBrowsePath(p.Path) || !stampPattern.MatchString(p.Stamp) {
		return errResticRestore
	}
	// La destination est un chemin comme un autre : elle reste propre et d'une longueur permise.
	if !IsBrowsePath(RestoreDestination(p.Path, p.Stamp)) {
		return errResticRestore
	}
	return nil
}

// validateService juge l'ordre d'un service : en place ou à l'essai, jamais
// à côté sans essai (c'est l'ordre classique), jamais un volume en place
// (l'agent n'écrit pas dans /var/lib/docker), un seul dossier, aucune partie
// deux fois.
func (p ResticRestoreParams) validateService() error {
	if !IsServiceFolder(p.Service) || len(p.Parts) == 0 || len(p.Parts) > maxResticReportParts ||
		p.Snapshot != "" || p.Path != "" || p.Stamp != "" {
		return errResticRestore
	}
	switch {
	case p.Mode == RestoreModeInPlace && !p.Trial:
	case p.Mode == RestoreModeReplace && !p.Trial:
	case p.Mode == RestoreModeBeside && p.Trial:
	default:
		return errResticRestore
	}
	seen := map[string]bool{}
	for _, part := range p.Parts {
		if part.validate() != nil || seen[part.Kind+"/"+part.Name] || p.Mode != RestoreModeBeside && part.Kind == ResticPartVolume {
			return errResticRestore
		}
		seen[part.Kind+"/"+part.Name] = true
	}
	return nil
}

// RestoreDestination : le chemin de la copie restaurée, à côté de l'original.
func RestoreDestination(path, stamp string) string {
	return strings.TrimSuffix(path, "/") + RestoreSuffix + stamp
}
