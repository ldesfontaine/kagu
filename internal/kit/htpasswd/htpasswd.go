// Package htpasswd lit et écrit un fichier d'utilisateurs au format de
// htpasswd -B : l'utilisateur et l'empreinte bcrypt de son mot de passe, une
// ligne chacun. rest-server (la cible restic) et le proxy (une adresse
// protégée par un mot de passe, D5 R-D5-21) lisent le même format.
package htpasswd

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Le coût bcrypt de htpasswd -B. rest-server garde en cache les vérifications
// réussies : le coût ne se paie pas à chaque requête.
const bcryptCost = 10

// Le fichier tient une ligne par utilisateur ; il se lit en entier.
const maxFileBytes = 64 << 10

// FileMode : le fichier n'est lisible que par son propriétaire.
const FileMode = 0o600

// Le préfixe qu'écrit Go et celui qu'écrit htpasswd -B : même algorithme,
// rest-server et Traefik lisent les deux.
const (
	goBcryptPrefix       = "$2a$"
	htpasswdBcryptPrefix = "$2y$"
)

// bcryptPattern : la forme qu'écrit htpasswd -B ($2y$) et celles qu'on lit
// aussi ($2a$, $2b$). Rien d'autre n'entre dans le fichier.
var bcryptPattern = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)

var (
	errUser = errors.New("htpasswd: user name invalid")
	errHash = errors.New("htpasswd: not a bcrypt hash")
	errLine = errors.New("htpasswd: line unreadable")
)

// IsBcryptHash dit si une valeur a la forme d'une empreinte bcrypt.
func IsBcryptHash(hash string) bool {
	return bcryptPattern.MatchString(hash)
}

// IsUser dit si un nom peut être un utilisateur du fichier : minuscules,
// chiffres et tirets (shape.Slug), donc ni « : », ni retour à la ligne.
func IsUser(name string) bool {
	return shape.Slug(name)
}

// HashPassword rend l'empreinte bcrypt d'un mot de passe, au format de
// htpasswd -B. Seule l'empreinte entre dans le fichier.
func HashPassword(password []byte) (string, error) {
	hash, err := bcrypt.GenerateFromPassword(password, bcryptCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return strings.Replace(string(hash), goBcryptPrefix, htpasswdBcryptPrefix, 1), nil
}

// PasswordMatches dit si une empreinte est celle de ce mot de passe : une
// ligne déjà juste ne se réécrit pas (bcrypt sale, l'empreinte changerait).
func PasswordMatches(hash string, password []byte) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), password) == nil
}

// Entry est une ligne du fichier : l'utilisateur et l'empreinte de son mot
// de passe.
type Entry struct {
	User string
	Hash string
}

func (e Entry) validate() error {
	if !IsUser(e.User) {
		return errUser
	}
	if !IsBcryptHash(e.Hash) {
		return errHash
	}
	return nil
}

// Parse lit le fichier ; une ligne illisible le rend illisible en entier, au
// lieu de perdre un utilisateur à la prochaine écriture.
func Parse(content []byte) ([]Entry, error) {
	var entries []Entry
	for line := range strings.Lines(string(content)) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		user, hash, hasColon := strings.Cut(line, ":")
		entry := Entry{User: user, Hash: hash}
		if !hasColon || entry.validate() != nil {
			return nil, errLine
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// SetUser ajoute l'utilisateur, ou remplace son empreinte.
func SetUser(entries []Entry, added Entry) ([]Entry, error) {
	if err := added.validate(); err != nil {
		return nil, err
	}
	kept := RemoveUser(entries, added.User)
	return append(kept, added), nil
}

// RemoveUser retire l'utilisateur.
func RemoveUser(entries []Entry, user string) []Entry {
	return slices.DeleteFunc(slices.Clone(entries), func(entry Entry) bool {
		return entry.User == user
	})
}

// WithPassword pose la ligne de l'utilisateur ; une empreinte qui vérifie
// déjà ce mot de passe est gardée telle quelle.
func WithPassword(entries []Entry, user, password string) ([]Entry, error) {
	for _, entry := range entries {
		if entry.User == user && PasswordMatches(entry.Hash, []byte(password)) {
			return entries, nil
		}
	}
	hash, err := HashPassword([]byte(password))
	if err != nil {
		return nil, err
	}
	return SetUser(entries, Entry{User: user, Hash: hash})
}

// Format rend le contenu du fichier, trié par utilisateur pour qu'une
// réécriture sans changement donne les mêmes octets.
func Format(entries []Entry) ([]byte, error) {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b Entry) int {
		return strings.Compare(a.User, b.User)
	})
	var content strings.Builder
	for _, entry := range sorted {
		if err := entry.validate(); err != nil {
			return nil, err
		}
		content.WriteString(entry.User + ":" + entry.Hash + "\n")
	}
	return []byte(content.String()), nil
}

// Read lit le fichier sous root ; absent, il est vide.
func Read(root *os.Root, name string) ([]Entry, error) {
	content, err := root.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read htpasswd: %w", err)
	}
	if len(content) > maxFileBytes {
		return nil, errLine
	}
	return Parse(content)
}

// Write remplace le fichier d'un seul coup, en FileMode : qui le relit voit
// l'ancien ou le nouveau, jamais une ligne coupée.
func Write(root *os.Root, name string, entries []Entry) error {
	content, err := Format(entries)
	if err != nil {
		return err
	}
	if err := fsx.WriteAtomic(root, name, content, FileMode); err != nil {
		return fmt.Errorf("write htpasswd: %w", err)
	}
	return nil
}
