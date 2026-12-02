package agentwire

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Le compose.yml d'un déploiement s'écrit ici, des deux côtés : le serveur le
// rend depuis l'annuaire, l'agent le relit et le rend à nouveau avant de
// l'écrire. Un fichier qui n'est pas, octet pour octet, ce que RenderCompose
// produirait de valeurs valables est refusé : ni privilège, ni réseau de
// l'hôte, ni montage hors de data/<unité>, même si l'ordre est signé.

// ComposeUnit est ce qu'une unité donne au fichier : son nom (celui du service
// Compose), l'image épinglée (image:version, puis @sha256:… s'il y a une
// empreinte), ses ports et, facultatifs, le dossier où monter ./data/<nom>,
// ses variables, ses ports internes, les unités qu'elle attend, son
// contrôle de santé et sa place sur les réseaux du proxy.
type ComposeUnit struct {
	Name     string
	Image    string
	Ports    []string
	DataPath string
	// Env : aucune valeur ne porte de « $ » ; le serveur a remplacé ses
	// marqueurs avant le rendu.
	Env    map[string]string
	Expose []string
	// DependsOn : d'autres unités du même service ; la condition se déduit
	// du contrôle de santé de la cible.
	DependsOn []string
	Health    *ComposeHealth
	// JoinProxy : l'unité rejoint le réseau que son service, et lui seul,
	// partage avec le proxy (R-ADR-9).
	JoinProxy bool
	// ProxyAddress : l'adresse fixe de l'unité du proxy sur le réseau
	// partagé ; non vide, l'unité est celle du proxy, seule sur ce réseau.
	ProxyAddress string
}

// ComposeHealth est un contrôle de santé de forme CMD : Test est la liste
// des arguments après « CMD », jamais un texte que le shell lirait. Les
// durées sont en secondes ; les noms JSON sont ceux de Compose.
type ComposeHealth struct {
	Test               []string `json:"test"`
	IntervalSeconds    int      `json:"interval"`
	TimeoutSeconds     int      `json:"timeout"`
	Retries            int      `json:"retries"`
	StartPeriodSeconds int      `json:"start_period"`
}

// Les refus de RenderCompose, un par valeur : le serveur les traduit en refus
// de l'annuaire, l'agent en ordre mal formé.
var (
	ErrComposeProject   = errors.New("compose project is not a folder name")
	ErrComposeServiceID = errors.New("service id is not an identifier")
	ErrComposeUnits     = errors.New("compose file holds no unit, or too many")
	ErrComposeUnitName  = errors.New("unit name is not a folder name")
	ErrComposeImage     = errors.New("image is not a pinned reference")
	ErrComposePort      = errors.New("port is not port, host:port, with an optional /tcp or /udp")
	ErrComposeDataPath  = errors.New("data path is not a clean absolute path")
	ErrComposeTooLarge  = errors.New("compose file is larger than an order carries")
	// ErrComposeNotOurs : le texte reçu n'est pas celui que RenderCompose
	// écrirait.
	ErrComposeNotOurs = errors.New("compose file is not the one the server renders")
)

// Les refus du vocabulaire d'une unité gérée (D1 §5), un par champ.
var (
	ErrComposeEnv       = errors.New("environment is not a variable name and a short value")
	ErrComposeExpose    = errors.New("expose is not a port, with an optional /tcp or /udp")
	ErrComposeDependsOn = errors.New("depends_on does not name another unit of the service")
	ErrComposeHealth    = errors.New("health check is not a CMD test within its bounds")
	// ErrComposeProxy : une adresse du proxy qui n'est pas une IPv4, une
	// unité du proxy qui rejoint aussi le réseau d'un service, ou deux unités
	// du proxy dans un fichier.
	ErrComposeProxy = errors.New("proxy network is not the service's own, or the proxy unit is not alone")
)

var (
	serviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	// Une référence épinglée : un nom (registre et port compris), un tag, puis
	// l'empreinte s'il y en a une. Ni espace, ni « $ » (Compose interpolerait
	// l'.env dans le nom de l'image), ni « { », « # », guillemet ou retour.
	composeImagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:-]{0,511}:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}(@sha256:[0-9a-f]{64})?$`)
	// Les minuscules sont admises : Ghost lit « url ».
	composeEnvKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

const (
	composeRestart  = "unless-stopped"
	composeEnvFile  = ".env"
	composeDataRoot = "data"
	maxComposePorts = 64
	// MaxComposeEnv et MaxComposeText : 64 variables, et 256 octets pour une
	// valeur ou un argument du contrôle de santé.
	MaxComposeEnv  = 64
	MaxComposeText = 256
	// Les bornes du contrôle de santé, en secondes (D1 §5).
	maxHealthArguments   = 16
	minHealthInterval    = 5
	maxHealthInterval    = 300
	minHealthTimeout     = 1
	maxHealthTimeout     = 60
	minHealthRetries     = 1
	maxHealthRetries     = 20
	maxHealthStartPeriod = 600
	// Le seul test admis ; CMD-SHELL donnerait la ligne à un shell.
	healthTestCommand = "CMD"
	// Les conditions de depends_on : la cible a un contrôle de santé, ou non.
	conditionHealthy = "service_healthy"
	conditionStarted = "service_started"
	// L'unité du proxy joint serve sur l'hôte par ce nom (D5) ; aucune autre
	// unité ne porte extra_hosts.
	proxyExtraHost = "host.docker.internal:host-gateway"
	// Le réseau du projet, que toute unité garde à côté de celui du proxy.
	defaultNetwork = "default"
)

// IsComposeImage : une référence épinglée que Compose lit telle quelle.
func IsComposeImage(reference string) bool {
	return composeImagePattern.MatchString(reference)
}

// IsComposePort : la forme courte d'un port, nombres entre 1 et 65535.
func IsComposePort(port string) bool {
	return shape.Port(port)
}

// IsComposeDataPath : un chemin absolu dans le conteneur, déjà propre, jamais
// « / » ; sans « : », il ne peut pas ajouter d'option au montage.
func IsComposeDataPath(target string) bool {
	return shape.DataPath(target) && path.Clean(target) == target
}

// IsComposeEnvKey : le nom d'une variable, que Compose et le shell lisent
// tel quel.
func IsComposeEnvKey(key string) bool {
	return composeEnvKeyPattern.MatchString(key)
}

// IsComposeText : une valeur de variable ou un argument du contrôle de
// santé. Ni retour, ni caractère de contrôle, ni « $ » que Compose
// interpolerait ; 256 octets au plus.
func IsComposeText(text string) bool {
	if len(text) > MaxComposeText || !utf8.ValidString(text) || strings.ContainsRune(text, '$') {
		return false
	}
	return !strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// IsComposeEnv : 64 variables au plus, chacune nommée et bornée.
func IsComposeEnv(env map[string]string) bool {
	if len(env) > MaxComposeEnv {
		return false
	}
	for key, value := range env {
		if !IsComposeEnvKey(key) || !IsComposeText(value) {
			return false
		}
	}
	return true
}

// IsComposeExpose : un port interne, la forme d'un port sans hôte.
func IsComposeExpose(port string) bool {
	return IsComposePort(port) && !strings.Contains(port, ":")
}

// IsComposeDependsOn : unit n'attend que d'autres unités de units, chacune
// une fois.
func IsComposeDependsOn(unit string, dependsOn, units []string) bool {
	seen := make(map[string]bool, len(dependsOn))
	for _, target := range dependsOn {
		if target == unit || seen[target] || !slices.Contains(units, target) {
			return false
		}
		seen[target] = true
	}
	return true
}

// Clone rend une copie qui ne partage rien avec h, ses arguments compris ;
// nil reste nil.
func (h *ComposeHealth) Clone() *ComposeHealth {
	if h == nil {
		return nil
	}
	clone := *h
	clone.Test = slices.Clone(h.Test)
	return &clone
}

// IsValid : un test CMD et ses arguments, puis chaque durée dans sa borne.
// Le premier argument n'est jamais un mot de Compose (CMD, CMD-SHELL, NONE).
func (h ComposeHealth) IsValid() bool {
	if len(h.Test) == 0 || len(h.Test) > maxHealthArguments {
		return false
	}
	if slices.Contains([]string{healthTestCommand, "CMD-SHELL", "NONE"}, h.Test[0]) {
		return false
	}
	for _, argument := range h.Test {
		if argument == "" || !IsComposeText(argument) {
			return false
		}
	}
	return h.IntervalSeconds >= minHealthInterval && h.IntervalSeconds <= maxHealthInterval &&
		h.TimeoutSeconds >= minHealthTimeout && h.TimeoutSeconds <= maxHealthTimeout &&
		h.Retries >= minHealthRetries && h.Retries <= maxHealthRetries &&
		h.StartPeriodSeconds >= 0 && h.StartPeriodSeconds <= maxHealthStartPeriod
}

// ProxyNetworkOf : le réseau que ce service, et lui seul, partage avec le
// proxy (R-ADR-9). L'agent le crée sous ce nom (T07-08).
func ProxyNetworkOf(serviceID string) string {
	return brand.ProxyNetwork + "-" + serviceID
}

// La forme du fichier. Rien d'autre ne s'y écrit. Les réseaux du proxy sont
// créés par l'agent, jamais par Compose : external.
type composeFile struct {
	Name     string                     `yaml:"name"`
	Services serviceList                `yaml:"services"`
	Networks map[string]externalNetwork `yaml:"networks,omitempty"`
}

type externalNetwork struct {
	External bool `yaml:"external"`
}

// Une unité sans champ nouveau rend les octets d'avant T06-08 (R-D1-5) :
// chaque champ facultatif est omis quand il est vide. Les cartes s'écrivent
// triées par l'encodeur.
type composeService struct {
	Image       string                `yaml:"image"`
	Restart     string                `yaml:"restart"`
	Ports       []quotedText          `yaml:"ports,omitempty"`
	Expose      []quotedText          `yaml:"expose,omitempty"`
	Volumes     []string              `yaml:"volumes,omitempty"`
	EnvFile     []envFile             `yaml:"env_file"`
	Environment map[string]quotedText `yaml:"environment,omitempty"`
	DependsOn   map[string]dependency `yaml:"depends_on,omitempty"`
	Healthcheck *healthcheck          `yaml:"healthcheck,omitempty"`
	Networks    *unitNetworks         `yaml:"networks,omitempty"`
	ExtraHosts  []string              `yaml:"extra_hosts,omitempty"`
	Labels      map[string]string     `yaml:"labels"`
}

// unitNetworks : le réseau du proxy qu'une unité rejoint. Sans adresse, la
// liste [default, ce réseau] ; avec, la carte de ce seul réseau et de
// l'adresse fixe de l'unité du proxy, qui n'a pas default : sa seule
// passerelle est celle du réseau partagé (D5).
type unitNetworks struct {
	proxyNetwork string
	address      string
}

type fixedAddress struct {
	IPv4Address string `yaml:"ipv4_address"`
}

func (n unitNetworks) MarshalYAML() (any, error) {
	if n.address != "" {
		return map[string]fixedAddress{n.proxyNetwork: {IPv4Address: n.address}}, nil
	}
	return []string{defaultNetwork, n.proxyNetwork}, nil
}

// dependency : la forme longue de depends_on, la seule qui dit la condition.
type dependency struct {
	Condition string `yaml:"condition"`
}

// healthcheck : les durées s'écrivent en secondes entières, « 30s ».
type healthcheck struct {
	Test        []string `yaml:"test"`
	Interval    string   `yaml:"interval"`
	Timeout     string   `yaml:"timeout"`
	Retries     int      `yaml:"retries"`
	StartPeriod string   `yaml:"start_period"`
}

// envFile : Compose 2.24 sait ignorer un fichier absent (required: false).
type envFile struct {
	Path     string `yaml:"path"`
	Required bool   `yaml:"required"`
}

// quotedText s'écrit toujours entre guillemets : « 8080:80 » nu serait lu
// comme un nombre sexagésimal par les lecteurs YAML 1.1.
type quotedText string

func (q quotedText) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: string(q)}, nil
}

type namedService struct {
	name    string
	service composeService
}

// serviceList garde l'ordre des unités : une carte Go s'écrirait triée.
type serviceList []namedService

func (l serviceList) MarshalYAML() (any, error) {
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, item := range l {
		var key, value yaml.Node
		if err := key.Encode(item.name); err != nil {
			return nil, err
		}
		if err := value.Encode(item.service); err != nil {
			return nil, err
		}
		mapping.Content = append(mapping.Content, &key, &value)
	}
	return mapping, nil
}

// RenderCompose écrit le compose.yml d'un projet, et rend les noms des unités
// qui montent un dossier de données. Chaque valeur est jugée avant d'être
// écrite, puis encodée par l'encodeur YAML : aucune ne peut ajouter une clé.
// Mêmes valeurs, même fichier, octet pour octet.
func RenderCompose(project, serviceID string, units []ComposeUnit) (compose []byte, dataDirs []string, err error) {
	if !IsComposeProject(project) {
		return nil, nil, ErrComposeProject
	}
	if !serviceIDPattern.MatchString(serviceID) {
		return nil, nil, ErrComposeServiceID
	}
	if len(units) == 0 || len(units) > MaxDataDirs {
		return nil, nil, ErrComposeUnits
	}
	// healthy : chaque unité du service, et si elle a un contrôle de santé.
	healthy := make(map[string]bool, len(units))
	proxyUnits := 0
	for _, unit := range units {
		if _, seen := healthy[unit.Name]; seen {
			return nil, nil, ErrComposeUnitName
		}
		healthy[unit.Name] = unit.Health != nil
		if unit.ProxyAddress != "" {
			proxyUnits++
		}
	}
	if proxyUnits > 1 {
		return nil, nil, ErrComposeProxy
	}
	file := composeFile{Name: project}
	for _, unit := range units {
		entry, err := composeServiceOf(serviceID, unit, healthy)
		if err != nil {
			return nil, nil, err
		}
		if unit.DataPath != "" {
			dataDirs = append(dataDirs, unit.Name)
		}
		file.Services = append(file.Services, namedService{name: unit.Name, service: entry})
		if entry.Networks != nil {
			file.declareExternal(entry.Networks.proxyNetwork)
		}
	}
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(file); err != nil {
		return nil, nil, fmt.Errorf("encode compose file: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, nil, fmt.Errorf("encode compose file: %w", err)
	}
	if buffer.Len() > MaxComposeBytes {
		return nil, nil, ErrComposeTooLarge
	}
	return buffer.Bytes(), dataDirs, nil
}

// composeServiceOf juge et écrit une unité ; healthy dit, pour chaque unité
// du service, si elle a un contrôle de santé.
func composeServiceOf(serviceID string, unit ComposeUnit, healthy map[string]bool) (composeService, error) {
	if !IsDataDirName(unit.Name) {
		return composeService{}, ErrComposeUnitName
	}
	if !IsComposeImage(unit.Image) {
		return composeService{}, ErrComposeImage
	}
	if len(unit.Ports) > maxComposePorts {
		return composeService{}, ErrComposePort
	}
	entry := composeService{
		Image:   unit.Image,
		Restart: composeRestart,
		EnvFile: []envFile{{Path: composeEnvFile, Required: false}},
		Labels: map[string]string{
			brand.LabelPrefix + container.LabelService: serviceID,
			brand.LabelPrefix + container.LabelUnit:    unit.Name,
		},
	}
	for _, port := range unit.Ports {
		if !IsComposePort(port) {
			return composeService{}, ErrComposePort
		}
		entry.Ports = append(entry.Ports, quotedText(port))
	}
	if unit.DataPath != "" {
		if !IsComposeDataPath(unit.DataPath) {
			return composeService{}, ErrComposeDataPath
		}
		entry.Volumes = []string{dataVolumePrefix(unit.Name) + unit.DataPath}
	}
	if err := entry.addNewFields(unit, healthy); err != nil {
		return composeService{}, err
	}
	if err := entry.addProxyNetwork(serviceID, unit); err != nil {
		return composeService{}, err
	}
	return entry, nil
}

// addProxyNetwork place l'unité sur un réseau du proxy : celui de son service
// (R-ADR-9), ou, pour l'unité du proxy, le réseau partagé à son adresse fixe
// avec la seule ligne extra_hosts admise.
func (entry *composeService) addProxyNetwork(serviceID string, unit ComposeUnit) error {
	if unit.ProxyAddress == "" {
		if unit.JoinProxy {
			entry.Networks = &unitNetworks{proxyNetwork: ProxyNetworkOf(serviceID)}
		}
		return nil
	}
	if unit.JoinProxy || !isProxyAddress(unit.ProxyAddress) {
		return ErrComposeProxy
	}
	entry.Networks = &unitNetworks{proxyNetwork: brand.ProxyNetwork, address: unit.ProxyAddress}
	entry.ExtraHosts = []string{proxyExtraHost}
	return nil
}

// isProxyAddress : une IPv4 nue, écrite sous sa forme canonique, jamais
// 0.0.0.0.
func isProxyAddress(text string) bool {
	address, err := netip.ParseAddr(text)
	return err == nil && address.Is4() && !address.IsUnspecified() && address.String() == text
}

// declareExternal déclare au niveau du fichier un réseau qu'une unité
// rejoint ; default, celui du projet, ne se déclare pas.
func (file *composeFile) declareExternal(network string) {
	if file.Networks == nil {
		file.Networks = make(map[string]externalNetwork, 1)
	}
	file.Networks[network] = externalNetwork{External: true}
}

// addNewFields écrit les quatre champs de T06-08, chacun jugé d'abord.
func (entry *composeService) addNewFields(unit ComposeUnit, healthy map[string]bool) error {
	if !IsComposeEnv(unit.Env) {
		return ErrComposeEnv
	}
	for key, value := range unit.Env {
		if entry.Environment == nil {
			entry.Environment = make(map[string]quotedText, len(unit.Env))
		}
		entry.Environment[key] = quotedText(value)
	}
	if len(unit.Expose) > maxComposePorts {
		return ErrComposeExpose
	}
	for _, port := range unit.Expose {
		if !IsComposeExpose(port) {
			return ErrComposeExpose
		}
		entry.Expose = append(entry.Expose, quotedText(port))
	}
	if !IsComposeDependsOn(unit.Name, unit.DependsOn, slices.Collect(maps.Keys(healthy))) {
		return ErrComposeDependsOn
	}
	for _, target := range unit.DependsOn {
		if entry.DependsOn == nil {
			entry.DependsOn = make(map[string]dependency, len(unit.DependsOn))
		}
		entry.DependsOn[target] = dependency{Condition: conditionOf(healthy[target])}
	}
	if unit.Health != nil {
		if !unit.Health.IsValid() {
			return ErrComposeHealth
		}
		entry.Healthcheck = healthcheckOf(*unit.Health)
	}
	return nil
}

// conditionOf : on attend une cible saine si elle sait le dire, démarrée
// sinon.
func conditionOf(targetHasHealth bool) string {
	if targetHasHealth {
		return conditionHealthy
	}
	return conditionStarted
}

func healthcheckOf(health ComposeHealth) *healthcheck {
	return &healthcheck{
		Test:        append([]string{healthTestCommand}, health.Test...),
		Interval:    secondsText(health.IntervalSeconds),
		Timeout:     secondsText(health.TimeoutSeconds),
		Retries:     health.Retries,
		StartPeriod: secondsText(health.StartPeriodSeconds),
	}
}

func secondsText(seconds int) string {
	return strconv.Itoa(seconds) + "s"
}

// secondsOf relit une durée que secondsText a écrite ; toute autre forme est
// refusée.
func secondsOf(text string) (int, bool) {
	digits, found := strings.CutSuffix(text, "s")
	seconds, err := strconv.Atoi(digits)
	return seconds, found && err == nil
}

// dataVolumePrefix : le seul montage qu'un service porte, ./data/<unité>:.
func dataVolumePrefix(name string) string {
	return "./" + composeDataRoot + "/" + name + ":"
}

// CheckCompose dit si un compose.yml reçu dans un ordre est exactement celui
// que RenderCompose écrirait pour ce projet, ce service et ces dossiers de
// données. L'agent le relit pour en tirer les valeurs, les rejuge en le
// rendant à nouveau, puis compare les octets : une ancre, une balise, un
// commentaire, une clé de plus (privileged, network_mode, cap_add, pid,
// volumes vers l'hôte…) ou un « $ » que Compose interpolerait le font refuser.
func CheckCompose(compose, project, serviceID string, dataDirs []string) error {
	if len(compose) > MaxComposeBytes || strings.ContainsRune(compose, '$') {
		return ErrComposeNotOurs
	}
	var read struct {
		Services yaml.Node `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(compose), &read); err != nil || read.Services.Kind != yaml.MappingNode {
		return ErrComposeNotOurs
	}
	pairs := read.Services.Content
	units := make([]ComposeUnit, 0, len(pairs)/2)
	for index := 0; index+1 < len(pairs); index += 2 {
		unit, err := composeUnitOf(pairs[index], pairs[index+1])
		if err != nil {
			return err
		}
		units = append(units, unit)
	}
	rendered, renderedDirs, err := RenderCompose(project, serviceID, units)
	if err != nil || string(rendered) != compose || !slices.Equal(renderedDirs, dataDirs) {
		return ErrComposeNotOurs
	}
	return nil
}

// composeUnitOf relit une unité : l'image, les ports, le montage, les
// variables, les ports internes, les noms des unités attendues, le
// contrôle de santé et la place sur un réseau du proxy. Le reste (restart,
// env_file, labels, la condition d'une dépendance, le nom d'un réseau,
// extra_hosts, les réseaux du fichier) se réécrit à l'identique ou fait
// échouer la comparaison.
func composeUnitOf(key, value *yaml.Node) (ComposeUnit, error) {
	var read struct {
		Image       string                `yaml:"image"`
		Ports       []string              `yaml:"ports"`
		Expose      []string              `yaml:"expose"`
		Volumes     []string              `yaml:"volumes"`
		Environment map[string]string     `yaml:"environment"`
		DependsOn   map[string]dependency `yaml:"depends_on"`
		Healthcheck *healthcheck          `yaml:"healthcheck"`
		Networks    yaml.Node             `yaml:"networks"`
	}
	if key.Kind != yaml.ScalarNode || value.Decode(&read) != nil || len(read.Volumes) > 1 {
		return ComposeUnit{}, ErrComposeNotOurs
	}
	unit := ComposeUnit{
		Name: key.Value, Image: read.Image, Ports: read.Ports, Expose: read.Expose, Env: read.Environment,
		DependsOn: slices.Sorted(maps.Keys(read.DependsOn)),
	}
	if !unit.readProxyNetwork(read.Networks) {
		return ComposeUnit{}, ErrComposeNotOurs
	}
	if read.Healthcheck != nil {
		health, isOurs := composeHealthOf(*read.Healthcheck)
		if !isOurs {
			return ComposeUnit{}, ErrComposeNotOurs
		}
		unit.Health = &health
	}
	if len(read.Volumes) == 1 {
		target, isData := strings.CutPrefix(read.Volumes[0], dataVolumePrefix(unit.Name))
		if !isData || target == "" {
			return ComposeUnit{}, ErrComposeNotOurs
		}
		unit.DataPath = target
	}
	return unit, nil
}

// readProxyNetwork relit les réseaux d'une unité : une liste de deux noms qui
// commence par default la fait rejoindre le réseau de son service, une carte
// d'un seul réseau donne l'adresse fixe du proxy. Les noms ne sont pas relus :
// le rendu les écrit depuis le service de l'ordre, la comparaison juge.
func (unit *ComposeUnit) readProxyNetwork(networks yaml.Node) bool {
	switch networks.Kind {
	case 0:
		return true
	case yaml.SequenceNode:
		var joined []string
		if networks.Decode(&joined) != nil || len(joined) != 2 || joined[0] != defaultNetwork {
			return false
		}
		unit.JoinProxy = true
		return true
	case yaml.MappingNode:
		var proxy map[string]fixedAddress
		if networks.Decode(&proxy) != nil || len(proxy) != 1 {
			return false
		}
		for _, address := range proxy {
			unit.ProxyAddress = address.IPv4Address
		}
		return unit.ProxyAddress != ""
	}
	return false
}

// composeHealthOf relit un contrôle de santé : « CMD » d'abord, des durées
// en secondes entières. Les bornes se rejugent au rendu.
func composeHealthOf(read healthcheck) (ComposeHealth, bool) {
	if len(read.Test) == 0 || read.Test[0] != healthTestCommand {
		return ComposeHealth{}, false
	}
	interval, intervalRead := secondsOf(read.Interval)
	timeout, timeoutRead := secondsOf(read.Timeout)
	startPeriod, startPeriodRead := secondsOf(read.StartPeriod)
	health := ComposeHealth{
		Test: read.Test[1:], IntervalSeconds: interval, TimeoutSeconds: timeout,
		Retries: read.Retries, StartPeriodSeconds: startPeriod,
	}
	return health, intervalRead && timeoutRead && startPeriodRead
}
