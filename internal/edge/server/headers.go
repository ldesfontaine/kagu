package server

import (
	"net/http"
	"strings"
)

// CSP stricte : aucun style ni script en ligne, rien depuis Internet.
const contentSecurityPolicy = "default-src 'none'; " +
	"script-src 'self'; " +
	"style-src 'self'; " +
	"img-src 'self' data:; " +
	"font-src 'self'; " +
	"connect-src 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'none'; " +
	"base-uri 'none'"

// iconPolicy est la politique d'une icône ouverte seule dans un onglet
// (R-D6-15) : rien ne s'y exécute, même un SVG qui porte un script. Elle
// remplace celle de l'interface, que securityHeaders a posée avant le handler.
// L'icône ne s'affiche que par une balise <img>, qui n'exécute rien non plus.
const iconPolicy = "default-src 'none'; sandbox"

// La même politique, sauf frame-ancestors : la page de statut publique
// se met dans le cadre d'un portail ou d'une documentation. Elle seule :
// elle ne porte aucun bouton, il n'y a rien à y détourner par un clic ;
// l'administration et l'API, elles, restent interdites de cadre.
const embeddablePolicy = "default-src 'none'; " +
	"script-src 'self'; " +
	"style-src 'self'; " +
	"img-src 'self' data:; " +
	"font-src 'self'; " +
	"connect-src 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors *; " +
	"base-uri 'none'"

// Les pages de statut publiques vivent sous /statut/<slug> (paquet public).
// Le chemin est connu ici parce que la politique de cadre se décide par lui.
const statusPath = "/statut"

// isPublicStatusPage dit si le chemin est une page HTML publique (/statut et
// /statut/<slug>, barre finale admise), la seule réponse qui relâche
// frame-ancestors : c'est elle qu'un portail ou une documentation met dans
// un cadre, jamais son API ni l'administration.
func isPublicStatusPage(path string) bool {
	rest, ok := strings.CutPrefix(path, statusPath)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return false
	}
	slug := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/")
	return !strings.Contains(slug, "/")
}

// Un an : la durée que demande la fiche D5 (R-D5-17).
const strictTransportSecurity = "max-age=31536000"

// servesOverHTTPS dit si public_url est en HTTPS. Elle seule décide de HSTS :
// posé sur une adresse en http:// (essai local, tunnel SSH), il ferait retenir
// au navigateur de ne plus joindre localhost qu'en HTTPS, pendant un an.
func (s *Server) servesOverHTTPS() bool {
	scheme, _, found := strings.Cut(s.publicURL, "://")
	return found && strings.EqualFold(scheme, "https")
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		if s.servesOverHTTPS() {
			headers.Set("Strict-Transport-Security", strictTransportSecurity)
			headers.Set("Cross-Origin-Opener-Policy", "same-origin")
		}
		if isPublicStatusPage(r.URL.Path) {
			headers.Set("Content-Security-Policy", embeddablePolicy)
		} else {
			headers.Set("Content-Security-Policy", contentSecurityPolicy)
			headers.Set("X-Frame-Options", "DENY")
		}
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Set("Referrer-Policy", "same-origin")
		headers.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}
