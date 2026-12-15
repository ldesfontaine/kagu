package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// kagu agent gate update [--to <version>] [--from <dossier>] [--yes] : recopie
// la porte root depuis une version signée (R-A5-10). Elle montre ce qu'elle
// change (le binaire visé, la version en place, la version signée, son
// empreinte), demande [o/N] comme grant (R-A5-12, R-DROIT-8), et n'écrit rien
// sans terminal ni --yes.
const gateUpdateVerb = "update"

func runAgentGate(args []string, command policyCommand, host copyHost) error {
	catalogs, err := lang.Load()
	if err != nil {
		return err
	}
	text := catalogs.For(lang.Default)
	if len(args) == 0 || args[0] != gateUpdateVerb {
		return &refusal{message: text.Format("agent.gate_usage", brand.Command)}
	}
	flags := flag.NewFlagSet("agent gate update", flag.ContinueOnError)
	to := flags.String("to", "", "la version à copier, vX.Y.Z ; vide : celle de ce binaire")
	from := flags.String("from", "", "un dossier à root qui porte SHA256SUMS, sa signature et le binaire, au lieu de l'adresse des versions")
	yes := flags.Bool("yes", false, "sans terminal seulement (script, cloud-init) : confirme sans poser la question ; avec un terminal, la question est posée")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return &refusal{message: text.Format("agent.gate_usage", brand.Command)}
	}
	// Un compte sans privilège est refusé avant tout : ni lecture ni question.
	if err := agent.RequireTrustRoot(command.euid); err != nil {
		return &refusal{message: text.Get("agent.gate_update_root_only")}
	}
	source := copySource{to: *to, from: *from}
	prepared, err := host.prepare(source)
	if err != nil {
		return explainGateCopyError(err, source, text)
	}
	describe := func() { printGateUpdate(command.out, text, prepared) }
	if err := confirmOnTerminal(command.out, command.openTerminal, *yes, text, describe); err != nil {
		return err
	}
	if err := host.lay(prepared); err != nil {
		return err
	}
	fmt.Fprintln(command.out, text.Format("agent.gate_update_done", prepared.target, prepared.signed.Version))
	// La copie est posée : elle se journalise avant le retrait de la porte
	// provisoire, dont l'échec ne doit pas l'effacer du journal.
	if err := host.audit(fmt.Sprintf("gate update: %s version=%s sha256=%s", prepared.target, prepared.signed.Version, prepared.digest())); err != nil {
		fmt.Fprintln(command.out, text.Format("agent.trust_audit_failed", err.Error()))
	}
	removed, err := agent.RemoveLegacyVzdumpGate(command.system)
	if err != nil {
		return err
	}
	if len(removed) > 0 {
		fmt.Fprintln(command.out, text.Get("agent.gate_update_legacy_removed"))
	}
	return nil
}

// printGateUpdate dit ce que la commande change, avant la question.
func printGateUpdate(out io.Writer, text lang.Catalog, prepared preparedCopy) {
	fmt.Fprintln(out, text.Get("agent.gate_update_change"))
	fmt.Fprintln(out, text.Format("agent.gate_update_binary", prepared.target))
	inPlace := text.Get("agent.gate_update_in_place_none")
	if prepared.hasInPlace {
		inPlace = prepared.inPlace.String()
	}
	fmt.Fprintln(out, text.Format("agent.gate_update_in_place", inPlace))
	fmt.Fprintln(out, text.Format("agent.gate_update_signed", prepared.signed.Version))
	fmt.Fprintln(out, text.Format("agent.gate_update_digest", prepared.digest()))
	if prepared.signed.ByBackup {
		fmt.Fprintln(out, text.Format("agent.gate_update_retires", prepared.keys.Current))
	}
	fmt.Fprintln(out, text.Get("agent.gate_update_source"))
}

// explainGateCopyError dit un refus de la copie dans les mots de l'opérateur ;
// toute autre erreur (réseau, disque) passe telle quelle.
func explainGateCopyError(err error, source copySource, text lang.Catalog) error {
	switch reason := copyRefusalReason(err); {
	case reason == reasonSourceUnsafe:
		return &refusal{message: text.Format("agent.gate_update_source_unsafe", source.from)}
	case reason != "":
		return &refusal{message: text.Get("agent.gate_update_" + reason)}
	case errors.Is(err, errBadVersion):
		return &refusal{message: text.Get("agent.gate_update_bad_version")}
	case errors.Is(err, errNoVersion):
		return &refusal{message: text.Get("agent.gate_update_no_version")}
	case errors.Is(err, errNotHTTPS):
		return &refusal{message: text.Get("agent.gate_update_not_https")}
	case errors.Is(err, release.ErrNoTrustedKey):
		return &refusal{message: text.Get("agent.gate_update_no_trusted_key")}
	case errors.Is(err, release.ErrRetiredKeysUnreadable):
		return &refusal{message: text.Format("agent.gate_update_retired_unreadable", brand.RootRetiredKeysPath)}
	case errors.Is(err, release.ErrFolderUnreadable):
		return &refusal{message: text.Format("agent.gate_update_folder_unreadable", source.from)}
	}
	return err
}
