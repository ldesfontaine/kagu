package agent

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/dockerwatch"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/fact/role"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
	"github.com/ldesfontaine/kagu/internal/fact/systemdunits"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/hostinfo"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/sampler"
	"github.com/ldesfontaine/kagu/internal/kit/wait"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// ErrIdentityRefused : le serveur ne reconnaît plus cette machine ; seul un
// nouvel enrôlement la ramène.
var ErrIdentityRefused = errors.New("identity refused by the server")

// ErrServerKeyMissing : la réponse à l'enrôlement ne porte pas de clé du
// serveur lisible ; l'agent n'a rien à épingler, rien n'est écrit.
var ErrServerKeyMissing = errors.New("enrollment answer carries no server key")

const (
	DefaultSignalInterval = 30 * time.Second
	minBackoff            = time.Second
	maxBackoff            = time.Minute
	backoffJitter         = 0.25
	// Un flux qui a tenu ce temps remet le délai de reconnexion au plus court.
	stableStream = 30 * time.Second
)

type Options struct {
	StateDir *os.Root
	// UnsafeState est posé par la commande quand CheckStateDir refuse ; l'agent
	// n'a alors que observe.
	UnsafeState error
	// Server et Token ne servent qu'au premier démarrage, pour s'enrôler.
	Server string
	Token  string
	// ServerKey est l'empreinte attendue de la clé du serveur (« SHA256:… »,
	// la ligne de join) : comparée avant que le jeton parte, puis à la réponse
	// d'enrôlement (R-B1-13). Exigée pour un serveur distant.
	ServerKey string
	// EnrollOnly rend la main dès l'identité écrite, ou relue si l'agent est
	// déjà enrôlé : ni flux, ni geste. C'est la reprise de setup.
	EnrollOnly bool
	// Language est la langue de l'opérateur, donnée par la commande
	// d'installation ; l'identité la garde ensuite.
	Language lang.Code
	// Rights sont les droits que la commande d'installation donne
	// (-rights) ; l'identité les garde ensuite. Vides : observe seul.
	Rights []agentpolicy.Capability
	// ReleaseKeys sont les clés de version que ce binaire embarque ;
	// HasReleaseKey est faux quand il n'en a pas (agent.update est alors refusé).
	ReleaseKeys   release.Keys
	HasReleaseKey bool
	// executable rend le chemin du binaire qui tourne, pour savoir s'il vient
	// de <état>/bin/ ; nil vaut os.Executable. Non exporté : seuls les tests
	// du paquet le remplacent, la commande ne peut pas le poser.
	executable func() (string, error)
	// readSSHKeys relève les clés SSH autorisées de la machine ; nil vaut la
	// lecture de la vraie machine. Non exporté : seuls les tests du paquet le
	// remplacent (ils ne lisent pas les comptes de l'hôte).
	readSSHKeys func() (sshkeys.Report, bool)
	// detectRoles reconnaît ce que la machine est ; nil vaut la lecture de la
	// vraie machine. Non exporté, pour la même raison que readSSHKeys.
	detectRoles func() role.Report
	readHost    func(ctx context.Context) hostinfo.Report
	// readUnits relève les unités systemd ; nil vaut la vraie machine.
	readUnits func(ctx context.Context) systemdunits.Report
	// readOSUpdates relève les mises à jour du système ; nil vaut la vraie
	// machine.
	readOSUpdates func(ctx context.Context) osupdate.Report
	// readConnections lit la table des connexions de l'hôte ; nil vaut la vraie
	// machine.
	readConnections func() hostconn.Report
	// GuardVersion est la version du lanceur stable sous lequel l'agent tourne
	// (GuardVersionFromEnv), 0 s'il n'en a pas : l'agent ne rapporte alors pas
	// de retour arrière, et refuse de basculer son lien.
	GuardVersion int
	// Anchors sont les ancres de confiance locales posées au premier lancement
	// (un drapeau par type, internal/fact/anchor) ; l'identité les garde ensuite, et
	// seul « agent trust » les change.
	Anchors map[string][]string
	// RootDir est la racine des services déployés (-root-dir), pour le premier
	// lancement ; l'identité la garde ensuite. Vide : brand.WorkspaceRoot. Sur
	// une machine à politique, celle de la politique vaut (R-A3-16).
	RootDir string
	// Version est celle du binaire ; le serveur l'affiche.
	Version        string
	SignalInterval time.Duration
	// SampleInterval est la cadence de mesure ; zéro vaut celle du produit.
	SampleInterval time.Duration
	// DockerSocket est la socket du démon ; vide vaut celle de Docker.
	DockerSocket string
	// ResticBinary et RestServerBinary sont les chemins que l'opérateur a
	// déclarés (-restic, -rest-server) ; vides, l'agent les cherche dans son
	// PATH. Il ne les télécharge jamais.
	ResticBinary     string
	RestServerBinary string
	// Hangups reçoit SIGHUP : l'agent relit alors sa politique. nil : la
	// relecture suit les ordres et l'intervalle seuls.
	Hangups <-chan os.Signal
	// policyPlace est où lire la politique ; nil vaut le dossier de root.
	// Non exporté : seuls les tests du paquet le remplacent.
	policyPlace *PolicyPlace
	// Roots est le magasin contre lequel les sondes de cette machine
	// vérifient une chaîne. nil vaut le magasin du système : c'est la
	// machine qui sonde qui juge, avec les autorités qu'elle connaît.
	Roots  *x509.CertPool
	Logger *slog.Logger
}

// Run enrôle l'agent si besoin, puis tient le flux ouvert jusqu'à ce que le
// contexte s'arrête ou que le serveur refuse l'identité pour de bon ; avec
// EnrollOnly, il s'arrête à l'identité.
func Run(ctx context.Context, opts Options) error {
	// Une mise à jour réussie arrête tout : les sondes, le veilleur Docker et
	// le flux vivent sous ce contexte, que la bascule du lien annule.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var updated atomic.Bool
	if opts.SignalInterval <= 0 {
		opts.SignalInterval = DefaultSignalInterval
	}
	if opts.SampleInterval <= 0 {
		opts.SampleInterval = resource.SampleInterval
	}
	identity, err := loadOrEnroll(ctx, opts)
	if err != nil || opts.EnrollOnly {
		return err
	}
	identity = notePolicyFormat(opts.StateDir, identity, opts.Logger)
	// Avant tout ce qui lit les droits : le flux les rapporte, le juge des
	// ordres les applique, et tous deux reçoivent cette identité.
	if opts.UnsafeState != nil {
		identity.narrowed = true
		opts.Logger.Warn("state dir is not safe, writing rights are off", "error", opts.UnsafeState.Error())
	}
	client, err := NewClient(identity.Server, opts.Version)
	if err != nil {
		return err
	}
	client.SetRollbackVersion(opts.GuardVersion)
	// Le compte est dit à chaque ouverture du flux, et une fois au journal :
	// c'est lui qui décide de ce que la machine laisse faire.
	account := CurrentAccount()
	client.SetAccount(account)
	opts.Logger.Info("agent running as", "uid", account.UID, "name", AccountLabel(account))
	// Ce que l'opérateur doit régler sans que l'agent s'arrête s'écrit au
	// journal dans sa langue.
	catalogs, err := lang.Load()
	if err != nil {
		return err
	}
	if opts.DockerSocket == "" {
		opts.DockerSocket = dockerapi.DefaultSocket
	}
	// La mesure continue pendant une coupure : le tampon rattrape au retour.
	readings := &buffer{}
	go sampleLoop(ctx, sampler.New(), readings, opts)
	// Les ordres signés : jugés et exécutés à leur arrivée, leurs résultats
	// attendent le signal suivant, qu'ils avancent. Le juge tient aussi la
	// politique, que les sondes et le veilleur Docker lisent.
	actions := newActionResults()
	place := agentPolicyPlace
	if opts.policyPlace != nil {
		place = *opts.policyPlace
	}
	orders := newOrderRunner(opts.StateDir, identity, place, opts.Version, opts.DockerSocket, actions, opts.Logger)
	warnWithoutMonotonicClock(orders.clock(), opts.Logger)
	go orders.watchPolicy(ctx, opts.Hangups, policyRereadInterval)
	// Le veilleur Docker aussi ; ses rapports attendent dans le leur.
	observed := &reports{}
	// Une unité qui tombe hors d'un ordre : sa capture, masquée, attend aussi.
	failures := newFailureCaptures()
	go failures.run(ctx, func(ctx context.Context, failed failedUnit) []agentwire.LogCapture {
		return orders.docker.captureFailure(ctx, orders.servicesRoot(), failed)
	})
	docker := dockerapi.New(opts.DockerSocket)
	// L'environnement des conteneurs ne se lit que par observe.env, demandé à
	// la politique à chaque lecture, comme probe.lan.
	watcher := dockerwatch.New(docker, watchedContainers{reports: observed, failures: failures}, dockerwatch.Options{Logger: opts.Logger, ReadEnvironment: orders.allows(agentpolicy.CapabilityObserveEnv)})
	go watcher.Run(ctx)
	// Les images de la machine se vérifient contre leur registre, avec le
	// trousseau Docker de la machine ; les constats attendent aussi.
	constated := &images{}
	updater := update.NewRunner(docker, update.NewChecker(docker, registry.New(registry.File{Path: dockerConfigPath()})), constated, opts.Logger)
	go updater.Run(ctx)
	// Les sondes tournent tant que l'agent vit : leur jeu vient du serveur,
	// mais une coupure du flux ne les arrête pas, le tampon garde les essais.
	checked := &results{refused: orders.noteRefusedRight}
	// Le réseau local ne s'ouvre aux sondes que par probe.lan, demandé à la
	// politique à chaque sonde. Un état mal gardé n'a que observe, donc le
	// ferme aussi.
	prober := probe.NewRunner(checked, probe.NewChecker(opts.Roots, orders.allows(agentpolicy.CapabilityProbeLAN)), opts.Logger)
	go prober.Run(ctx)
	// Les ordres longs (recevoir une sauvegarde) s'exécutent à part, un à la
	// fois, et vivent avec l'agent comme les sondes : une coupure du flux ne
	// les interrompt pas, seul leur téléchargement échoue.
	orders.fetch.use(client)
	orders.updater.keys, orders.updater.hasKey = opts.ReleaseKeys, opts.HasReleaseKey
	orders.updater.guarded = opts.GuardVersion > 0
	// Ce que le lanceur a fait en notre absence se dit au journal et au
	// serveur ; la mise à jour en attente se confirme à l'ouverture du flux.
	outcome := newUpdateOutcome(opts.StateDir, opts.Version, actions, opts.Logger)
	outcome.announce()
	if opts.executable != nil {
		orders.updater.executable = opts.executable
	}
	orders.updater.restart = func() {
		updated.Store(true)
		stop()
	}
	// restic : les binaires déclarés, le relais par le serveur pour la source,
	// et rest-server relancé si la machine est une cible déjà préparée.
	orders.useResticBinaries(opts.ResticBinary, opts.RestServerBinary)
	orders.restic.source.relay = func(target string) (restic.ProxyConfig, error) {
		return client.resticRelayConfig(identity, target)
	}
	orders.startRestic(ctx)
	// Une production coupée net a laissé de quoi remplir le disque dans produce/.
	if err := clearProduceDir(opts.StateDir); err != nil {
		opts.Logger.Warn("clear produce dir", "error", err)
	}
	go orders.worker.run(ctx)
	// Une montée de version coupée par un redémarrage reprend sa fenêtre.
	orders.resumeUpdates(ctx)
	// Les clés SSH autorisées : relevées en lecture seule, à part du flux.
	collectSSHKeys := opts.readSSHKeys
	if collectSSHKeys == nil {
		collectSSHKeys = readSSHKeys
	}
	sshReported := &sshReports{}
	go sshKeysLoop(ctx, collectSSHKeys, sshReported, sshKeysPeriod, opts.Logger)
	// Ce que la machine est : lu en lecture seule, à part du flux.
	detectMachineRoles := opts.detectRoles
	if detectMachineRoles == nil {
		detectMachineRoles = detectRoles
	}
	roleReported := &roleReports{}
	go rolesLoop(ctx, detectMachineRoles, roleReported, rolesPeriod, opts.Logger)
	// Où tourne la machine et ses disques : lus de même, à part du flux.
	readMachineHost := opts.readHost
	if readMachineHost == nil {
		readMachineHost = hostinfo.Read
	}
	hostReported := &hostReports{}
	go hostLoop(ctx, readMachineHost, hostReported, hostPeriod, opts.Logger)
	// Les unités systemd : relevées de même, en lecture seule, à part du flux.
	readMachineUnits := opts.readUnits
	if readMachineUnits == nil {
		readMachineUnits = readUnits
	}
	unitsReported := &unitReports{}
	go unitsLoop(ctx, readMachineUnits, unitsReported, unitsPeriod, opts.Logger)
	// Les mises à jour du système : simulées par apt, lues de même, à part du
	// flux.
	readMachineOSUpdates := opts.readOSUpdates
	if readMachineOSUpdates == nil {
		readMachineOSUpdates = readOSUpdates
	}
	osUpdatesReported := &osUpdateReports{}
	go osUpdatesLoop(ctx, readMachineOSUpdates, osUpdatesReported, osUpdatesPeriod, opts.Logger)
	// Qui joint les ports de l'hôte : la table des connexions, lue de même.
	readHostConnections := opts.readConnections
	if readHostConnections == nil {
		readHostConnections = readConnections
	}
	connectionsReported := &connectionReports{}
	go connectionsLoop(ctx, readHostConnections, connectionsReported, connectionsPeriod, connectionsHeartbeat, opts.Logger)
	// La cible ou la source restic : relue à part du flux, comme les rôles.
	resticReported := &resticReports{}
	go resticLoop(ctx, orders, resticReported, resticPeriod, opts.Logger)
	err = keepConnected(ctx, client, identity, &pending{
		readings: readings, reports: observed, results: checked, images: constated, actions: actions, sshKeys: sshReported, roles: roleReported, host: hostReported, units: unitsReported, connections: connectionsReported, restic: resticReported, osUpdates: osUpdatesReported, captures: failures,
		logs: watcher, probes: prober, updates: updater, orders: orders, outcome: outcome,
	}, catalogs.For(identity.Language), opts)
	if updated.Load() {
		return ErrUpdated
	}
	return err
}

// pending est ce que l'agent a à livrer, et ce qui sait servir les
// journaux, les sondes, les vérifications d'images et les ordres quand le
// serveur les demande.
type pending struct {
	readings *buffer
	reports  *reports
	results  *results
	images   *images
	actions  *actionResults
	sshKeys  *sshReports
	roles    *roleReports
	host     *hostReports
	units    *unitReports
	// connections : qui joint les ports de l'hôte.
	connections *connectionReports
	restic      *resticReports
	// captures : les chutes d'unités prises hors d'un ordre.
	captures  *failureCaptures
	osUpdates *osUpdateReports
	logs      container.LogSource
	probes    probe.Assignable
	updates   update.Assignable
	orders    *orderRunner
	// La mise à jour en attente de confirmation et ce que le lanceur a fait ;
	// nil tolérée.
	outcome *updateOutcome
	// Les droits que le compte ne peut pas exercer, tels que le dernier flux
	// les a dits : le journal ne parle que d'un changement.
	unavailable map[string]string
}

// judgeRights juge ce que le compte de l'agent ne peut pas exercer, le met sur
// le client pour l'ouverture du flux, et ne le dit au journal que s'il a changé.
func (p *pending) judgeRights(ctx context.Context, client *Client, rights []agentpolicy.Capability, root string, logger *slog.Logger) {
	unavailable := judgeRights(ctx, rights, root, p.orders.checks)
	client.SetUnavailable(unavailable)
	client.SetRootEquivalent(rootEquivalent(os.Geteuid(), rights, p.orders.checks))
	if machine.FormatUnavailable(unavailable) == machine.FormatUnavailable(p.unavailable) {
		return
	}
	for _, right := range machine.JudgedCapabilities() {
		if reason := unavailable[right]; reason != "" && reason != p.unavailable[right] {
			logger.Warn("rights not exercisable", "right", right, "reason", reason)
		}
	}
	if len(unavailable) == 0 && len(p.unavailable) > 0 {
		logger.Info("every right can be exercised again")
	}
	p.unavailable = unavailable
}

func sampleLoop(ctx context.Context, probe *sampler.Sampler, readings *buffer, opts Options) {
	ticker := time.NewTicker(opts.SampleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			reading, ok, err := probe.Sample(now)
			if err != nil {
				opts.Logger.Warn("sample machine", "error", err)
				continue
			}
			if ok {
				readings.push(reading)
			}
		}
	}
}

func loadOrEnroll(ctx context.Context, opts Options) (Identity, error) {
	identity, err := LoadIdentity(opts.StateDir)
	if err == nil {
		opts.Logger.Info("identity loaded", "machine_id", identity.MachineID, "server", identity.Server)
		return identity, nil
	}
	if !errors.Is(err, ErrNotEnrolled) {
		return Identity{}, err
	}
	if opts.Server == "" || opts.Token == "" {
		return Identity{}, ErrNotEnrolled
	}
	return enroll(ctx, opts)
}

// enroll tire l'identité, la présente avec le jeton, puis l'écrit avec l'id
// que le serveur a retenu : un ré-enrôlement garde l'id de la machine.
func enroll(ctx context.Context, opts Options) (Identity, error) {
	rights, err := agentpolicy.NormalizeCapabilities(opts.Rights)
	if err != nil {
		return Identity{}, err
	}
	identity, err := NewIdentity(opts.Server, opts.Language, rights)
	if err != nil {
		return Identity{}, err
	}
	identity.RootDir = opts.RootDir
	identity.Anchors = opts.Anchors
	client, err := NewClient(identity.Server, opts.Version)
	if err != nil {
		return Identity{}, err
	}
	if err := checkServerKeyBeforeToken(ctx, client, opts); err != nil {
		return Identity{}, err
	}
	response, err := client.Enroll(ctx, identity, opts.Token, hostinfo.Collect())
	if err != nil {
		return Identity{}, err
	}
	serverKey, err := decodeServerKey(response.ServerKey)
	if err != nil {
		return Identity{}, err
	}
	// Une seconde fois : la clé qui sera épinglée est celle de la ligne,
	// pas celle qu'un intermédiaire aurait glissée dans la réponse. Le jeton
	// est consommé, mais rien n'est écrit.
	if opts.ServerKey != "" {
		if err := sameServerKey(serverKey, opts.ServerKey); err != nil {
			return Identity{}, err
		}
	}
	identity.MachineID = response.MachineID
	identity.AgentID = response.AgentID
	identity.ServerKey = serverKey
	identity.EnrolledAt = time.Now().UTC()
	if err := SaveIdentity(opts.StateDir, identity); err != nil {
		return Identity{}, err
	}
	opts.Logger.Info("enrolled", "machine_id", identity.MachineID, "name", response.Name, "rights", strings.Join(identity.Rights, ","),
		"server_key", identity.ServerKeyFingerprint())
	return identity, nil
}

// ErrServerKeyRequired : un serveur distant s'enrôle avec l'empreinte de sa
// clé (-server-key), sans quoi la clé s'apprendrait de qui répond (N-M1).
var ErrServerKeyRequired = errors.New("enrolling with a remote server needs its key fingerprint")

// checkServerKeyBeforeToken compare la clé que le serveur présente à
// l'empreinte attendue avant que le jeton parte : un écart laisse le jeton
// valable (R-B1-13). Par la socket locale ou la boucle, la machine est celle
// du serveur : rien à comparer si l'empreinte manque.
func checkServerKeyBeforeToken(ctx context.Context, client *Client, opts Options) error {
	if opts.ServerKey == "" {
		if strings.HasPrefix(opts.Server, unixScheme) || isLoopback(opts.Server) {
			return nil
		}
		return ErrServerKeyRequired
	}
	_, err := CheckServerKey(ctx, client, opts.ServerKey)
	return err
}

// errPolicyChanged ferme le flux pour le rouvrir avec ce que la politique et
// les ancres disent désormais.
var errPolicyChanged = errors.New("agent policy changed on disk")

func keepConnected(ctx context.Context, client *Client, identity Identity, pending *pending, text lang.Catalog, opts Options) error {
	delay := minBackoff
	for {
		startedAt := time.Now()
		err := connectOnce(ctx, client, identity, pending, opts)
		if ctx.Err() != nil {
			return nil
		}
		var refused *ServerError
		isRefused := errors.As(err, &refused)
		if isRefused && refused.Permanent() {
			if _, older := serverOlderThanAgent(refused); older {
				message, _ := Explain(err, text)
				opts.Logger.Error(message)
			}
			return fmt.Errorf("%w: %w", ErrIdentityRefused, err)
		}
		// Le serveur a oublié la session, en redémarrant le plus souvent : un
		// nouveau défi suffit. Pas de boucle serrée, une session ne se perd
		// qu'au signal, un intervalle après l'ouverture du flux.
		if isRefused && refused.Code == codeNoSession {
			opts.Logger.Info("session expired, reconnecting now")
			continue
		}
		if time.Since(startedAt) > stableStream {
			delay = minBackoff
		}
		// L'horloge décalée ne se règle pas seule : l'opérateur doit lire
		// pourquoi la machine reste hors ligne, l'agent continue d'essayer.
		if isRefused && refused.Code == codeClockSkew {
			message, _ := Explain(err, text)
			opts.Logger.Warn("clock skew, reconnecting", "message", message, "delay", delay.Round(time.Millisecond))
		} else {
			opts.Logger.Warn("stream lost, reconnecting", "error", err, "delay", delay.Round(time.Millisecond))
		}
		if !wait.For(ctx, jittered(delay)) {
			return nil
		}
		delay = min(delay*2, maxBackoff)
	}
}

// connectOnce tient un flux et envoie un signal à intervalle régulier tant
// qu'il vit ; il rend la main dès que le flux tombe. Ce qui attendait dans
// le tampon des conteneurs est marqué rejoué : le serveur l'écrit sans y
// voir du neuf.
func connectOnce(ctx context.Context, client *Client, identity Identity, pending *pending, opts Options) error {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// La politique relue : ce qu'elle dit est rapporté à l'ouverture, et un
	// changement plus tard rouvre le flux. Le signal d'un changement déjà
	// rapporté ici est vidé d'abord. La clé du serveur que le flux redit est
	// celle qu'elle accepte en ce moment : « agent trust set » l'a peut-être
	// changée depuis le démarrage.
	select {
	case <-pending.orders.policyChanged:
	default:
	}
	applied := pending.orders.currentPolicy()
	identity.ServerKey = applied.AcceptedServerKey()
	client.SetCapabilities(applied.Rights)
	client.SetRightsUntil(applied.Until)
	client.SetPolicy(applied.Source, applied.Digest, applied.Refusal)
	client.SetAnchors(anchor.FromFile(applied.Anchors))
	client.SetRoot(applied.ServicesRoot)
	// Le compte et la machine ont pu changer depuis la dernière ouverture : un
	// dossier rendu, un groupe docker ajouté. Les droits se jugent à neuf.
	pending.judgeRights(streamCtx, client, applied.Rights, applied.ServicesRoot, opts.Logger)
	stream, err := client.OpenStream(streamCtx, identity)
	if err != nil {
		return err
	}
	defer stream.Close()
	pending.orders.serverProtocol.Store(stream.ServerProtocol)
	// Les colis se téléchargent sous le jeton de ce flux, et tant qu'il vit.
	pending.orders.fetch.setSession(stream.Session)
	defer pending.orders.fetch.setSession("")
	opts.Logger.Info("connected", "server", identity.Server)
	// Le flux s'ouvre après que le serveur a noté la version de l'agent : une
	// mise à jour en attente est confirmée ici, et pas avant.
	pending.outcome.confirm()
	pending.reports.markReplayed()
	pending.results.markReplayed()
	pending.images.markReplayed()
	pending.sshKeys.markReplayed()
	pending.roles.markReplayed()
	pending.host.markReplayed()
	pending.units.markReplayed()
	pending.connections.markReplayed()
	pending.restic.markReplayed()
	pending.osUpdates.markReplayed()

	commands := newCommandRunner(streamCtx, client, stream.Session, pending.logs, pending.probes, pending.updates, pending.orders, opts.Logger)
	lost := make(chan error, 1)
	go func() { lost <- stream.Follow(commands.handle) }()

	ticker := time.NewTicker(opts.SignalInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-lost:
			return err
		case <-ticker.C:
			if err := signal(ctx, client, stream.Session, pending, opts.Logger); err != nil {
				return err
			}
		case <-pending.orders.policyChanged:
			// Un droit ou une ancre posé ou retiré à la main : le flux se
			// rouvre pour que le serveur le sache, sans quoi il enverrait un
			// ordre refusé, ou griserait un geste permis.
			opts.Logger.Info("agent policy changed on disk, reopening the stream to report it")
			return errPolicyChanged
		case <-pending.actions.ready:
			// La réponse à un ordre part sans attendre le prochain signal.
			if err := signal(ctx, client, stream.Session, pending, opts.Logger); err != nil {
				return err
			}
		}
	}
}

// signal livre le tampon par lots, tant qu'il reste de quoi faire un lot
// plein : un rattrapage se vide en quelques signaux serrés. Une erreur
// réseau remet le lot dans le tampon ; un 429 du serveur aussi, mais sans
// rompre le flux. Une section refusée est jetée, elle
// ne passera jamais ; les autres sont écrites et ne repartent pas. Les
// essais des sondes partent dans le même corps, à côté des mesures et des
// conteneurs.
func signal(ctx context.Context, client *Client, session string, pending *pending, logger *slog.Logger) error {
	for {
		sent := signalBatch{
			readings:    pending.readings.take(resource.MaxReadingsPerSignal),
			containers:  pending.reports.take(),
			probes:      pending.results.take(),
			images:      pending.images.take(),
			actions:     pending.actions.take(),
			sshKeys:     pending.sshKeys.take(),
			roles:       pending.roles.take(),
			host:        pending.host.take(),
			units:       pending.units.take(),
			connections: pending.connections.take(),
			restic:      pending.restic.take(),
			osUpdates:   pending.osUpdates.take(),
			captures:    pending.captures.take(),
		}
		rejected, err := client.Signal(ctx, session, sent.request())
		var refused *ServerError
		switch {
		case errors.As(err, &refused) && refused.Status == http.StatusTooManyRequests:
			// Le serveur freine cette machine : rien n'est perdu, tout repart au
			// prochain signal, et le flux reste ouvert. Le fermer ferait
			// redemander un défi, ce qui ajoute au flot qu'on cherche à calmer.
			logger.Warn("signal throttled by the server, will retry on the next one")
			sent.restoreAfter(pending, "")
			return nil
		case errors.As(err, &refused) && refused.Status == http.StatusBadRequest:
			// Un serveur plus vieux s'arrête à la première section refusée :
			// celles d'avant sont écrites, celles d'après ne l'ont pas été.
			logger.Warn("signal refused", "code", refused.Code)
			sent.restoreAfter(pending, refusedSection(refused.Code))
		case err != nil:
			sent.restoreAfter(pending, "")
			return err
		}
		for section, code := range rejected {
			logger.Warn("signal section refused", "section", section, "code", code)
		}
		if _, refusedActions := rejected[agentwire.SectionActions]; err == nil && !refusedActions {
			pending.outcome.delivered(sent.actions)
		}
		if len(sent.readings) < resource.MaxReadingsPerSignal {
			return nil
		}
	}
}

// Ce qu'un signal emporte, section par section.
type signalBatch struct {
	readings    []sampler.Reading
	containers  *container.Report
	probes      *probe.Report
	images      *update.Report
	actions     *agentwire.ActionReport
	sshKeys     *sshkeys.Report
	roles       *role.Report
	host        *hostinfo.Report
	units       *systemdunits.Report
	connections *hostconn.Report
	restic      *agentwire.ResticReport
	captures    []agentwire.LogCaptureOf
	osUpdates   *osupdate.Report
}

func (b signalBatch) request() agentwire.SignalRequest {
	return agentwire.SignalRequest{Readings: b.readings, Services: b.containers, Probes: b.probes, Images: b.images, Actions: b.actions, SSHKeys: b.sshKeys, Roles: b.roles, Host: b.host, SystemdUnits: b.units, HostConnections: b.connections, Restic: b.restic, OSUpdates: b.osUpdates, LogCaptures: b.captures}
}

// restoreAfter remet dans le tampon les sections qui suivent celle
// nommée, dans l'ordre où le serveur les écrit ; sans nom, tout le lot.
// Une clé inconnue ne dit pas où le serveur s'est arrêté : rien ne revient.
func (b signalBatch) restoreAfter(pending *pending, refused string) {
	isUnwritten := refused == ""
	if !isUnwritten && !slices.Contains(agentwire.SignalSections(), refused) {
		return
	}
	for _, section := range agentwire.SignalSections() {
		if isUnwritten {
			b.restore(pending, section)
		}
		if section == refused {
			isUnwritten = true
		}
	}
}

func (b signalBatch) restore(pending *pending, section string) {
	switch section {
	case agentwire.SectionReadings:
		pending.readings.restore(b.readings)
	case agentwire.SectionServices:
		pending.reports.restore(b.containers)
	case agentwire.SectionProbes:
		pending.results.restore(b.probes)
	case agentwire.SectionImages:
		pending.images.restore(b.images)
	case agentwire.SectionActions:
		pending.actions.restore(b.actions)
	case agentwire.SectionSSHKeys:
		pending.sshKeys.restore(b.sshKeys)
	case agentwire.SectionRoles:
		pending.roles.restore(b.roles)
	case agentwire.SectionHost:
		pending.host.restore(b.host)
	case agentwire.SectionSystemd:
		pending.units.restore(b.units)
	case agentwire.SectionHostConnections:
		pending.connections.restore(b.connections)
	case agentwire.SectionRestic:
		pending.restic.restore(b.restic)
	case agentwire.SectionLogCaptures:
		pending.captures.restore(b.captures)
	case agentwire.SectionOSUpdates:
		pending.osUpdates.restore(b.osUpdates)
	}
}

// refusedSection retrouve la section d'une clé de refus de l'ancien serveur.
func refusedSection(code string) string {
	for _, section := range agentwire.SignalSections() {
		if agentwire.SectionRefusal(section) == code {
			return section
		}
	}
	return code
}

func jittered(delay time.Duration) time.Duration {
	spread := float64(delay) * backoffJitter
	offset := (rand.Float64()*2 - 1) * spread // #nosec G404 -- un délai de reconnexion, pas un secret.
	return delay + time.Duration(offset)
}
