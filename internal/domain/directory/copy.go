package directory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/link"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// CopyRequest est ce que la personne règle d'une copie (C2). MachineID vide :
// chaque service garde la machine de sa source (« les mêmes machines »).
// PlanHash est l'empreinte du plan qu'elle a lu ; vide, rien n'est comparé
// (un jeton ne lit pas le plan).
type CopyRequest struct {
	Name      string
	MachineID string
	PlanHash  string
}

// CopyNoteKind dit pourquoi une machine ne donne aucune adresse à la copie
// (R-C2-4).
type CopyNoteKind string

const (
	CopyNoBaseDomain CopyNoteKind = "no_base_domain"
	CopyNoProxy      CopyNoteKind = "no_proxy"
)

// CopyMachineNote est ce que le plan dit d'une machine d'arrivée.
type CopyMachineNote struct {
	MachineID   string
	MachineName string
	Kind        CopyNoteKind
}

// CopyConflictKind est ce que la copie ne peut pas écrire.
type CopyConflictKind string

const (
	CopyConflictName           CopyConflictKind = "name"
	CopyConflictFolder         CopyConflictKind = "folder"
	CopyConflictComposeProject CopyConflictKind = "compose_project"
	CopyConflictAddress        CopyConflictKind = "address"
)

// CopyConflict nomme ce qui est déjà pris : le plan s'arrête là, avec la
// liste, avant d'écrire.
type CopyConflict struct {
	Kind    CopyConflictKind
	Subject string
}

// PlannedCopy est ce que la copie d'un service ferait : son dossier, ses
// adresses, et tout ce qu'elle laisse ou demande. Rien de secret : les noms
// des variables, jamais une valeur.
type PlannedCopy struct {
	SourceID       string
	Name           string
	MachineID      string
	MachineName    string
	Folder         string
	ComposeProject string
	// Addresses : les hôtes de la copie, sous le domaine de base de la
	// machine d'arrivée. Chacune naît « Ne pas indexer » (R-D5-20).
	Addresses []string
	// DroppedPorts : les ports publiés qui entreraient en conflit sur la
	// machine, non copiés (R-C2-5).
	DroppedPorts []int
	// PortOnly : les ports par lesquels la copie se joint faute d'adresse
	// (R-C2-4) ; vide si la source n'avait pas d'adresse ou si la copie
	// n'en perd aucune.
	PortOnly []int
	// Variables : les noms des variables saisies, à saisir avant le premier
	// déploiement (R-C2-2).
	Variables []string
	// PausedProbes : les sondes copiées, en pause (R-C2-6) ; SkippedProbes :
	// celles dont la cible ne se réécrit pas.
	PausedProbes  []string
	SkippedProbes []string
	// PasswordsNotCopied : les hôtes de la source dont le mot de passe ne
	// suit pas (R-D5-21).
	PasswordsNotCopied []string
	// SourceUpdatedAt : la date de mise à jour de la source, que l'empreinte
	// du plan porte.
	SourceUpdatedAt time.Time
}

// CopyPlan est ce que la copie ferait, montré avant d'écrire (13 §3.1, comme
// manifest.Plan). Il ne vaut que sans conflit : voir Applicable.
type CopyPlan struct {
	EnvironmentID string
	SourceName    string
	ProjectID     string
	ProjectName   string
	Name          string
	// MachineID : la machine choisie ; vide, « les mêmes machines ».
	MachineID string
	Services  []PlannedCopy
	// Recreate : les services observés ou libres, que Kagu n'écrit pas : à
	// recréer sur l'environnement copié (C2 §5).
	Recreate []string
	// CopiedOnce : les noms que plusieurs machines de la source portent et
	// que la machine choisie ne reçoit qu'une fois.
	CopiedOnce []string
	Machines   []CopyMachineNote
	Conflicts  []CopyConflict
	// Hash identifie ce que l'écriture ferait ; la confirmation le compare.
	Hash string

	// Ce que l'écriture exécute, et l'empreinte de la déclaration de chaque
	// source (la date de mise à jour a la précision de la seconde) ; jamais
	// publiés.
	write   EnvironmentCopy
	sources []string
}

// Applicable : la copie s'écrit si rien n'est pris et si un service au moins
// se copie.
func (p CopyPlan) Applicable() bool {
	return len(p.Conflicts) == 0 && len(p.Services) > 0
}

// EnvironmentCopy est ce que le store écrit, en une transaction (R-C2-7) :
// l'environnement, puis chaque service avec ses adresses et ses sondes, puis
// les liens re-visés.
type EnvironmentCopy struct {
	Environment Environment
	Services    []ServiceCopy
	Links       []link.Link
	At          time.Time
}

// ServiceCopy est un service copié, déclaré « managed » : son dossier est
// figé dès la copie (R-C2-3).
type ServiceCopy struct {
	Service   Service
	Folder    string
	Addresses []Address
	Probes    []probe.Probe
}

// MachineIDs rend les machines que la copie touche, sans doublon.
func (c EnvironmentCopy) MachineIDs() []string {
	var machineIDs []string
	for _, copied := range c.Services {
		if !slices.Contains(machineIDs, copied.Service.MachineID) {
			machineIDs = append(machineIDs, copied.Service.MachineID)
		}
	}
	return machineIDs
}

// PlanCopy dit ce que copier l'environnement ferait, sans rien écrire. Les
// refus qui ne dépendent que de la demande (nom, machine) sont des erreurs ;
// ce qui est déjà pris sur une machine est un conflit du plan.
func (d *Directory) PlanCopy(ctx context.Context, sourceID string, request CopyRequest) (CopyPlan, error) {
	projects, err := d.store.ListProjects(ctx)
	if err != nil {
		return CopyPlan{}, err
	}
	project, source, err := EnvironmentOf(projects, sourceID)
	if err != nil {
		return CopyPlan{}, err
	}
	name := strings.TrimSpace(request.Name)
	if err := CheckEnvironmentName(name); err != nil {
		return CopyPlan{}, err
	}
	if slices.ContainsFunc(project.Environments, func(existing Environment) bool { return existing.Name == name }) {
		return CopyPlan{}, ErrEnvironmentNameTaken
	}
	id, err := NewID(EnvironmentPrefix)
	if err != nil {
		return CopyPlan{}, fmt.Errorf("generate environment id: %w", err)
	}
	run := &copyRun{
		directory: d, ctx: ctx, project: project, source: source, at: d.now(),
		machineID: strings.TrimSpace(request.MachineID),
		plan: CopyPlan{
			EnvironmentID: source.ID, SourceName: source.Name, ProjectID: project.ID, ProjectName: project.Name,
			Name: name, MachineID: strings.TrimSpace(request.MachineID),
		},
		environment: Environment{ID: id, ProjectID: project.ID, Name: name, CopiedFrom: source.ID, ServiceIDs: []string{}, CreatedAt: d.now(), UpdatedAt: d.now()},
		facts:       map[string]*machineFacts{},
		unitKeys:    map[link.Endpoint]link.Endpoint{},
	}
	err = run.build()
	return run.plan, err
}

// CopyEnvironment copie l'environnement : le plan est refait, comparé à celui
// que la personne a lu (request.PlanHash), puis écrit en une transaction. Un
// plan périmé n'écrit rien et rend le plan d'aujourd'hui avec
// ErrCopyPlanChanged ; un conflit, avec ErrCopyNotApplicable. R-C2-1 : cela
// déclare, rien ne part vers une machine.
func (d *Directory) CopyEnvironment(ctx context.Context, sourceID string, request CopyRequest) (Environment, CopyPlan, error) {
	d.copying.Lock()
	defer d.copying.Unlock()
	plan, err := d.PlanCopy(ctx, sourceID, request)
	if err != nil {
		return Environment{}, CopyPlan{}, err
	}
	switch {
	case request.PlanHash != "" && request.PlanHash != plan.Hash:
		return Environment{}, plan, ErrCopyPlanChanged
	case len(plan.Conflicts) > 0:
		return Environment{}, plan, ErrCopyNotApplicable
	case !plan.Applicable():
		return Environment{}, plan, ErrNothingToCopy
	}
	if err := d.store.CopyEnvironment(ctx, plan.write); err != nil {
		return Environment{}, plan, err
	}
	copied := plan.write.Environment
	d.logger.Info("environment copied", "environment_id", copied.ID, "copied_from", sourceID, "name", copied.Name, "services", len(plan.Services))
	d.auditor.Record(ctx, copyEvent(plan))
	d.settle(ctx, plan.write.MachineIDs()...)
	d.changed()
	return copied, plan, nil
}

func copyEvent(plan CopyPlan) audit.Event {
	names := make([]string, 0, len(plan.Services))
	for _, planned := range plan.Services {
		names = append(names, planned.Name)
	}
	return audit.Event{
		Action: audit.EnvironmentCopy, ObjectID: plan.write.Environment.ID, ObjectName: plan.Name,
		Details: audit.Details{
			"project_id": plan.ProjectID, "project": plan.ProjectName,
			"copied_from": plan.EnvironmentID, "source": plan.SourceName, "services": strings.Join(names, ","),
		},
	}
}

// machineFacts est ce que le plan lit d'une machine d'arrivée, une fois.
type machineFacts struct {
	name       string
	baseDomain string
	hasProxy   bool
	services   []Service
	taken      []int
}

// copyRun est le travail d'un plan : il lit, décide et note, service après
// service.
type copyRun struct {
	directory   *Directory
	ctx         context.Context
	project     Project
	source      Environment
	environment Environment
	at          time.Time
	machineID   string
	plan        CopyPlan
	facts       map[string]*machineFacts
	machines    map[string]string
	// unitKeys : l'instance d'une unité de la source -> celle de sa copie,
	// pour re-viser les liens.
	unitKeys map[link.Endpoint]link.Endpoint
	// hosts : les adresses que le plan a déjà prises (hôte et chemin).
	hosts map[string]bool
}

func (r *copyRun) build() error {
	sources, err := r.directory.store.ListDeclaredServices(r.ctx, Filter{EnvironmentID: r.source.ID})
	if err != nil {
		return err
	}
	if r.machines, err = r.directory.store.MachineNames(r.ctx); err != nil {
		return err
	}
	probes, err := r.directory.store.ListProbes(r.ctx, "")
	if err != nil {
		return err
	}
	r.hosts = map[string]bool{}
	for _, source := range r.copiable(sources) {
		if err := r.planService(source, probes); err != nil {
			return err
		}
	}
	if err := r.relink(); err != nil {
		return err
	}
	r.plan.write = EnvironmentCopy{Environment: r.environment, Services: r.plan.write.Services, Links: r.plan.write.Links, At: r.at}
	r.plan.Hash, err = r.plan.hash()
	return err
}

// copiable garde les services que Kagu écrit (gérés, Compose) et nomme les
// autres « à recréer » (C2 §5). Quand une seule machine reçoit tout, un nom
// porté par plusieurs machines de la source n'est copié qu'une fois.
func (r *copyRun) copiable(sources []Service) []Service {
	var kept []Service
	for _, source := range sources {
		switch {
		case source.Mode != ModeManaged || source.Origin != OriginCompose:
			r.plan.Recreate = append(r.plan.Recreate, source.Name)
		case r.machineID != "" && slices.ContainsFunc(kept, func(earlier Service) bool { return earlier.Name == source.Name }):
			if !slices.Contains(r.plan.CopiedOnce, source.Name) {
				r.plan.CopiedOnce = append(r.plan.CopiedOnce, source.Name)
			}
		default:
			kept = append(kept, source)
		}
	}
	return kept
}

// machineFactsOf lit une machine d'arrivée la première fois qu'un service y
// va.
func (r *copyRun) machineFactsOf(machineID string) (*machineFacts, error) {
	if known, ok := r.facts[machineID]; ok {
		return known, nil
	}
	reach, err := r.directory.store.MachineReach(r.ctx, machineID)
	if errors.Is(err, machine.ErrNotFound) {
		return nil, machine.ErrUnknown
	}
	if err != nil {
		return nil, err
	}
	services, err := r.directory.store.ListDeclaredServices(r.ctx, Filter{MachineID: machineID})
	if err != nil {
		return nil, err
	}
	taken, err := r.directory.takenHostPorts(r.ctx, machineID, services)
	if err != nil {
		return nil, err
	}
	facts := &machineFacts{
		name: r.machines[machineID], baseDomain: reach.BaseDomain,
		hasProxy: slices.ContainsFunc(services, func(service Service) bool { return service.Definition().ProvidesTheProxy() }),
		services: services, taken: taken,
	}
	r.facts[machineID] = facts
	r.noteMachine(machineID, facts)
	return facts, nil
}

// noteMachine dit, une fois par machine, pourquoi elle ne donne aucune
// adresse : pas de domaine de base, sinon pas de proxy (R-C2-4).
func (r *copyRun) noteMachine(machineID string, facts *machineFacts) {
	kind := CopyNoteKind("")
	switch {
	case facts.baseDomain == "":
		kind = CopyNoBaseDomain
	case !facts.hasProxy:
		kind = CopyNoProxy
	default:
		return
	}
	r.plan.Machines = append(r.plan.Machines, CopyMachineNote{MachineID: machineID, MachineName: facts.name, Kind: kind})
}

func (f *machineFacts) givesAddresses() bool {
	return f.baseDomain != "" && f.hasProxy
}

// planService prépare la copie d'un service géré : sa déclaration, ses
// adresses, ses sondes.
func (r *copyRun) planService(source Service, probes []probe.Probe) error {
	machineID := source.MachineID
	if r.machineID != "" {
		machineID = r.machineID
	}
	facts, err := r.machineFactsOf(machineID)
	if err != nil {
		return err
	}
	folder := agentwire.ServiceFolder(r.project.Name, source.Name, r.environment.Name)
	if !agentwire.IsServiceFolder(folder) {
		return ErrNameInvalid
	}
	composeProject := agentwire.ComposeProjectOf(folder)
	r.noteConflicts(facts, source.Name, folder, composeProject)

	definition := source.Definition()
	definition.MachineID = machineID
	definition.EnvironmentID = r.environment.ID
	definition.ComposeProject = composeProject
	dropped := dropTakenPorts(&definition, facts)
	definition = definition.Complete()
	if err := CheckDeclaration(definition, ""); err != nil {
		return err
	}
	id, err := NewID(ServicePrefix)
	if err != nil {
		return fmt.Errorf("generate service id: %w", err)
	}
	units, err := freshUnits(id, definition)
	if err != nil {
		return err
	}
	service := serviceOf(id, definition, units)
	service.DeclaredBy = ByOperator
	service.CreatedAt, service.UpdatedAt = r.at, r.at
	service.Mode, service.Life, service.Folder = ModeManaged, LifeDeclared, folder
	r.mapUnits(source, service)

	planned := PlannedCopy{
		SourceID: source.ID, Name: source.Name, MachineID: machineID, MachineName: facts.name, Folder: folder,
		ComposeProject: composeProject, DroppedPorts: dropped, Variables: typedVariablesOf(source),
		SourceUpdatedAt: source.UpdatedAt,
	}
	digest, err := definitionDigest(source.Definition())
	if err != nil {
		return err
	}
	r.plan.sources = append(r.plan.sources, digest)
	copied := ServiceCopy{Service: service, Folder: folder}
	hosts, err := r.copyAddresses(source, facts, &planned, &copied)
	if err != nil {
		return err
	}
	r.copyProbes(source, probes, hosts, &planned, &copied)
	r.plan.Services = append(r.plan.Services, planned)
	r.plan.write.Services = append(r.plan.write.Services, copied)
	return nil
}

// noteConflicts lit ce qui est déjà pris sur la machine d'arrivée : le nom
// d'un service non rangé (R-C1-3), le dossier (R-OBJ-7), le projet Compose.
func (r *copyRun) noteConflicts(facts *machineFacts, name, folder, composeProject string) {
	for _, held := range facts.services {
		if held.Name == name && held.EnvironmentID == "" {
			r.conflict(CopyConflictName, name)
		}
		if held.HasFolder() && held.Folder == folder {
			r.conflict(CopyConflictFolder, folder)
		}
		if held.ComposeProject == composeProject {
			r.conflict(CopyConflictComposeProject, composeProject)
		}
	}
}

func (r *copyRun) conflict(kind CopyConflictKind, subject string) {
	conflict := CopyConflict{Kind: kind, Subject: subject}
	if !slices.Contains(r.plan.Conflicts, conflict) {
		r.plan.Conflicts = append(r.plan.Conflicts, conflict)
	}
}

// dropTakenPorts retire de la définition les ports publiés qui entreraient en
// conflit sur la machine (R-C2-5) et rend leurs numéros ; ceux qu'elle garde
// sont pris pour les services suivants du plan.
func dropTakenPorts(definition *ServiceDefinition, facts *machineFacts) []int {
	var dropped []int
	for index := range definition.Units {
		var kept []string
		for _, declared := range definition.Units[index].Ports {
			port, published := declaredHostPort(declared, definition.Origin)
			if published && slices.Contains(facts.taken, port) {
				dropped = append(dropped, port)
				continue
			}
			if published {
				facts.taken = append(facts.taken, port)
			}
			kept = append(kept, declared)
		}
		definition.Units[index].Ports = kept
	}
	return dropped
}

// typedVariablesOf rend les noms des variables saisies de la source : elles
// se saisissent avant le premier déploiement de la copie (R-C2-2).
func typedVariablesOf(source Service) []string {
	var names []string
	for _, variable := range DeclaredVariables(source.Variables) {
		if variable.Birth == BirthTyped {
			names = append(names, variable.Name)
		}
	}
	return names
}

// mapUnits note, pour chaque unité de la source, l'instance de sa copie : un
// lien de l'opérateur entre deux services copiés y est re-visé.
func (r *copyRun) mapUnits(source, copied Service) {
	for index, unit := range source.Units {
		from, to := UnitKey(source, unit), UnitKey(copied, copied.Units[index])
		if from != "" && to != "" {
			r.unitKeys[link.Endpoint{MachineID: source.MachineID, Key: from}] = link.Endpoint{MachineID: copied.MachineID, Key: to}
		}
	}
}

// copyAddresses suffixe chaque adresse de la source (R-C2-4). Sur une machine
// sans domaine de base ou sans proxy, aucune n'est copiée : le service se joint
// par son port publié.
//
// Elle rend l'hôte de la copie de chaque hôte de la source : les sondes y
// réécrivent leur cible.
func (r *copyRun) copyAddresses(source Service, facts *machineFacts, planned *PlannedCopy, copied *ServiceCopy) (map[string]string, error) {
	hosts := map[string]string{}
	addresses, err := r.directory.store.ListAddresses(r.ctx, source.ID)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return hosts, nil
	}
	if !facts.givesAddresses() {
		planned.PortOnly = copied.Service.Definition().DeclaredHostPorts()
		return hosts, nil
	}
	for _, address := range addresses {
		host, found := CopiedHost(address.Host, r.environment.Name, facts.baseDomain)
		if !found {
			continue
		}
		judged, err := r.directory.JudgeAddress(AddressRequest{Host: host, Path: address.Path})
		if err != nil {
			r.conflict(CopyConflictAddress, host)
			continue
		}
		holder, err := r.directory.store.AddressHostHolder(r.ctx, judged.Host)
		if err != nil {
			return nil, err
		}
		key := judged.Host + judged.Path
		if holder != "" || r.hosts[key] {
			r.conflict(CopyConflictAddress, judged.Host)
			continue
		}
		r.hosts[key] = true
		suffix, err := ident.New()
		if err != nil {
			return nil, fmt.Errorf("generate address id: %w", err)
		}
		// Le mot de passe ne suit jamais (R-D5-21), « Ne pas indexer » prend la
		// valeur d'office du nouvel environnement (R-D5-20), le SSO reste.
		copied.Addresses = append(copied.Addresses, Address{
			ID: AddressPrefix + suffix, ServiceID: copied.Service.ID, Host: judged.Host, Path: judged.Path,
			UnitName: address.UnitName, Port: address.Port, Kind: address.Kind, SSO: address.SSO,
			NoIndex: NoIndexAtBirth(false), CreatedAt: r.at,
		})
		hosts[address.Host] = judged.Host
		if !slices.Contains(planned.Addresses, judged.Host) {
			planned.Addresses = append(planned.Addresses, judged.Host)
		}
		if address.BasicUser != "" && !slices.Contains(planned.PasswordsNotCopied, address.Host) {
			planned.PasswordsNotCopied = append(planned.PasswordsNotCopied, address.Host)
		}
	}
	return hosts, nil
}

// copyProbes copie en pause chaque sonde du service dont la cible se réécrit
// vers une adresse copiée (R-C2-6) ; les autres sont nommées, jamais copiées :
// aucune sonde de la copie ne vise la source. hosts : l'hôte de la copie de
// chaque hôte de la source.
func (r *copyRun) copyProbes(source Service, probes []probe.Probe, hosts map[string]string, planned *PlannedCopy, copied *ServiceCopy) {
	for _, found := range probes {
		if found.ServiceID != source.ID {
			continue
		}
		target, rewritten := rewriteProbeTarget(found, hosts)
		suffix, err := ident.New()
		if !rewritten || err != nil {
			planned.SkippedProbes = append(planned.SkippedProbes, found.Name)
			continue
		}
		duplicate := probe.Probe{
			ID: suffix, Name: found.Name, Kind: found.Kind, Target: target, MachineID: found.MachineID,
			ServiceID: copied.Service.ID, Status: probe.StatusPaused, Interval: found.Interval, Timeout: found.Timeout,
			FailureThreshold: found.FailureThreshold, RecoveryThreshold: found.RecoveryThreshold,
			Method: found.Method, ExpectedStatus: found.ExpectedStatus, ExpectedBody: found.ExpectedBody,
			FollowRedirects: found.FollowRedirects, TLS: found.TLS, CreatedAt: r.at,
		}
		copied.Probes = append(copied.Probes, duplicate)
		planned.PausedProbes = append(planned.PausedProbes, found.Name)
	}
}

// rewriteProbeTarget réécrit l'hôte de la cible vers celui de l'adresse
// copiée ; faux quand la cible ne vise aucune adresse copiée : un IP, un
// autre nom, une adresse que la copie n'a pas.
func rewriteProbeTarget(found probe.Probe, hosts map[string]string) (string, bool) {
	address, err := probe.ParseTarget(found.Kind, found.Target)
	if err != nil {
		return "", false
	}
	copiedHost, copied := hosts[shape.CanonicalHost(address.Host)]
	if !copied {
		return "", false
	}
	if found.Kind == probe.KindTCP {
		return net.JoinHostPort(copiedHost, address.Port), true
	}
	parsed, err := url.Parse(found.Target)
	if err != nil {
		return "", false
	}
	parsed.Host = copiedHost
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(copiedHost, port)
	}
	return parsed.String(), true
}

// relink re-vise les liens que l'opérateur a écrits : entre deux services
// copiés, vers les copies ; vers un service hors de l'environnement (le proxy
// du socle), vers la même cible. Un lien qui vise la source de l'extérieur
// ne suit pas.
func (r *copyRun) relink() error {
	if len(r.unitKeys) == 0 {
		return nil
	}
	existing, err := r.directory.store.ListLinks(r.ctx, "")
	if err != nil {
		return err
	}
	for _, written := range existing {
		if written.Proof != link.ProofDeclared || written.Signal != link.SignalOperator {
			continue
		}
		from, inside := r.unitKeys[written.From]
		if !inside {
			continue
		}
		to, copied := r.unitKeys[written.To]
		if !copied {
			to = written.To
		}
		suffix, err := ident.New()
		if err != nil {
			return fmt.Errorf("generate link id: %w", err)
		}
		r.plan.write.Links = append(r.plan.write.Links, link.Link{
			ID: link.ServicePrefix + suffix, From: from, To: to, Nature: written.Nature, Proof: written.Proof,
			Signal: written.Signal, Port: written.Port, FirstSeen: r.at, LastSeen: r.at,
		})
	}
	return nil
}

// hash est l'empreinte de ce que le plan montre : la confirmation la compare
// à celle du plan qu'elle a lu. Il porte la date de mise à jour et la
// déclaration de chaque source, et non les identifiants tirés au hasard.
func (p CopyPlan) hash() (string, error) {
	shown := p
	shown.Hash = ""
	return digestOf(struct {
		Plan    CopyPlan
		Sources []string
	}{shown, p.sources})
}

// definitionDigest est l'empreinte de la déclaration d'un service source.
func definitionDigest(definition ServiceDefinition) (string, error) {
	return digestOf(definition)
}

func digestOf(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("hash copy: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
