package server

import (
	"net/http"
	"path"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les fichiers déclarés d'un service tels que l'onglet Fichiers les lit
// (D4 §5, niveau 0) : ce que la déclaration garde, jamais le fichier rempli
// qui n'existe que sur la machine (R-D4-5). Ils s'écrivent par service.declare
// (PUT du service) : un fichier relu porte son empreinte, read_sha256 dans le
// corps, et une modification partie d'une autre est refusée (R-D4-7).
//
// Ces routes sont ouvertes aux jetons (niveau 0) : un jeton lit les noms,
// chemins, tailles, empreintes et références, jamais le contenu. Le contenu
// est un texte que Kagu n'a pas écrit ; la forme marquée qui le rend à un
// jeton naît avec T11-02 (R-GESTE-7), comme celle de la réponse d'une sonde.

type serviceFileJSON struct {
	Unit string `json:"unit"`
	Name string `json:"name"`
	// Path : tel que déclaré, vide sous un conf_dir ; Mount : où le conteneur
	// le voit, dans l'un et l'autre cas.
	Path    string   `json:"path"`
	Mount   string   `json:"mount"`
	Size    int      `json:"size"`
	SHA256  string   `json:"sha256"`
	Refs    []string `json:"refs"`
	Content string   `json:"content"`
	// Pending : enregistré, pas encore déployé.
	Pending bool `json:"pending"`
}

type serviceFilesResponse struct {
	Files []serviceFileJSON `json:"files"`
}

// serviceFilesOf rend les fichiers du service, par unité puis par position ;
// pending porte les clés (agentwire.FileKey) de ceux qui attendent.
func serviceFilesOf(service directory.Service, pending map[string]bool) []serviceFileJSON {
	files := []serviceFileJSON{}
	for _, unit := range service.Units {
		for _, file := range unit.Files {
			mount := file.Path
			if mount == "" {
				mount = path.Join(unit.ConfDir, file.Name)
			}
			files = append(files, serviceFileJSON{
				Unit: unit.Name, Name: file.Name, Path: file.Path, Mount: mount, Size: file.Size, SHA256: file.SHA256,
				Refs: nonNilStrings(file.Refs), Content: file.Content, Pending: pending[agentwire.FileKey(unit.Name, file.Name)],
			})
		}
	}
	return files
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// pendingFileKeys rend les clés des fichiers que le prochain déploiement
// ajoutera ou changera.
func (s *Server) pendingFileKeys(r *http.Request, serviceID string) (map[string]bool, error) {
	releases, err := s.deploy.Releases(r.Context(), serviceID)
	if err != nil {
		return nil, err
	}
	changes, err := s.deploy.ReleasePendingFiles(r.Context(), serviceID, releases)
	if err != nil {
		return nil, err
	}
	pending := map[string]bool{}
	for _, change := range changes {
		if change.Kind != directory.FileRemoved {
			pending[agentwire.FileKey(change.Unit, change.Name)] = true
		}
	}
	return pending, nil
}

// readServiceFiles lit le service et ses fichiers, ou répond et rend faux.
func (s *Server) readServiceFiles(w http.ResponseWriter, r *http.Request) ([]serviceFileJSON, bool) {
	service, err := s.reader.GetDeclaredService(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return nil, false
	}
	pending, err := s.pendingFileKeys(r, service.ID)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return nil, false
	}
	files := serviceFilesOf(service, pending)
	if _, byToken := apiTokenFrom(r.Context()); byToken {
		withoutContent(files)
	}
	return files, true
}

// withoutContent retire le contenu des fichiers rendus à un jeton : sans la
// marque non fiable (T11-02), le texte ne sort pas (R-GESTE-7).
func withoutContent(files []serviceFileJSON) {
	for index := range files {
		files[index].Content = ""
	}
}

// listServiceFiles rend les fichiers déclarés d'un service.
func (s *Server) listServiceFiles(w http.ResponseWriter, r *http.Request) {
	if files, ok := s.readServiceFiles(w, r); ok {
		s.writeAPI(w, http.StatusOK, serviceFilesResponse{Files: files})
	}
}

// getServiceFile rend un fichier déclaré : l'unité et le nom se disent dans
// le chemin, le nom avec ses « / » (conf_dir).
func (s *Server) getServiceFile(w http.ResponseWriter, r *http.Request) {
	files, ok := s.readServiceFiles(w, r)
	if !ok {
		return
	}
	for _, file := range files {
		if file.Unit == r.PathValue("unit") && file.Name == r.PathValue("name") {
			s.writeAPI(w, http.StatusOK, file)
			return
		}
	}
	s.apiNotFound(w)
}
