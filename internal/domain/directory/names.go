package directory

// UnplacedBesidePlaced dit que deux services de même nom sur une même machine
// se heurtent par leur rangement : l'un est dans un environnement, l'autre non
// (R-C1-3). Deux rangés du même environnement et deux non rangés ont leur
// index unique ; seule cette paire, le code la voit.
func UnplacedBesidePlaced(environmentID, otherEnvironmentID string) bool {
	return (environmentID == "") != (otherEnvironmentID == "")
}
