package directory

import "strconv"

// UnplacedBesidePlaced dit que deux services de même nom sur une même machine
// se heurtent par leur rangement : l'un est dans un environnement, l'autre non
// (R-C1-3). Deux rangés du même environnement et deux non rangés ont leur
// index unique ; seule cette paire, le code la voit.
func UnplacedBesidePlaced(environmentID, otherEnvironmentID string) bool {
	return (environmentID == "") != (otherEnvironmentID == "")
}

// FirstFreeName rend base si elle est libre, sinon base-2, base-3… : le
// premier nom libre d'un service (R-OBJ-6), la seule boucle qui numérote.
// taken dit si un nom est pris ; une erreur de taken s'arrête là.
func FirstFreeName(base string, taken func(name string) (bool, error)) (string, error) {
	name := base
	for number := 2; ; number++ {
		isTaken, err := taken(name)
		if err != nil {
			return "", err
		}
		if !isTaken {
			return name, nil
		}
		name = base + "-" + strconv.Itoa(number)
	}
}
