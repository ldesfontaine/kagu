package restic

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/recovery"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// ExternalRetention : sept nuits, quatre semaines, six mois (E3, points
// ouverts) ; chaque dépôt garde en plus ses trois derniers instantanés, le
// plancher que l'agent tient (Q-T09-06-2).
func ExternalRetention() Retention {
	return Retention{Daily: 7, Weekly: 4, Monthly: 6}
}

// maxMachineSegment borne le nom de la machine dans le chemin de son dépôt.
const maxMachineSegment = 40

// repoPathOf compose le chemin du dépôt d'une source :
// « <préfixe>/<nom de la machine>-<8 premiers caractères de son id> » (R-E3-1).
// Le serveur le calcule une fois, l'agent ne le choisit pas.
func repoPathOf(prefix, machineName, machineID string) string {
	name := shape.Shorten(machineName, maxMachineSegment)
	if name == "" {
		name = "machine"
	}
	return prefix + "/" + name + "-" + machineID[:min(len(machineID), 8)]
}

// Validate rend le premier refus de la définition, sans base.
func (d DestinationDefinition) Validate() error {
	if !printableName.MatchString(d.Name) {
		return ErrDestinationNameInvalid
	}
	if err := d.validateStorage(); err != nil {
		return err
	}
	if !agentwire.IsExternalRepoPath(d.Prefix) {
		return ErrDestinationPrefixInvalid
	}
	if len(d.Sources) == 0 {
		return ErrDestinationNoSource
	}
	seen, keys := map[string]bool{}, map[string]bool{}
	for _, source := range d.Sources {
		if err := source.validate(d.kind()); err != nil {
			return err
		}
		if seen[source.MachineID] {
			return ErrDestinationSourceTwice
		}
		if keys[source.AccessKey] {
			return ErrDestinationSameCredential
		}
		seen[source.MachineID], keys[source.AccessKey] = true, true
	}
	return nil
}

// kind rend la sorte de la destination : S3 quand la saisie ne dit rien.
func (d DestinationDefinition) kind() string { return cmp.Or(d.Kind, DestinationKindS3) }

// validateStorage juge l'adresse du stockage selon sa sorte : un seau S3, ou
// un serveur SFTP.
func (d DestinationDefinition) validateStorage() error {
	switch d.kind() {
	case DestinationKindS3:
		if _, err := agentwire.ParseS3Endpoint(d.Endpoint); err != nil {
			return ErrDestinationEndpointInvalid
		}
		if !agentwire.IsS3Bucket(d.Bucket) {
			return ErrDestinationBucketInvalid
		}
		if !agentwire.IsS3Region(d.Region) {
			return ErrDestinationRegionInvalid
		}
	case DestinationKindSFTP:
		if _, _, err := agentwire.ParseSFTPAddress(d.Endpoint); err != nil {
			return ErrDestinationSFTPAddress
		}
		if d.Bucket != "" || d.Region != "" {
			return ErrDestinationSFTPFields
		}
	default:
		return ErrDestinationKindInvalid
	}
	return nil
}

// validate juge les identifiants d'une source selon la sorte de sa destination.
func (c SourceCredentials) validate(kind string) error {
	if kind == DestinationKindSFTP {
		// Un compte par machine (R-E3-14), de la forme d'un nom de compte portable.
		if !agentpolicy.IsAccountName(c.AccessKey) || c.SecretKey != "" {
			return ErrDestinationSFTPAccount
		}
		return nil
	}
	if !agentwire.IsS3Credential(c.AccessKey) || !agentwire.IsS3Credential(c.SecretKey) {
		return ErrDestinationCredential
	}
	return nil
}

// CreateDestination déclare une destination S3 ou SFTP et ses sources. La clé de
// secours de 256 bits est tirée ici, scellée en base, et rendue UNE fois à
// l'appelant (R-E3-4) ; le mot de passe du dépôt de chaque machine en dérive.
// Les identifiants saisis sont scellés en base. Rien de cela n'entre dans
// l'audit ni dans un journal. Les services du plan y entrent d'office.
func (s *Service) CreateDestination(ctx context.Context, definition DestinationDefinition) (CreatedDestination, error) {
	if definition.Prefix == "" {
		definition.Prefix = brand.ID
	}
	if err := definition.Validate(); err != nil {
		return CreatedDestination{}, err
	}
	at := action.OrderEnd(s.now())
	sources := make([]ExternalSource, 0, len(definition.Sources))
	key, err := recovery.New()
	if err != nil {
		return CreatedDestination{}, fmt.Errorf("new recovery key: %w", err)
	}
	id, err := ident.New()
	if err != nil {
		return CreatedDestination{}, fmt.Errorf("new destination id: %w", err)
	}
	for _, credentials := range definition.Sources {
		source, err := s.newSource(ctx, id, definition.Prefix, key, credentials, at)
		if err != nil {
			return CreatedDestination{}, err
		}
		sources = append(sources, source)
	}
	destination := Destination{
		ID: id, Name: definition.Name, Kind: definition.kind(), Endpoint: definition.Endpoint, Bucket: definition.Bucket,
		Region: definition.Region, Prefix: definition.Prefix, Retention: ExternalRetention(), DatabaseIncluded: true, CreatedAt: s.now(),
	}
	if err := s.store.InsertExternalDestination(ctx, destination, key, sources); err != nil {
		return CreatedDestination{}, err
	}
	s.logger.Info("external destination created", "destination_id", id, "sources", len(sources))
	s.auditor.Record(ctx, destinationEvent(audit.ResticDestinationCreate, destination, len(sources)))
	if err := s.SyncPlan(ctx); err != nil {
		s.logger.Error("sync external plan", "error", err)
	}
	s.changed()
	return CreatedDestination{Destination: destination, RecoveryKey: key}, nil
}

// newSource compose la source d'une machine : son dépôt sous le préfixe, ses
// identifiants, le mot de passe de son dépôt dérivé de la clé de secours
// (R-E3-4). La machine existe et son agent a restic.produce.
func (s *Service) newSource(ctx context.Context, destinationID, prefix string, key recovery.Key, credentials SourceCredentials, at time.Time) (ExternalSource, error) {
	source, err := s.machines.Get(ctx, credentials.MachineID)
	if errors.Is(err, machine.ErrNotFound) {
		return ExternalSource{}, ErrSourceUnknown
	}
	if err != nil {
		return ExternalSource{}, fmt.Errorf("get source machine: %w", err)
	}
	if err := judgeRepositoryRight(source, at); err != nil {
		return ExternalSource{}, err
	}
	password, err := key.Password(recovery.MachineLabel(source.ID))
	if err != nil {
		return ExternalSource{}, err
	}
	return ExternalSource{
		DestinationID: destinationID, MachineID: source.ID, MachineName: source.Name, RepoPath: repoPathOf(prefix, source.Name, source.ID),
		Secrets: ExternalSecrets{AccessKey: credentials.AccessKey, SecretKey: credentials.SecretKey, RepoPassword: password},
	}, nil
}

// AddSource ajoute une machine source à une destination, avec SES
// identifiants (R-E3-14) : jamais ceux d'une autre source. Une destination
// jugée n'ouvrir qu'une machine la refuse (R-SAUV-9), jugé par le store dans
// la transaction d'écriture. Le verdict s'efface : « Tester » doit éprouver
// la nouvelle source.
func (s *Service) AddSource(ctx context.Context, destinationID string, credentials SourceCredentials) error {
	destination, err := s.store.GetExternalDestination(ctx, destinationID)
	if err != nil {
		return err
	}
	if err := credentials.validate(destination.Kind); err != nil {
		return err
	}
	listed, err := s.store.ListExternalSources(ctx)
	if err != nil {
		return fmt.Errorf("list external sources: %w", err)
	}
	for _, other := range sourcesOfDestination(listed, destinationID) {
		opened, err := s.store.GetExternalSource(ctx, destinationID, other.MachineID)
		if err != nil {
			return err
		}
		if opened.Secrets.AccessKey == credentials.AccessKey {
			return ErrDestinationSameCredential
		}
	}
	key, err := s.store.ExternalRecoveryKey(ctx, destinationID)
	if err != nil {
		return err
	}
	source, err := s.newSource(ctx, destinationID, destination.Prefix, key, credentials, action.OrderEnd(s.now()))
	if err != nil {
		return err
	}
	if err := s.store.AddExternalSource(ctx, source); err != nil {
		return err
	}
	s.logger.Info("external source added", "destination_id", destinationID, "source", source.MachineID)
	s.auditor.Record(ctx, audit.Event{
		Action: audit.ResticDestinationSourceAdd, ObjectID: destination.ID, ObjectName: destination.Name,
		Details: audit.Details{"source_machine_id": source.MachineID},
	})
	if err := s.SyncPlan(ctx); err != nil {
		s.logger.Error("sync external plan", "error", err)
	}
	s.changed()
	return nil
}

func destinationEvent(verb audit.Action, destination Destination, sources int) audit.Event {
	return audit.Event{
		Action: verb, ObjectID: destination.ID, ObjectName: destination.Name,
		Details: audit.Details{"kind": destination.Kind, "endpoint": destination.Endpoint, "bucket": destination.Bucket, "sources": fmt.Sprint(sources)},
	}
}

// TestDestination joue « Tester » : chaque machine source reçoit l'ordre de
// mettre son dépôt à disposition (restic init puis relecture), avec ses
// identifiants et le mot de passe de son dépôt dans le secret signé de
// l'ordre ; puis, quand toutes l'ont fait, l'objet témoin et le voisin
// (advanceTest). Le verdict d'avant s'efface. Une destination fermée
// (R-SAUV-9) ne se teste plus : elle se supprime et se recrée.
func (s *Service) TestDestination(ctx context.Context, id string) error {
	s.testing.Lock()
	defer s.testing.Unlock()
	destination, err := s.store.GetExternalDestination(ctx, id)
	if err != nil {
		return err
	}
	listed, err := s.store.ListExternalSources(ctx)
	if err != nil {
		return fmt.Errorf("list external sources: %w", err)
	}
	sources := sourcesOfDestination(listed, id)
	if err := destination.JudgeSources(len(sources)); err != nil {
		return err
	}
	if err := s.store.ResetExternalTest(ctx, id); err != nil {
		return err
	}
	var sent int
	var firstRefusal error
	for _, source := range sources {
		if _, err := s.sendProvision(ctx, destination, source); err != nil {
			s.logger.Warn("external provision not sent", "destination_id", id, "source", source.MachineID, "error", err)
			firstRefusal = cmp.Or(firstRefusal, err)
			continue
		}
		sent++
	}
	if sent == 0 && firstRefusal != nil {
		return firstRefusal
	}
	s.auditor.Record(ctx, destinationEvent(audit.ResticDestinationTest, destination, sent))
	return s.advanceTest(ctx, id)
}

// sendProvision envoie restic.external.provision à une source et suit son
// issue ; rend le run, qu'un maillon de « Remplacer par cette machine » attend.
func (s *Service) sendProvision(ctx context.Context, destination Destination, listed ExternalSource) (action.Run, error) {
	source, err := s.store.GetExternalSource(ctx, destination.ID, listed.MachineID)
	if err != nil {
		return action.Run{}, err
	}
	if source.Secrets.isLost(destination.Kind) {
		return action.Run{}, ErrDestinationSecretLost
	}
	status, err := s.machines.Get(ctx, source.MachineID)
	if err != nil {
		return action.Run{}, fmt.Errorf("get source machine: %w", err)
	}
	if err := judgeRepositoryRight(status, action.OrderEnd(s.now())); err != nil {
		return action.Run{}, err
	}
	params, secret := provisionOrderOf(destination, source)
	encoded, err := json.Marshal(params)
	if err != nil {
		return action.Run{}, fmt.Errorf("encode external provision: %w", err)
	}
	order, err := secretOrder(source.MachineID, agentwire.KindResticExternalProvision, encoded, secret)
	if err != nil {
		return action.Run{}, err
	}
	run, err := s.sendNoted(ctx, order, ErrSourceRightMissing, orderNote{
		sent: func(ctx context.Context, run action.Run) error {
			return s.store.NoteExternalProvision(ctx, destination.ID, source.MachineID, ProvisionOutcome{RunID: run.ID, State: StateSent}, s.now())
		},
		// Pas par noteProvision : l'appelant de « Tester » tient s.testing et
		// fait avancer l'essai lui-même.
		lost: func(ctx context.Context, run action.Run) {
			lost := ProvisionOutcome{RunID: run.ID, State: StateFailed, Reason: runReason(run.State, run.Reason)}
			if err := s.store.NoteExternalProvision(ctx, destination.ID, source.MachineID, lost, s.now()); err != nil {
				s.logger.Error("note external provision", "destination_id", destination.ID, "error", err)
			}
		},
	})
	if err != nil {
		return action.Run{}, err
	}
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		s.followProvision(followCtx, source, run)
	}()
	return run, nil
}

// provisionOrderOf compose l'ordre de mise à disposition d'une source : chez S3,
// ses deux clés ; chez SFTP, son compte et l'empreinte épinglée de l'hôte (vide
// au premier test), jamais une clé SSH, que la machine tire elle-même.
func provisionOrderOf(destination Destination, source ExternalSource) (agentwire.ResticExternalProvisionParams, agentwire.ResticExternalProvisionSecret) {
	params := agentwire.ResticExternalProvisionParams{
		DestinationID: destination.ID, Kind: destination.Kind, Endpoint: destination.Endpoint, RepoPath: source.RepoPath,
	}
	secret := agentwire.ResticExternalProvisionSecret{RepoPassword: source.Secrets.RepoPassword}
	if destination.Kind == DestinationKindSFTP {
		params.SFTPUser, params.HostKeyFP = source.Secrets.AccessKey, destination.SFTPHostKeyFP
		return params, secret
	}
	params.Bucket, params.Region = destination.Bucket, destination.Region
	secret.AccessKey, secret.SecretKey = source.Secrets.AccessKey, source.Secrets.SecretKey
	return params, secret
}

// followProvision attend la fin de l'ordre. Le verdict de l'agent arrive par
// son signal ; un ordre fini sans réponse (expiré, non livré, délai dépassé)
// se note ici.
func (s *Service) followProvision(ctx context.Context, source ExternalSource, run action.Run) {
	waitCtx, cancel := context.WithTimeout(ctx, runWaitLimit)
	defer cancel()
	finished, err := s.sender.Wait(waitCtx, run.ID)
	if err != nil || !isServerFinished(finished) {
		return
	}
	latest, err := s.store.FindExternalSourceByProvisionRun(ctx, source.MachineID, run.ID)
	if err != nil || latest.Provision.State != StateSent {
		return
	}
	outcome := ProvisionOutcome{RunID: run.ID, State: StateFailed, Reason: runReason(finished.State, finished.Reason)}
	s.noteProvision(ctx, latest, outcome)
}

// recordProvisionResult garde ce qu'une source a rapporté de sa mise à
// disposition. Rend vrai si le résultat était celui d'une mise à disposition.
func (s *Service) recordProvisionResult(ctx context.Context, machineID string, result agentwire.ActionResult) bool {
	source, err := s.store.FindExternalSourceByProvisionRun(ctx, machineID, result.RunID)
	if err != nil {
		return false
	}
	state := agentState(result.State)
	if state == StateRunning || source.Provision.State != StateSent {
		return true
	}
	outcome := ProvisionOutcome{RunID: result.RunID, State: state, Reason: agentReason(result.Reason)}
	s.noteProvision(ctx, source, s.judgeSFTPReport(ctx, source, result.SFTP, outcome))
	return true
}

func (s *Service) noteProvision(ctx context.Context, source ExternalSource, outcome ProvisionOutcome) {
	if outcome.State != StateSucceeded {
		s.logger.Warn("external provision failed", "destination_id", source.DestinationID, "source", source.MachineID, "reason", outcome.Reason)
	}
	if err := s.store.NoteExternalProvision(ctx, source.DestinationID, source.MachineID, outcome, s.now()); err != nil {
		s.logger.Error("note external provision", "destination_id", source.DestinationID, "error", err)
		return
	}
	if err := s.refreshTest(ctx, source.DestinationID); err != nil {
		s.logger.Error("refresh external test", "destination_id", source.DestinationID, "error", err)
	}
}

// refreshTest fait avancer « Tester » après le rapport d'une source.
func (s *Service) refreshTest(ctx context.Context, destinationID string) error {
	s.testing.Lock()
	defer s.testing.Unlock()
	return s.advanceTest(ctx, destinationID)
}

// DeletePlan dit ce que la suppression d'une destination ferait : les
// sauvegardes d'office qui partent, les dépôts qui restent chez le
// fournisseur. Rien ne bloque : retirer une destination n'efface rien chez lui.
func (s *Service) DeletePlan(ctx context.Context, id string) (deletion.Plan, error) {
	if _, err := s.store.GetExternalDestination(ctx, id); err != nil {
		return deletion.Plan{}, err
	}
	backups, err := s.store.ListResticBackups(ctx)
	if err != nil {
		return deletion.Plan{}, fmt.Errorf("list restic backups: %w", err)
	}
	sources, err := s.store.ListExternalSources(ctx)
	if err != nil {
		return deletion.Plan{}, fmt.Errorf("list external sources: %w", err)
	}
	var plan deletion.Plan
	plan.Remove(deletion.KindExternalBackups, len(slices.DeleteFunc(slices.Clone(backups), func(backup Backup) bool { return backup.DestinationID != id })))
	plan.Detach(deletion.KindExternalRepositories, len(sourcesOfDestination(sources, id)))
	return plan, nil
}

// DeleteDestination retire la destination, ses sources et ses sauvegardes
// d'office ; ses dépôts restent chez le fournisseur, que Kagu n'efface jamais.
// L'opérateur retape le nom. Les identifiants et la clé de secours partent de
// la base avec elle.
func (s *Service) DeleteDestination(ctx context.Context, id, confirmName string) error {
	destination, err := s.store.GetExternalDestination(ctx, id)
	if err != nil {
		return err
	}
	if confirmName != destination.Name {
		return ErrDestinationConfirmName
	}
	if err := s.store.DeleteExternalDestination(ctx, id); err != nil {
		return err
	}
	s.logger.Info("external destination deleted", "destination_id", id)
	s.auditor.Record(ctx, destinationEvent(audit.ResticDestinationDelete, destination, 0))
	s.Supervise(ctx)
	s.changed()
	return nil
}

// ExcludeService sort un service du plan d'une destination ; IncludeService
// l'y remet (R-SAUV-1). Sa sauvegarde d'office part avec la sortie.
func (s *Service) ExcludeService(ctx context.Context, destinationID, serviceID string) error {
	if err := s.judgeExclusion(ctx, destinationID, serviceID); err != nil {
		return err
	}
	exclusion := Exclusion{DestinationID: destinationID, ServiceID: serviceID, CreatedBy: audit.ActorFrom(ctx).WrittenLabel(), CreatedAt: s.now()}
	if err := s.store.InsertExternalExclusion(ctx, exclusion); err != nil {
		return err
	}
	return s.afterPlanChange(ctx, audit.ResticDestinationExclude, destinationID, serviceID)
}

func (s *Service) IncludeService(ctx context.Context, destinationID, serviceID string) error {
	if err := s.judgeExclusion(ctx, destinationID, serviceID); err != nil {
		return err
	}
	if err := s.store.DeleteExternalExclusion(ctx, destinationID, serviceID); err != nil {
		return err
	}
	return s.afterPlanChange(ctx, audit.ResticDestinationInclude, destinationID, serviceID)
}

// judgeExclusion : la destination existe et le service est de ceux qu'un plan
// d'office sauvegarderait (géré, des données) : on ne sort pas ce qui n'y est pas.
func (s *Service) judgeExclusion(ctx context.Context, destinationID, serviceID string) error {
	if _, err := s.store.GetExternalDestination(ctx, destinationID); err != nil {
		return err
	}
	service, err := s.store.ResticService(ctx, serviceID)
	if errors.Is(err, ErrServiceNotFound) {
		return ErrExclusionUnknown
	}
	if err != nil {
		return fmt.Errorf("get declared service: %w", err)
	}
	docker, err := s.store.ResticServiceDocker(ctx, serviceID)
	if err != nil {
		return fmt.Errorf("read service docker inventory: %w", err)
	}
	if !service.Managed || !hasData(service, docker) {
		return ErrExclusionUnknown
	}
	return nil
}

func (s *Service) afterPlanChange(ctx context.Context, verb audit.Action, destinationID, serviceID string) error {
	if err := s.SyncPlan(ctx); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{Action: verb, ObjectID: destinationID, Details: audit.Details{"service_id": serviceID}})
	s.Supervise(ctx)
	s.changed()
	return nil
}

// SetDatabaseIncluded coche ou décoche la base de Kagu pour une destination :
// décochée, sa sauvegarde sort du plan et la nuit n'y envoie plus rien ; un
// choix, sans alerte (R-E3-18). L'archive locale du plan de la base reste.
func (s *Service) SetDatabaseIncluded(ctx context.Context, destinationID string, included bool) error {
	destination, err := s.store.GetExternalDestination(ctx, destinationID)
	if err != nil {
		return err
	}
	if destination.DatabaseIncluded == included {
		return nil
	}
	if err := s.store.SetExternalDatabaseIncluded(ctx, destinationID, included); err != nil {
		return err
	}
	if err := s.SyncPlan(ctx); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{Action: audit.ResticDestinationDatabase, ObjectID: destinationID, ObjectName: destination.Name, Details: audit.Details{"included": strconv.FormatBool(included)}})
	s.Supervise(ctx)
	s.changed()
	return nil
}

// SyncPlan met les sauvegardes d'office d'accord avec le plan : une ligne de
// restic_backups par service du plan et par destination, qui y entre quand le
// service y entre (destination créée, service déclaré, remis dans le plan,
// environnement recoché) et qui part quand il en sort. Un service dont la
// machine n'a pas de dépôt chez la destination n'y entre pas.
func (s *Service) SyncPlan(ctx context.Context) error {
	s.planning.Lock()
	defer s.planning.Unlock()
	destinations, err := s.store.ListExternalDestinations(ctx)
	if err != nil {
		return fmt.Errorf("list external destinations: %w", err)
	}
	services, err := s.store.ListResticServices(ctx)
	if err != nil {
		return fmt.Errorf("list services: %w", err)
	}
	docker, err := s.store.ListResticServiceDocker(ctx)
	if err != nil {
		return fmt.Errorf("list services docker inventory: %w", err)
	}
	sources, err := s.store.ListExternalSources(ctx)
	if err != nil {
		return fmt.Errorf("list external sources: %w", err)
	}
	exclusions, err := s.store.ListExternalExclusions(ctx)
	if err != nil {
		return fmt.Errorf("list external exclusions: %w", err)
	}
	backups, err := s.store.ListResticBackups(ctx)
	if err != nil {
		return fmt.Errorf("list restic backups: %w", err)
	}
	excluded := excludedBy(exclusions)
	planned := map[string]bool{}
	for _, destination := range destinations {
		for _, service := range PlanOf(services, docker, excluded[destination.ID]) {
			if !hasExternalSource(sources, destination.ID, service.MachineID) {
				continue
			}
			planned[plannedKey(destination.ID, service.ID)] = true
			if slices.ContainsFunc(backups, func(backup Backup) bool {
				return backup.DestinationID == destination.ID && backup.ServiceID == service.ID
			}) {
				continue
			}
			if err := s.insertPlannedBackup(ctx, destination, service); err != nil {
				return err
			}
		}
		if err := s.planDatabase(ctx, destination, sources, backups, planned); err != nil {
			return err
		}
	}
	for _, backup := range backups {
		if backup.DestinationID == "" || planned[plannedKeyOf(backup)] {
			continue
		}
		if err := s.store.DeleteResticBackup(ctx, backup.ID); err != nil && !errors.Is(err, ErrBackupNotFound) {
			return err
		}
	}
	return nil
}

// plannedKey nomme une ligne du plan : le service d'une destination, ou la
// base (databasePlanned) ; plannedKeyOf la tire d'une sauvegarde écrite.
func plannedKey(destinationID, subject string) string {
	return destinationID + "/" + subject
}

func plannedKeyOf(backup Backup) string {
	if backup.Scope == agentwire.ResticScopeDatabase {
		return plannedKey(backup.DestinationID, databasePlanned)
	}
	return plannedKey(backup.DestinationID, backup.ServiceID)
}

// insertPlannedBackup écrit la ligne qui porte l'état de la sauvegarde d'un
// service vers une destination. Son nom est pris ; il porte alors le début de
// l'identifiant du service.
func (s *Service) insertPlannedBackup(ctx context.Context, destination Destination, service ServiceRef) error {
	id, err := ident.New()
	if err != nil {
		return fmt.Errorf("new backup id: %w", err)
	}
	user, err := agentwire.ResticUserFor(service.MachineID)
	if err != nil {
		return ErrSourceUnknown
	}
	planned := Backup{
		ID: id, Name: service.Name + " → " + destination.Name, SourceMachineID: service.MachineID, Scope: agentwire.ResticScopeService,
		ServiceID: service.ID, DestinationID: destination.ID, RepoUser: user, Schedule: ScheduleDaily, Retention: destination.Retention,
		CreatedAt: s.now(),
	}
	err = s.store.InsertResticBackup(ctx, planned)
	if errors.Is(err, ErrBackupExists) {
		planned.Name += " (" + service.ID[:min(len(service.ID), 8)] + ")"
		err = s.store.InsertResticBackup(ctx, planned)
	}
	if err != nil {
		return err
	}
	s.logger.Info("restic backup planned", "backup_id", id, "destination_id", destination.ID, "service_id", service.ID)
	return nil
}
