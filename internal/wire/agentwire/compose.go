package agentwire

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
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
// l'hôte, ni montage hors de data/, même si l'ordre est signé.

// ComposeUnit est ce qu'une unité donne au fichier : son nom (celui du service
// Compose), l'image épinglée (image:version, puis @sha256:… s'il y a une
// empreinte), ses ports et, facultatifs, ses dossiers de données, sa
// commande, sa limite de mémoire, ses variables, ses ports internes, les
// unités qu'elle attend, son contrôle de santé et sa place sur les réseaux
// du proxy.
type ComposeUnit struct {
	Name  string
	Image string
	Ports []string
	// DataMounts : dans l'ordre de l'annuaire ; chaque Dir y est figé à
	// l'ajout du dossier (R-VIE-7), le rendu l'écrit tel quel.
	DataMounts []ComposeMount
	// Command et Entrypoint : des listes d'arguments, jamais un texte que
	// le shell lirait.
	Command    []string
	Entrypoint []string
	// MemoryLimitMB : en Mio ; 0, aucune limite.
	MemoryLimitMB int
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
	// ProxySeat : l'unité est le proxy de la machine, seule sur kagu-proxy, à
	// l'adresse fixe, avec host-gateway (R-D5-15). Le serveur ne la pose que
	// sur l'unité « proxy » du service du socle qui fournit le proxy ; l'agent
	// la rejuge sur ce qu'il tient lui-même.
	ProxySeat bool
	// Files : les fichiers déclarés, dans l'ordre de l'annuaire, montés en
	// lecture seule après les données ; avec ConfDir, conf/<unité> entier
	// s'y monte (D4).
	Files   []ComposeFile
	ConfDir string
}

// ComposeMount est un dossier de données : ./data/<Dir> monté sur Path.
type ComposeMount struct {
	Dir  string `json:"dir"`
	Path string `json:"path"`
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
	ErrComposeDataPath  = errors.New("data path is not a clean absolute path, or is mounted twice")
	ErrComposeDataDir   = errors.New("data dir is not one folder under data, or lands on another one")
	ErrComposeTooLarge  = errors.New("compose file is larger than an order carries")
	// ErrComposeProxySeat : la place du proxy sur une autre unité que
	// « proxy », deux fois, ou avec le réseau d'un service.
	ErrComposeProxySeat = errors.New("proxy seat is held by the proxy unit alone, once")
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
	ErrComposeCommand   = errors.New("command or entrypoint is not a short list of one-line arguments")
	// La borne de la machine se juge au serveur (directory.CheckMemoryLimit).
	ErrComposeMemoryLimit = errors.New("memory limit is out of its bounds")
)

var (
	serviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	// Une référence épinglée : un nom (registre et port compris), un tag, puis
	// l'empreinte s'il y en a une. Ni espace, ni « $ » (Compose interpolerait
	// l'.env dans le nom de l'image), ni « { », « # », guillemet ou retour.
	composeImagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:-]{0,511}:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}(@sha256:[0-9a-f]{64})?$`)
	// Les minuscules sont admises : Ghost lit « url ».
	composeEnvKeyPattern = regexp.MustCompile(`^` + envKeyText + `$`)
)

// envKeyText : le motif d'un nom de variable, sans ancre ; un fichier
// déclaré cite une variable sous ce nom (FileRefs).
const envKeyText = `[A-Za-z_][A-Za-z0-9_]{0,63}`

const (
	composeRestart = "unless-stopped"
	// Les quatre réglages fixes de toute unité (R-D1-13) : jamais déclarés.
	// Seul NET_RAW part : « ALL » empêcherait les images qui changent
	// d'utilisateur au démarrage (SETUID, SETGID, CHOWN).
	composeDroppedCapability = "NET_RAW"
	composeSecurityOption    = "no-new-privileges:true"
	composePidsLimit         = 1024
	composeLogDriver         = "local"
	composeLogMaxSize        = "10m"
	composeLogMaxFile        = "3"
	composeDataRoot          = "data"
	maxComposePorts          = 64
	// MaxComposeUnits : les unités d'un service (directory.MaxUnits), et
	// celles qu'un rapport de déploiement nomme au plus.
	MaxComposeUnits = 32
	// MaxDataMounts : les dossiers de données d'une unité (D1 §5).
	MaxDataMounts = 8
	// Les bornes de mem_limit, en Mio : 16 Mio à 1 Tio.
	MinMemoryLimitMB = 16
	MaxMemoryLimitMB = 1 << 20
	// MaxComposeEnv et MaxComposeText : 64 variables, et 256 octets pour une
	// valeur ou un argument du contrôle de santé.
	MaxComposeEnv  = 64
	MaxComposeText = 256
	// Les arguments d'une commande, d'un entrypoint ou d'un test de santé.
	maxComposeArguments = 16
	// Les bornes du contrôle de santé, en secondes (D1 §5).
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
	// Le réseau du projet, que toute unité garde à côté de celui du proxy.
	defaultNetwork = "default"
)

// IsServiceID : l'identifiant d'un service tel qu'un ordre le porte ; il
// nomme aussi un fichier (la route du service), sans point ni barre.
func IsServiceID(id string) bool {
	return serviceIDPattern.MatchString(id)
}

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
	return shape.CleanDataPath(target)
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
	return isArgumentText(text) && !strings.ContainsRune(text, '$')
}

// isArgumentText : 256 octets au plus d'UTF-8, sans retour ni caractère de
// contrôle (l'octet nul compris).
func isArgumentText(text string) bool {
	if len(text) > MaxComposeText || !utf8.ValidString(text) {
		return false
	}
	return !strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// IsComposeArguments : une commande, un entrypoint ou un test de santé ;
// 16 arguments au plus, chacun non vide et jugé par IsComposeText.
func IsComposeArguments(arguments []string) bool {
	if len(arguments) > maxComposeArguments {
		return false
	}
	for _, argument := range arguments {
		if argument == "" || !IsComposeText(argument) {
			return false
		}
	}
	return true
}

// IsComposeMemoryLimit : 0 (aucune limite), ou de 16 Mio à 1 Tio.
func IsComposeMemoryLimit(megabytes int) bool {
	return megabytes == 0 || (megabytes >= MinMemoryLimitMB && megabytes <= MaxMemoryLimitMB)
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

// IsComposeDependsOnAcyclic : vrai quand les dépendances (unité -> unités
// qu'elle attend) ne forment aucune boucle. Seul juge du cycle : l'annuaire et
// le rendu l'appellent, aucun n'a de parcours propre.
func IsComposeDependsOnAcyclic(graph map[string][]string) bool {
	const (
		visiting = 1
		done     = 2
	)
	state := make(map[string]int, len(graph))
	var acyclicFrom func(node string) bool
	acyclicFrom = func(node string) bool {
		switch state[node] {
		case visiting:
			return false
		case done:
			return true
		}
		state[node] = visiting
		for _, target := range graph[node] {
			if !acyclicFrom(target) {
				return false
			}
		}
		state[node] = done
		return true
	}
	for node := range graph {
		if !acyclicFrom(node) {
			return false
		}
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
	if len(h.Test) == 0 || !IsComposeArguments(h.Test) {
		return false
	}
	if slices.Contains([]string{healthTestCommand, "CMD-SHELL", "NONE"}, h.Test[0]) {
		return false
	}
	return h.IntervalSeconds >= minHealthInterval && h.IntervalSeconds <= maxHealthInterval &&
		h.TimeoutSeconds >= minHealthTimeout && h.TimeoutSeconds <= maxHealthTimeout &&
		h.Retries >= minHealthRetries && h.Retries <= maxHealthRetries &&
		h.StartPeriodSeconds >= 0 && h.StartPeriodSeconds <= maxHealthStartPeriod
}

// EnvFileName : l'.env d'un service, dans son dossier : Compose le lit,
// l'agent l'écrit depuis le secret d'un ordre.
const EnvFileName = ".env"

// ProxyNetworkOf : le réseau que ce service, et lui seul, partage avec le
// proxy (R-ADR-9). L'agent le crée sous ce nom, interne, sur la plage que
// l'ordre porte (ProxySubnet).
func ProxyNetworkOf(serviceID string) string {
	return brand.ProxyNetwork + "-" + serviceID
}

// La place du proxy (R-D5-15, R-D5-18) : kagu-proxy est le réseau du proxy
// seul. Plage fixe, passerelle en .1, proxy en .2 ; la plage dynamique
// (ip_range) n'atteint pas .2, aucun autre conteneur ne peut le recevoir,
// même proxy arrêté.
const (
	ProxySeatUnit    = "proxy"
	ProxySeatSubnet  = "172.31.255.0/24"
	ProxySeatGateway = "172.31.255.1"
	ProxySeatAddress = "172.31.255.2"
	ProxySeatRange   = "172.31.255.128/25"
	// host-gateway fait pointer ce nom sur docker0, quel que soit le réseau
	// du conteneur : c'est par lui que le proxy joint serve.
	ProxySeatHostName = "host.docker.internal"
	proxySeatHost     = ProxySeatHostName + ":host-gateway"
)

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

// Une unité sans champ nouveau rend les octets d'avant T06-08 (R-D1-5), plus
// les quatre réglages fixes : chaque champ facultatif est omis quand il est vide. Les cartes s'écrivent
// triées par l'encodeur.
type composeService struct {
	Image       string                `yaml:"image"`
	Restart     string                `yaml:"restart"`
	CapDrop     []string              `yaml:"cap_drop"`
	SecurityOpt []quotedText          `yaml:"security_opt"`
	PidsLimit   int                   `yaml:"pids_limit"`
	Logging     logging               `yaml:"logging"`
	Entrypoint  []quotedText          `yaml:"entrypoint,omitempty"`
	Command     []quotedText          `yaml:"command,omitempty"`
	Ports       []quotedText          `yaml:"ports,omitempty"`
	Expose      []quotedText          `yaml:"expose,omitempty"`
	Volumes     []string              `yaml:"volumes,omitempty"`
	EnvFile     []envFile             `yaml:"env_file"`
	Environment map[string]quotedText `yaml:"environment,omitempty"`
	DependsOn   map[string]dependency `yaml:"depends_on,omitempty"`
	Healthcheck *healthcheck          `yaml:"healthcheck,omitempty"`
	ExtraHosts  []quotedText          `yaml:"extra_hosts,omitempty"`
	Networks    *unitNetworks         `yaml:"networks,omitempty"`
	MemLimit    string                `yaml:"mem_limit,omitempty"`
	Labels      map[string]string     `yaml:"labels"`
}

// logging : le pilote local borne le disque ; max-size avant max-file, d'où
// des structures et non des cartes, que l'encodeur trierait.
type logging struct {
	Driver  string         `yaml:"driver"`
	Options loggingOptions `yaml:"options"`
}

type loggingOptions struct {
	MaxSize quotedText `yaml:"max-size"`
	MaxFile quotedText `yaml:"max-file"`
}

// unitNetworks : le réseau du proxy qu'une unité rejoint, écrit comme la
// liste [default, ce réseau] ; la place du proxy s'écrit en carte, avec son
// adresse fixe, et sans default : kagu-proxy est sa seule route.
type unitNetworks struct {
	proxyNetwork string
	seat         bool
}

type seatNetwork struct {
	Address string `yaml:"ipv4_address"`
}

func (n unitNetworks) MarshalYAML() (any, error) {
	if n.seat {
		return map[string]seatNetwork{n.proxyNetwork: {Address: ProxySeatAddress}}, nil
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

// RenderCompose écrit le compose.yml d'un projet, et rend ses dossiers de
// données, sous data/, dans l'ordre des unités puis de leurs montages.
// Chaque valeur est jugée avant d'être
// écrite, puis encodée par l'encodeur YAML : aucune ne peut ajouter une clé.
// Mêmes valeurs, même fichier, octet pour octet.
func RenderCompose(project, serviceID string, units []ComposeUnit) (compose []byte, dataDirs []string, err error) {
	if !IsComposeProject(project) {
		return nil, nil, ErrComposeProject
	}
	if !IsServiceID(serviceID) {
		return nil, nil, ErrComposeServiceID
	}
	if len(units) == 0 || len(units) > MaxComposeUnits {
		return nil, nil, ErrComposeUnits
	}
	// healthy : chaque unité du service, et si elle a un contrôle de santé.
	healthy := make(map[string]bool, len(units))
	dependencies := make(map[string][]string, len(units))
	for _, unit := range units {
		if _, seen := healthy[unit.Name]; seen {
			return nil, nil, ErrComposeUnitName
		}
		healthy[unit.Name] = unit.Health != nil
		dependencies[unit.Name] = unit.DependsOn
	}
	if !IsComposeDependsOnAcyclic(dependencies) {
		return nil, nil, ErrComposeDependsOn
	}
	dataDirs, err = dataDirsOf(units)
	if err != nil {
		return nil, nil, err
	}
	if !holdsOneProxySeat(units) {
		return nil, nil, ErrComposeProxySeat
	}
	file := composeFile{Name: project}
	for _, unit := range units {
		entry, err := composeServiceOf(serviceID, unit, healthy)
		if err != nil {
			return nil, nil, err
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
		Image:       unit.Image,
		Restart:     composeRestart,
		CapDrop:     []string{composeDroppedCapability},
		SecurityOpt: []quotedText{composeSecurityOption},
		PidsLimit:   composePidsLimit,
		Logging: logging{
			Driver:  composeLogDriver,
			Options: loggingOptions{MaxSize: composeLogMaxSize, MaxFile: composeLogMaxFile},
		},
		EnvFile: []envFile{{Path: EnvFileName, Required: false}},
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
	targets := make([]string, 0, len(unit.DataMounts))
	for _, mount := range unit.DataMounts {
		if !IsComposeDataPath(mount.Path) || slices.Contains(targets, mount.Path) {
			return composeService{}, ErrComposeDataPath
		}
		targets = append(targets, mount.Path)
		entry.Volumes = append(entry.Volumes, dataVolumePrefix(mount.Dir)+mount.Path)
	}
	if err := entry.addConfFiles(unit, targets); err != nil {
		return composeService{}, err
	}
	if err := entry.addNewFields(unit, healthy); err != nil {
		return composeService{}, err
	}
	entry.addProxyNetwork(serviceID, unit)
	if err := entry.addCommandAndMemory(unit); err != nil {
		return composeService{}, err
	}
	return entry, nil
}

// holdsOneProxySeat : au plus une unité du fichier tient la place du proxy,
// l'unité « proxy », qui ne rejoint aussi aucun réseau de service.
func holdsOneProxySeat(units []ComposeUnit) bool {
	seats := 0
	for _, unit := range units {
		if !unit.ProxySeat {
			continue
		}
		seats++
		if unit.Name != ProxySeatUnit || unit.JoinProxy {
			return false
		}
	}
	return seats <= 1
}

// addProxyNetwork place l'unité sur le réseau de son service (R-ADR-9), ou,
// pour le proxy, sur kagu-proxy à l'adresse fixe, avec host-gateway
// (R-D5-15).
func (entry *composeService) addProxyNetwork(serviceID string, unit ComposeUnit) {
	switch {
	case unit.ProxySeat:
		entry.Networks = &unitNetworks{proxyNetwork: brand.ProxyNetwork, seat: true}
		entry.ExtraHosts = []quotedText{proxySeatHost}
	case unit.JoinProxy:
		entry.Networks = &unitNetworks{proxyNetwork: ProxyNetworkOf(serviceID)}
	}
}

// declareExternal déclare au niveau du fichier un réseau qu'une unité
// rejoint ; default, celui du projet, ne se déclare pas.
func (file *composeFile) declareExternal(network string) {
	if file.Networks == nil {
		file.Networks = make(map[string]externalNetwork, 1)
	}
	file.Networks[network] = externalNetwork{External: true}
}

// dataDirsOf juge les dossiers de données du fichier (R-D1-4) : chacun un
// nom sous data/, huit par unité, jamais deux fois, jamais le nom d'une
// autre unité du service, où tomberait son premier dossier.
func dataDirsOf(units []ComposeUnit) ([]string, error) {
	names := make([]string, 0, len(units))
	for _, unit := range units {
		names = append(names, unit.Name)
	}
	var dirs []string
	for _, unit := range units {
		if len(unit.DataMounts) > MaxDataMounts {
			return nil, ErrComposeDataDir
		}
		for _, mount := range unit.DataMounts {
			if !IsDataDirName(mount.Dir) || !IsDataDirFree(mount.Dir, unit.Name, names, dirs) {
				return nil, ErrComposeDataDir
			}
			dirs = append(dirs, mount.Dir)
		}
	}
	return dirs, nil
}

// IsDataDirFree : dir, un dossier de l'unité owner, n'est aucun des dossiers
// déjà pris du service (taken), ni le nom d'une autre de ses unités (names),
// où tomberait le premier dossier de celle-ci (R-D1-4).
func IsDataDirFree(dir, owner string, names, taken []string) bool {
	if slices.Contains(taken, dir) {
		return false
	}
	return dir == owner || !slices.Contains(names, dir)
}

// addCommandAndMemory écrit command, entrypoint et mem_limit (T06-10),
// chacun jugé d'abord.
func (entry *composeService) addCommandAndMemory(unit ComposeUnit) error {
	if !IsComposeArguments(unit.Command) || !IsComposeArguments(unit.Entrypoint) {
		return ErrComposeCommand
	}
	for _, argument := range unit.Command {
		entry.Command = append(entry.Command, quotedText(argument))
	}
	for _, argument := range unit.Entrypoint {
		entry.Entrypoint = append(entry.Entrypoint, quotedText(argument))
	}
	if !IsComposeMemoryLimit(unit.MemoryLimitMB) {
		return ErrComposeMemoryLimit
	}
	if unit.MemoryLimitMB > 0 {
		entry.MemLimit = megabytesText(unit.MemoryLimitMB)
	}
	return nil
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

// megabytesText écrit une limite de mémoire comme Compose la lit, « 512m ».
func megabytesText(megabytes int) string {
	return strconv.Itoa(megabytes) + "m"
}

// megabytesOf relit une limite que megabytesText a écrite.
func megabytesOf(text string) (int, bool) {
	digits, found := strings.CutSuffix(text, "m")
	megabytes, err := strconv.Atoi(digits)
	return megabytes, found && err == nil
}

// secondsOf relit une durée que secondsText a écrite ; toute autre forme est
// refusée.
func secondsOf(text string) (int, bool) {
	digits, found := strings.CutSuffix(text, "s")
	seconds, err := strconv.Atoi(digits)
	return seconds, found && err == nil
}

// dataVolumePrefix : le seul montage qu'un service porte, ./data/<dir>:, où
// dir est celui que l'annuaire a figé.
func dataVolumePrefix(dir string) string {
	return composeDataPrefix + dir + ":"
}

const composeDataPrefix = "./" + composeDataRoot + "/"

// DataDirPath rend le chemin d'un dossier de données dans le dossier du
// service, data/<dir> : celui que Compose monte.
func DataDirPath(dir string) string {
	return path.Join(composeDataRoot, dir)
}

// CheckCompose dit si un compose.yml reçu dans un ordre est exactement celui
// que RenderCompose écrirait pour ce projet, ce service, ces dossiers de
// données et ces fichiers déclarés : les montages conf/ sont exactement ceux
// de la liste, en lecture seule, et le label de chaque unité dit leurs
// contenus. L'agent le relit pour en tirer les valeurs, les rejuge en le
// rendant à nouveau, puis compare les octets : une ancre, une balise, un
// commentaire, une clé de plus (privileged, network_mode, cap_add, pid,
// volumes vers l'hôte…) ou un « $ » que Compose interpolerait le font refuser.
func CheckCompose(compose, project, serviceID string, dataDirs []string, files []OrderFile) error {
	services, err := readComposeServices(compose)
	if err != nil {
		return err
	}
	units, err := composeUnitsOf(services)
	if err != nil {
		return err
	}
	if !fillConfDigests(units, files) {
		return ErrComposeNotOurs
	}
	rendered, renderedDirs, err := RenderCompose(project, serviceID, units)
	if err != nil || string(rendered) != compose || !slices.Equal(renderedDirs, dataDirs) {
		return ErrComposeNotOurs
	}
	return nil
}

// readComposeServices lit les services d'un compose.yml reçu, sous les
// mêmes bornes que CheckCompose.
func readComposeServices(compose string) (yaml.Node, error) {
	var read struct {
		Services yaml.Node `yaml:"services"`
	}
	if len(compose) > MaxComposeBytes || strings.ContainsRune(compose, '$') {
		return yaml.Node{}, ErrComposeNotOurs
	}
	if err := yaml.Unmarshal([]byte(compose), &read); err != nil || read.Services.Kind != yaml.MappingNode {
		return yaml.Node{}, ErrComposeNotOurs
	}
	return read.Services, nil
}

// composeUnitsOf relit chaque unité du nœud « services ».
func composeUnitsOf(services yaml.Node) ([]ComposeUnit, error) {
	pairs := services.Content
	units := make([]ComposeUnit, 0, len(pairs)/2)
	for index := 0; index+1 < len(pairs); index += 2 {
		unit, err := composeUnitOf(pairs[index], pairs[index+1])
		if err != nil {
			return nil, err
		}
		units = append(units, unit)
	}
	return units, nil
}

// composeUnitsIn relit les unités d'un compose.yml reçu, dans l'ordre du
// fichier.
func composeUnitsIn(compose string) ([]ComposeUnit, error) {
	services, err := readComposeServices(compose)
	if err != nil {
		return nil, err
	}
	return composeUnitsOf(services)
}

// composeUnitNames rend les noms des unités d'un compose.yml reçu, dans
// l'ordre du fichier.
func composeUnitNames(compose string) ([]string, error) {
	units, err := composeUnitsIn(compose)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(units))
	for _, unit := range units {
		names = append(names, unit.Name)
	}
	return names, nil
}

// ProxySeatUnits rend les unités d'un compose.yml reçu qui réclament la place
// du proxy (la carte kagu-proxy). Le fichier le dit, il ne l'accorde pas :
// l'agent juge la place sur ce qu'il tient lui-même (R-D5-15).
func ProxySeatUnits(compose string) ([]string, error) {
	units, err := composeUnitsIn(compose)
	if err != nil {
		return nil, err
	}
	var claimants []string
	for _, unit := range units {
		if unit.ProxySeat {
			claimants = append(claimants, unit.Name)
		}
	}
	return claimants, nil
}

// composeUnitOf relit une unité : l'image, la commande, les ports, les
// montages des données et des fichiers, les variables, les ports internes, les noms des unités
// attendues, le contrôle de santé, la limite de mémoire et la place sur un
// réseau du proxy. Le reste (restart, env_file, labels, la condition d'une
// dépendance, le nom d'un réseau, extra_hosts, les réseaux du fichier) se
// réécrit à l'identique ou fait échouer la comparaison.
func composeUnitOf(key, value *yaml.Node) (ComposeUnit, error) {
	var read struct {
		Image       string                `yaml:"image"`
		Entrypoint  []string              `yaml:"entrypoint"`
		Command     []string              `yaml:"command"`
		Ports       []string              `yaml:"ports"`
		Expose      []string              `yaml:"expose"`
		Volumes     []string              `yaml:"volumes"`
		Environment map[string]string     `yaml:"environment"`
		DependsOn   map[string]dependency `yaml:"depends_on"`
		Healthcheck *healthcheck          `yaml:"healthcheck"`
		Networks    yaml.Node             `yaml:"networks"`
		MemLimit    *string               `yaml:"mem_limit"`
	}
	if key.Kind != yaml.ScalarNode || value.Decode(&read) != nil || len(read.Volumes) > MaxDataMounts+MaxConfFiles {
		return ComposeUnit{}, ErrComposeNotOurs
	}
	unit := ComposeUnit{
		Name: key.Value, Image: read.Image, Command: read.Command, Entrypoint: read.Entrypoint,
		Ports: read.Ports, Expose: read.Expose, Env: read.Environment,
		DependsOn: slices.Sorted(maps.Keys(read.DependsOn)),
	}
	if !unit.readProxyNetwork(read.Networks) {
		return ComposeUnit{}, ErrComposeNotOurs
	}
	if read.MemLimit != nil {
		megabytes, isOurs := megabytesOf(*read.MemLimit)
		if !isOurs {
			return ComposeUnit{}, ErrComposeNotOurs
		}
		unit.MemoryLimitMB = megabytes
	}
	if read.Healthcheck != nil {
		health, isOurs := composeHealthOf(*read.Healthcheck)
		if !isOurs {
			return ComposeUnit{}, ErrComposeNotOurs
		}
		unit.Health = &health
	}
	for _, volume := range read.Volumes {
		if mount, isData := composeMountOf(volume); isData {
			unit.DataMounts = append(unit.DataMounts, mount)
			continue
		}
		if !unit.readConfMount(volume) {
			return ComposeUnit{}, ErrComposeNotOurs
		}
	}
	return unit, nil
}

// readProxyNetwork relit les réseaux d'une unité : une liste de deux noms qui
// commence par default la fait rejoindre le réseau de son service ; la carte
// de kagu-proxy réclame la place du proxy. Les noms
// ne sont pas relus : le rendu les écrit depuis le service de l'ordre, la
// comparaison juge. Toute autre carte est refusée.
func (unit *ComposeUnit) readProxyNetwork(networks yaml.Node) bool {
	switch networks.Kind {
	case 0:
		return true
	case yaml.MappingNode:
		// La carte de la place du proxy : l'adresse et extra_hosts ne sont pas
		// relus, le rendu les écrit, la comparaison juge.
		unit.ProxySeat = len(networks.Content) == 2 && networks.Content[0].Value == brand.ProxyNetwork
		return unit.ProxySeat
	case yaml.SequenceNode:
		var joined []string
		if networks.Decode(&joined) != nil || len(joined) != 2 || joined[0] != defaultNetwork {
			return false
		}
		unit.JoinProxy = true
		return true
	}
	return false
}

// composeMountOf relit un montage ./data/<dir>:<chemin> ; le dir et le
// chemin se rejugent au rendu, un « : » de trop rend un autre fichier.
func composeMountOf(volume string) (ComposeMount, bool) {
	rest, isData := strings.CutPrefix(volume, composeDataPrefix)
	dir, target, cut := strings.Cut(rest, ":")
	if !isData || !cut || dir == "" || target == "" {
		return ComposeMount{}, false
	}
	return ComposeMount{Dir: dir, Path: target}, true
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
