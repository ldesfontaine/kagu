package server

import (
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
)

// getCatalogIcon sert l'icône d'un modèle, ou d'un aperçu : les octets de la
// ligne du catalogue, sous le type exact qu'elle garde (jamais celui que la
// requête ou le nom suggère), avec nosniff et sa propre politique. Une
// lecture : modèle inconnu ou sans icône, 404 ; la tuile garde l'initiale.
func (s *Server) getCatalogIcon(w http.ResponseWriter, r *http.Request) {
	image, imageType, err := s.reader.GetCatalogIcon(r.Context(), r.PathValue("name"))
	if errors.Is(err, catalog.ErrNotFound) {
		s.apiNotFound(w)
		return
	}
	if s.failed(w, r, err, nil) {
		return
	}
	headers := w.Header()
	headers.Set("Content-Type", imageType)
	headers.Set("X-Content-Type-Options", "nosniff")
	headers.Set("Content-Security-Policy", iconPolicy)
	headers.Set("Cache-Control", "private, no-cache")
	if _, err := w.Write(image); err != nil {
		s.logger.Warn("write catalog icon", "error", err)
	}
}
