package directory

import "github.com/ldesfontaine/kagu/internal/kit/refusal"

// ErrPublicURLNotWritten : public_url n'est plus écrite (D5, ARB-33) ; l'adresse
// d'un service est une Adresse (service.address.add, le champ addresses du
// fichier). Reçue par l'API, un jeton ou un fichier, elle est refusée plutôt
// que lue et perdue sans bruit.
var ErrPublicURLNotWritten = refusal.Invalid("directory.public_url_not_written", "public_url is no longer written: give the service an address")

// CheckPublicURLNotWritten juge la public_url qu'une requête ou un fichier
// porte. Vide, ou égale à celle que la base garde (un export renvoyé tel quel,
// un service d'avant les adresses), elle ne dit rien de neuf ; toute autre
// valeur est refusée. kept est vide pour un service qui n'existe pas encore.
func CheckPublicURLNotWritten(sent, kept string) error {
	if sent == "" || sent == kept {
		return nil
	}
	return ErrPublicURLNotWritten
}
