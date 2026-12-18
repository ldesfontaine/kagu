package manifest

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Annotations sont les commentaires de l'export, dans la langue de
// l'interface. L'appelant les tire du catalogue : le paquet n'en importe pas.
type Annotations struct {
	// En tête du fichier ; une ligne par ligne du texte, sans le « # ».
	Header string
	// Au-dessus d'un service que l'export propose : il vient de conteneurs
	// non déclarés, l'opérateur le relit avant d'appliquer.
	Proposed string
}

// Encode écrit le fichier en version 2, dans l'ordre des listes de file :
// les services rangés sous leur environnement, les non rangés à la racine.
// Les mêmes entrées donnent les mêmes octets : ni date, ni ordre de table.
func Encode(file File, annotations Annotations) ([]byte, error) {
	return encode(file, annotations, ExportOptions{})
}

// encode est Encode avec les choix de l'export (options).
func encode(file File, annotations Annotations, options ExportOptions) ([]byte, error) {
	root := block()
	root.HeadComment = annotations.Header
	root.add("version", number(Version))
	root.add("machines", sequence(machineNodes(file.Machines)))
	root.add("projects", sequence(projectNodes(file.Projects, annotations, options)))
	root.add("services", sequence(serviceNodes(file.Services, annotations, options)))
	root.add("probes", sequence(probeNodes(file.Probes)))
	root.add("heartbeats", sequence(heartbeatNodes(file.Heartbeats)))
	root.add("ignored", sequence(ignoredNodes(file.Ignored)))

	var output bytes.Buffer
	encoder := yaml.NewEncoder(&output)
	encoder.SetIndent(2)
	if err := encoder.Encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root.Node}}); err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	return output.Bytes(), nil
}

// --- Les noeuds ---

// mapping range les clés d'un bloc dans l'ordre où on les ajoute : c'est ce
// qui rend l'écriture déterministe.
type mapping struct {
	*yaml.Node
}

func block() mapping {
	return mapping{&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}}
}

func (m mapping) add(key string, value *yaml.Node) {
	m.Content = append(m.Content, text(key), value)
}

func (m mapping) addText(key, value string) {
	if value != "" {
		m.add(key, text(value))
	}
}

// text est toujours une chaîne : l'encodeur guillemette ce qui ne resterait
// pas une chaîne une fois relu (« 16.4 », « true », « 1 »). Il ne connaît pas
// les pièges de YAML 1.1 ni la clé de fusion, que d'autres lecteurs prennent
// pour un booléen, un nombre ou une fusion : on les guillemette ici.
func text(value string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	if value == "<<" || isOldBool(value) || isBase60Float(value) {
		node.Style = yaml.DoubleQuotedStyle
	}
	return node
}

// isOldBool et isBase60Float sont recopiées de go.yaml.in/yaml/v3 (encode.go,
// fonctions du même nom), qui s'en sert pour guillemeter une chaîne quand on
// lui donne une valeur Go mais pas quand on lui donne un yaml.Node. À revoir
// à chaque montée de la bibliothèque.
func isOldBool(s string) bool {
	switch s {
	case "y", "Y", "yes", "Yes", "YES", "on", "On", "ON",
		"n", "N", "no", "No", "NO", "off", "Off", "OFF":
		return true
	}
	return false
}

// De http://yaml.org/type/float.html, comme dans la bibliothèque.
var base60float = regexp.MustCompile(`^[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+(?:\.[0-9_]*)?$`)

func isBase60Float(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	if !(c == '+' || c == '-' || c >= '0' && c <= '9') || strings.IndexByte(s, ':') < 0 {
		return false
	}
	return base60float.MatchString(s)
}

// quoted force les guillemets : une version ou un port a l'air d'un nombre,
// et celui qui édite « 3.1.2 » en « 3.2 » en ferait un décimal.
func quoted(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Style: yaml.DoubleQuotedStyle}
}

func number(value int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(value)}
}

func yamlBool(value bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(value)}
}

func sequence(items []*yaml.Node) *yaml.Node {
	node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items}
	if len(items) == 0 {
		node.Style = yaml.FlowStyle
	}
	return node
}

// shortList écrit une liste courte sur une ligne : [proxy, tls].
func shortList(values []string, scalar func(string) *yaml.Node) *yaml.Node {
	items := make([]*yaml.Node, 0, len(values))
	for _, value := range values {
		items = append(items, scalar(value))
	}
	node := sequence(items)
	node.Style = yaml.FlowStyle
	return node
}

func machineNodes(machines []Machine) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(machines))
	for _, item := range machines {
		entry := block()
		entry.add("name", text(item.Name))
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

func projectNodes(projects []Project, annotations Annotations, options ExportOptions) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(projects))
	for _, item := range projects {
		entry := block()
		entry.addText("id", item.ID)
		entry.add("name", text(item.Name))
		entry.addText("title", item.Title)
		entry.add("environments", sequence(environmentNodes(item.Environments, annotations, options)))
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

func environmentNodes(environments []Environment, annotations Annotations, options ExportOptions) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(environments))
	for _, item := range environments {
		entry := block()
		entry.addText("id", item.ID)
		entry.add("name", text(item.Name))
		entry.add("services", sequence(serviceNodes(item.Services, annotations, options)))
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

// serviceNodes n'écrit jamais Projects : la version 2 range un service par
// l'environnement qui le porte.
func serviceNodes(services []Service, annotations Annotations, options ExportOptions) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(services))
	for _, item := range services {
		entry := block()
		if item.Proposed {
			entry.HeadComment = annotations.Proposed
		}
		entry.addText("id", item.ID)
		entry.add("machine", text(item.Machine))
		entry.add("name", text(item.Name))
		entry.addText("title", item.Title)
		entry.add("nature", text(string(item.Nature)))
		entry.addText("category", string(item.Category))
		entry.add("origin", text(string(item.Origin)))
		entry.addText("compose_project", item.ComposeProject)
		entry.addText("public_url", item.PublicURL)
		if len(item.Addresses) > 0 {
			entry.add("addresses", sequence(addressNodes(item.Addresses)))
		}
		if len(item.Provides) > 0 {
			provides := make([]string, 0, len(item.Provides))
			for _, capability := range item.Provides {
				provides = append(provides, string(capability))
			}
			entry.add("provides", shortList(provides, text))
		}
		if len(item.Variables) > 0 {
			entry.add("variables", sequence(variableNodes(item.Variables)))
		}
		if item.FirstStart != nil && !options.WithoutThirdPartyText {
			entry.add("first_start", firstStartNode(*item.FirstStart))
		}
		if len(item.Units) > 0 {
			entry.add("units", sequence(unitNodes(item.Units, annotations, options)))
		}
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

func addressNodes(addresses []Address) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(addresses))
	for _, address := range addresses {
		entry := block()
		entry.add("host", text(address.Host))
		entry.add("path", text(address.Path))
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

func unitNodes(units []Unit, annotations Annotations, options ExportOptions) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(units))
	for _, item := range units {
		entry := block()
		entry.add("name", text(item.Name))
		entry.addText("image", item.Image)
		if item.Version != "" {
			entry.add("version", quoted(item.Version))
		}
		entry.addText("digest", item.Digest)
		entry.addText("container_name", item.ContainerName)
		entry.addText("systemd_unit", item.SystemdUnit)
		if len(item.Ports) > 0 {
			entry.add("ports", shortList(item.Ports, quoted))
		}
		if len(item.DataMounts) > 0 {
			entry.add("data", sequence(dataMountNodes(item.DataMounts)))
		}
		if len(item.Env) > 0 && !options.WithoutThirdPartyText {
			entry.add("env", environmentNode(item.Env))
		}
		if len(item.EnvHelp) > 0 && !options.WithoutThirdPartyText {
			entry.add("env_help", environmentNode(item.EnvHelp))
		}
		if len(item.Expose) > 0 {
			entry.add("expose", shortList(item.Expose, quoted))
		}
		if len(item.DependsOn) > 0 {
			entry.add("depends_on", shortList(item.DependsOn, text))
		}
		if item.Health != nil {
			entry.add("health", healthNode(*item.Health))
		}
		if len(item.Command) > 0 && !options.WithoutThirdPartyText {
			entry.add("command", shortList(item.Command, quoted))
		}
		if len(item.Entrypoint) > 0 && !options.WithoutThirdPartyText {
			entry.add("entrypoint", shortList(item.Entrypoint, quoted))
		}
		if item.MemoryLimitMB > 0 {
			entry.add("memory_limit_mb", number(item.MemoryLimitMB))
		}
		if len(item.Files) > 0 {
			entry.add("files", sequence(fileNodes(item.Files, options)))
		}
		entry.addText("conf_dir", item.ConfDir)
		if len(item.PreDeploy) > 0 && !options.WithoutThirdPartyText {
			entry.add("pre_deploy", sequence(commandNodes(item.PreDeploy)))
		}
		if item.MigratesOnStart {
			entry.add("migrates_on_start", yamlBool(true))
		}
		entry.addText("updates", string(item.Updates))
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

// commandNodes écrit une commande par ligne, ses arguments en liste courte.
func commandNodes(commands [][]string) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(commands))
	for _, command := range commands {
		nodes = append(nodes, shortList(command, quoted))
	}
	return nodes
}

// firstStartNode écrit {unit: app, command: [...]} sur une ligne.
func firstStartNode(first agentwire.UnitCommand) *yaml.Node {
	entry := block()
	entry.Style = yaml.FlowStyle
	entry.add("unit", text(first.Unit))
	entry.add("command", shortList(first.Command, quoted))
	return entry.Node
}

func dataMountNodes(mounts []directory.DataMount) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(mounts))
	for _, mount := range mounts {
		entry := block()
		entry.add("name", text(mount.Name))
		entry.add("path", text(mount.Path))
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

// variableNodes écrit le nom et ce qu'on sait d'une variable, jamais une
// valeur ni la source. Le générateur et la longueur ne vont qu'avec une
// tirée ; « required » ne s'écrit que vrai, comme les booléens d'une sonde.
func variableNodes(variables []directory.Variable) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(variables))
	for _, variable := range variables {
		entry := block()
		entry.add("name", text(variable.Name))
		entry.add("birth", text(string(variable.Birth)))
		if variable.Birth == directory.BirthGenerated {
			entry.add("generator", text(string(variable.Generator)))
			entry.add("length", number(variable.Length))
		}
		if len(variable.Aliases) > 0 {
			entry.add("aliases", shortList(variable.Aliases, text))
		}
		if variable.Required {
			entry.add("required", yamlBool(true))
		}
		entry.addText("help", variable.Help)
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

// fileNodes écrit chaque fichier par nom, chemin (absent sous conf_dir) et
// contenu, jamais l'empreinte, que l'annuaire pose. Sans le contenu quand
// l'export le retire (options.WithoutThirdPartyText).
func fileNodes(files []directory.FileDefinition, options ExportOptions) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(files))
	for _, file := range files {
		entry := block()
		entry.add("name", text(file.Name))
		entry.addText("path", file.Path)
		if !options.WithoutThirdPartyText {
			entry.add("content", contentNode(file.Content))
		}
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

// contentNode écrit un contenu de plusieurs lignes en bloc littéral « | »,
// lisible et éditable ; l'encodeur le met entre guillemets quand le bloc ne
// le redonnerait pas tel quel (espace en fin de ligne, caractère de
// contrôle). Une autre fin de ligne que « \n » s'écrit échappée entre
// guillemets doubles : la bibliothèque coupe la ligne à U+2028 et U+2029,
// et un lecteur YAML 1.2 relirait l'indentation qui suit comme du contenu.
func contentNode(content string) *yaml.Node {
	if strings.ContainsAny(content, "\r\u0085\u2028\u2029") {
		return quoted(content)
	}
	node := text(content)
	if strings.Contains(content, "\n") {
		node.Style = yaml.LiteralStyle
	}
	return node
}

// environmentNode écrit les variables par nom, valeurs guillemetées : « 8080 »
// et « true » restent du texte.
func environmentNode(variables map[string]string) *yaml.Node {
	entry := block()
	for _, name := range slices.Sorted(maps.Keys(variables)) {
		entry.add(name, quoted(variables[name]))
	}
	return entry.Node
}

func healthNode(health agentwire.ComposeHealth) *yaml.Node {
	entry := block()
	entry.add("test", shortList(health.Test, text))
	entry.add("interval", number(health.IntervalSeconds))
	entry.add("timeout", number(health.TimeoutSeconds))
	entry.add("retries", number(health.Retries))
	entry.add("start_period", number(health.StartPeriodSeconds))
	return entry.Node
}

// probeNodes écrit tout champ dont le défaut n'est pas vide, défauts
// compris : un défaut qui change dans le code ne change pas un fichier
// versionné. Les champs HTTP ne vont qu'avec http, « tls » qu'avec tcp.
func probeNodes(probes []Probe) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(probes))
	for _, item := range probes {
		entry := block()
		entry.addText("id", item.ID)
		entry.add("name", text(item.Name))
		entry.addText("runner", item.Runner)
		entry.addText("service", item.Service)
		entry.add("kind", text(string(item.Kind)))
		entry.add("target", text(item.Target))
		entry.add("interval", text(shape.FormatDuration(item.Interval)))
		entry.add("timeout", text(shape.FormatDuration(item.Timeout)))
		entry.add("failure_threshold", number(item.FailureThreshold))
		entry.add("recovery_threshold", number(item.RecoveryThreshold))
		if item.Kind == probe.KindHTTP {
			entry.addText("method", item.Method)
			entry.addText("expected_status", item.ExpectedStatus)
			entry.addText("expected_body", item.ExpectedBody)
			if item.FollowRedirects {
				entry.add("follow_redirects", yamlBool(true))
			}
		}
		if item.Kind == probe.KindTCP && item.TLS {
			entry.add("tls", yamlBool(true))
		}
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

// heartbeatNodes ne porte jamais le jeton : la tâche n'a que le marqueur.
func heartbeatNodes(heartbeats []Heartbeat) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(heartbeats))
	for _, item := range heartbeats {
		entry := block()
		entry.addText("id", item.ID)
		entry.add("name", text(item.Name))
		entry.addText("machine", item.Machine)
		entry.add("every", text(shape.FormatDuration(item.Every)))
		entry.add("grace", text(shape.FormatDuration(item.Grace)))
		secret := block()
		secret.Style = yaml.FlowStyle
		secret.add("secret", text(SecretKept))
		entry.add("token", secret.Node)
		nodes = append(nodes, entry.Node)
	}
	return nodes
}

func ignoredNodes(keys []IgnoredKey) []*yaml.Node {
	nodes := make([]*yaml.Node, 0, len(keys))
	for _, item := range keys {
		entry := block()
		entry.add("machine", text(item.Machine))
		entry.add(string(item.Kind), text(item.Value))
		nodes = append(nodes, entry.Node)
	}
	return nodes
}
