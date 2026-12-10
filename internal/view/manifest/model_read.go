package manifest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

const (
	// ModelFile est le seul fichier lu d'un dossier de modèle : un compose.yml
	// voisin n'est jamais regardé (R-D6-1).
	ModelFile = "model.yml"
	// ModelFormat est la version du format de l'en-tête (« model: 1 »).
	ModelFormat = 1
)

// Model est un service prérempli : un en-tête, et le bloc d'un service
// d'apply. Pas de format à part (R-D6-1).
type Model struct {
	Name     string
	Version  int
	Title    string
	Summary  string
	Category directory.Category
	Nature   directory.Nature
	Needs    Needs
	// FirstAccountOpen : fraîchement déployée, l'application offre à qui ouvre
	// son adresse de créer le premier compte (R-D6-14 b) ; l'écran de fin et
	// la tuile le disent. Faux : elle naît installée, ou n'a pas de compte.
	FirstAccountOpen bool
	// Service ne porte ni machine, ni nom, ni origine : Declare les pose.
	Service Service
}

// Needs : ce que le modèle demande à la machine, gardé tel qu'écrit.
type Needs struct {
	Memory string
	Disk   string
}

// firstAccountOpen est la seule valeur de la clé « first_account » de
// l'en-tête ; sans la clé, le modèle naît installé (R-D6-14 a).
const firstAccountOpen = "open"

// modelRequired sont les clés de l'en-tête sans lesquelles le modèle n'est pas
// un modèle ; needs seule est facultative.
var modelRequired = []string{"model", "name", "version", "title", "summary", "category", "nature", "service"}

// filledByTheModel sont les clés d'un service que l'en-tête ou la déclaration
// posent : le bloc service ne les écrit pas.
var filledByTheModel = []string{"id", "machine", "name", "title", "nature", "category", "origin", "compose_project", "public_url"}

// modelServiceKeys est la liste des clés d'un service d'apply, moins ce que le
// modèle remplit : une seule liste, celle de la lecture d'un fichier.
func modelServiceKeys() []string {
	known := fileServiceKeys(Version)
	return slices.DeleteFunc(known, func(key string) bool { return slices.Contains(filledByTheModel, key) })
}

// ReadModel lit le dossier d'un modèle. Un modèle refusé rend ses refus, tous,
// et un modèle vide. Une erreur seule dit que le dossier ne se lit pas.
func ReadModel(dir string) (Model, []Problem, error) {
	file, err := os.Open(filepath.Join(dir, ModelFile)) // #nosec G304 -- le dossier que l'opérateur nomme sur sa ligne de commande.
	if err != nil {
		return Model{}, nil, fmt.Errorf("read model: %w", err)
	}
	defer file.Close()
	data, err := fsx.ReadLimited(file, MaxFileBytes)
	if errors.Is(err, fsx.ErrTooLarge) {
		return Model{}, []Problem{{Key: KeyFileTooLarge, Value: fileTooLargeText}}, nil
	}
	if err != nil {
		return Model{}, nil, fmt.Errorf("read model: %w", err)
	}
	model, problems := ParseModel(data)
	return model, problems, nil
}

// ParseModel lit le texte d'un modèle comme Parse lit celui d'un fichier :
// chaque refus porte sa ligne, rien n'est rendu s'il y en a un.
func ParseModel(data []byte) (Model, []Problem) {
	root, read, problems := openDocument(data)
	if problems != nil {
		return Model{}, problems
	}
	model := read.readModel(root)
	if len(read.problems) > 0 {
		return Model{}, read.problems
	}
	return model, nil
}

func (r *fileReader) readModel(root *yaml.Node) Model {
	var model Model
	given := map[string]bool{}
	r.fields(root, "", append([]string{"needs", "first_account"}, modelRequired...), nil, func(key string, value *yaml.Node) {
		given[key] = true
		switch key {
		case "model":
			r.readModelFormat(value)
		case "name":
			model.Name = r.text(value, key)
			if !shape.FolderName(model.Name) {
				r.refuse(directory.ErrNameInvalid, value)
			}
		case "version":
			model.Version = r.integer(value, key)
			if model.Version < 1 {
				r.add(KeyTypeInvalid, value, key)
			}
		case "title":
			model.Title = r.text(value, key)
			given[key] = model.Title != ""
			if utf8.RuneCountInString(model.Title) > directory.MaxTitleLength {
				r.refuse(directory.ErrTitleInvalid, value)
			}
		case "summary":
			model.Summary = r.text(value, key)
			given[key] = model.Summary != ""
		case "category":
			model.Category = directory.Category(r.text(value, key))
			if !slices.Contains(directory.Categories(), model.Category) {
				r.refuse(directory.ErrCategoryInvalid, value)
			}
		case "nature":
			model.Nature = directory.Nature(r.text(value, key))
			if !slices.Contains(directory.Natures(), model.Nature) {
				r.refuse(directory.ErrNatureInvalid, value)
			}
		case "needs":
			model.Needs = r.readNeeds(value)
		case "first_account":
			model.FirstAccountOpen = r.text(value, key) == firstAccountOpen
			if !model.FirstAccountOpen {
				r.add(KeyTypeInvalid, value, key)
			}
		case "service":
			model.Service = r.readService(value, modelServiceKeys(), Version)
			r.judgeModelService(model, value)
		}
	})
	if root.Kind == yaml.MappingNode {
		for _, key := range modelRequired {
			if !given[key] {
				r.add(KeyModelFieldMissing, root, key)
			}
		}
	}
	return model
}

func (r *fileReader) readModelFormat(node *yaml.Node) {
	before := len(r.problems)
	format := r.integer(node, "model")
	if len(r.problems) == before && format != ModelFormat {
		r.add(KeyVersionUnsupported, node, strconv.Itoa(format))
	}
}

func (r *fileReader) readNeeds(node *yaml.Node) Needs {
	var needs Needs
	r.fields(node, "needs", []string{"memory", "disk"}, nil, func(key string, value *yaml.Node) {
		switch key {
		case "memory":
			needs.Memory = r.text(value, key)
		case "disk":
			needs.Disk = r.text(value, key)
		}
	})
	return needs
}

// refuse note le refus d'un composant du domaine, sous sa clé, à la ligne du
// nœud. Jamais le texte de l'erreur : il a pu citer ce que le fichier contient.
func (r *fileReader) refuse(err error, node *yaml.Node) {
	r.refuseAt(err, node.Line)
}

func (r *fileReader) refuseAt(err error, line int) {
	key, refused := refusal.KeyOf(err)
	if !refused {
		key = KeyEntryInvalid
	}
	if len(r.problems) < maxProblems {
		r.problems = append(r.problems, Problem{Key: key, Line: line})
	}
}

// judgeModelService ajoute à la lecture d'apply ce que seul un modèle exige :
// une version qui n'est pas latest et une empreinte, pour chaque unité. Le
// reste (ports, bornes) est jugé par le domaine, sur le service tel que la
// déclaration le posera.
func (r *fileReader) judgeModelService(model Model, node *yaml.Node) {
	before := len(r.problems)
	for _, unit := range model.Service.Units {
		if err := directory.CheckVersion(unit.Version); err != nil {
			r.refuseAt(err, unit.Line)
		}
		switch {
		case unit.Digest == "":
			r.addAt(KeyModelDigestMissing, unit.Line, unit.Name)
		case !shape.Digest(unit.Digest):
			r.refuseAt(directory.ErrDigestInvalid, unit.Line)
		}
	}
	if len(r.problems) > before {
		return
	}
	declared := definitionOf(model.declaredService("model", model.Name), "model", "")
	if err := declared.Validate(); err != nil {
		r.refuseAt(err, node.Line)
	}
}

func (r *fileReader) addAt(key string, line int, value string) {
	if len(r.problems) < maxProblems {
		r.problems = append(r.problems, Problem{Key: key, Line: line, Value: value})
	}
}

// Placement dit où `apply --model` range le service quand rien d'autre n'est
// demandé : le projet du modèle, son environnement principal ; un outil
// d'infra va au socle.
func (m Model) Placement() (project, environment string) {
	project = m.Name
	if m.Nature == directory.NatureInfra {
		project = directory.BaseProjectName
	}
	return project, directory.MainEnvironmentName
}

// declaredService est le service du modèle, sur la machine et sous le nom
// donnés : un projet Compose du nom du service, comme un service écrit à la
// main.
func (m Model) declaredService(machine, name string) Service {
	service := m.Service
	service.Machine, service.Name = machine, name
	service.Nature, service.Category = m.Nature, m.Category
	service.Origin, service.ComposeProject = directory.OriginCompose, name
	return service
}

// Declare rend le fichier d'apply que `apply --model` envoie au serveur : le
// service du modèle sur la machine, sous le nom, dans le projet et
// l'environnement donnés.
func (m Model) Declare(machine, name, project, environment string) File {
	return File{
		Version:  Version,
		Machines: []Machine{{Name: machine}},
		Projects: []Project{{
			Name: project,
			Environments: []Environment{{
				Name:     environment,
				Services: []Service{m.declaredService(machine, name)},
			}},
		}},
	}
}
