package directory

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/tlsinspect"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Tone est ce qu'une ligne du verdict dit : bon, à regarder (orange), mauvais
// (rouge), ou pas essayé (idle : une ligne qu'un nom sans réponse a fermée ne
// peut jamais passer pour bonne).
type Tone string

const (
	ToneOK     Tone = "ok"
	ToneWarn   Tone = "warn"
	ToneDanger Tone = "danger"
	ToneIdle   Tone = "idle"
)

// Les raisons de la ligne « Nom », des mots d'une liste fermée que l'écran
// traduit.
const (
	ReasonUnresolved = "unresolved"
	ReasonElsewhere  = "elsewhere"
	ReasonForbidden  = "forbidden"
)

// Les raisons de la ligne « Certificat » que tlsinspect ne dit pas (les autres
// sont ses Cause*).
const (
	ReasonCertificateUntrusted = "untrusted"
	ReasonCertificateExpired   = "expired"
	ReasonCertificateExpiring  = "expiring"
)

// Les clés du catalogue des phrases « ce qu'il reste à faire » : le serveur
// rend la clé et ses arguments, l'écran écrit la phrase.
const (
	todoARecord     = "address.todo_a_record"
	todoARecordBox  = "address.todo_a_record_box"
	todoCNAMERecord = "address.todo_cname_record"
	todoElsewhere   = "address.todo_elsewhere"
	todoForbidden   = "address.todo_forbidden"
	todoCertificate = "address.todo_cert_"
	todoAnswer      = "address.todo_answer_"
)

// answerTimeoutSeconds : l'attente de la réponse d'une adresse.
const answerTimeoutSeconds = 10

// Todo est la phrase de ce qu'il reste à faire : une clé de catalogue et ses
// arguments, jamais le texte.
type Todo struct {
	Key  string            `json:"key"`
	Args map[string]string `json:"args"`
}

// todoArgumentOrder : l'ordre où les catalogues placent les arguments d'une
// phrase (%s, %s). L'écran lit le même (web/src/lib/addresses.ts,
// todoArguments) ; setup l'imprime par Arguments.
var todoArgumentOrder = []string{"host", "ip", "target", "days", "code"}

// Arguments rend les arguments de la phrase dans l'ordre du catalogue.
func (t Todo) Arguments() []any {
	arguments := []any{}
	for _, name := range todoArgumentOrder {
		if argument, given := t.Args[name]; given {
			arguments = append(arguments, argument)
		}
	}
	return arguments
}

// VerdictLine est une ligne du verdict. Todo est nul quand la ligne est bonne.
type VerdictLine struct {
	Tone   Tone
	Reason string
	Todo   *Todo
}

// CertificateLine : NotAfter est zéro quand aucun certificat n'a été lu.
type CertificateLine struct {
	VerdictLine
	NotAfter time.Time
}

// AnswerLine : Code est nul sans réponse HTTP. Received est ce que le service
// a présenté (le sujet de son certificat) : le seul texte d'un tiers du
// verdict, nettoyé (untrusted.Strip) et borné.
type AnswerLine struct {
	VerdictLine
	Code     *int
	Received string
}

// Verdict est le relevé d'une adresse, en trois lignes (R-ADR-4) : Nom écrit
// ici, Certificat par tlsinspect.Inspect, Réponse par probe.Checker.Check.
type Verdict struct {
	CheckedAt   time.Time
	Name        VerdictLine
	Certificate CertificateLine
	Answer      AnswerLine
}

// Tone est le ton de l'adresse : celui de sa pire ligne (rouge, orange, bon) ;
// idle quand aucune ligne n'a été essayée. C'est la seule définition de l'état
// d'une adresse : l'API la rend, la liste « à traiter » la lit, l'écran
// l'affiche sans la recalculer.
func (v Verdict) Tone() Tone {
	tones := []Tone{v.Name.Tone, v.Certificate.Tone, v.Answer.Tone}
	for _, worst := range []Tone{ToneDanger, ToneWarn, ToneOK} {
		if slices.Contains(tones, worst) {
			return worst
		}
	}
	return ToneIdle
}

// IsBad dit si l'adresse est en défaut : une ligne rouge. C'est ce qui la met
// dans la liste « à traiter » ; l'orange et le non essayé n'y sont pas.
func (v Verdict) IsBad() bool {
	return v.Tone() == ToneDanger
}

// Resolver est le DNS que le verdict interroge. LookupNS dit si un nom est
// l'apex d'une zone (un domaine nu), qui n'admet pas de CNAME.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupNS(ctx context.Context, host string) ([]*net.NS, error)
}

// MachineReach est ce que l'annuaire lit d'une machine pour ses adresses :
// celles que Kagu lui connaît (machines.address, que serve voit), son domaine
// de base et son nom public. Vides quand ils manquent.
type MachineReach struct {
	Addresses  []string
	BaseDomain string
	PublicName string
	// SSOHosts : les hôtes des adresses du service qui fournit sso sur la
	// machine (canoniques) ; là seulement une adresse SSO renvoie ses visiteurs.
	SSOHosts []string
}

// Inspector lit le certificat d'une adresse ; le dernier paramètre est le
// droit au réseau privé, que le verdict ne donne jamais (R-D5-11).
type Inspector func(ctx context.Context, rawURL string, allowPrivate bool) (tlsinspect.Report, error)

// Prober exécute une sonde ; probe.Checker en est l'unique moteur.
type Prober interface {
	Check(ctx context.Context, task probe.Task, now time.Time) probe.Result
}

// AddressChecker juge une adresse. Il ne compose aucune connexion : le
// certificat et la réponse viennent des deux moteurs qui existent.
type AddressChecker struct {
	resolver Resolver
	inspect  Inspector
	prober   Prober
	now      func() time.Time
}

// NewAddressChecker branche les moteurs de production. La sonde se joue sans
// le droit au réseau privé : un jeton ne fait pas sonder la boucle locale par
// un nom à lui.
func NewAddressChecker() AddressChecker {
	return AddressChecker{
		resolver: net.DefaultResolver,
		inspect:  tlsinspect.Inspect,
		prober:   probe.NewChecker(nil, func() bool { return false }),
		now:      time.Now,
	}
}

// Judge relève une adresse. Des adresses de la machine du service, seules les
// publiques comptent (R-D5-11), et la garde de sortie ne dépend pas d'elles :
// un nom qui résout vers la boucle locale, un pont Docker ou le réseau local
// n'est jamais joint.
func (c AddressChecker) Judge(ctx context.Context, address Address, machine MachineReach) Verdict {
	now := c.now()
	verdict := Verdict{
		CheckedAt:   now,
		Certificate: CertificateLine{VerdictLine: VerdictLine{Tone: ToneIdle}},
		Answer:      AnswerLine{VerdictLine: VerdictLine{Tone: ToneIdle}},
	}
	verdict.Name = c.JudgeName(ctx, address.Host, machine)
	if verdict.Name.Tone == ToneDanger {
		return verdict
	}
	verdict.Certificate = c.judgeCertificate(ctx, address.Host, now)
	verdict.Answer = c.judgeAnswer(ctx, address, machine.SSOHosts, now)
	return verdict
}

// JudgeName écrit la ligne « Nom » seule, sans rien joindre : setup la lit
// avant que le proxy ne demande un certificat (limites de Let's Encrypt).
func (c AddressChecker) JudgeName(ctx context.Context, host string, machine MachineReach) VerdictLine {
	resolved := resolve(ctx, c.resolver, host)
	return c.judgeName(ctx, host, resolved, publicAddresses(machine.Addresses), machine.PublicName)
}

// resolve rend les adresses d'un hôte sans port : une adresse écrite est la
// sienne, un nom passe par le résolveur. C'est la seule résolution d'un hôte
// du paquet (l'adresse d'un service, le registre d'une image) ; un nom qui ne
// résout pas n'en a aucune.
func resolve(ctx context.Context, resolver Resolver, host string) []net.IP {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}
	}
	found, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	ips := make([]net.IP, 0, len(found))
	for _, address := range found {
		ips = append(ips, address.IP)
	}
	return ips
}

// localAddress rend la première adresse que Kagu tient pour la machine ou son
// réseau (egress.Forbidden ou egress.Private), nil s'il n'y en a pas : une
// seule suffit à juger le nom.
func localAddress(ips []net.IP) net.IP {
	for _, ip := range ips {
		if egress.Forbidden(ip) || egress.Private(ip) {
			return ip
		}
	}
	return nil
}

// publicAddresses garde les adresses de la machine que machine.IsPublicAddress
// admet : la boucle locale et le pont Docker, que la machine porte, n'en sont
// pas.
func publicAddresses(addresses []string) []net.IP {
	var public []net.IP
	for _, address := range addresses {
		if !machine.IsPublicAddress(address) {
			continue
		}
		host := address
		if withoutPort, _, err := net.SplitHostPort(address); err == nil {
			host = withoutPort
		}
		public = append(public, net.ParseIP(host))
	}
	return public
}

// judgeName écrit la ligne « Nom ». Un nom sans réponse donne la phrase de
// l'enregistrement à poser ; un nom vers une adresse que Kagu ne joint jamais
// est rouge ; un nom ailleurs est orange, jamais rouge (R-D5-7).
func (c AddressChecker) judgeName(ctx context.Context, host string, resolved, machine []net.IP, publicName string) VerdictLine {
	if len(resolved) == 0 {
		return c.unresolvedName(ctx, host, machine, publicName)
	}
	if ip := localAddress(resolved); ip != nil {
		return VerdictLine{Tone: ToneDanger, Reason: ReasonForbidden, Todo: &Todo{
			Key: todoForbidden, Args: map[string]string{"host": host, "ip": ip.String()},
		}}
	}
	for _, ip := range resolved {
		for _, ours := range machine {
			if ip.Equal(ours) {
				return VerdictLine{Tone: ToneOK}
			}
		}
	}
	return VerdictLine{Tone: ToneWarn, Reason: ReasonElsewhere, Todo: &Todo{
		Key: todoElsewhere, Args: map[string]string{"host": host, "ip": resolved[0].String()},
	}}
}

// unresolvedName dit l'enregistrement à poser (R-D5-22) : avec un nom
// public, un CNAME vers lui, sauf pour un domaine nu, qui n'en admet pas ;
// sinon un A vers l'adresse publique de la machine, que la phrase de la box
// remplace quand elle n'en a pas.
func (c AddressChecker) unresolvedName(ctx context.Context, host string, machine []net.IP, publicName string) VerdictLine {
	line := VerdictLine{Tone: ToneDanger, Reason: ReasonUnresolved}
	if publicName != "" && host != publicName && !c.isZoneApex(ctx, host) {
		line.Todo = &Todo{Key: todoCNAMERecord, Args: map[string]string{"host": host, "target": publicName}}
		return line
	}
	if len(machine) == 0 {
		line.Todo = &Todo{Key: todoARecordBox, Args: map[string]string{"host": host}}
		return line
	}
	line.Todo = &Todo{Key: todoARecord, Args: map[string]string{"host": host, "ip": machine[0].String()}}
	return line
}

// isZoneApex dit si le nom porte des enregistrements NS : l'apex d'une zone
// (client.example.org, client.shop.example.org, un sous-domaine délégué), sans liste de suffixes.
// Seul « ce nom n'a pas de NS » répond non ; dans le doute (le DNS ne répond
// pas), oui : un A vaut partout.
func (c AddressChecker) isZoneApex(ctx context.Context, host string) bool {
	_, err := c.resolver.LookupNS(ctx, host)
	var dnsError *net.DNSError
	return !errors.As(err, &dnsError) || !dnsError.IsNotFound
}

// judgeCertificate : tlsinspect.Inspect, sans le droit au réseau privé.
func (c AddressChecker) judgeCertificate(ctx context.Context, host string, now time.Time) CertificateLine {
	report, err := c.inspect(ctx, webURL(host, ""), false)
	if err != nil {
		return CertificateLine{VerdictLine: failure(ToneDanger, tlsinspect.CauseOther, todoCertificate, host)}
	}
	if report.Outcome == tlsinspect.Unreachable {
		return CertificateLine{VerdictLine: failure(ToneDanger, knownCertificateReason(report.Cause), todoCertificate, host)}
	}
	line := CertificateLine{NotAfter: report.NotAfter}
	remaining := report.NotAfter.Sub(now)
	switch {
	case remaining <= 0:
		line.VerdictLine = failure(ToneDanger, ReasonCertificateExpired, todoCertificate, host)
	case report.Outcome != tlsinspect.Trusted:
		line.VerdictLine = failure(ToneDanger, ReasonCertificateUntrusted, todoCertificate, host)
	case remaining < probe.CertificateWarning*24*time.Hour:
		line.VerdictLine = failure(ToneWarn, ReasonCertificateExpiring, todoCertificate, host)
		line.Todo.Args["days"] = strconv.Itoa(int(remaining / (24 * time.Hour)))
	default:
		line.Tone = ToneOK
	}
	return line
}

// expectedStatusOf : la sonde part sans identifiants ; une adresse à mot de
// passe qui répond autre chose que 401 n'est pas protégée (R-D5-21). Une
// adresse derrière le SSO renvoie au portail (302) ou refuse (401) : un 2xx
// veut dire que le forwardAuth manque.
func expectedStatusOf(address Address) string {
	switch {
	case address.SSO:
		return "302,401"
	case address.BasicUser != "":
		return "401"
	}
	return "2xx"
}

// followsRedirects : une adresse derrière le SSO se juge sur sa première
// réponse ; suivie jusqu'au portail, elle finirait en 200 par accident.
func followsRedirects(address Address) bool {
	return !address.SSO
}

// judgeAnswer : probe.Checker.Check sur l'adresse, redirections suivies sauf
// derrière le SSO, où un 302 ne vaut que vers une adresse du SSO (ssoHosts).
func (c AddressChecker) judgeAnswer(ctx context.Context, address Address, ssoHosts []string, now time.Time) AnswerLine {
	task := probe.Task{
		Kind:            probe.KindHTTP,
		Target:          webURL(address.Host, address.Path),
		TimeoutSeconds:  answerTimeoutSeconds,
		Method:          "GET",
		ExpectedStatus:  expectedStatusOf(address),
		FollowRedirects: followsRedirects(address),
	}
	result := c.prober.Check(ctx, task, now)
	line := AnswerLine{Code: result.Code}
	if result.Certificate != nil {
		cleaned, _ := untrusted.Strip(result.Certificate.Subject)
		line.Received = untrusted.Bound(cleaned, probe.MaxIssuerLength)
	}
	switch result.Outcome {
	case probe.OutcomeUp:
		line.Tone = ToneOK
	case probe.OutcomeDegraded:
		line.VerdictLine = failure(ToneWarn, string(result.Reason), todoAnswer, address.Host)
	default:
		line.VerdictLine = failure(ToneDanger, string(result.Reason), todoAnswer, address.Host)
	}
	if line.Tone == ToneOK && address.SSO && redirectsElsewhere(result, ssoHosts) {
		line.VerdictLine = failure(ToneDanger, ReasonSSORedirectElsewhere, todoAnswer, address.Host)
	}
	if line.Todo != nil && result.Code != nil {
		line.Todo.Args["code"] = strconv.Itoa(*result.Code)
	}
	if answersWithoutAskingPassword(address, result) {
		line.VerdictLine = failure(ToneDanger, ReasonProtectionMissing, todoAnswer, address.Host)
	}
	if line.Tone == ToneOK {
		line.VerdictLine = judgeNoIndex(address, result.RobotsTag)
	}
	return line
}

// ReasonSSORedirectElsewhere : l'adresse SSO répond 302 mais ailleurs que
// chez le SSO : c'est l'application qui renvoie vers sa propre page de
// connexion, le forwardAuth manque (R-D5-21).
const ReasonSSORedirectElsewhere = "sso_redirect_elsewhere"

// ReasonProtectionMissing : l'adresse porte un mot de passe et répond 2xx à
// une sonde sans identifiants : la protection manque (route pas redéployée,
// ou proxy en place sans son fichier d'utilisateurs) (R-D5-21).
const ReasonProtectionMissing = "protection_missing"

// answersWithoutAskingPassword : la sonde attendait 401 et reçoit un 2xx.
// Toute autre réponse refusée garde sa phrase de statut.
func answersWithoutAskingPassword(address Address, result probe.Result) bool {
	if address.BasicUser == "" || result.Outcome == probe.OutcomeUp || result.Code == nil {
		return false
	}
	return *result.Code >= http.StatusOK && *result.Code < http.StatusMultipleChoices
}

// redirectsElsewhere dit si la réponse est une redirection qui ne va pas à
// une adresse du SSO. Un 401 refuse déjà : il n'a pas de Location à juger.
func redirectsElsewhere(result probe.Result, ssoHosts []string) bool {
	if result.Code == nil || *result.Code == http.StatusUnauthorized {
		return false
	}
	return result.LocationHost == "" || !slices.Contains(ssoHosts, result.LocationHost)
}

// Les raisons de la ligne « Réponse » qui viennent de « Ne pas indexer »
// (R-D5-20) : la case est cochée et l'en-tête manque (un proxy pas encore
// redéployé, ou déjà en place sans la ligne) ; l'environnement principal
// répond noindex (posé par l'application elle-même). Toutes deux en orange.
const (
	ReasonNoIndexMissing = "noindex_missing"
	ReasonNoIndexOnMain  = "noindex_on_main"
)

// AnswerReasons liste les raisons de la ligne « Réponse » que le verdict écrit
// lui-même : de quoi vérifier que chacune a sa phrase au catalogue.
func AnswerReasons() []string {
	return []string{ReasonNoIndexMissing, ReasonNoIndexOnMain, ReasonSSORedirectElsewhere, ReasonProtectionMissing}
}

// judgeNoIndex lit l'en-tête X-Robots-Tag d'une réponse bonne.
func judgeNoIndex(address Address, robotsTag string) VerdictLine {
	asked := asksNoIndex(robotsTag)
	switch {
	case address.NoIndex && !asked:
		return failure(ToneWarn, ReasonNoIndexMissing, todoAnswer, address.Host)
	case !address.NoIndex && asked && address.InMain:
		return failure(ToneWarn, ReasonNoIndexOnMain, todoAnswer, address.Host)
	}
	return VerdictLine{Tone: ToneOK}
}

// asksNoIndex : une des directives de l'en-tête est noindex, ou none qui
// l'emporte, pour tous les moteurs ou un seul (« googlebot: noindex »).
func asksNoIndex(robotsTag string) bool {
	for _, directive := range strings.FieldsFunc(strings.ToLower(robotsTag), func(r rune) bool { return r == ',' || r == ':' || r == ' ' }) {
		if directive == "noindex" || directive == "none" {
			return true
		}
	}
	return false
}

// webURL compose l'adresse https d'un hôte : une IPv6 littérale prend ses
// crochets, sans quoi aucun des deux moteurs ne la lit.
func webURL(host, path string) string {
	return (&url.URL{Scheme: "https", Host: bracketed(host), Path: path}).String()
}

func bracketed(host string) string {
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// failure écrit une ligne qui n'est pas bonne : sa phrase est la clé du
// préfixe suivie de la raison.
func failure(tone Tone, reason, keyPrefix, host string) VerdictLine {
	return VerdictLine{Tone: tone, Reason: reason, Todo: &Todo{
		Key: keyPrefix + reason, Args: map[string]string{"host": host},
	}}
}

// knownCertificateReason rend la cause si le catalogue a sa phrase, « other »
// sinon : une cause que tlsinspect ajouterait un jour n'écrit pas une clé sans
// phrase.
func knownCertificateReason(cause string) string {
	if slices.Contains(CertificateReasons(), cause) {
		return cause
	}
	return tlsinspect.CauseOther
}

// CertificateReasons liste les raisons de la ligne « Certificat » : de quoi
// vérifier que chacune a sa phrase au catalogue.
func CertificateReasons() []string {
	return []string{
		ReasonCertificateUntrusted, ReasonCertificateExpired, ReasonCertificateExpiring,
		tlsinspect.CauseTimeout, tlsinspect.CauseRefused, tlsinspect.CauseUnresolved, tlsinspect.CauseNoRoute,
		tlsinspect.CauseForbidden, tlsinspect.CauseNotTLS, tlsinspect.CauseOther,
	}
}
