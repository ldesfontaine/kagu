package directory

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)

// Complete pose ce que l'opérateur n'a pas à dire : les espaces en trop
// sont retirés, les doublons de fournitures aussi, et le
// genre de chaque unité se déduit de l'origine du service.
func (d ServiceDefinition) Complete() ServiceDefinition {
	d.MachineID = strings.TrimSpace(d.MachineID)
	d.Name = strings.TrimSpace(d.Name)
	d.Title = strings.TrimSpace(d.Title)
	d.Category = Category(strings.TrimSpace(string(d.Category)))
	d.ComposeProject = strings.TrimSpace(d.ComposeProject)
	d.Provides = withoutDuplicates(d.Provides)
	d.EnvironmentID = strings.TrimSpace(d.EnvironmentID)
	d.FirstStart = completeFirstStart(d.FirstStart)
	units := make([]UnitDefinition, 0, len(d.Units))
	for _, unit := range d.Units {
		units = append(units, unit.complete(unitKindOf(d.Origin)))
	}
	d.Units = units
	variables := make([]Variable, 0, len(d.Variables))
	for _, variable := range d.Variables {
		variables = append(variables, variable.complete())
	}
	// Le store les relit par nom : l'ordre n'est pas une différence.
	slices.SortStableFunc(variables, func(a, b Variable) int { return strings.Compare(a.Name, b.Name) })
	d.Variables = variables
	return d
}

func (u UnitDefinition) complete(kind UnitKind) UnitDefinition {
	u.ID = strings.TrimSpace(u.ID)
	u.Name = strings.TrimSpace(u.Name)
	u.Kind = kind
	u.Image = strings.TrimSpace(u.Image)
	u.Version = strings.TrimSpace(u.Version)
	u.Digest = strings.TrimSpace(u.Digest)
	u.ContainerName = strings.TrimSpace(u.ContainerName)
	u.SystemdUnit = strings.TrimSpace(u.SystemdUnit)
	mounts := make([]DataMount, 0, len(u.DataMounts))
	for _, mount := range u.DataMounts {
		mounts = append(mounts, DataMount{Name: strings.TrimSpace(mount.Name), Path: strings.TrimSpace(mount.Path), Dir: mount.Dir})
	}
	u.DataMounts = mounts
	ports := make([]string, 0, len(u.Ports))
	for _, port := range u.Ports {
		ports = append(ports, strings.TrimSpace(port))
	}
	u.Ports = ports
	files := make([]FileDefinition, 0, len(u.Files))
	for _, file := range u.Files {
		files = append(files, FileDefinition{
			Name: strings.TrimSpace(file.Name), Path: strings.TrimSpace(file.Path),
			Content: file.Content, SHA256: agentwire.FileDigest([]byte(file.Content)), ReadSHA256: file.ReadSHA256,
		})
	}
	u.Files = files
	u.ConfDir = strings.TrimSpace(u.ConfDir)
	u.UpdatePolicy = container.UpdatePolicy(strings.TrimSpace(string(u.UpdatePolicy)))
	if u.UpdatePolicy == "" {
		u.UpdatePolicy = container.PolicyWatch
	}
	return u
}

// withoutDuplicates garde la première occurrence de chaque valeur, dans
// l'ordre donné ; les espaces autour d'une valeur sont retirés.
func withoutDuplicates[T ~string](values []T) []T {
	kept := make([]T, 0, len(values))
	for _, value := range values {
		value = T(strings.TrimSpace(string(value)))
		if !slices.Contains(kept, value) {
			kept = append(kept, value)
		}
	}
	return kept
}

// Validate rend l'erreur de la première règle violée, dans l'ordre où
// l'opérateur remplit le formulaire. d doit être complétée.
func (d ServiceDefinition) Validate() error {
	if d.MachineID == "" {
		return machine.ErrUnknown
	}
	if !shape.FolderName(d.Name) {
		return ErrNameInvalid
	}
	if utf8.RuneCountInString(d.Title) > MaxTitleLength {
		return ErrTitleInvalid
	}
	if !slices.Contains(Natures(), d.Nature) {
		return ErrNatureInvalid
	}
	if d.Category != "" && !slices.Contains(Categories(), d.Category) {
		return ErrCategoryInvalid
	}
	if !slices.Contains(Origins(), d.Origin) {
		return ErrOriginInvalid
	}
	if err := d.validateComposeProject(); err != nil {
		return err
	}
	if err := d.validateProvides(); err != nil {
		return err
	}
	if err := d.validateUnits(); err != nil {
		return err
	}
	return d.validateVariables()
}

// Le projet Compose est ce qui permet de retrouver le service parmi les
// conteneurs : sans objet pour un conteneur seul ou un binaire.
func (d ServiceDefinition) validateComposeProject() error {
	if d.Origin != OriginCompose {
		if d.ComposeProject != "" {
			return ErrComposeProjectInvalid
		}
		return nil
	}
	if !shape.FolderName(d.ComposeProject) {
		return ErrComposeProjectInvalid
	}
	return nil
}

func (d ServiceDefinition) validateProvides() error {
	for _, capability := range d.Provides {
		if !slices.Contains(Capabilities(), capability) {
			return ErrProvidesInvalid
		}
	}
	if len(d.Provides) > 0 && d.Nature != NatureInfra {
		return ErrProvidesNeedInfra
	}
	return nil
}

func (d ServiceDefinition) validateUnits() error {
	if len(d.Units) < 1 || len(d.Units) > MaxUnits {
		return ErrUnitsInvalid
	}
	names := make([]string, 0, len(d.Units))
	for _, unit := range d.Units {
		names = append(names, unit.Name)
	}
	seen := make(map[string]bool, len(d.Units))
	keys := make(map[string]bool, len(d.Units))
	for _, unit := range d.Units {
		// L'identifiant seul ne dit pas le nom d'avant : une unité qui en
		// porte un est jugée gardée, l'écriture rejuge (keptUnits).
		before := ""
		if unit.ID != "" {
			before = unit.Name
		}
		if err := CheckUnitName(unit.Name, before); err != nil {
			return err
		}
		if seen[unit.Name] {
			return ErrUnitNameTaken
		}
		seen[unit.Name] = true
		if err := unit.validate(d.Origin, names); err != nil {
			return err
		}
		for _, key := range []string{"container:" + unit.ContainerName, "systemd:" + unit.SystemdUnit} {
			if strings.HasSuffix(key, ":") {
				continue
			}
			if keys[key] {
				return ErrUnitKeyDuplicate
			}
			keys[key] = true
		}
	}
	if err := d.validateFileTotals(); err != nil {
		return err
	}
	if err := d.validateFirstStart(names); err != nil {
		return err
	}
	dependencies := make(map[string][]string, len(d.Units))
	for _, unit := range d.Units {
		dependencies[unit.Name] = unit.DependsOn
	}
	if !agentwire.IsComposeDependsOnAcyclic(dependencies) {
		return ErrDependsOnInvalid
	}
	return nil
}

// validate juge une unité ; units sont les noms des unités du service, que
// depends_on peut viser.
func (u UnitDefinition) validate(origin Origin, units []string) error {
	if err := validateImage(u.Image, unitKindOf(origin)); err != nil {
		return err
	}
	if err := validateVersion(u.Version); err != nil {
		return err
	}
	if u.Digest != "" && (unitKindOf(origin) == UnitBinary || !shape.Digest(u.Digest)) {
		return ErrDigestInvalid
	}
	if err := u.validateMatchKeys(origin); err != nil {
		return err
	}
	if err := validatePorts(u.Ports); err != nil {
		return err
	}
	if err := u.validateDataMounts(origin); err != nil {
		return err
	}
	if err := u.validateComposeFields(origin, units); err != nil {
		return err
	}
	if err := u.validateCommandAndMemory(origin); err != nil {
		return err
	}
	if err := u.validateFiles(origin); err != nil {
		return err
	}
	if err := u.validateCommands(origin); err != nil {
		return err
	}
	return u.validateUpdatePolicy(origin)
}

// Les deux marqueurs qu'une valeur d'env peut porter (D1 §5) : l'adresse du
// service et la plage du réseau qu'il partage avec le proxy. Le rendu les
// remplace ; tout autre « $ » est refusé, et le fichier n'en porte aucun.
const (
	MarkerAddress     = "${address}"
	MarkerProxySubnet = "${proxy_subnet}"
)

var envMarkers = strings.NewReplacer(MarkerAddress, "", MarkerProxySubnet, "")

// HasEnvMarker dit si une valeur d'env porte un marqueur à remplacer.
func HasEnvMarker(value string) bool {
	return envMarkers.Replace(value) != value
}

// CitesAddress dit si une unité cite ${address} dans son env : sans adresse, le
// rendu refuse ce service (deploy.env_marker_unknown).
func (d ServiceDefinition) CitesAddress() bool {
	for _, unit := range d.Units {
		for _, value := range unit.Env {
			if strings.Contains(value, MarkerAddress) {
				return true
			}
		}
	}
	return false
}

// Les quatre champs que le compose.yml rend se jugent par les bornes
// d'agentwire, celles que le rendu et l'agent rejugent ; un binaire n'en
// porte aucun.
func (u UnitDefinition) validateComposeFields(origin Origin, units []string) error {
	isBinary := unitKindOf(origin) == UnitBinary
	if (isBinary && len(u.Env) > 0) || !validEnv(u.Env) {
		return ErrEnvInvalid
	}
	if !validEnvHelp(u.EnvHelp, u.Env) {
		return ErrEnvHelpInvalid
	}
	if (isBinary && len(u.Expose) > 0) || len(u.Expose) > MaxPorts {
		return ErrExposeInvalid
	}
	for _, port := range u.Expose {
		if !agentwire.IsComposeExpose(port) {
			return ErrExposeInvalid
		}
	}
	if (isBinary && len(u.DependsOn) > 0) || !agentwire.IsComposeDependsOn(u.Name, u.DependsOn, units) {
		return ErrDependsOnInvalid
	}
	if u.Health != nil && (isBinary || !u.Health.IsValid()) {
		return ErrHealthInvalid
	}
	return nil
}

// validEnv : la déclaration est jugée comme le rendu la jugera, ses
// marqueurs ôtés ; la valeur tapée tient aussi dans sa borne.
func validEnv(env map[string]string) bool {
	rendered := make(map[string]string, len(env))
	for key, value := range env {
		if len(value) > agentwire.MaxComposeText {
			return false
		}
		rendered[key] = envMarkers.Replace(value)
	}
	return agentwire.IsComposeEnv(rendered)
}

// validEnvHelp : une aide n'existe que pour un réglage de la même unité, et
// se juge comme celle d'une variable secrète (isValidHelp).
func validEnvHelp(help, env map[string]string) bool {
	for name, text := range help {
		if _, declared := env[name]; !declared || text == "" || !isValidHelp(text) {
			return false
		}
	}
	return true
}

// secretNameParts sont les morceaux de nom qui disent un secret (R-SEC-8).
var secretNameParts = []string{"PASSWORD", "PASSWD", "SECRET", "KEY", "TOKEN"}

// EnvNameLooksSecret dit si le nom d'une variable sent le secret : il porte
// l'un des morceaux de secretNameParts, sans égard à la casse. Un nom n'est
// qu'un indice : la déclaration est acceptée, le plan signale.
func EnvNameLooksSecret(name string) bool {
	upper := strings.ToUpper(name)
	return slices.ContainsFunc(secretNameParts, func(part string) bool { return strings.Contains(upper, part) })
}

// Un binaire n'a pas d'image à interroger : sa seule politique est celle par
// défaut.
func (u UnitDefinition) validateUpdatePolicy(origin Origin) error {
	if !container.IsUpdatePolicy(u.UpdatePolicy) {
		return ErrUpdatePolicyInvalid
	}
	if unitKindOf(origin) == UnitBinary && u.UpdatePolicy != container.PolicyWatch {
		return ErrUpdatePolicyInvalid
	}
	return nil
}

// Une image porte son nom, la version et l'empreinte sont à côté : une
// référence qui les mêlerait ne se comparerait plus à ce que Docker montre.
func validateImage(image string, kind UnitKind) error {
	if kind == UnitBinary {
		if image != "" {
			return ErrImageInvalid
		}
		return nil
	}
	if image == "" || len(image) > MaxImageLength || strings.ContainsAny(image, " \t@") {
		return ErrImageInvalid
	}
	// Un « : » avant le dernier « / » est un port de registre, pas une version.
	if strings.Contains(image[strings.LastIndex(image, "/")+1:], ":") {
		return ErrImageInvalid
	}
	// L'écart lit l'image avec registry.Parse : une image qu'il refuse
	// (des majuscules, par exemple) serait « illisible » pour toujours.
	if _, err := registry.Parse(image); err != nil {
		return ErrImageInvalid
	}
	return nil
}

// CheckVersion juge une version qu'un geste exige (passer à un tag) : la
// forme d'un tag, jamais vide, jamais latest. Le déploiement l'appelle avant
// de rendre le compose ; l'annuaire, avant d'offrir et d'écrire.
func CheckVersion(version string) error {
	if version == "" {
		return ErrVersionInvalid
	}
	return validateVersion(version)
}

// CheckImage juge l'image qu'un geste fait prendre à une unité conteneur : sa
// version (CheckVersion) et son empreinte, vide ou de la forme sha256 que la
// déclaration admet.
func CheckImage(version, digest string) error {
	if err := CheckVersion(version); err != nil {
		return err
	}
	if digest != "" && !shape.Digest(digest) {
		return ErrDigestInvalid
	}
	return nil
}

// « latest » ne dit pas quelle version tourne : la déclaration ne
// permettrait plus de savoir si elle est à jour.
func validateVersion(version string) error {
	if version == "" {
		return nil
	}
	if !shape.Tag(version) {
		return ErrVersionInvalid
	}
	if strings.EqualFold(version, "latest") {
		return ErrVersionLatest
	}
	return nil
}

// La clé d'observation dépend de l'origine : le nom du conteneur pour un
// conteneur seul, l'unité systemd pour un binaire, rien pour Compose, où
// le nom de l'unité est celui du service dans le projet.
func (u UnitDefinition) validateMatchKeys(origin Origin) error {
	if origin == OriginContainer {
		if !containerNamePattern.MatchString(u.ContainerName) {
			return ErrContainerNameInvalid
		}
	} else if u.ContainerName != "" {
		return ErrContainerNameInvalid
	}
	if origin == OriginBinary {
		if !shape.SystemdUnit(u.SystemdUnit) {
			return ErrSystemdUnitInvalid
		}
	} else if u.SystemdUnit != "" {
		return ErrSystemdUnitInvalid
	}
	return nil
}

// Les dossiers de données sont ceux du conteneur : un binaire n'en monte
// pas. Huit au plus, chacun nommé une fois ; chaque chemin se juge comme le
// rendu le juge (agentwire.IsComposeDataPath : « . », « .. » et « / »
// refusés), une seule fois dans l'unité.
func (u UnitDefinition) validateDataMounts(origin Origin) error {
	if len(u.DataMounts) == 0 {
		return nil
	}
	if unitKindOf(origin) == UnitBinary {
		return ErrDataPathInvalid
	}
	if len(u.DataMounts) > agentwire.MaxDataMounts {
		return ErrDataMountInvalid
	}
	names := make([]string, 0, len(u.DataMounts))
	targets := make([]string, 0, len(u.DataMounts))
	for _, mount := range u.DataMounts {
		if !shape.FolderName(mount.Name) || slices.Contains(names, mount.Name) {
			return ErrDataMountInvalid
		}
		if !agentwire.IsComposeDataPath(mount.Path) || slices.Contains(targets, mount.Path) {
			return ErrDataPathInvalid
		}
		names = append(names, mount.Name)
		targets = append(targets, mount.Path)
	}
	return nil
}

// command, entrypoint et la limite de mémoire se jugent par les bornes
// d'agentwire ; la mémoire de la machine se juge au déploiement
// (CheckMemoryLimit). Un binaire n'en porte aucun.
func (u UnitDefinition) validateCommandAndMemory(origin Origin) error {
	isBinary := unitKindOf(origin) == UnitBinary
	if isBinary && (len(u.Command) > 0 || len(u.Entrypoint) > 0) {
		return ErrCommandInvalid
	}
	if !agentwire.IsComposeArguments(u.Command) || !agentwire.IsComposeArguments(u.Entrypoint) {
		return ErrCommandInvalid
	}
	if (isBinary && u.MemoryLimitMB != 0) || !agentwire.IsComposeMemoryLimit(u.MemoryLimitMB) {
		return ErrMemoryLimitInvalid
	}
	return nil
}

// CheckMemoryLimit juge une limite de mémoire contre la machine qui la
// porte : 16 Mio au moins, jamais plus que sa mémoire. machineBytes vaut 0
// quand la machine n'a encore rien relevé : seule la borne d'1 Tio, que
// l'agent rejuge, tient alors.
func CheckMemoryLimit(megabytes int, machineBytes int64) error {
	if !agentwire.IsComposeMemoryLimit(megabytes) {
		return ErrMemoryLimitInvalid
	}
	if machineBytes > 0 && int64(megabytes)<<20 > machineBytes {
		return ErrMemoryLimitInvalid
	}
	return nil
}

// CheckUnitName juge le nom d'une unité : une unité nouvelle a un nom de
// dossier, sans point ni majuscule (D1 §5) ; une unité gardée garde le sien
// (before), son ./data/<unité> ne bouge pas (R-VIE-7).
func CheckUnitName(name, before string) error {
	if name == before && shape.UnitName(name) {
		return nil
	}
	if !shape.FolderName(name) {
		return ErrUnitNameInvalid
	}
	return nil
}

func validatePorts(ports []string) error {
	if len(ports) > MaxPorts {
		return ErrPortsInvalid
	}
	for _, port := range ports {
		if !shape.Port(port) {
			return ErrPortsInvalid
		}
	}
	return nil
}

func (d ProjectDefinition) Complete() ProjectDefinition {
	d.Name = strings.TrimSpace(d.Name)
	d.Title = strings.TrimSpace(d.Title)
	d.Environment = strings.TrimSpace(d.Environment)
	if d.Environment == "" {
		d.Environment = MainEnvironmentName
	}
	d.Publication = d.Publication.Complete()
	return d
}

func (d ProjectDefinition) Validate() error {
	if !shape.FolderName(d.Name) {
		return ErrProjectNameInvalid
	}
	if utf8.RuneCountInString(d.Title) > MaxTitleLength {
		return ErrProjectTitleInvalid
	}
	return d.Publication.Validate()
}

// CheckServiceName juge le nom d'un service saisi, à la création ou au
// renommage : un nom court (R-C1-13). Un nom gardé n'est pas rejugé (QA-25) :
// before est le nom d'avant, vide à la création.
func CheckServiceName(name, before string) error {
	if name != before && shape.ServiceName(name) != nil {
		return ErrNameInvalid
	}
	return nil
}

// CheckProjectName juge le nom d'un projet saisi, comme CheckServiceName.
func CheckProjectName(name, before string) error {
	if name != before && shape.ProjectName(name) != nil {
		return ErrProjectNameInvalid
	}
	return nil
}

// CheckEnvironmentName juge le nom d'un environnement saisi : minuscules et
// chiffres, sans tiret (R-C1-13).
func CheckEnvironmentName(name string) error {
	if shape.EnvironmentName(name) != nil {
		return ErrEnvironmentNameInvalid
	}
	return nil
}

// validateFiles juge les fichiers déclarés d'une unité (R-D4-3) : un service
// Compose seul en porte, rien d'autre ne les monterait (D7). Chaque texte
// tient dans sa borne ; la forme et les montages se jugent par
// agentwire.CheckUnitFiles, celui que le rendu et l'agent rejugent.
func (u UnitDefinition) validateFiles(origin Origin) error {
	if len(u.Files) == 0 && u.ConfDir == "" {
		return nil
	}
	if origin != OriginCompose {
		return ErrFileInvalid
	}
	if len(u.Files) > agentwire.MaxConfFiles {
		return ErrFilesTooMany
	}
	for _, file := range u.Files {
		if len(file.Content) > agentwire.MaxConfFileBytes {
			return ErrFileTooLarge
		}
		if !agentwire.IsConfFileText(file.Content) {
			return ErrFileInvalid
		}
	}
	targets := make([]string, 0, len(u.DataMounts))
	for _, mount := range u.DataMounts {
		targets = append(targets, mount.Path)
	}
	switch agentwire.CheckUnitFiles(u.composeFiles(), u.ConfDir, targets) {
	case nil:
		return nil
	case agentwire.ErrComposeConfDir:
		return ErrConfDirInvalid
	}
	return ErrFileInvalid
}

// composeFiles : les fichiers de l'unité tels que le rendu les monte.
func (u UnitDefinition) composeFiles() []agentwire.ComposeFile {
	files := make([]agentwire.ComposeFile, 0, len(u.Files))
	for _, file := range u.Files {
		files = append(files, agentwire.ComposeFile{Name: file.Name, Path: file.Path, SHA256: file.SHA256})
	}
	return files
}

// validateFileTotals : 16 fichiers et 256 Kio par service, toutes unités
// comprises (R-D4-3).
func (d ServiceDefinition) validateFileTotals() error {
	count, size := 0, 0
	for _, unit := range d.Units {
		count += len(unit.Files)
		for _, file := range unit.Files {
			size += len(file.Content)
		}
	}
	if count > agentwire.MaxConfFiles || size > agentwire.MaxConfBytes {
		return ErrFilesTooMany
	}
	return nil
}
