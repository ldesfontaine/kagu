package release

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// SignedFile est un fichier d'une version signée, tel qu'il a été vérifié :
// la version, ses sommes et leur signature, et les octets du fichier. Qui le
// pose écrit ces octets-là, il ne relit rien.
type SignedFile struct {
	Release
	SumsFile  []byte
	Signature []byte
	Content   []byte
}

// ReadSignedFile lit SHA256SUMS et sa signature, les vérifie avec keys, juge
// la version contre rule (Release.Admit), puis lit le seul fichier name que la
// version liste, sous la borne limit, et vérifie sa somme. Le même chemin
// pour qui lit la version dans un dossier ou à une adresse : seul l'Opener
// change. Rien n'est rendu d'une version qui ne passe pas (R-DROIT-10).
func ReadSignedFile(open Opener, keys Keys, rule Rule, name string, limit int64) (SignedFile, error) {
	sums, signature, signed, err := readSignedSums(open, keys)
	if err != nil {
		return SignedFile{}, err
	}
	if err := signed.Admit(rule); err != nil {
		return SignedFile{}, err
	}
	content, err := readListed(open, signed, name, limit)
	if err != nil {
		return SignedFile{}, fmt.Errorf("signed file %s: %w", name, err)
	}
	return SignedFile{Release: signed, SumsFile: sums, Signature: signature, Content: content}, nil
}

// readSignedSums lit SHA256SUMS et sa signature par open, puis les vérifie
// avec keys : la seule lecture des sommes d'une version.
func readSignedSums(open Opener, keys Keys) (sums, signature []byte, signed Release, err error) {
	sums, err = readSmallFrom(open, brand.ReleaseSumsFile)
	if err != nil {
		return nil, nil, Release{}, err
	}
	signature, err = readSmallFrom(open, brand.ReleaseSignatureFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, Release{}, fmt.Errorf("%w: %s", ErrSignatureMissing, brand.ReleaseSignatureFile)
	}
	if err != nil {
		return nil, nil, Release{}, err
	}
	signed, err = VerifySums(sums, signature, keys)
	if err != nil {
		return nil, nil, Release{}, err
	}
	return sums, signature, signed, nil
}
