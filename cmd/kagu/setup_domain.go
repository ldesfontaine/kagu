package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/proxymodel"
	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/proxysecret"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// L'interface en HTTPS (B1 §5, D5 §5) : setup --domain, --proxy et --sso.
// Avec un domaine, serve écoute docker0 (R-B1-8) ; le proxy de Kagu est posé
// si les ports 80 et 443 sont libres, sinon setup donne la route à coller
// dans celui qui est en place (R-ADR-6). Le nom se vérifie avant que le proxy
// ne demande un certificat : Let's Encrypt limite les échecs par nom.

// Les deux proxys de --proxy et de setup.json.
const (
	proxyManaged  = "managed"
	proxyExisting = "existing"
)

const (
	// Le proxy géré : son image se télécharge, puis sa santé.
	proxyWait = 5 * time.Minute
	// Les lignes « certificat » et « réponse » du verdict (B1 §5).
	certificateWait = 120 * time.Second
	// Le secret du mode SSO : lisible par root et le compte du serveur.
	forwardSecretMode = 0o640
	// L'.env du proxy, comme l'agent l'écrit.
	proxyEnvMode = 0o600
)

const (
	controlLocalProxyPath       = "/control/admin/local-proxy"
	controlInterfaceVerdictPath = "/control/admin/interface-verdict"
)

// checkAccessFlags juge --domain et --proxy avant tout geste : un nom sous
// un DNS générique est refusé (R-B1-17), comme un --proxy inconnu.
func (r *setupRun) checkAccessFlags(domain string, domainGiven bool, proxy string) error {
	if proxy != "" && proxy != proxyManaged && proxy != proxyExisting {
		return &refusal{message: r.text.Get("setup.proxy_unknown")}
	}
	if !domainGiven {
		return nil
	}
	parsed, err := r.parseDomain(domain)
	r.domain = parsed
	return err
}

// parseDomain met le domaine de l'interface sous sa forme (vide : aucun).
func (r *setupRun) parseDomain(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	domain, err := machine.ParseInterfaceDomain(raw)
	if errors.Is(err, machine.ErrGenericNeedsInterface) {
		return "", &refusal{message: r.text.Get("setup.domain_generic")}
	}
	if err != nil {
		return "", &refusal{message: r.text.Get("machine.interface_domain_invalid")}
	}
	return domain, nil
}

// chooseDomain rend le domaine de l'interface : --domain (déjà lu par
// checkAccessFlags), sinon la réponse d'un setup d'avant, sinon la question,
// posée sur le terminal ; sans terminal, aucun (R-B1-1). Avec --restore, la
// question est la même : elle précède celles de la destination, et le domaine
// d'une machine perdue n'est lu nulle part dans la base restaurée.
func (r *setupRun) chooseDomain(given bool) error {
	if !given {
		domain := r.state.Domain
		if domain == "" {
			parsed, err := r.parseDomain(r.askDomain())
			if err != nil {
				return err
			}
			domain = parsed
		}
		r.domain = domain
	}
	r.state.Domain = r.domain
	return nil
}

// askDomain pose la question du domaine ; Entrée, ou pas de terminal : accès
// local seulement.
func (r *setupRun) askDomain() string {
	terminal, err := r.openTerminal()
	if err != nil {
		return ""
	}
	defer terminal.Close()
	fmt.Fprint(r.out, r.text.Get("setup.domain_question"))
	answer, _ := bufio.NewReader(terminal).ReadString('\n')
	fmt.Fprintln(r.out)
	return strings.TrimSpace(answer)
}

// chooseAccess juge --proxy et --sso, qui n'ont de sens qu'avec un domaine :
// le tunnel SSH ne passe ni par un proxy ni par un SSO. Sans --proxy, le
// choix d'un setup d'avant vaut ; sinon les ports 80 et 443 le font (R-B1-1).
// L'adresse du SSO, la route fixe la juge (setup.forward_auth_invalid).
func (r *setupRun) chooseAccess(proxy, sso string) error {
	for option, value := range map[string]string{"--proxy": proxy, "--sso": sso} {
		if value != "" && r.domain == "" {
			return &refusal{message: r.text.Format("setup.option_needs_domain", option)}
		}
	}
	if r.domain == "" {
		return nil
	}
	if sso == "" {
		sso = r.state.SSO
	}
	r.sso, r.state.SSO = sso, sso
	r.proxy = proxy
	if r.proxy == "" {
		r.proxy = r.state.Proxy
	}
	// Le premier déploiement du proxy précède l'écriture de l'.env que sa route
	// cite : l'agent refuserait le secret absent. Refusé avant tout geste, le
	// refus s'enlève avec FIX-T0711-SSO-ORDRE.
	if sso != "" && r.proxy != proxyExisting {
		return &refusal{message: r.text.Get("setup.sso_needs_proxy_env")}
	}
	return nil
}

// judgePorts dit qui tient 80 et 443 (hostconn, le compte et non le
// processus, Q-T07-11-1). Sans choix, des ports pris donnent le proxy en
// place ; --proxy managed sur des ports pris est refusé, avec ceux qui les
// tiennent. Le proxy de Kagu déjà posé tient lui-même ses ports : un choix
// gardé ne se rejuge pas.
func (r *setupRun) judgePorts() error {
	if r.domain == "" || r.proxy == proxyExisting || r.state.Proxy == proxyManaged {
		return nil
	}
	holders, err := r.system.PortHolders(proxymodel.Ports)
	if err != nil {
		return err
	}
	r.holders = holders
	switch {
	case len(holders) == 0:
		r.proxy = proxyManaged
	case r.proxy == proxyManaged:
		return &refusal{message: r.text.Format("setup.proxy_ports_taken", strings.Join(holders, ", "))}
	default:
		r.proxy = proxyExisting
	}
	return nil
}

// domainSteps : avec un domaine, le nom d'abord, avant tout certificat ;
// puis le proxy ; puis le certificat et la réponse.
func (r *setupRun) domainSteps() []setupStep {
	if r.domain == "" {
		return nil
	}
	proxy := setupStep{step.SetupProxy, r.installProxy}
	if r.proxy == proxyExisting {
		proxy = setupStep{step.SetupProxyInPlace, r.keepProxyInPlace}
	}
	return []setupStep{{step.SetupName, r.checkName}, proxy, {step.SetupCertificate, r.checkCertificate}}
}

// serverConfig : ce que setup écrit dans config.toml. Sans domaine, la
// boucle locale ; avec, docker0, l'adresse publique en HTTPS et le proxy de
// Kagu seul cru (R-B1-8, D5 §5) ; en SSO, le fichier du secret.
func (r *setupRun) serverConfig() (config.SetupFile, error) {
	file := config.SetupFile{Listen: config.DefaultListen, StateDir: r.paths.stateDir, ReleasesURL: r.releasesURL}
	if r.domain == "" {
		return file, nil
	}
	gateway, err := r.system.BridgeGateway()
	if err != nil {
		return file, &stepFailure{reason: r.text.Format("setup.bridge_missing", err), todo: r.text.Get("setup.bridge_missing_todo")}
	}
	listen, err := config.BridgeListen(gateway)
	if err != nil {
		return file, &stepFailure{reason: r.text.Format("setup.bridge_not_private", gateway), todo: r.text.Get("setup.bridge_missing_todo")}
	}
	file.Listen, file.PublicURL, file.TrustedProxies = listen, "https://"+r.domain, []string{config.ManagedProxyPeer()}
	if r.sso != "" {
		file.ForwardSecretFile = r.paths.forwardSecret
	}
	return file, nil
}

// keepsServerConfig dit si un config.toml déjà là sert déjà ce domaine. Un
// fichier qui sert autre chose n'est pas réécrit : l'opérateur y a peut-être
// mis du sien.
func keepsServerConfig(existing config.Config, want config.SetupFile) bool {
	return existing.Listen == want.Listen && existing.PublicURL == want.PublicURL && existing.ForwardSecretFile == want.ForwardSecretFile
}

// ensureForwardSecret tire le secret du mode SSO s'il manque, root:<compte
// du serveur> en 0640 (R-D5-9) ; un fichier là se relit comme serve le
// relira. Le secret reste en mémoire pour l'.env du proxy.
func (r *setupRun) ensureForwardSecret(owner fsx.Owner) (bool, error) {
	if r.sso == "" {
		return false, nil
	}
	secret, err := proxysecret.Load(r.paths.forwardSecret)
	if err == nil {
		r.forwardSecret = secret
		return false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, &stepFailure{reason: err.Error(), todo: r.text.Format("setup.forward_secret_todo", r.paths.forwardSecret)}
	}
	if secret, err = drawForwardSecret(); err != nil {
		return false, err
	}
	dir, err := os.OpenRoot(filepath.Dir(r.paths.forwardSecret))
	if err != nil {
		return false, err
	}
	defer dir.Close()
	if err := fsx.WriteAtomicOwned(dir, filepath.Base(r.paths.forwardSecret), []byte(secret+"\n"), forwardSecretMode, owner); err != nil {
		return false, err
	}
	r.forwardSecret = secret
	return true, nil
}

// checkName : la ligne « Nom » du verdict de l'interface, seule (R-D5-7). Un
// nom qui pointe ailleurs (une box) avertit sans arrêter.
func (r *setupRun) checkName(ctx context.Context) (step.State, string, error) {
	verdict, err := r.interfaceVerdict(ctx, true)
	if err != nil {
		return "", "", err
	}
	switch verdict.Name.Tone {
	case directory.ToneOK:
		return step.StateDone, r.domain, nil
	case directory.ToneWarn:
		return step.StateWarned, r.todoText(verdict.Name), nil
	}
	return "", "", &stepFailure{reason: r.todoText(verdict.Name), todo: r.text.Get("setup.name_todo")}
}

// installProxy fait déclarer le modèle du proxy dans le socle, avec la route
// fixe vers serve, puis le déployer par l'agent de cette machine ; la coche
// attend qu'il tourne. En SSO, l'.env du proxy reçoit le secret.
func (r *setupRun) installProxy(ctx context.Context) (step.State, string, error) {
	status, body, err := r.control.post(ctx, controlLocalProxyPath, struct {
		ForwardAuth string `json:"forward_auth"`
	}{r.sso}, controlTimeout)
	if err != nil {
		return "", "", err
	}
	if status != http.StatusCreated {
		return "", "", &stepFailure{reason: r.refusalText(status, body), todo: r.text.Get("setup.proxy_todo")}
	}
	r.state.Proxy = proxyManaged
	var proxy localProxy
	running, err := waitUntil(ctx, r.proxyWait, r.poll, func(ctx context.Context) (bool, error) {
		read, err := r.readLocalProxy(ctx)
		proxy = read
		return read.Life == string(directory.LifeRunning), err
	})
	if err != nil {
		return "", "", err
	}
	if !running {
		return "", "", &stepFailure{reason: r.text.Format("setup.proxy_not_running", proxy.Life), todo: r.text.Get("setup.proxy_todo")}
	}
	if err := r.writeProxyEnv(proxy.Folder); err != nil {
		return "", "", err
	}
	return step.StateDone, r.text.Get("setup.proxy_detail"), nil
}

// localProxy est ce que serve dit du proxy de cette machine.
type localProxy struct {
	Life   string `json:"life"`
	Folder string `json:"folder"`
}

func (r *setupRun) readLocalProxy(ctx context.Context) (localProxy, error) {
	var proxy localProxy
	body, err := r.control.get(ctx, controlLocalProxyPath)
	if err != nil {
		return proxy, err
	}
	if err := json.Unmarshal(body, &proxy); err != nil {
		return proxy, fmt.Errorf("read the proxy: %w", err)
	}
	return proxy, nil
}

// writeProxyEnv pose le secret du mode SSO dans l'.env du proxy, à son
// compte, en gardant ses autres lignes (R-D5-9) : rien ne traverse le
// serveur. Par os.Root : root ne suit aucun lien que le compte aurait posé.
func (r *setupRun) writeProxyEnv(folder string) error {
	if r.forwardSecret == "" {
		return nil
	}
	if !agentwire.IsServiceFolder(folder) {
		return fmt.Errorf("the proxy folder %q is not a service folder", folder)
	}
	_, _, owner, err := r.accounts()
	if err != nil {
		return err
	}
	workspace, err := os.OpenRoot(r.paths.workspace)
	if err != nil {
		return err
	}
	defer workspace.Close()
	service, err := workspace.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer service.Close()
	existing, err := service.ReadFile(agentwire.EnvFileName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return fsx.WriteAtomicOwned(service, agentwire.EnvFileName, withEnvLine(existing, agentwire.ForwardSecretKey, r.forwardSecret), proxyEnvMode, owner)
}

// withEnvLine rend l'.env où key vaut value, ses autres lignes gardées.
func withEnvLine(content []byte, key, value string) []byte {
	var kept bytes.Buffer
	for line := range bytes.Lines(content) {
		if !bytes.HasPrefix(line, []byte(key+"=")) {
			kept.Write(line)
		}
	}
	if kept.Len() > 0 && !bytes.HasSuffix(kept.Bytes(), []byte("\n")) {
		kept.WriteByte('\n')
	}
	kept.WriteString(key + "=" + value + "\n")
	return kept.Bytes()
}

// keepProxyInPlace : rien n'est installé (R-ADR-6). La coche dit qui tient
// les ports ; setup donne la route à coller dans ce proxy, la même que celle
// du proxy de Kagu, sans le SSO.
func (r *setupRun) keepProxyInPlace(context.Context) (step.State, string, error) {
	r.state.Proxy = proxyExisting
	_, portText, err := net.SplitHostPort(r.listen)
	if err != nil {
		return "", "", err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return "", "", err
	}
	route, err := agentwire.RenderFixedRoute([]string{r.domain}, port, nil)
	if err != nil {
		return "", "", err
	}
	fmt.Fprintln(r.out, r.text.Get("setup.route_to_paste"))
	fmt.Fprintln(r.out)
	for line := range strings.Lines(route) {
		fmt.Fprint(r.out, "    "+line)
	}
	fmt.Fprintln(r.out)
	fmt.Fprintln(r.out, r.text.Format("setup.route_trusted_proxy", r.paths.configFile))
	if r.sso != "" {
		fmt.Fprintln(r.out, r.text.Format("setup.route_sso", r.sso, brand.ProxySecretHeader, r.paths.forwardSecret))
	}
	fmt.Fprintln(r.out)
	if len(r.holders) == 0 {
		return step.StateDone, r.text.Get("setup.proxy_chosen"), nil
	}
	return step.StateDone, r.text.Format("setup.proxy_holders", strings.Join(r.holders, ", ")), nil
}

// checkCertificate attend les lignes « Certificat » et « Réponse » du
// verdict de l'interface, au plus certificateWait.
func (r *setupRun) checkCertificate(ctx context.Context) (step.State, string, error) {
	var last interfaceVerdict
	good, err := waitUntil(ctx, r.certificateWait, r.poll, func(ctx context.Context) (bool, error) {
		verdict, err := r.interfaceVerdict(ctx, false)
		last = verdict
		return usable(verdict.Certificate) && usable(verdict.Answer), err
	})
	if err != nil {
		return "", "", err
	}
	if good {
		return step.StateDone, "https://" + r.domain, nil
	}
	failing := last.Certificate
	if usable(failing) {
		failing = last.Answer
	}
	return "", "", &stepFailure{reason: r.todoText(failing), todo: r.text.Format("setup.certificate_todo", int(r.certificateWait.Seconds()))}
}

// usable : une ligne bonne, ou à regarder (un certificat qui expire bientôt).
func usable(line verdictLine) bool {
	return line.Tone == directory.ToneOK || line.Tone == directory.ToneWarn
}

// interfaceVerdict et verdictLine relisent le verdict que serve rend
// (verdictToJSON) : setup l'affiche sans le recalculer.
type interfaceVerdict struct {
	Name        verdictLine `json:"name"`
	Certificate verdictLine `json:"certificate"`
	Answer      verdictLine `json:"answer"`
}

type verdictLine struct {
	Tone   directory.Tone  `json:"tone"`
	Reason string          `json:"reason"`
	Todo   *directory.Todo `json:"todo"`
}

func (r *setupRun) interfaceVerdict(ctx context.Context, nameOnly bool) (interfaceVerdict, error) {
	var verdict interfaceVerdict
	path := controlInterfaceVerdictPath
	if nameOnly {
		path += "?name_only=true"
	}
	status, body, err := r.control.do(ctx, http.MethodGet, path, nil, controlTimeout)
	if err != nil {
		return verdict, err
	}
	if status != http.StatusOK {
		return verdict, &stepFailure{reason: r.refusalText(status, body), todo: r.text.Get("setup.failed_todo")}
	}
	if err := json.Unmarshal(body, &verdict); err != nil {
		return verdict, fmt.Errorf("read the verdict: %w", err)
	}
	return verdict, nil
}

// todoText : la phrase « ce qu'il reste à faire » d'une ligne, celle de
// l'écran ; sa raison quand elle n'en a pas.
func (r *setupRun) todoText(line verdictLine) string {
	if line.Todo == nil {
		return line.Reason
	}
	return r.text.Format(line.Todo.Key, line.Todo.Arguments()...)
}

// refusalText : la phrase du refus du serveur, celle de l'écran.
func (r *setupRun) refusalText(status int, body []byte) string {
	var refused struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &refused) == nil && refused.Error != "" {
		return r.text.Get(refused.Error)
	}
	return serverRefusal(status, body).Error()
}

// openLine : l'adresse à ouvrir à la fin, et le SSO quand il garde l'entrée.
func (r *setupRun) openLine() string {
	if r.sso != "" {
		return r.text.Format("setup.open_sso", "https://"+r.domain)
	}
	return r.text.Format("setup.open", "https://"+r.domain)
}

// drawForwardSecret tire le secret du mode SSO : 256 bits en hexadécimal,
// ce que « openssl rand -hex 32 » donne.
func drawForwardSecret() (string, error) {
	return ident.NewSecret()
}

// BridgeGateway lit l'adresse de docker0 par la socket de Docker.
func (hostSetupSystem) BridgeGateway() (netip.Addr, error) {
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	return dockerapi.New(dockerapi.DefaultSocket).BridgeGateway(ctx)
}

// PortHolders lit, en root, les comptes qui tiennent ces ports.
func (hostSetupSystem) PortHolders(ports []int) ([]string, error) {
	return hostconn.HoldersOf(hostconn.Local(), ports)
}
