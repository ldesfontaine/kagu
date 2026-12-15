package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/edge/server"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/fact/auth"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/hostinfo"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/live"
	"github.com/ldesfontaine/kagu/internal/kit/peercred"
	"github.com/ldesfontaine/kagu/internal/kit/proxysecret"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

const (
	readHeaderTimeout = 10 * time.Second
	// Une connexion gardée ouverte sans requête se ferme au bout de deux
	// minutes ; un flux en direct n'est pas concerné, il a une requête.
	idleTimeout     = 2 * time.Minute
	shutdownTimeout = 10 * time.Second
	stateDirMode    = 0o700
	// Le défaut de net/http est 1 Mio d'en-têtes par requête, et /ping/ et
	// /statut sont ouverts : un anonyme pourrait y mettre une URL d'un mégaoctet.
	// Les en-têtes légitimes (Authorization Bearer, X-Forwarded-For, preuve
	// signée de l'agent, le cookie de session de l'interface) tiennent en
	// quelques centaines d'octets. Les cookies qu'un mandataire
	// d'authentification pose sur le domaine parent arrivent aussi, mais
	// pèsent quelques Kio : la marge reste large.
	maxHeaderBytes = 64 << 10
)

func runServe(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultPath, "chemin du fichier de configuration")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, warnings, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if cfg.ServesClearHTTPBeyondLoopback() {
		return refuseClearListen(cfg.Listen)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.SlogLevel()}))
	for _, warning := range warnings {
		logger.Warn("config", "detail", warning)
	}
	// Le secret du mandataire avant tout le reste : un fichier faux ou trop ouvert ne doit
	// jamais laisser le mode forward croire une adresse faute de mieux.
	forwardSecret, err := proxysecret.Load(cfg.ForwardSecretFile)
	if err != nil {
		return err
	}
	stateDir, err := openStateDir(cfg.StateDir)
	if err != nil {
		return err
	}
	defer stateDir.Close()
	if err := requirePrivateStateDir(stateDir, cfg.StateDir); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Ce que serve fait de lui-même, au démarrage et dans ses boucles, va au
	// journal d'audit sous « rule » ; une requête a son propre contexte.
	ctx = audit.WithActor(ctx, audit.Rule(""))

	db, err := store.Open(ctx, stateDir)
	if err != nil {
		return err
	}
	defer db.Close()
	// La clé avant tout ce qui lit un secret.
	if err := openSecrets(ctx, stateDir, db, logger); err != nil {
		return err
	}
	// La clé qui signe les ordres aux agents, créée au premier démarrage.
	serverKey, err := openServerKey(stateDir, logger)
	if err != nil {
		return err
	}
	now := time.Now()
	if err := db.PurgeTokens(ctx, now, now.Add(-machine.ConsumedTokenRetention)); err != nil {
		logger.Warn("purge enrollment tokens", "error", err)
	}
	// Les composants, branchés entre eux ; tout ce qui suit n'appartient
	// qu'à serve.
	parts, err := buildComponents(cfg, stateDir, db, logger)
	if err != nil {
		return err
	}

	// Le bus du direct : les composants y publient, les onglets y lisent. La
	// page de statut écoute le bus interne pour relire, et publie sur les
	// deux bus quand quelque chose de visible change.
	bus := live.New()
	publicBus := live.New()
	parts.machines.SetWatcher(bus)
	parts.heartbeats.SetWatcher(bus)
	parts.resources.SetWatcher(bus)
	parts.containers.SetWatcher(bus)
	parts.probes.SetWatcher(bus)
	parts.declared.SetWatcher(bus)
	parts.links.SetWatcher(bus)
	parts.updates.SetWatcher(bus)
	parts.statusPage.AddWatcher(bus)
	parts.statusPage.AddWatcher(publicBus)
	parts.statusPage.SetFeed(bus)
	parts.alerts.SetWatcher(bus)
	parts.support.SetWatcher(bus)
	parts.manifests.SetWatcher(bus)
	parts.actions.SetWatcher(bus)
	parts.sshKeys.SetWatcher(bus)
	parts.systemd.SetWatcher(bus)
	parts.hostConns.SetWatcher(bus)
	parts.roles.SetWatcher(bus)
	parts.proxmox.SetWatcher(bus)
	parts.firewalls.SetWatcher(bus)
	parts.verbRequests.SetWatcher(bus)
	parts.actions.SetKey(serverKey)
	// Les colis des ordres longs (la sauvegarde) : un dossier vidé à chaque
	// démarrage de serve.
	outbox, err := action.NewOutbox(stateDir)
	if err != nil {
		return err
	}
	parts.actions.SetOutbox(outbox)
	parts.backups.SetParcels(outbox)
	// Un plan machine lancé à la main se mène derrière la requête : il suit la
	// vie de serve.
	parts.backups.SetLifetime(ctx)
	parts.backups.SetWatcher(bus)
	// Une sauvegarde restic lancée à la main est suivie derrière la requête.
	parts.restic.SetLifetime(ctx)
	parts.restic.SetWatcher(bus)
	// La sauvegarde d'avant un déploiement (R-SAUV-7) et l'ordre qui la suit
	// se mènent derrière la requête, enchaînés par action.
	parts.deployer.SetBackupBefore(parts.restic, parts.actions, ctx)
	// Le suivi d'un geste sur un invité Proxmox (relire l'hôte quand il a
	// réussi) vit avec serve.
	parts.proxmox.SetLifetime(ctx)

	// serve n'observe rien de sa propre machine : c'est l'agent installé sur
	// elle, comme sur les autres. L'empreinte de la machine ne sert qu'à le
	// reconnaître à l'enrôlement, pour qu'il prenne l'identifiant stable de
	// la machine Kagu et son historique.
	hostname, _ := os.Hostname()
	parts.machines.SetServerHost(hostinfo.HostFingerprint(), hostname)
	offerLocalEnrollment(ctx, logger, parts)

	syncCatalogAtStartup(ctx, logger, parts)
	logInterfaceAccess(ctx, logger, parts.operator, cfg.Listen)
	warnIfForwardUnproven(ctx, logger, parts.operator, forwardSecret != "")
	// Vingt boucles de fond, et le lanceur du verdict d'après un déploiement : les échéances, le rollup et la purge des
	// mesures, la purge des conteneurs, le rollup et la purge des sondes, la
	// purge des constats d'images, la page de statut, les machines perdues,
	// le moteur des alertes, l'horloge de la machine, les clés de version retirées, le notifieur, la purge des jetons d'API, l'échéance des demandes de verbe, la fin
	// de support, l'expiration et la purge des ordres, la sauvegarde de la
	// base, la nuit de restic, le relevé des hôtes Proxmox, le relevé des pare-feu, le verdict des adresses ; et, lancé par chaque rapport
	// de déploiement réussi, le verdict d'après un déploiement. Ils finissent avant
	// que la base ne se ferme.
	var loops sync.WaitGroup
	parts.declared.SetSpawner(func(work func(ctx context.Context)) { runLoop(&loops, func() { work(ctx) }) })
	runLoop(&loops, func() { parts.heartbeats.Watch(ctx) })
	runLoop(&loops, func() { parts.resources.Watch(ctx) })
	runLoop(&loops, func() { parts.containers.Watch(ctx) })
	runLoop(&loops, func() { parts.probes.Watch(ctx) })
	runLoop(&loops, func() { parts.updates.Watch(ctx) })
	runLoop(&loops, func() { parts.statusPage.Watch(ctx) })
	runLoop(&loops, func() { parts.machines.Watch(ctx) })
	runLoop(&loops, func() { parts.alerts.Watch(ctx) })
	runLoop(&loops, func() { parts.clockWatch.Watch(ctx) })
	runLoop(&loops, func() { parts.releaseKeyWatch.Watch(ctx) })
	runLoop(&loops, func() { parts.notifier.Run(ctx) })
	runLoop(&loops, func() { parts.apiTokens.Watch(ctx) })
	runLoop(&loops, func() { parts.verbRequests.Watch(ctx) })
	runLoop(&loops, func() { parts.support.Watch(ctx) })
	runLoop(&loops, func() { parts.actions.Watch(ctx) })
	runLoop(&loops, func() { parts.backups.Watch(ctx) })
	runLoop(&loops, func() { parts.restic.Watch(ctx) })
	runLoop(&loops, func() { parts.proxmox.Watch(ctx) })
	runLoop(&loops, func() { parts.firewalls.Watch(ctx) })
	runLoop(&loops, func() { parts.declared.WatchAddresses(ctx) })
	defer func() { stop(); loops.Wait() }()
	// Une sonde dont la cible porte des identifiants, d'avant leur refus, ne
	// repart pas : le mot de passe est retiré, elle attend que l'opérateur
	// règle sa cible à nouveau.
	removeLegacyProbePasswords(ctx, parts.probes, parts.alerts, db, logger)
	if err := parts.probes.PauseTargetsWithCredentials(ctx); err != nil {
		logger.Warn("pause probes with credentials", "error", err)
	}
	// Les services saisis avant que le rapprochement existe, ou pendant que
	// le serveur était arrêté, sont rattachés sans attendre l'inventaire
	// suivant de chaque agent. Les exclusions se disent après : c'est
	// l'unité rattachée qui porte la politique.
	parts.containers.RematchAll(ctx)
	// Les liens d'ordre des conteneurs déjà connus, de même.
	parts.containers.RecordLinksAll(ctx)

	// L'arrêt d'un apply suit celui du serveur : un apply en cours finit son
	// changement puis se journalise « interrompu ».
	parts.manifests.SetLifetime(ctx)
	// Un passage resté « en cours » est celui d'un arrêt brutal : plus rien
	// ne l'écrit, il passe en échec pour que le journal dise vrai.
	if _, err := parts.manifests.FailInterrupted(ctx); err != nil {
		logger.Warn("mark interrupted applies", "error", err)
	}

	options := parts.serverOptions(cfg)
	options.Live = bus
	options.PublicLive = publicBus
	options.ForwardSecret = forwardSecret
	options.ResponseWriteTimeout = cfg.WriteTimeout()
	options.RequestReadTimeout = cfg.WriteTimeout()
	options.ConnectionsPerSource = cfg.MaxConnectionsPerSource
	options.AuthGlobalPerMinute = cfg.AuthGlobalPerMinute
	options.PingGlobalPerMinute = cfg.PingGlobalPerMinute
	options.APIReadPerSecond = cfg.APIReadPerSecond
	options.APIReadBurst = cfg.APIReadBurst
	options.RunWaitsPerToken = cfg.RunWaitsPerToken
	server, err := server.New(options)
	if err != nil {
		return err
	}
	// Le serveur tient les flux des agents : c'est lui qui leur commande.
	parts.containers.SetCommander(server)
	parts.probes.SetCommander(server)
	parts.updates.SetCommander(server)
	parts.actions.SetCommander(server)
	parts.relay.SetPusher(server)
	// Le port principal s'ouvre avant la socket de commande : un second serve
	// sur le même state_dir échoue ici, avant d'avoir touché à la socket du
	// premier.
	listener, err := listenLimited(cfg, logger)
	if err != nil {
		return err
	}
	control := startControlSocket(logger, cfg.StateDir, server.ControlHandler(), peercred.Peer)
	agents := openAgentSocket(logger, server.AgentSocketHandler())
	return listenUntilSignal(ctx, logger, newHTTPServer(cfg.Listen, server), listener, []*http.Server{control, agents}, cfg)
}

// listenLimited ouvre le port principal ; ses connexions sont comptées à
// l'acceptation (R-A2-18).
func listenLimited(cfg config.Config, logger *slog.Logger) (net.Listener, error) {
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("serve: %w", err)
	}
	return server.LimitConnections(listener, server.ConnectionLimits{
		Total:     cfg.MaxConnections,
		PerSource: cfg.MaxConnectionsPerSource,
		Trusted:   cfg.TrustedPrefixes(),
		Logger:    logger,
	}), nil
}

// logInterfaceAccess dit au journal comment l'interface est gardée. Sans
// compte, elle attend sa première configuration : la page n'accepte rien sans
// le code que la commande tire, et le journal dit laquelle lancer.
func logInterfaceAccess(ctx context.Context, logger *slog.Logger, operator *auth.Service, listen string) {
	state, err := operator.State(ctx)
	if err != nil {
		logger.Warn("read interface authentication", "error", err)
		return
	}
	if state.Mode != auth.ModeNone {
		logger.Info("interface authentication", "mode", string(state.Mode), "username", state.Username, "header", state.Header)
		return
	}
	logger.Warn("première configuration en attente : `sudo "+brand.Command+" admin setup-code`", "listen", listen)
}

// warnIfForwardUnproven prévient quand le mode forward est actif sans que rien
// prouve le passage par le mandataire : pas de secret, donc l'adresse du pair
// de confiance est la seule preuve (R-CNX-1).
// La config seule ne peut pas le dire, le mode est dans la base ; c'est ici
// que les deux sont connus. L'accès n'est pas coupé : ce serait enfermer
// l'opérateur d'une installation existante.
func warnIfForwardUnproven(ctx context.Context, logger *slog.Logger, operator *auth.Service, hasSecret bool) {
	if hasSecret {
		return
	}
	state, err := operator.State(ctx)
	if err != nil || state.Mode != auth.ModeForward {
		return
	}
	logger.Warn("forward authentication has no proof of the proxy: the proxy address alone proves nothing, anything that reaches the listener through it, or from a loopback proxy any local process, can send the identity header and be the operator; set forward_secret_file and have the proxy send the secret",
		"header", state.Header, "secret_header", brand.ProxySecretHeader)
}

func runLoop(loops *sync.WaitGroup, loop func()) {
	loops.Add(1)
	go func() {
		defer loops.Done()
		loop()
	}()
}

// Le répertoire d'état est ouvert une fois par os.Root ; les composants qui
// y écrivent passent par lui.
func openStateDir(path string) (*os.Root, error) {
	if err := os.MkdirAll(path, stateDirMode); err != nil { // bounded: config.StateDir
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, fmt.Errorf("open state dir: %w", err)
	}
	return root, nil
}

// newHTTPServer prépare le serveur HTTP. Les flux en direct (agents,
// interface, journaux, statut) ne finissent qu'avec le contexte de
// leur requête : il dérive d'un contexte de base annulé dès l'arrêt, sans
// quoi Shutdown les attendrait jusqu'à son délai. Une requête courte en
// cours au même instant voit aussi son contexte annulé : sa transaction
// est annulée, l'agent ou le navigateur la rejoue.
//
// Ni ReadTimeout ni WriteTimeout : ils couperaient aussi les flux. Les
// durées de lecture et d'écriture se posent route par route (server/limits.go), et
// les connexions se comptent à l'acceptation (server.LimitConnections).
//
// Pas de ReadTimeout : net/http annule le contexte d'une requête dont la
// lecture expire, même une fois le corps lu, ce qui couperait tous les
// flux. Un corps lent est borné en taille (1 Mio) et, par route, en durée
// (boundRequestRead).
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	base, cancelBase := context.WithCancel(context.Background())
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	httpServer.RegisterOnShutdown(cancelBase)
	return httpServer
}

// listenUntilSignal sert sur listener jusqu'au signal d'arrêt. sockets sont
// les sockets locales (commande, agents) ; une entrée nil n'a pas pu s'ouvrir.
func listenUntilSignal(ctx context.Context, logger *slog.Logger, httpServer *http.Server, listener net.Listener, sockets []*http.Server, cfg config.Config) error {
	sockets = slices.DeleteFunc(sockets, func(socket *http.Server) bool { return socket == nil })
	for _, socket := range sockets {
		// Fermer retire aussi le fichier de la socket, quelle que soit la
		// sortie.
		defer socket.Close()
	}
	failed := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Listen, "state_dir", cfg.StateDir, "version", version.String())
		failed <- httpServer.Serve(listener)
	}()

	select {
	case err := <-failed:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	// Les sockets locales s'arrêtent en même temps que le serveur principal,
	// pas avant lui : une requête lente sur l'une ne doit pas manger le délai
	// du reste.
	socketsDone := make(chan error, len(sockets))
	for _, socket := range sockets {
		go func() { socketsDone <- socket.Shutdown(shutdownCtx) }()
	}
	mainErr := httpServer.Shutdown(shutdownCtx)
	for range sockets {
		if err := <-socketsDone; err != nil {
			logger.Warn("shutdown local socket", "error", err)
		}
	}
	if mainErr != nil && !errors.Is(mainErr, http.ErrServerClosed) {
		return fmt.Errorf("shutdown: %w", mainErr)
	}
	return nil
}

// offerLocalEnrollment émet, tant que la machine Kagu n'a jamais eu
// d'agent, le jeton qui l'installe : c'est la première étape de
// l'installation. La ligne se lit dans l'interface, à la première
// configuration ; le journal dit seulement qu'elle attend, jamais le jeton.
func offerLocalEnrollment(ctx context.Context, logger *slog.Logger, parts *components) {
	_, token, err := parts.machines.OfferLocalEnrollment(ctx)
	if errors.Is(err, machine.ErrLocalEnrolled) {
		return
	}
	if err != nil {
		logger.Warn("offer the agent of this machine", "error", err)
		return
	}
	catalogs, err := lang.Load()
	if err != nil {
		logger.Warn("load languages", "error", err)
		return
	}
	text := catalogs.For(parts.preferences.CurrentLanguage())
	logger.Info("enrollment token waiting for the agent of this machine", "message", text.Get("machine.local_agent_waiting"),
		"name", token.Name, "expires_at", token.ExpiresAt.UTC())
}

// syncCatalogAtStartup range les modèles que les versions déjà importées
// portent, avant la première requête. Un catalogue illisible ne bloque pas
// le démarrage.
func syncCatalogAtStartup(ctx context.Context, logger *slog.Logger, parts *components) {
	if parts.catalog == nil {
		return
	}
	if _, err := parts.catalog.Sync(ctx); err != nil {
		logger.Warn("catalog sync at startup", "error", err)
	}
}
