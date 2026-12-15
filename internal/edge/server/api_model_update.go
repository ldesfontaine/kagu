package server

import (
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// modelImageJSON est une image que la montée du modèle déploierait.
type modelImageJSON struct {
	Unit        string `json:"unit"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
}

// modelUpdateJSON est ce que la dernière version du modèle changerait. Before
// et After sont le reste, en YAML, que la personne reporte à la main ; vides
// quand il n'y en a pas. available est faux quand il n'y a rien à montrer.
type modelUpdateJSON struct {
	Available bool             `json:"available"`
	Model     string           `json:"model,omitempty"`
	From      int              `json:"from,omitempty"`
	To        int              `json:"to,omitempty"`
	Images    []modelImageJSON `json:"images"`
	Skipped   []string         `json:"skipped"`
	Before    string           `json:"before"`
	After     string           `json:"after"`
}

// modelUpdateRequest nomme la version du modèle que la personne a vue.
type modelUpdateRequest struct {
	Version int `json:"version"`
}

// modelUpdateAppliedJSON : l'ordre des images, les unités sautées (nommées),
// et si un reste attend d'être reporté à la main.
type modelUpdateAppliedJSON struct {
	Run     actionRunJSON `json:"run"`
	Skipped []string      `json:"skipped"`
	Rest    bool          `json:"rest"`
}

// modelUpdateOf juge la montée du modèle d'un service : le plan, et la ligne
// du catalogue qu'il vise. Un service qui ne vient d'aucun modèle, ou dont le
// modèle n'a rien de plus récent, n'a pas de plan (found faux).
func (s *Server) modelUpdateOf(r *http.Request) (plan manifest.ModelUpdate, found bool, err error) {
	service, err := s.reader.GetDeclaredService(r.Context(), r.PathValue("id"))
	if err != nil || service.Model.Name == "" {
		return manifest.ModelUpdate{}, false, err
	}
	newest, err := s.reader.GetCatalogModel(r.Context(), service.Model.Name)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && !newest.Supersedes(service.Model)) {
		return manifest.ModelUpdate{}, false, nil
	}
	if err != nil {
		return manifest.ModelUpdate{}, false, err
	}
	plan, err = manifest.PlanModelUpdate(newest, service)
	return plan, err == nil && !plan.Empty(), err
}

// getModelUpdate montre ce que la mise à jour du modèle ferait, sans rien
// envoyer (R-D6-8).
func (s *Server) getModelUpdate(w http.ResponseWriter, r *http.Request) {
	plan, found, err := s.modelUpdateOf(r)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	shown := modelUpdateJSON{Images: []modelImageJSON{}, Skipped: []string{}}
	if found {
		shown = modelUpdateToJSON(plan)
	}
	s.writeAPI(w, http.StatusOK, shown)
}

func modelUpdateToJSON(plan manifest.ModelUpdate) modelUpdateJSON {
	shown := modelUpdateJSON{
		Available: true, Model: plan.Name, From: plan.From, To: plan.To,
		Images: []modelImageJSON{}, Skipped: append([]string{}, plan.Skipped...),
	}
	for _, move := range plan.Images {
		shown.Images = append(shown.Images, modelImageJSON{Unit: move.Unit, FromVersion: move.FromVersion, ToVersion: move.ToVersion})
	}
	if plan.Before != plan.After {
		shown.Before, shown.After = plan.Before, plan.After
	}
	return shown
}

// updateModel applique la mise à jour du modèle : les images, et rien que les
// images, par DeployImages (le même chemin et le même filet de retour que
// toute montée). Le reste se reporte à la main (R-VIE-2) ; une unité hors
// « watch » est sautée, et la réponse la nomme.
func (s *Server) updateModel(w http.ResponseWriter, r *http.Request) {
	var request modelUpdateRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	plan, found, err := s.modelUpdateOf(r)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	if !found || len(plan.Images) == 0 {
		s.failed(w, r, catalog.ErrNothingToUpdate, nil)
		return
	}
	if request.Version != plan.To {
		s.failed(w, r, catalog.ErrModelChanged, nil)
		return
	}
	images := make(map[string]deploy.Image, len(plan.Images))
	for _, move := range plan.Images {
		images[move.UnitID] = deploy.Image{Version: move.ToVersion, Digest: move.ToDigest}
	}
	run, err := s.deploy.DeployImages(r.Context(), r.PathValue("id"), images, "", audit.ActorFrom(r.Context()))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	shown := modelUpdateToJSON(plan)
	s.writeAPI(w, http.StatusCreated, modelUpdateAppliedJSON{Run: actionRunToJSON(r.Context(), run), Skipped: shown.Skipped, Rest: shown.Before != ""})
}
