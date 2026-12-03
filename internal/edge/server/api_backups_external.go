package server

import (
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
)

// Les destinations externes (E3) : un stockage S3 loué, un dépôt par machine
// source. Créer, tester, supprimer une destination, sortir un service du plan
// et cocher un environnement sont des gestes de niveau 3 : un secret se saisit,
// aucun jeton n'y va. La clé de secours se montre dans la réponse de la
// création, UNE fois ; aucune route ne la rend jamais ensuite, et aucune ne
// rend un identifiant ou un mot de passe : la page lit l'aperçu des
// sauvegardes, qui n'en porte aucun.

// Une machine source et ses identifiants, bornés à son préfixe chez le
// fournisseur (R-E3-14). Chez SFTP, access_key est le compte de la machine et
// secret_key reste vide : sa clé SSH, la machine la tire elle-même.
type externalSourceRequest struct {
	MachineID string `json:"machine_id"`
	AccessKey string `json:"access_key"` // #nosec G117 -- saisi à la création, scellé en base, jamais rendu.
	SecretKey string `json:"secret_key"` // #nosec G117 -- idem.
}

type externalDestinationRequest struct {
	// Vide : s3.
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	Bucket   string `json:"bucket"`
	Region   string `json:"region"`
	// Vide : le nom du produit.
	Prefix  string                  `json:"prefix"`
	Sources []externalSourceRequest `json:"sources"`
}

// La destination créée et sa clé de secours : la seule fois où elle se rend.
type externalDestinationCreatedJSON struct {
	ID          string `json:"id"`
	RecoveryKey string `json:"recovery_key"`
}

type externalDestinationDeleteRequest struct {
	// Le nom de la destination, retapé.
	ConfirmName string `json:"confirm_name"`
}

type environmentBackupRequest struct {
	Backup bool `json:"backup"`
}

func (s *Server) createExternalDestination(w http.ResponseWriter, r *http.Request) {
	var request externalDestinationRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	definition := restic.DestinationDefinition{
		Kind: request.Kind, Name: request.Name, Endpoint: request.Endpoint, Bucket: request.Bucket, Region: request.Region, Prefix: request.Prefix,
		Sources: httpx.ConvertAll(request.Sources, func(source externalSourceRequest) restic.SourceCredentials {
			return restic.SourceCredentials{MachineID: source.MachineID, AccessKey: source.AccessKey, SecretKey: source.SecretKey}
		}),
	}
	created, err := s.restic.CreateDestination(r.Context(), definition)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, externalDestinationCreatedJSON{ID: created.Destination.ID, RecoveryKey: created.RecoveryKey.Shown()})
}

// testExternalDestination joue « Tester » : l'ordre part à chaque source, le
// verdict arrive par leur signal.
func (s *Server) testExternalDestination(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !s.readAPI(w, r, &request) {
		return
	}
	s.finishAPIAction(w, r, s.restic.TestDestination(r.Context(), r.PathValue("id")), restic.ErrDestinationNotFound)
}

// addExternalSource ajoute une machine source, avec SES identifiants. Le
// refus d'une destination qui ne sert qu'une machine vient du composant
// (409 restic.destination_single_machine) ; le handler ne le recalcule pas.
func (s *Server) addExternalSource(w http.ResponseWriter, r *http.Request) {
	var request externalSourceRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	credentials := restic.SourceCredentials{MachineID: request.MachineID, AccessKey: request.AccessKey, SecretKey: request.SecretKey}
	s.finishAPIAction(w, r, s.restic.AddSource(r.Context(), r.PathValue("id"), credentials), restic.ErrDestinationNotFound)
}

func (s *Server) getExternalDestinationDeletePlan(w http.ResponseWriter, r *http.Request) {
	plan, err := s.restic.DeletePlan(r.Context(), r.PathValue("id"))
	s.writeDeletionPlan(w, r, plan, err, restic.ErrDestinationNotFound)
}

func (s *Server) deleteExternalDestination(w http.ResponseWriter, r *http.Request) {
	var request externalDestinationDeleteRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	s.finishAPIAction(w, r, s.restic.DeleteDestination(r.Context(), r.PathValue("id"), request.ConfirmName), restic.ErrDestinationNotFound)
}

// excludeService sort un service du plan d'une destination ; includeService
// l'y remet.
func (s *Server) excludeService(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !s.readAPI(w, r, &request) {
		return
	}
	s.finishAPIAction(w, r, s.restic.ExcludeService(r.Context(), r.PathValue("id"), r.PathValue("service")), restic.ErrDestinationNotFound)
}

func (s *Server) includeService(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !s.readAPI(w, r, &request) {
		return
	}
	s.finishAPIAction(w, r, s.restic.IncludeService(r.Context(), r.PathValue("id"), r.PathValue("service")), restic.ErrDestinationNotFound)
}

type destinationDatabaseRequest struct {
	Included bool `json:"included"`
}

// setDestinationDatabase coche ou décoche la base de Kagu pour une destination :
// décochée, elle sort du plan, sans alerte (R-E3-18).
func (s *Server) setDestinationDatabase(w http.ResponseWriter, r *http.Request) {
	var request destinationDatabaseRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	s.finishAPIAction(w, r, s.restic.SetDatabaseIncluded(r.Context(), r.PathValue("id"), request.Included), restic.ErrDestinationNotFound)
}

// setEnvironmentBackup coche ou décoche la sauvegarde d'un environnement :
// l'annuaire écrit la case, la sauvegarde remet son plan d'accord (R-E3-18).
func (s *Server) setEnvironmentBackup(w http.ResponseWriter, r *http.Request) {
	var request environmentBackupRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	if s.failed(w, r, s.directory.SetEnvironmentBackup(r.Context(), r.PathValue("id"), request.Backup), directory.ErrEnvironmentNotFound) {
		return
	}
	s.finishAPIAction(w, r, s.restic.SyncPlan(r.Context()), nil)
}

// Ce que la page Sauvegardes lit des destinations : des faits, jamais un
// secret. verify est la vérification du dépôt de la machine par elle-même.
type overviewDestinationJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint"`
	Bucket   string `json:"bucket"`
	Region   string `json:"region"`
	Prefix   string `json:"prefix"`
	// L'empreinte de l'hôte SFTP, épinglée au premier test ; vide avant, et pour S3.
	SFTPHostKeyFP string                `json:"sftp_host_key_fp"`
	Retention     overviewRetentionJSON `json:"retention"`
	CreatedAt     time.Time             `json:"created_at"`
	Test          overviewTestJSON      `json:"test"`
	Verdict       overviewVerdictJSON   `json:"verdict"`
	// closed : la destination ouvre le dépôt des autres machines et en a
	// plusieurs ; plus aucun ordre ne part vers ses sources (R-SAUV-9).
	Closed bool `json:"closed"`
	// La base de Kagu part chez cette destination (R-E3-2).
	DatabaseIncluded bool                            `json:"database_included"`
	Sources          []overviewDestinationSourceJSON `json:"sources"`
	Services         []overviewPlanServiceJSON       `json:"services"`
}

// Le verdict de « Tester » : sent, succeeded, failed ou refused, vide si jamais
// tenté ; reason est un mot fermé.
type overviewTestJSON struct {
	State  string     `json:"state"`
	Reason string     `json:"reason"`
	At     *time.Time `json:"at"`
}

// Le verdict de « Tester » (R-E3-14, R-E3-15) : true, false, ou null pour
// « non vérifié ». unlocked_reason est l'issue fermée du témoin qui a manqué.
type overviewVerdictJSON struct {
	Locked         *bool  `json:"locked"`
	Scoped         *bool  `json:"scoped"`
	SingleMachine  *bool  `json:"single_machine"`
	UnlockedReason string `json:"unlocked_reason"`
}

type overviewDestinationSourceJSON struct {
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	RepoPath    string `json:"repo_path"`
	// La clé publique de la machine, à poser chez un fournisseur SFTP ; vide
	// avant sa mise à disposition, et pour S3. Jamais la privée.
	SFTPPublicKey string     `json:"sftp_public_key"`
	ProvisionedAt *time.Time `json:"provisioned_at"`
	// La dernière mise à disposition : sent, succeeded, failed ou refused.
	ProvisionState  string             `json:"provision_state"`
	ProvisionReason string             `json:"provision_reason"`
	LastForget      *lastForgetJSON    `json:"last_forget"`
	Verify          overviewVerifyJSON `json:"verify"`
}

// Un service que le plan d'office sauvegarderait : planned, excluded (sorti par
// l'opérateur : excluded_by et excluded_at) ou env_off (son environnement est
// décoché : un choix, sans alerte).
type overviewPlanServiceJSON struct {
	ServiceID   string     `json:"service_id"`
	ServiceName string     `json:"service_name"`
	MachineID   string     `json:"machine_id"`
	MachineName string     `json:"machine_name"`
	State       string     `json:"state"`
	ExcludedBy  string     `json:"excluded_by"`
	ExcludedAt  *time.Time `json:"excluded_at"`
}

// La case d'un environnement : coché, ses services entrent au plan.
type overviewEnvironmentJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ProjectName string `json:"project_name"`
	Main        bool   `json:"main"`
	Backup      bool   `json:"backup"`
}

func overviewDestinationToJSON(destination restic.DestinationView) overviewDestinationJSON {
	retention := destination.Retention
	return overviewDestinationJSON{
		ID: destination.ID, Name: destination.Name, Kind: destination.Kind, Endpoint: destination.Endpoint, Bucket: destination.Bucket,
		Region: destination.Region, Prefix: destination.Prefix, SFTPHostKeyFP: destination.SFTPHostKeyFP, CreatedAt: destination.CreatedAt.UTC(),
		Retention: overviewRetentionJSON{
			Known: true, Applied: true, KeepLast: retention.Last, KeepDaily: retention.Daily, KeepWeekly: retention.Weekly,
			KeepMonthly: retention.Monthly, KeepYearly: retention.Yearly,
		},
		Test: overviewTestJSON{State: destination.Test.State, Reason: destination.Test.Reason, At: httpx.TimeOrNil(destination.Test.At)},
		Verdict: overviewVerdictJSON{
			Locked: destination.Verdict.Locked, Scoped: destination.Verdict.Scoped, SingleMachine: destination.Verdict.SingleMachine,
			UnlockedReason: destination.Verdict.UnlockedReason,
		},
		Closed:           destination.Closed,
		DatabaseIncluded: destination.DatabaseIncluded,
		Sources:          httpx.ConvertAll(destination.Sources, overviewDestinationSourceToJSON),
		Services:         httpx.ConvertAll(destination.Services, overviewPlanServiceToJSON),
	}
}

func overviewDestinationSourceToJSON(source restic.DestinationSourceView) overviewDestinationSourceJSON {
	out := overviewDestinationSourceJSON{
		MachineID: source.MachineID, MachineName: source.MachineName, RepoPath: source.RepoPath, SFTPPublicKey: source.SFTPPublicKey,
		ProvisionedAt: httpx.TimeOrNil(source.ProvisionedAt), ProvisionState: source.Provision.State, ProvisionReason: source.Provision.Reason,
		Verify: overviewVerifyToJSON(source.Verify),
	}
	if source.Retain.State != "" {
		out.LastForget = &lastForgetJSON{At: httpx.TimeOrNil(source.Retain.At), State: source.Retain.State, Reason: source.Retain.Reason}
	}
	return out
}

func overviewPlanServiceToJSON(service restic.PlanServiceView) overviewPlanServiceJSON {
	return overviewPlanServiceJSON{
		ServiceID: service.ServiceID, ServiceName: service.ServiceName, MachineID: service.MachineID, MachineName: service.MachineName,
		State: service.State, ExcludedBy: service.ExcludedBy, ExcludedAt: httpx.TimeOrNil(service.ExcludedAt),
	}
}

func overviewEnvironmentToJSON(environment restic.EnvironmentRef) overviewEnvironmentJSON {
	return overviewEnvironmentJSON{
		ID: environment.ID, Name: environment.Name, ProjectName: environment.ProjectName, Main: environment.Main, Backup: environment.Backup,
	}
}
