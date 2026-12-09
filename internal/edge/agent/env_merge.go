package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// mergeEnvFile pose les variables de l'ordre dans l'.env du dossier du service
// (R-D3-2) : l'.env de la machine est lu, fusionné par mergeEnv, puis écrit
// d'un coup en 0600. Un .env qui n'est pas un fichier ordinaire (un lien n'est
// pas suivi), trop grand, ou que dotenv refuse n'est ni lu ni écrasé : l'ordre
// s'arrête avant d'écrire (env_unread).
func mergeEnvFile(dir *os.Root, set map[string]string) error {
	var current []byte
	content, err := readRegularFile(dir, envFileName, maxEnvReadBytes)
	switch {
	case err == nil:
		current = content
	case !errors.Is(err, fs.ErrNotExist):
		return failWith(agentwire.ReasonEnvUnread, err)
	}
	merged, err := mergeEnv(string(current), set)
	if err != nil {
		return failWith(agentwire.ReasonEnvUnread, err)
	}
	if err := fsx.WriteAtomic(dir, envFileName, []byte(merged), envFileMode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	return nil
}

// mergeEnv rend l'.env où chaque nom de set a pour seule ligne NOM='valeur' :
// l'instruction d'un nom déjà là est remplacée en place (ses doublons partent),
// un nom neuf s'ajoute à la fin, trié. Tout le reste, commentaires compris,
// reste octet pour octet : aucun ordre ne retire une valeur (R-SEC-5).
//
// Le fichier est découpé et jugé par la dotenv de Compose (envStatements,
// envEntries) : si la fusion ne relit pas exactement les noms attendus avec
// les valeurs posées, rien ne s'écrit.
func mergeEnv(current string, set map[string]string) (string, error) {
	before, err := envEntries(current)
	if err != nil {
		return "", fmt.Errorf("the .env is refused by the dotenv reader: %w", err)
	}
	statements, err := envStatements(current)
	if err != nil {
		return "", err
	}
	var merged strings.Builder
	replaced := map[string]bool{}
	for _, statement := range statements {
		name, assignsASetName, err := setNameOf(statement, set)
		switch {
		case err != nil:
			return "", err
		case !assignsASetName:
			merged.WriteString(statement.text)
		case !replaced[name]:
			merged.WriteString(envLine(name, set[name]))
			replaced[name] = true
		}
	}
	if merged.Len() > 0 && !strings.HasSuffix(merged.String(), "\n") {
		merged.WriteString("\n")
	}
	for _, name := range slices.Sorted(maps.Keys(set)) {
		if !replaced[name] {
			merged.WriteString(envLine(name, set[name]))
		}
	}
	if merged.Len() > maxEnvReadBytes {
		return "", errors.New("the merged .env is larger than the agent reads")
	}
	if err := checkMergedEnv(merged.String(), before, set); err != nil {
		return "", err
	}
	return merged.String(), nil
}

// envLine écrit une variable posée : entre guillemets simples, où Compose ne
// change le sens d'aucun caractère (espace, #, $, ", \). La valeur n'a ni « ' »
// ni retour à la ligne (agentwire.IsSettableValue).
func envLine(name, value string) string {
	return name + "='" + value + "'\n"
}

// checkMergedEnv relit l'.env fusionné comme Compose le lit : mêmes noms
// qu'avant plus ceux de l'ordre, et les valeurs de l'ordre à l'octet près.
func checkMergedEnv(merged string, before map[string]string, set map[string]string) error {
	after, err := envEntries(merged)
	if err != nil {
		return fmt.Errorf("the merged .env is refused by the dotenv reader: %w", err)
	}
	want := len(before)
	for name := range set {
		if _, existed := before[name]; !existed {
			want++
		}
	}
	if len(after) != want {
		return errors.New("the merged .env does not hold the expected names")
	}
	for name, value := range set {
		if after[name] != value {
			return errors.New("the merged .env does not read back the set values")
		}
	}
	return nil
}

// envStatement est une suite de lignes entières d'un .env que dotenv lit
// seule, avec les noms qu'elle affecte : aucun pour un commentaire ou une
// ligne vide, plusieurs quand une valeur entre guillemets est suivie d'une
// autre affectation sur la même ligne.
type envStatement struct {
	text  string
	names []string
}

// envStatements découpe un .env en instructions, sans lecteur à côté de
// dotenv : chaque instruction est la plus courte suite de lignes que dotenv
// lit seule (une valeur entre guillemets qui traverse des lignes ne se ferme
// qu'à son guillemet). Toute variable y est tenue pour définie, pour qu'une
// interpolation (${A:?…}) ne fasse pas échouer une ligne lue hors du fichier ;
// une variable héritée (« NOM » seul) compte alors comme affectée.
func envStatements(text string) ([]envStatement, error) {
	everyNameDefined := func(string) (string, bool) { return "defined", true }
	var statements []envStatement
	start := 0
	for end := 0; end < len(text); {
		end = lineEnd(text, end)
		names, err := readDotenv(text[start:end], everyNameDefined)
		if err != nil && end < len(text) {
			end = nextQuoteLine(text, end)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("the .env does not split into statements: %w", err)
		}
		statements = append(statements, envStatement{text: text[start:end], names: slices.Sorted(maps.Keys(names))})
		start = end
	}
	return statements, nil
}

// nextQuoteLine saute les lignes sans guillemet qui suivent end, sauf la
// dernière : une valeur ouverte ne se ferme que sur une ligne qui en porte
// un. dotenv ne relit plus l'instruction depuis son début à chaque ligne
// (quadratique pour une longue valeur sur plusieurs lignes).
func nextQuoteLine(text string, end int) int {
	for next := lineEnd(text, end); next < len(text) && !strings.ContainsAny(text[end:next], `"'`); next = lineEnd(text, end) {
		end = next
	}
	return end
}

// lineEnd rend l'index qui suit le retour à la ligne de la ligne qui commence
// en start, ou la fin du texte.
func lineEnd(text string, start int) int {
	newline := strings.IndexByte(text[start:], '\n')
	if newline < 0 {
		return len(text)
	}
	return start + newline + 1
}

// setNameOf rend le nom de set qu'une instruction affecte. Une instruction
// qui affecte un nom de set avec un autre nom ne peut être ni gardée (elle
// redonnerait l'ancienne valeur) ni remplacée (l'autre nom partirait) : la
// fusion s'arrête.
func setNameOf(statement envStatement, set map[string]string) (string, bool, error) {
	for _, name := range statement.names {
		if _, isSet := set[name]; !isSet {
			continue
		}
		if len(statement.names) > 1 {
			return "", false, errors.New("a .env line assigns a set name with other names")
		}
		return name, true, nil
	}
	return "", false, nil
}
