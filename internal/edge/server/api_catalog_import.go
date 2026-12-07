package server

import (
	"context"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
)

// maxCatalogImportRequest borne le corps d'un import : l'archive, en base64
// dans une chaîne JSON, plus un peu de marge.
const maxCatalogImportRequest = catalog.MaxImportBytes*4/3 + 4<<10

// CatalogImporter range les modèles qu'une personne apporte (R-D6-4).
type CatalogImporter interface {
	Preview(ctx context.Context, archive []byte) (catalog.ImportReport, error)
	Import(ctx context.Context, archive []byte) (catalog.ImportReport, error)
	ImportConfirmed(ctx context.Context, archive []byte, confirmedHash string) (catalog.ImportReport, error)
}

type catalogImportRequest struct {
	// Archive : catalog.tar.gz, en base64.
	Archive []byte `json:"archive"`
	// ConfirmHash : l'empreinte de l'archive que la personne a vue ; vide, la
	// réponse dit ce que l'import ferait et n'écrit rien.
	ConfirmHash string `json:"confirm_hash"`
}

type importedModelJSON struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	// Outcome : « added », ou « unchanged » si cette version était déjà là.
	Outcome string `json:"outcome"`
}

type importRefusalJSON struct {
	Model string `json:"model"`
	Line  int    `json:"line"`
	Key   string `json:"key"`
}

type catalogImportResponse struct {
	Hash string `json:"hash"`
	// Imported : les modèles sont rangés ; faux pour l'aperçu.
	Imported bool                `json:"imported"`
	Models   []importedModelJSON `json:"models"`
	Refusals []importRefusalJSON `json:"refusals"`
}

func catalogImportOf(report catalog.ImportReport, imported bool) catalogImportResponse {
	response := catalogImportResponse{
		Hash: report.Hash, Imported: imported,
		Models: []importedModelJSON{}, Refusals: []importRefusalJSON{},
	}
	for _, model := range report.Models {
		outcome := "added"
		if model.Outcome == catalog.Unchanged {
			outcome = "unchanged"
		}
		response.Models = append(response.Models, importedModelJSON{Name: model.Name, Version: model.Version, Title: model.Title, Outcome: outcome})
	}
	for _, refused := range report.Refusals {
		response.Refusals = append(response.Refusals, importRefusalJSON{Model: refused.Model, Line: refused.Line, Key: refused.Key})
	}
	return response
}

// readCatalogImport lit le corps d'un import ; sans importeur (jamais en
// marche : les composants le posent toujours), la route n'existe pas.
func (s *Server) readCatalogImport(w http.ResponseWriter, r *http.Request) (catalogImportRequest, bool) {
	var request catalogImportRequest
	if s.catalogImport == nil {
		s.apiNotFound(w)
		return request, false
	}
	return request, s.readAPIWithin(w, r, &request, maxCatalogImportRequest)
}

// importCatalogAsRoot est la commande de root : lancer la commande est la
// confirmation, l'archive est rangée d'un trait.
func (s *Server) importCatalogAsRoot(w http.ResponseWriter, r *http.Request) {
	request, ok := s.readCatalogImport(w, r)
	if !ok {
		return
	}
	report, err := s.catalogImport.Import(r.Context(), request.Archive)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, catalogImportOf(report, true))
}

// importCatalogByPerson est le dépôt de l'interface, geste de niveau 3 : sans
// l'empreinte de l'archive que la personne a vue, rien n'est écrit.
func (s *Server) importCatalogByPerson(w http.ResponseWriter, r *http.Request) {
	request, ok := s.readCatalogImport(w, r)
	if !ok {
		return
	}
	if request.ConfirmHash == "" {
		report, err := s.catalogImport.Preview(r.Context(), request.Archive)
		if s.failed(w, r, err, nil) {
			return
		}
		s.writeAPI(w, http.StatusOK, catalogImportOf(report, false))
		return
	}
	report, err := s.catalogImport.ImportConfirmed(r.Context(), request.Archive, request.ConfirmHash)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, catalogImportOf(report, true))
}
