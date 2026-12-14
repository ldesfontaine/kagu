package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/syslog"
	"os"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// kagu agent trust list | add <type> <valeur> | remove <type> <valeur>
// | set server-key <clé> | add server-key <clé> -keep-old <durée>
// | add retired-release-key <clé> : les ancres
// de confiance locales de l'agent (internal/fact/anchor) et la clé du serveur
// qu'il accepte, dans sa politique. Seule voie qui les change après
// l'installation ; réservée à root. Ce qui change est dit, puis demandé
// [o/N] (R-A3-15) ; le message du changement est écrit au journal du système
// (journald, via /dev/log). retired-release-key est à part : la liste des clés
// de version que root ne croit plus (brand.RootRetiredKeysPath), que la porte
// et les copies signées lisent ; elle n'est jamais dans l'état de l'agent
// (R-DROIT-10, Q-T14-01-1).
func runAgentTrust(args []string, command policyCommand) error {
	flags := flag.NewFlagSet("agent trust", flag.ContinueOnError)
	stateDir := flags.String("state", defaultAgentStateDir, "répertoire d'état de l'agent")
	yes := flags.Bool("yes", false, "sans terminal seulement (script, cloud-init) : confirme sans poser la question ; avec un terminal, la question est posée")
	keepOld := flags.Duration("keep-old", 0, "add server-key : garde l'ancienne clé acceptée cette durée (5m à 168h)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	catalogs, err := lang.Load()
	if err != nil {
		return err
	}
	text := catalogs.For(lang.Default)
	request, ok := splitTrustArguments(flags.Args())
	// Les drapeaux se donnent aussi après les mots : « add server-key <clé>
	// -keep-old 1h ».
	if ok && request.Verb != agent.TrustList {
		if err := flags.Parse(flags.Args()[3:]); err != nil {
			return err
		}
		ok = flags.NArg() == 0
	}
	if !ok {
		return &refusal{message: trustUsage(text)}
	}
	request.KeepOld = *keepOld
	if request.Kind == trustRetiredReleaseKey {
		return runTrustRetiredKey(request, *yes, command, text)
	}
	root, err := openStateDir(*stateDir)
	if err != nil {
		return explainStateDirError(err, *stateDir, agent.CurrentAccount(), text)
	}
	defer root.Close()
	// L'identité connaît la langue choisie à l'installation.
	if identity, loadErr := agent.LoadIdentity(root); loadErr == nil && identity.Language != "" {
		text = catalogs.For(identity.Language)
	}
	// Un compte sans privilège est refusé sans qu'on lui pose la question.
	if err := agent.RequireTrustRoot(command.euid); err != nil {
		return explainTrustError(err, request, text)
	}
	place, err := command.place(root)
	if err != nil {
		return err
	}
	opts := agent.PolicyOptions{StateDir: root, StatePath: *stateDir, Place: place, EUID: command.euid, Audit: auditToSystemJournal, Clock: command.clock}
	if request.Verb == agent.TrustList {
		report, err := agent.ReadPolicyAsRoot(opts)
		if err != nil {
			return explainTrustError(err, request, text)
		}
		printTrustList(command.out, text, report.Applied)
		return printRetiredReleaseKeys(command.out, text, command.retiredKeysDir)
	}
	change, err := agent.Trust(opts, request, confirmChange(command.out, command.openTerminal, *yes, text, laidBySetup(command.setupStateFile)))
	if err != nil {
		return explainTrustError(err, request, text)
	}
	printPolicyDone(command, text, change)
	return nil
}

func trustUsage(text lang.Catalog) string {
	return text.Format("agent.trust_usage", brand.Command, strings.Join(anchor.Names(), ", "))
}

// splitTrustArguments lit « list », ou « add|remove|set <type> <valeur> »
// suivi de drapeaux.
func splitTrustArguments(arguments []string) (agent.TrustRequest, bool) {
	switch {
	case len(arguments) == 1 && arguments[0] == agent.TrustList:
		return agent.TrustRequest{Verb: agent.TrustList}, true
	case len(arguments) >= 3 && slices.Contains([]string{agent.TrustAdd, agent.TrustRemove, agent.TrustSet}, arguments[0]):
		return agent.TrustRequest{Verb: arguments[0], Kind: arguments[1], Value: arguments[2]}, true
	}
	return agent.TrustRequest{}, false
}

// printTrustList écrit les clés du serveur acceptées, puis les ancres.
func printTrustList(out io.Writer, text lang.Catalog, applied agent.AppliedPolicy) {
	if len(applied.ServerKeys) == 0 {
		fmt.Fprintf(out, "%s\t%s\n", agentpolicy.TrustServerKey, text.Get("agent.trust_list_none"))
	}
	for _, key := range applied.ServerKeys {
		fmt.Fprintf(out, "%s\t%s\n", agentpolicy.TrustServerKey, ident.KeyFingerprint(key))
	}
	printAnchors(out, text, anchor.FromFile(applied.Anchors))
}

// printAnchors écrit un type par ligne, dans l'ordre du registre : ses valeurs,
// « aucune » ou « illisible ». Les deux derniers états se distinguent.
func printAnchors(out io.Writer, text lang.Catalog, state anchor.State) {
	for _, kind := range anchor.Kinds() {
		switch {
		case state.Unreadable[kind.Name]:
			fmt.Fprintf(out, "%s\t%s\n", kind.Name, text.Get("agent.trust_list_unreadable"))
		case len(state.Values[kind.Name]) == 0:
			fmt.Fprintf(out, "%s\t%s\n", kind.Name, text.Get("agent.trust_list_none"))
		default:
			fmt.Fprintf(out, "%s\t%s\n", kind.Name, strings.Join(state.Values[kind.Name], " "))
		}
	}
}

func explainTrustError(err error, request agent.TrustRequest, text lang.Catalog) error {
	kindName := request.Kind
	var unsafe *agent.UnsafeStateError
	switch {
	case errors.Is(err, agent.ErrTrustNotRoot):
		return &refusal{message: text.Get("agent.trust_root_only")}
	case errors.Is(err, agent.ErrTrustUnknownKind):
		return &refusal{message: text.Format("agent.trust_unknown_kind", kindName, strings.Join(anchor.Names(), ", "))}
	case errors.Is(err, agent.ErrTrustUnknownVerb), errors.Is(err, agent.ErrKeepOldServerKeyOnly):
		return &refusal{message: trustUsage(text)}
	case errors.Is(err, agent.ErrKeepOldRequired):
		return &refusal{message: text.Format("agent.trust_keep_old_required", agentpolicy.AgentLine("trust", agent.TrustSet, agentpolicy.TrustServerKey, request.Value))}
	case errors.Is(err, agentpolicy.ErrDurationOutOfBounds):
		return &refusal{message: text.Get("agent.trust_keep_old_bounds")}
	case errors.Is(err, agentpolicy.ErrNoMonotonicClock):
		return explainPolicyError(err, text)
	case errors.Is(err, agentpolicy.ErrServerKeyInvalid):
		return &refusal{message: text.Get("agent.trust_server_key_invalid")}
	case errors.Is(err, agentpolicy.ErrNoServerKeyToKeep):
		return &refusal{message: text.Get("agent.trust_no_server_key_to_keep")}
	case errors.Is(err, agentpolicy.ErrServerKeyAlreadyAccepted):
		return &refusal{message: text.Get("agent.trust_server_key_already")}
	case errors.Is(err, agent.ErrNotMigrated):
		return &refusal{message: text.Format("agent.policy_not_migrated", agentpolicy.MigrateLine())}
	case errors.Is(err, agent.ErrAgentTooOld):
		return &refusal{message: text.Get("agent.policy_agent_too_old")}
	case errors.Is(err, agentpolicy.ErrUnreadable):
		return &refusal{message: text.Format("agent.policy_unreadable", err.Error())}
	case errors.Is(err, agent.ErrNotEnrolled):
		return &refusal{message: text.Get("agent.not_enrolled")}
	case errors.As(err, &unsafe):
		return &refusal{message: text.Format("agent.trust_unsafe", unsafe.Error())}
	case errors.Is(err, anchor.ErrUnreadable):
		return &refusal{message: text.Format("agent.trust_value_invalid", kindName)}
	case errors.Is(err, anchor.ErrTooMany):
		return &refusal{message: text.Format("agent.trust_full", kindName)}
	case errors.Is(err, anchor.ErrStoredUnreadable):
		return &refusal{message: text.Format("agent.trust_stored_unreadable", kindName)}
	case errors.Is(err, anchor.ErrAbsent):
		return &refusal{message: text.Format("agent.trust_absent", kindName)}
	}
	return err
}

// auditToSystemJournal écrit le changement au journal du système : /dev/log,
// que journald lit, sous le nom de l'agent et la facilité « authpriv ».
func auditToSystemJournal(message string) error {
	writer, err := syslog.New(syslog.LOG_NOTICE|syslog.LOG_AUTHPRIV, brand.AgentAccount)
	if err != nil {
		return err
	}
	defer writer.Close()
	return writer.Notice(message)
}

// trustRetiredReleaseKey est le type de « trust add » qui retire une clé de
// version pour root : sa liste à lui, que l'agent ne peut pas écrire.
const trustRetiredReleaseKey = "retired-release-key"

// runTrustRetiredKey joue « agent trust add retired-release-key <clé> » :
// root ne croit plus cette clé de version, dans sa liste à lui. Une clé
// retirée ne revient jamais : ni remove ni set. Ce qui change est dit, puis
// demandé [o/N] (R-A3-15) ; la ligne va au journal du système.
func runTrustRetiredKey(request agent.TrustRequest, yes bool, command policyCommand, text lang.Catalog) error {
	if request.Verb != agent.TrustAdd {
		return &refusal{message: text.Get("agent.trust_retired_only_add")}
	}
	if err := agent.RequireTrustRoot(command.euid); err != nil {
		return explainTrustError(err, request, text)
	}
	key, err := release.ParsePublicKey(request.Value)
	if err != nil {
		return &refusal{message: text.Get("agent.trust_retired_invalid")}
	}
	describe := func() { fmt.Fprintln(command.out, text.Format("agent.trust_retired_change", key)) }
	if err := confirmOnTerminal(command.out, command.openTerminal, yes, text, describe); err != nil {
		return err
	}
	added, err := retireKeyForRoot(command.retiredKeysDir, command.retiredKeysOwner, key)
	if err != nil {
		return explainRootRetiredError(err, text)
	}
	if !added {
		fmt.Fprintln(command.out, text.Get("agent.trust_retired_same"))
		return nil
	}
	fmt.Fprintln(command.out, text.Format("agent.trust_retired_done", key))
	if err := auditToSystemJournal("trust: retired release key " + key.String() + " (root list)"); err != nil {
		fmt.Fprintln(os.Stderr, text.Format("agent.trust_audit_failed", err.Error()))
	}
	return nil
}

// retireKeyForRoot ajoute key à la liste de root, dans le dossier dir de la
// politique (à owner, fermé aux autres : jugé sur le dossier ouvert avant
// toute écriture) ; vrai si elle n'y était pas. La montée (upgrade) et le
// geste trust écrivent la liste ainsi, une seule fois.
func retireKeyForRoot(dir string, owner uint32, key release.PublicKey) (bool, error) {
	if err := os.MkdirAll(dir, systemDirMode); err != nil {
		return false, err
	}
	opened, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer opened.Close()
	if err := agent.CheckDirOwnedBy(opened, dir, owner); err != nil {
		return false, err
	}
	return release.RetireKey(opened, key)
}

func explainRootRetiredError(err error, text lang.Catalog) error {
	var unsafe *agent.UnsafeStateError
	switch {
	case errors.As(err, &unsafe):
		return &refusal{message: text.Format("agent.trust_retired_unsafe", unsafe.Path)}
	case errors.Is(err, release.ErrRetiredKeysUnreadable):
		return &refusal{message: text.Format("agent.gate_update_retired_unreadable", brand.RootRetiredKeysPath)}
	}
	return err
}

// printRetiredReleaseKeys écrit les clés de version que root ne croit plus,
// une par ligne, ou « aucune » ; une liste qui ne se lit pas se dit.
func printRetiredReleaseKeys(out io.Writer, text lang.Catalog, dir string) error {
	opened, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(out, "%s\t%s\n", trustRetiredReleaseKey, text.Get("agent.trust_list_none"))
		return nil
	}
	if err != nil {
		return err
	}
	defer opened.Close()
	retired, err := release.RetiredKeys(opened)
	if errors.Is(err, release.ErrRetiredKeysUnreadable) {
		fmt.Fprintf(out, "%s\t%s\n", trustRetiredReleaseKey, text.Get("agent.trust_list_unreadable"))
		return nil
	}
	if err != nil {
		return err
	}
	if len(retired) == 0 {
		fmt.Fprintf(out, "%s\t%s\n", trustRetiredReleaseKey, text.Get("agent.trust_list_none"))
	}
	for _, key := range retired {
		fmt.Fprintf(out, "%s\t%s\n", trustRetiredReleaseKey, key)
	}
	return nil
}
