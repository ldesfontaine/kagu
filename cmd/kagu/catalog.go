package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

const catalogImportPath = "/control/admin/catalog/import"

// kagu catalog : les gestes de root sur le catalogue de modèles, par la
// socket locale du serveur qui tourne. import range les modèles d'une archive
// apportée à la main (R-D6-4) : root la lance, c'est sa confirmation.
func runCatalog(args []string) error {
	return catalogCommand(args, os.Stdout, os.Geteuid())
}

func catalogCommand(args []string, out io.Writer, euid int) error {
	catalogs, err := lang.Load()
	if err != nil {
		return err
	}
	text := catalogs.For(lang.Default)
	if len(args) == 0 || args[0] != "import" {
		fmt.Fprintln(os.Stderr, text.Get("catalog.cli_usage"))
		if len(args) == 0 {
			return &refusal{message: text.Get("catalog.cli_missing")}
		}
		return &refusal{message: text.Format("catalog.cli_unknown", printable(args[0]))}
	}
	flags := flag.NewFlagSet("catalog import", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	configPath := flags.String("config", config.DefaultPath, "chemin du fichier de configuration")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if euid != 0 {
		return rootOnlyRefusal(text)
	}
	if flags.NArg() != 1 {
		return &refusal{message: text.Get("catalog.cli_archive_missing")}
	}
	archive, err := readCatalogArchive(flags.Arg(0), text)
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	run := adminRun{client: newControlClient(cfg.StateDir), text: text, out: out}
	return importCatalog(context.Background(), run, archive)
}

// readCatalogArchive lit l'archive, sans dépasser ce que le serveur admet.
func readCatalogArchive(path string, text lang.Catalog) ([]byte, error) {
	file, err := os.Open(path) // #nosec G304 -- le fichier que root nomme.
	if err != nil {
		return nil, &refusal{message: text.Format("catalog.cli_archive_unreadable", printable(path), printable(err.Error()))}
	}
	defer file.Close()
	archive, err := fsx.ReadLimited(file, catalog.MaxImportBytes)
	if errors.Is(err, fsx.ErrTooLarge) {
		return nil, &refusal{message: text.Get("catalog.import_too_large")}
	}
	if err != nil {
		return nil, &refusal{message: text.Format("catalog.cli_archive_unreadable", printable(path), printable(err.Error()))}
	}
	return archive, nil
}

// catalogImportAnswer est la réponse de la route de root : ce que chaque
// modèle est devenu, et les modèles refusés avec leur ligne.
type catalogImportAnswer struct {
	Models []struct {
		Name    string `json:"name"`
		Version int    `json:"version"`
		Outcome string `json:"outcome"`
	} `json:"models"`
	Refusals []struct {
		Model string `json:"model"`
		Line  int    `json:"line"`
		Key   string `json:"key"`
	} `json:"refusals"`
}

func importCatalog(ctx context.Context, run adminRun, archive []byte) error {
	status, body, err := run.client.post(ctx, catalogImportPath, map[string][]byte{"archive": archive}, controlTimeout)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return run.refusalOf(status, body)
	}
	var answer catalogImportAnswer
	if err := json.Unmarshal(body, &answer); err != nil {
		return fmt.Errorf("read the server's answer: %w", err)
	}
	added, unchanged := 0, 0
	for _, model := range answer.Models {
		key := "catalog.cli_added"
		if model.Outcome == "unchanged" {
			key, unchanged = "catalog.cli_unchanged", unchanged+1
		} else {
			added++
		}
		fmt.Fprintln(run.out, run.text.Format(key, printable(model.Name), model.Version))
	}
	for _, refused := range answer.Refusals {
		fmt.Fprintln(run.out, refusedLine(run.text, refused.Model, refused.Line, refused.Key))
	}
	_, err = fmt.Fprintln(run.out, run.text.Format("catalog.cli_summary", added, unchanged, len(answer.Refusals)))
	return err
}

// refusedLine dit un modèle refusé, avec sa ligne quand le refus en cite une.
// Le texte d'un refus de lecture porte des « %d » que seul l'écran de l'apply
// sait remplir : à défaut, la clé elle-même se lit.
func refusedLine(text lang.Catalog, model string, line int, key string) string {
	reason := text.Get(catalogKey(key))
	if strings.Contains(reason, "%") {
		reason = printable(key)
	}
	if line > 0 {
		return text.Format("catalog.cli_refused_line", printable(model), line, reason)
	}
	return text.Format("catalog.cli_refused", printable(model), reason)
}
