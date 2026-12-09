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
// la ligne d'un nom déjà là est remplacée en place (ses doublons partent), un
// nom neuf s'ajoute à la fin, trié. Tout le reste, commentaires compris, reste
// octet pour octet : aucun ordre ne retire une valeur (R-SEC-5).
//
// Le fichier est jugé comme Compose le lit (envEntries) avant et après : si
// la fusion ne donne pas exactement les noms attendus avec les valeurs
// posées, rien ne s'écrit.
func mergeEnv(current string, set map[string]string) (string, error) {
	before, err := envEntries(current)
	if err != nil {
		return "", fmt.Errorf("the .env is refused by the dotenv reader: %w", err)
	}
	var merged strings.Builder
	replaced := map[string]bool{}
	for _, entry := range envEntryLines(current) {
		name, isAssignment := envAssignedName(entry)
		value, isSet := set[name]
		switch {
		case !isAssignment || !isSet:
			merged.WriteString(entry)
		case !replaced[name]:
			merged.WriteString(envLine(name, value))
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

// envEntryLines coupe un .env en entrées, chacune avec son retour à la ligne :
// une ligne, ou plusieurs quand une valeur entre guillemets en traverse
// (dotenv les lit ainsi). Une continuation n'est jamais prise pour un nom.
func envEntryLines(text string) []string {
	var entries []string
	for start := 0; start < len(text); {
		end := lineEnd(text, start)
		if quote, valueStart := envValueQuote(text[start:end]); quote != 0 {
			if closing := closingQuote(text, start+valueStart+1, quote); closing >= 0 {
				end = lineEnd(text, closing)
			}
		}
		entries = append(entries, text[start:end])
		start = end
	}
	return entries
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

// envValueQuote rend le guillemet qui ouvre la valeur d'une ligne
// d'affectation, et l'index de ce guillemet dans la ligne ; 0 sans guillemet.
func envValueQuote(line string) (quote byte, at int) {
	_, rest, ok := splitAssignment(line)
	if !ok {
		return 0, 0
	}
	value := strings.TrimLeft(rest, " \t")
	if value == "" || (value[0] != '"' && value[0] != '\'' && value[0] != '`') {
		return 0, 0
	}
	return value[0], len(line) - len(value)
}

// closingQuote rend l'index du guillemet qui ferme, à partir de from ; -1 s'il
// n'y en a pas. Un guillemet double peut être échappé par un antislash.
func closingQuote(text string, from int, quote byte) int {
	for index := from; index < len(text); index++ {
		switch {
		case quote == '"' && text[index] == '\\':
			index++
		case text[index] == quote:
			return index
		}
	}
	return -1
}

// envAssignedName rend le nom que la ligne affecte : « NOM=… », « NOM: … » ou
// « export NOM=… ». Faux pour un commentaire, une ligne vide ou ce que dotenv
// n'y lit pas comme une affectation.
func envAssignedName(entry string) (string, bool) {
	name, _, ok := splitAssignment(entry)
	return name, ok
}

// splitAssignment coupe une ligne en nom et reste après « = » ou « : ».
func splitAssignment(line string) (name, rest string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	if after, found := strings.CutPrefix(trimmed, "export"); found && after != "" && (after[0] == ' ' || after[0] == '\t') {
		trimmed = strings.TrimLeft(after, " \t")
	}
	length := 0
	for length < len(trimmed) && isEnvNameByte(trimmed[length]) {
		length++
	}
	if length == 0 {
		return "", "", false
	}
	tail := strings.TrimLeft(trimmed[length:], " \t")
	if tail == "" || (tail[0] != '=' && tail[0] != ':') {
		return "", "", false
	}
	return trimmed[:length], tail[1:], true
}

func isEnvNameByte(char byte) bool {
	return char == '_' || char == '.' || char == '-' ||
		(char >= '0' && char <= '9') || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}
