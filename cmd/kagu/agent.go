package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/trust"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

const defaultAgentStateDir = brand.AgentStateDir

// updatedExitCode : « mis à jour, relance-moi ». Ni 0 ni 1 (une erreur) ni 2
// (un refus, que systemd ne relance pas).
const updatedExitCode = 3

// Un refus se dit à l'opérateur dans sa langue et sort avec le code 2 ; une
// erreur porte une phrase puis le détail, code 1.
type refusal struct {
	message string
}

func (r *refusal) Error() string {
	return r.message
}

// kagu agent : le premier lancement porte -server, reçoit le jeton sur
// l'entrée standard et s'enrôle ; les suivants relisent l'identité et se
// connectent. -enroll-only s'arrête à l'identité, écrite ou déjà là.
func runAgent(args []string) error {
	asRoot := policyCommand{out: os.Stdout, openTerminal: openControllingTerminal, euid: os.Geteuid(), place: agent.SystemPolicyPlace, setupStateFile: brand.SetupStateFile, retiredKeysDir: brand.AgentPolicyDir,
		system: agent.HostSystem{GateCopy: func() error { return newCopyHost("").install(copySource{}) }}}
	if len(args) > 0 && args[0] == machine.VzdumpStreamCommand {
		return runVzdumpStream(args[1:])
	}
	if len(args) > 0 && args[0] == "trust" {
		return runAgentTrust(args[1:], asRoot)
	}
	if len(args) > 0 && args[0] == machine.GateCommand {
		return runAgentGate(args[1:], asRoot, newCopyHost(""))
	}
	if len(args) > 0 && args[0] == machine.ProxmoxTokenCommand {
		return runAgentProxmoxToken(args[1:], asRoot)
	}
	if len(args) > 0 && args[0] == "policy" {
		return runAgentPolicyMigrate(args[1:], asRoot)
	}
	if len(args) > 0 && (args[0] == policyRights || args[0] == policyGrant || args[0] == policyRevoke) {
		return runAgentPolicy(args[0], args[1:], asRoot)
	}
	catalogs, err := lang.Load()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	server := flags.String("server", "", "adresse de "+brand.ProductName+", premier lancement seulement")
	enrollOnly := flags.Bool("enroll-only", false, catalogs.For(lang.Default).Get("agent.enroll_only_help"))
	// -token n'existe que pour être refusé avec une phrase claire, plutôt que
	// l'erreur générique d'un drapeau inconnu.
	flags.String("token", "", "refusé : le jeton se lit sur l'entrée standard")
	serverKey := flags.String("server-key", "", "empreinte « SHA256:… » de la clé de "+brand.ProductName+", premier lancement seulement")
	language := flags.String("lang", string(lang.Default), "langue des messages, premier lancement seulement")
	rights := flags.String("rights", "", "droits cochés à l'installation, premier lancement seulement (observe par défaut)")
	rootDir := flags.String("root-dir", brand.WorkspaceRoot, "racine des services déployés, premier lancement seulement")
	stateDir := flags.String("state", defaultAgentStateDir, "répertoire d'état de l'agent")
	dockerSocket := flags.String("docker-socket", dockerapi.DefaultSocket, "socket du démon Docker de cette machine")
	caFile := flags.String("ca-file", "", "paquet PEM d'une autorité interne, ajouté au magasin du système pour les sondes")
	// restic.produce et restic.target : l'agent ne télécharge aucun binaire,
	// il les cherche ici ou dans son PATH.
	resticBinary := flags.String("restic", "", "chemin absolu de restic (droits restic.produce et restic.docker) ; vide : cherché dans le PATH")
	restServerBinary := flags.String("rest-server", "", "chemin absolu de rest-server (droit restic.target) ; vide : cherché dans le PATH")
	// Un drapeau par type d'ancre de confiance locale, premier lancement
	// seulement : la liste vient du registre, pas d'ici.
	anchorFlags := map[string]*string{}
	for _, kind := range anchor.Kinds() {
		anchorFlags[kind.Name] = flags.String(kind.Flag, "", "ancres "+kind.Name+" posées à l'installation (valeurs séparées par des virgules), premier lancement seulement")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	// Les autorités avant tout le reste : un chemin faux arrête l'agent
	// plutôt que de lui faire refuser toutes les chaînes en silence.
	roots, err := trust.Load(*caFile)
	if err != nil {
		return err
	}
	code, ok := lang.Parse(*language)
	if !ok {
		return fmt.Errorf("unknown language %q", *language)
	}
	// Dans la ligne de commande, le jeton serait lisible de tous les comptes
	// de la machine par /proc : le premier qui le copie prend l'identité.
	if flagIsSet(flags, "token") {
		return &refusal{message: catalogs.For(code).Get("agent.token_flag_refused")}
	}
	// L'empreinte aussi : mal écrite, elle ne serait égale à aucune clé.
	if *serverKey != "" && !ident.IsKeyFingerprint(*serverKey) {
		return &refusal{message: catalogs.For(code).Get("agent.server_key_invalid")}
	}
	// Les droits se jugent avant l'enrôlement : un droit mal écrit ne doit
	// pas consommer le jeton.
	capabilities, err := agentpolicy.ParseCapabilities(*rights)
	if err != nil {
		return &refusal{message: catalogs.For(code).Get("agent.rights_invalid")}
	}
	// Les ancres aussi : une valeur mal écrite ne doit pas consommer le jeton.
	anchors, badAnchor := parseAnchorFlags(anchorFlags)
	if badAnchor != nil {
		return &refusal{message: catalogs.For(code).Format("agent.anchor_invalid", badAnchor.Flag, badAnchor.Max)}
	}
	// La racine aussi se juge avant l'enrôlement, pour la même raison.
	if !agentpolicy.ValidCapabilityPath(*rootDir) {
		return &refusal{message: catalogs.For(code).Get("agent.root_invalid")}
	}
	for _, binary := range []string{*resticBinary, *restServerBinary} {
		if binary != "" && !agentpolicy.ValidCapabilityPath(binary) {
			return &refusal{message: catalogs.For(code).Get("agent.binary_invalid")}
		}
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	root, err := openStateDir(*stateDir)
	if err != nil {
		return explainStateDirError(err, *stateDir, agent.CurrentAccount(), catalogs.For(code))
	}
	defer root.Close()

	// Un état mal gardé ne coupe pas l'agent : il ne garde que observe, et
	// l'écart se lit sur la fiche de la machine. Jugé après l'ouverture : le
	// dossier ouvert doit être celui que le chemin désigne.
	unsafeState := agent.CheckStateDir(root, *stateDir)

	enrollmentToken, err := enrollmentTokenFor(root, *server, os.Stdin, os.Stderr, stdinIsTerminal(), catalogs.For(code))
	if err != nil {
		return explainAgentError(err, root, code, catalogs)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// SIGHUP fait relire la politique (R-A3-4) ; le lanceur le relaie.
	hangups := make(chan os.Signal, 1)
	signal.Notify(hangups, syscall.SIGHUP)
	defer signal.Stop(hangups)
	logger.Info("agent starting", "version", version.String(), "state_dir", *stateDir)
	// Sans clé de version embarquée, l'agent refuse agent.update : il ne
	// saurait rien vérifier.
	releaseKeys, keyErr := release.TrustedPublicKeys()
	err = agent.Run(ctx, agent.Options{
		StateDir:     root,
		UnsafeState:  unsafeState,
		Server:       *server,
		Token:        enrollmentToken,
		EnrollOnly:   *enrollOnly,
		ServerKey:    *serverKey,
		Language:     code,
		Rights:       capabilities,
		Anchors:      anchors,
		RootDir:      *rootDir,
		Version:      version.Number(),
		DockerSocket: *dockerSocket,
		Roots:        roots,
		Logger:       logger,
		Hangups:      hangups,

		ResticBinary:     *resticBinary,
		RestServerBinary: *restServerBinary,

		ReleaseKeys:   releaseKeys,
		HasReleaseKey: keyErr == nil,
		GuardVersion:  agent.GuardVersionFromEnv(),
	})
	if err == nil {
		return nil
	}
	// Mis à jour : le lien current vise la nouvelle version, systemd relance.
	if errors.Is(err, agent.ErrUpdated) {
		logger.Info("agent updated, exiting for systemd to restart it")
		return &exitStatus{code: updatedExitCode}
	}
	return explainAgentError(err, root, code, catalogs)
}

// explainStateDirError dit à l'opérateur, en un refus (code 2), que le compte de
// l'agent n'a pas son dossier d'état, avec la commande qui le lui donne : un
// agent lancé sous un compte sans privilège sur un dossier de root ne doit pas
// finir sur « permission denied » seul. Toute autre erreur passe telle quelle.
func explainStateDirError(err error, path string, account machine.Account, text lang.Catalog) error {
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	label := agent.AccountLabel(account)
	return &refusal{message: text.Format("agent.state_denied", label, path, label, path)}
}

// parseAnchorFlags lit les drapeaux d'ancres ; rend le type dont la valeur est
// mauvaise, le cas échéant.
func parseAnchorFlags(flags map[string]*string) (map[string][]string, *anchor.Kind) {
	anchors := map[string][]string{}
	for _, kind := range anchor.Kinds() {
		values, err := anchor.ParseList(kind, *flags[kind.Name])
		if err != nil {
			return nil, &kind
		}
		if len(values) > 0 {
			anchors[kind.Name] = values
		}
	}
	return anchors, nil
}

func flagIsSet(flags *flag.FlagSet, name string) bool {
	set := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

// enrollmentTokenFor rend le jeton à présenter, lu sur l'entrée standard, ou
// "" quand l'agent n'a pas à s'enrôler. L'entrée n'est lue que pour un agent
// sans identité et avec -server : un agent déjà enrôlé, lancé par systemd
// (entrée sur /dev/null), ne doit jamais s'y bloquer.
func enrollmentTokenFor(stateDir *os.Root, server string, in io.Reader, prompt io.Writer, interactive bool, text lang.Catalog) (string, error) {
	if _, err := agent.LoadIdentity(stateDir); !errors.Is(err, agent.ErrNotEnrolled) || server == "" {
		return "", nil
	}
	if interactive {
		fmt.Fprint(prompt, text.Get("agent.token_prompt"))
	}
	return readEnrollmentToken(in)
}

// maxTokenLine borne la lecture : un jeton tient en quelques dizaines
// d'octets, un flux sans fin n'a pas à remplir la mémoire.
const maxTokenLine = 4096

// readEnrollmentToken lit une ligne et en retire les espaces. Une entrée
// fermée ou vide n'est pas un jeton.
func readEnrollmentToken(in io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(in, maxTokenLine)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read enrollment token: %w", err)
	}
	token := strings.TrimSpace(line)
	if token == "" {
		return "", agent.ErrTokenMissing
	}
	return token, nil
}

// explainAgentError dit l'échec à l'opérateur dans sa langue, un refus
// (code 2) ou une erreur (code 1).
func explainAgentError(err error, root *os.Root, code lang.Code, catalogs lang.Catalogs) error {
	// L'identité connaît la langue choisie à l'installation ; le drapeau ne
	// sert qu'au premier lancement.
	if identity, loadErr := agent.LoadIdentity(root); loadErr == nil && identity.Language != "" {
		code = identity.Language
	}
	message, refused := agent.Explain(err, catalogs.For(code))
	if refused {
		return &refusal{message: message}
	}
	return errors.New(message)
}
