package server

import (
	"net/http"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/proxmox"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La méthode « * » : toutes, pour un fourre-tout.
const anyMethod = "*"

// frontPattern est le fourre-tout du front : la seule route dont les fichiers
// compilés s'servent sans identifiants.
const frontPattern = "/"

type route struct {
	method  string
	pattern string
	handler http.HandlerFunc
}

// L'arbre des routes, figé par routes_test.go : tout ajout casse le test,
// c'est voulu. Sous /api, ce que le front appelle, en JSON : une route par
// lecture, une route par action. Sous /agent, ce que l'agent d'une machine
// appelle (paquet agentapi) ; sous /ping, ce qu'un cron appelle, sans
// authentification : le jeton est le secret (paquet ping). Sous /statut, la
// page publique et ses routes, sans authentification et limitées en débit
// (paquet public). Ces trois paquets déclarent leurs routes, montées ici à
// leur place. Tout le reste est le front, servi par spa.go. Ce qui revient à
// l'opérateur passe par son authentification, ou attend la première
// configuration tant qu'aucun compte n'existe : voir auth_middleware.go.
func (s *Server) routes() []route {
	routes := []route{
		{"GET", "/api/session", s.session},
		{"PUT", "/api/session/language", s.setLanguage},
		{"GET", "/api/i18n/{code}", s.catalogAPI},
		{"GET", "/api/counts", s.counts},
		{"GET", "/api/events", s.events},
		{"GET", "/api/machines", s.listMachines},
		{"POST", "/api/machines/tokens", s.grantsAuthority(s.createMachineToken)},
		{"DELETE", "/api/machines/tokens/{id}", s.cancelMachineToken},
		{"GET", "/api/machines/tokens/{id}/progress", s.getTokenProgress},
		{"GET", "/api/machines/{id}", s.getMachine},
		{"DELETE", "/api/machines/{id}", s.removeMachine},
		{"GET", "/api/machines/{id}/delete-plan", s.getMachineDeletePlan},
		{"POST", "/api/machines/{id}/actions/reenroll", s.grantsAuthority(s.reenrollMachine)},
		{"POST", "/api/machines/{id}/actions/replace", s.replaceMachine},
		{"POST", "/api/machines/{id}/actions/ping", s.pingAgent},
		{"POST", "/api/machines/{id}/actions/request-right", s.requestRight},
		{"GET", "/api/machines/{id}/agent-update", s.getAgentUpdate},
		{"POST", "/api/machines/{id}/actions/update-agent", s.updateAgent},
		{"POST", "/api/machines/{id}/actions/rollback-agent", s.rollbackAgent},
		{"GET", "/api/agent-updates", s.listAgentUpdates},
		{"GET", "/api/agent-migration", s.getAgentMigration},
		{"PUT", "/api/machines/{id}/update-last", s.setUpdateLast},
		{"PUT", "/api/machines/{id}/role", s.setRole},
		{"PUT", "/api/machines/{id}/placement", s.setPlacement},
		{"PUT", "/api/machines/{id}/base-domain", s.setBaseDomain},
		{"PUT", "/api/machines/{id}/public-name", s.setPublicName},
		{"POST", "/api/machines/{id}/actions/check-base-domain", s.checkBaseDomain},
		{"GET", "/api/machines/{id}/thresholds", s.getMachineThresholds},
		{"PUT", "/api/machines/{id}/thresholds/{resource}", s.setMachineThreshold},
		{"DELETE", "/api/machines/{id}/thresholds/{resource}", s.clearMachineThreshold},
		{"GET", "/api/machines/{id}/storage", s.getMachineStorage},
		{"POST", "/api/machines/{id}/actions/check-updates", s.checkUpdates},
		{"GET", "/api/machines/{id}/resources", s.getMachineResources},
		{"GET", "/api/machines/{id}/resources/history", s.getMachineHistory},
		{"GET", "/api/resources", s.listResources},
		{"GET", "/api/machines/{id}/containers", s.listMachineContainers},
		{"GET", "/api/machines/{id}/network", s.getMachineNetwork},
		{"GET", "/api/machines/{id}/probes", s.listMachineProbes},
		{"GET", "/api/machines/{id}/ssh-keys", s.getMachineSSHKeys},
		{"GET", "/api/machines/{id}/exposure", s.getMachineExposure},
		// Marquer attendu, reconnaître, tout marquer : le niveau 3 de E2, de
		// l'interface seule. Aucun jeton, aucun verbe, rien dans apply.
		{"PUT", "/api/machines/{id}/expected-ports/{proto}/{port}", s.markPortExpected},
		{"DELETE", "/api/machines/{id}/expected-ports/{proto}/{port}", s.unmarkPortExpected},
		{"POST", "/api/machines/{id}/exposure/accept-all", s.acceptAllExposure},
		{"PUT", "/api/ssh-keys/known/{fingerprint}", s.recogniseKey},
		{"DELETE", "/api/ssh-keys/known/{fingerprint}", s.forgetKey},
		{"GET", "/api/machines/{id}/systemd-units", s.getMachineSystemdUnits},
		{"GET", "/api/machines/{id}/maintenance", s.getMachineMaintenance},
		{"GET", "/api/machines/{id}/diagnosis", s.getMachineDiagnosis},
		{"GET", "/api/services/{id}/diagnosis", s.getServiceDiagnosis},
		{"GET", "/api/machines/{id}/proxmox", s.getMachineProxmox},
		{"PUT", "/api/machines/{id}/proxmox", s.setMachineProxmox},
		// Un retrait en action et non en DELETE /api/machines/{id}/proxmox : ce
		// motif recoupe DELETE /api/machines/tokens/{id} (tokens/proxmox), et le
		// multiplexeur de Go refuse deux motifs dont aucun n'est plus précis.
		{"POST", "/api/machines/{id}/actions/remove-proxmox", s.removeMachineProxmox},
		// Relire l'hôte tout de suite : après avoir collé les commandes pveum de la
		// fiche, l'opérateur n'attend pas les cinq minutes du relevé.
		{"POST", "/api/machines/{id}/actions/refresh-proxmox", s.refreshMachineProxmox},
		// Une route par geste et non un joker : le registre des verbes associe un
		// verbe à une route, un joker rendrait la liste blanche d'un jeton floue.
		{"POST", "/api/machines/{id}/proxmox/guests/{vmid}/actions/start", s.actOnProxmoxGuest(proxmox.VerbStart)},
		{"POST", "/api/machines/{id}/proxmox/guests/{vmid}/actions/shutdown", s.actOnProxmoxGuest(proxmox.VerbShutdown)},
		{"POST", "/api/machines/{id}/proxmox/guests/{vmid}/actions/snapshot", s.actOnProxmoxGuest(proxmox.VerbSnapshot)},
		{"POST", "/api/machines/{id}/proxmox/guests/{vmid}/actions/snapshot-delete", s.actOnProxmoxGuest(proxmox.VerbSnapshotDelete)},
		{"POST", "/api/certificate/inspect", s.inspectCertificate},
		{"GET", "/api/firewalls", s.listFirewalls},
		{"POST", "/api/firewalls", s.createFirewall},
		{"GET", "/api/firewalls/{id}", s.getFirewall},
		{"PUT", "/api/firewalls/{id}", s.updateFirewall},
		{"DELETE", "/api/firewalls/{id}", s.deleteFirewall},
		{"GET", "/api/firewalls/{id}/rules", s.listFirewallRules},
		{"GET", "/api/firewalls/{id}/interfaces", s.listFirewallInterfaces},
		{"GET", "/api/firewalls/{id}/leases", s.listFirewallLeases},
		{"GET", "/api/firewalls/{id}/flows", s.listFirewallFlows},
		{"GET", "/api/ssh-keys", s.getSSHKeyMatrix},
		{"GET", "/api/network", s.listNetworks},
		{"GET", "/api/containers", s.listContainers},
		{"GET", "/api/containers/{id}", s.getContainer},
		{"GET", "/api/containers/{id}/transitions", s.listContainerTransitions},
		{"GET", "/api/containers/{id}/logs", s.getContainerLogs},
		{"GET", "/api/containers/{id}/logs/stream", s.streamContainerLogs},
		{"GET", "/api/directory/services", s.listDeclaredServices},
		{"GET", "/api/catalog", s.listCatalog},
		{"GET", "/api/catalog/{name}", s.getCatalogModel},
		{"GET", "/api/catalog/{name}/assistant", s.getCatalogAssistant},
		{"GET", "/api/catalog/{name}/icon", s.getCatalogIcon},
		{"POST", "/api/catalog/install", s.installCatalogModel},
		{"POST", "/api/catalog/import", s.importCatalogByPerson},
		{"POST", "/api/directory/services", s.createDeclaredService},
		{"GET", "/api/directory/services/{id}", s.getDeclaredService},
		{"PUT", "/api/directory/services/{id}", s.updateDeclaredService},
		{"DELETE", "/api/directory/services/{id}", s.deleteDeclaredService},
		{"GET", "/api/directory/services/{id}/delete-plan", s.getDeclaredServiceDeletePlan},
		{"GET", "/api/directory/services/{id}/links", s.getServiceLinks},
		{"GET", "/api/directory/services/{id}/deploy-plan", s.getDeployPlan},
		{"GET", "/api/directory/services/{id}/model-update", s.getModelUpdate},
		{"GET", "/api/directory/services/{id}/variables", s.listServiceVariables},
		{"GET", "/api/directory/services/{id}/files", s.listServiceFiles},
		{"GET", "/api/directory/services/{id}/files/{unit}/{name...}", s.getServiceFile},
		{"GET", "/api/directory/services/{id}/releases", s.listReleases},
		{"GET", "/api/directory/services/{id}/releases/{number}", s.getRelease},
		{"PUT", "/api/directory/services/{id}/releases/{number}/label", s.renameRelease},
		{"POST", "/api/directory/services/{id}/actions/deploy", s.deployService},
		{"POST", "/api/directory/services/{id}/actions/redeploy", s.redeployService},
		{"POST", "/api/directory/services/{id}/actions/update-model", s.updateModel},
		{"POST", "/api/directory/services/{id}/actions/revert", s.revertService},
		{"POST", "/api/directory/services/{id}/actions/revert-with-data", s.revertServiceWithData},
		{"POST", "/api/directory/services/{id}/actions/keep", s.keepService},
		{"POST", "/api/directory/services/{id}/actions/move", s.moveService},
		{"POST", "/api/directory/services/{id}/actions/propose-adoption", s.proposeAdoption},
		{"POST", "/api/directory/services/{id}/actions/adopt", s.adoptService},
		{"POST", "/api/directory/services/{id}/actions/unadopt", s.unadoptService},
		{"POST", "/api/directory/services/{id}/actions/stop", s.stopService},
		{"POST", "/api/directory/services/{id}/actions/start", s.startService},
		{"POST", "/api/directory/services/{id}/actions/remove", s.removeService},
		{"POST", "/api/directory/services/{id}/actions/purge", s.purgeService},
		{"POST", "/api/directory/services/{id}/addresses", s.addServiceAddress},
		{"POST", "/api/directory/services/{id}/actions/settle-public-url", s.settlePublicURL},
		{"DELETE", "/api/directory/services/{id}/addresses/{address}", s.removeServiceAddress},
		{"PUT", "/api/directory/services/{id}/addresses/{address}", s.updateServiceAddress},
		{"PUT", "/api/directory/services/{id}/addresses/{address}/protection", s.protectServiceAddress},
		{"POST", "/api/directory/services/{id}/addresses/actions/check", s.checkServiceAddresses},
		{"PUT", "/api/directory/units/{id}/update-policy", s.setUnitUpdatePolicy},
		{"POST", "/api/directory/units/{id}/actions/upgrade", s.upgradeUnit},
		{"GET", "/api/projects", s.listShownProjects},
		{"GET", "/api/environments/{id}", s.getEnvironment},
		{"GET", "/api/directory/projects", s.listProjects},
		{"POST", "/api/directory/projects", s.createProject},
		{"GET", "/api/directory/projects/{id}", s.getProject},
		{"PUT", "/api/directory/projects/{id}", s.updateProject},
		{"DELETE", "/api/directory/projects/{id}", s.deleteProject},
		{"POST", "/api/directory/projects/{id}/environments", s.createEnvironment},
		{"DELETE", "/api/environments/{id}", s.deleteEnvironment},
		{"GET", "/api/environments/{id}/delete-plan", s.getEnvironmentDeletePlan},
		{"GET", "/api/environments/{id}/copy-plan", s.getEnvironmentCopyPlan},
		{"POST", "/api/environments/{id}/actions/copy", s.copyEnvironment},
		{"GET", "/api/directory/projects/{id}/delete-plan", s.getProjectDeletePlan},
		{"GET", "/api/directory/placement-choices", s.listPlacementChoices},
		{"GET", "/api/directory/proposed-port", s.getProposedPort},
		{"POST", "/api/directory/links", s.createLink},
		{"DELETE", "/api/directory/links/{id}", s.deleteLink},
		{"POST", "/api/directory/links/{id}/actions/confirm", s.confirmLink},
		{"POST", "/api/directory/links/{id}/actions/dismiss", s.dismissLink},
		{"POST", "/api/directory/links/{id}/actions/restore", s.restoreLink},
		{"GET", "/api/directory/gaps", s.getDirectoryGaps},
		{"GET", "/api/directory/proposal", s.getDirectoryProposal},
		{"GET", "/api/directory/address-proposal", s.getAddressProposal},
		{"POST", "/api/directory/ignored", s.ignoreKey},
		{"DELETE", "/api/directory/ignored", s.unignoreKey},
		{"GET", "/api/manifest/export", s.exportManifest},
		{"POST", "/api/manifest/plan", s.planManifest},
		{"POST", "/api/manifest/apply", s.applyManifest},
		{"GET", "/api/manifest/applies", s.listApplies},
		{"GET", "/api/manifest/applies/{id}", s.getApply},
		{"GET", "/api/probes", s.listProbes},
		{"POST", "/api/probes", s.createProbe},
		{"GET", "/api/probes/{id}", s.getProbe},
		{"PUT", "/api/probes/{id}", s.updateProbe},
		{"DELETE", "/api/probes/{id}", s.deleteProbe},
		{"GET", "/api/probes/{id}/delete-plan", s.getProbeDeletePlan},
		{"POST", "/api/probes/{id}/actions/pause", s.pauseProbe},
		{"POST", "/api/probes/{id}/actions/resume", s.resumeProbe},
		{"GET", "/api/jobs", s.listJobs},
		{"POST", "/api/jobs", s.createJob},
		{"GET", "/api/jobs/{id}", s.getJob},
		{"PUT", "/api/jobs/{id}", s.updateJob},
		{"DELETE", "/api/jobs/{id}", s.deleteJob},
		{"GET", "/api/jobs/{id}/delete-plan", s.getJobDeletePlan},
		{"POST", "/api/jobs/{id}/actions/pause", s.pauseJob},
		{"POST", "/api/jobs/{id}/actions/resume", s.resumeJob},
		{"POST", "/api/jobs/{id}/actions/regenerate-token", s.regenerateJobToken},
		{"GET", "/api/status/components", s.listComponents},
		{"POST", "/api/status/components", s.createComponent},
		{"GET", "/api/status/components/{id}", s.getComponent},
		{"PUT", "/api/status/components/{id}", s.updateComponent},
		{"DELETE", "/api/status/components/{id}", s.deleteComponent},
		{"GET", "/api/status/components/{id}/delete-plan", s.getComponentDeletePlan},
		{"POST", "/api/status/components/reset", s.returnToAutomatic},
		{"GET", "/api/status/incidents", s.listIncidents},
		{"POST", "/api/status/incidents", s.openIncident},
		{"GET", "/api/status/incidents/{id}", s.getIncident},
		{"PUT", "/api/status/incidents/{id}", s.changeIncident},
		{"DELETE", "/api/status/incidents/{id}", s.deleteIncident},
		{"POST", "/api/status/incidents/{id}/updates", s.addIncidentUpdate},
		{"GET", "/api/attention", s.listAttention},
		{"GET", "/api/first-steps", s.listFirstSteps},
		{"GET", "/api/alerts", s.listAlerts},
		{"GET", "/api/alerts/channels", s.listChannels},
		{"POST", "/api/alerts/channels", s.createChannel},
		{"GET", "/api/alerts/channels/{id}", s.getChannel},
		{"PUT", "/api/alerts/channels/{id}", s.updateChannel},
		{"DELETE", "/api/alerts/channels/{id}", s.deleteChannel},
		{"POST", "/api/alerts/channels/{id}/actions/test", s.testChannel},
		{"GET", "/api/alerts/mutes", s.listMutes},
		{"POST", "/api/alerts/mutes", s.createMute},
		{"DELETE", "/api/alerts/mutes/{id}", s.deleteMute},
		{"POST", "/api/alerts/actions/acknowledge", s.acknowledgeAlerts},
		{"GET", "/api/alerts/{id}", s.getAlert},
		{"POST", "/api/alerts/{id}/actions/acknowledge", s.acknowledgeAlert},
		{"GET", "/api/token/verbs", s.listTokenVerbs},
		{"GET", "/api/gestures", s.listGestures},
		{"GET", "/api/verb-requests", s.listVerbRequests},
		{"POST", "/api/verb-requests/{id}/actions/confirm", s.confirmVerbRequest},
		{"POST", "/api/verb-requests/{id}/actions/reject", s.rejectVerbRequest},
		{"GET", "/api/settings/api-tokens", s.listAPITokens},
		{"POST", "/api/settings/api-tokens", s.grantsAuthority(s.createAPIToken)},
		{"PUT", "/api/settings/api-tokens/{id}/reach", s.grantsAuthority(s.setAPITokenReach)},
		{"POST", "/api/settings/api-tokens/revoke-all", s.revokeAllAPITokens},
		{"DELETE", "/api/settings/api-tokens/{id}", s.revokeAPIToken},
		{"POST", "/api/settings/api-tokens/{id}/actions/resume-requests", s.resumeVerbRequests},
		{"GET", "/api/settings/mcp", s.getMCPCheck},
		{"GET", "/api/settings/thresholds", s.getThresholds},
		{"PUT", "/api/settings/thresholds/{resource}", s.setThreshold},
		{"GET", "/api/settings/reminder", s.getReminderSettings},
		{"PUT", "/api/settings/reminder", s.setReminderSettings},
		{"GET", "/api/settings/lifecycle", s.getLifecycleSettings},
		{"PUT", "/api/settings/lifecycle", s.setLifecycleSettings},
		{"GET", "/api/settings/mail", s.getMailSettings},
		{"PUT", "/api/settings/mail", s.setMailSettings},
		{"POST", "/api/settings/mail/actions/test", s.testMailSettings},
		{"GET", "/api/auth", s.getAuth},
		{"POST", "/api/auth/setup", s.setupAuth},
		{"POST", "/api/auth/login", s.login},
		{"POST", "/api/auth/logout", s.logout},
		{"GET", "/api/auth/sessions", s.listOperatorSessions},
		{"DELETE", "/api/auth/sessions/{id}", s.closeOperatorSession},
		{"POST", "/api/auth/sessions/actions/close-others", s.closeOtherSessions},
		{"PUT", "/api/auth/password", s.changeAuthPassword},
		{"POST", "/api/auth/reauth", s.reauth},
		{"GET", "/api/auth/totp/proposal", s.proposeTOTP},
		{"POST", "/api/auth/totp", s.enableTOTP},
		{"DELETE", "/api/auth/totp", s.disableTOTP},
		{"GET", "/api/audit", s.listAudit},
		{"GET", "/api/audit/forwarding", s.auditForwarding},
		{"GET", "/api/actions", s.listActions},
		{"GET", "/api/actions/{id}", s.getActionRun},
		{"GET", "/api/agents/server-key", s.getServerKey},
		{"GET", "/api/agents/activity", s.listAgentActivity},
		{"GET", "/api/backups", s.getBackups},
		{"GET", "/api/backups/overview", s.getBackupOverview},
		{"GET", "/api/backups/runs", s.getBackupRuns},
		{"POST", "/api/backups/keyring", s.createBackupKeyring},
		{"POST", "/api/backups/destinations", s.createBackupDestination},
		{"DELETE", "/api/backups/destinations/{id}", s.deleteBackupDestination},
		{"PUT", "/api/backups/plans/{subject}", s.saveBackupPlan},
		{"DELETE", "/api/backups/plans/{subject}", s.deleteBackupPlan},
		{"POST", "/api/backups/plans/{subject}/actions/run", s.runBackup},
		// Une destination externe (un stockage S3 loué) n'est pas une destination
		// de plan par archives : son dépôt est celui de chaque machine source.
		{"POST", "/api/backups/external-destinations", s.createExternalDestination},
		{"POST", "/api/backups/external-destinations/{id}/actions/test", s.testExternalDestination},
		{"POST", "/api/backups/external-destinations/{id}/sources", s.addExternalSource},
		{"GET", "/api/backups/external-destinations/{id}/delete-plan", s.getExternalDestinationDeletePlan},
		{"DELETE", "/api/backups/external-destinations/{id}", s.deleteExternalDestination},
		{"PUT", "/api/backups/external-destinations/{id}/exclusions/{service}", s.excludeService},
		{"DELETE", "/api/backups/external-destinations/{id}/exclusions/{service}", s.includeService},
		{"PUT", "/api/backups/external-destinations/{id}/database", s.setDestinationDatabase},
		{"PUT", "/api/environments/{id}/backup", s.setEnvironmentBackup},
		// Restic : une cible est une machine, une sauvegarde part d'une machine
		// source. La machine est dans le chemin : la portée d'un jeton se juge
		// sur elle, comme pour les gestes Proxmox.
		{"POST", "/api/machines/{id}/actions/restic-target-setup", s.setupResticTarget},
		{"POST", "/api/machines/{id}/actions/restic-target-remove", s.removeResticTarget},
		{"POST", "/api/machines/{id}/restic-backups", s.createResticBackup},
		{"PUT", "/api/machines/{id}/restic-backups/{backup}", s.updateResticBackup},
		{"DELETE", "/api/machines/{id}/restic-backups/{backup}", s.deleteResticBackup},
		{"POST", "/api/machines/{id}/restic-backups/{backup}/actions/run", s.runResticBackup},
		{"POST", "/api/machines/{id}/restic-backups/{backup}/actions/verify", s.verifyResticBackup},
		{"POST", "/api/machines/{id}/restic-backups/{backup}/actions/browse", s.browseResticBackup},
		{"POST", "/api/machines/{id}/restic-backups/{backup}/actions/restore", s.restoreResticBackup},
		{"POST", "/api/machines/{id}/restic-backups/{backup}/actions/restore-in-place", s.restoreResticBackupInPlace},
		{"GET", "/api/machines/{id}/restic-backups/{backup}/restorations/{subject}", s.resticRestoreSteps},
		{"POST", mcpPattern, s.serveMCP},
		{"GET", mcpPattern, s.serveMCP},
		{"DELETE", mcpPattern, s.serveMCP},
		{anyMethod, mcpPattern, s.serveMCP},
		{anyMethod, mcpUnknownPattern, s.unknownMCPRoute},
		{anyMethod, "/api/", s.apiUnknown},
		{"GET", releaseFilesPattern, s.serveReleaseFile},
	}
	add := func(method, pattern string, handler http.HandlerFunc) {
		routes = append(routes, route{method, pattern, handler})
	}
	s.agent.Routes(add)
	s.pings.Routes(add)
	s.public.Routes(add)
	return append(routes, route{anyMethod, frontPattern, s.serveApp})
}

// Les routes de flux : elles restent ouvertes tant que leur client y est, et
// n'ont pas de durée d'écriture (limits.go). Le journal d'un conteneur, les
// flux des onglets et des visiteurs, celui de l'agent : chacun envoie un
// ping régulier, un client parti se voit à l'écriture. Toute autre route est
// bornée par défaut. Une route de flux de plus se dit ici.
var streamRoutes = []string{
	"GET /api/events", "GET /api/containers/{id}/logs/stream",
	"GET /statut/{slug}/api/events",
	"GET /agent/stream",
	"GET " + mcpPattern,
}

// Les routes de transfert : un colis, un relais restic (jusqu'à 256 Mio par
// requête). Pas de durée d'écriture non plus, mais coupées quand plus aucun
// octet ne passe pendant transferIdleTimeout.
var transferRoutes = []string{
	"GET " + agentwire.ParcelRoute + "{parcel}/{name}", "PUT " + agentwire.ParcelRoute + "{parcel}/{name}",
	anyMethod + " " + agentwire.ResticRelayRoute + "{target}/",
	"GET " + agentwire.ResticRelayBodyRoute + "{id}", "POST " + agentwire.ResticRelayResponseRoute + "{id}",
	"GET " + releaseFilesPattern,
}

// Les routes qui ont leur propre durée d'écriture : browse, qui attend la
// cible plus longtemps que la durée générale, et la lecture d'un run, qui
// attend sa fin (?wait=).
var ownBoundRoutes = map[string]time.Duration{
	"GET /api/actions/{id}": runWaitWriteBound,
	"POST /api/machines/{id}/restic-backups/{backup}/actions/browse": browseWriteBound,
}

// isStreamRoute dit si la route est un flux, hors de la durée d'écriture.
func isStreamRoute(method, pattern string) bool {
	return slices.Contains(streamRoutes, method+" "+pattern)
}

func isTransferRoute(method, pattern string) bool {
	return slices.Contains(transferRoutes, method+" "+pattern)
}

// boundByKind pose les durées d'une route selon ce qu'elle est : un flux, un
// transfert, ou une route à sa propre borne. Le port et la socket des agents
// locaux bornent de même les routes de l'agent.
func boundByKind(method, pattern string, handler http.HandlerFunc) http.HandlerFunc {
	switch {
	case isStreamRoute(method, pattern):
		handler = liftDeadlines(handler)
	case isTransferRoute(method, pattern):
		handler = liftDeadlines(cutIfIdle(transferIdleTimeout, handler))
	}
	if bound, ok := ownBoundRoutes[method+" "+pattern]; ok {
		handler = boundTo(bound, handler)
	}
	return handler
}

func (s *Server) apiUnknown(w http.ResponseWriter, _ *http.Request) {
	s.apiNotFound(w)
}
