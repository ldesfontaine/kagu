package step

// Les étapes d'arrivée d'une machine, dans l'ordre où join les coche : la
// seule liste (B1 §3). Le terminal et la tuile « en cours d'arrivée » cochent
// celle-ci.
var (
	EnrollSystem    = Define("step.enroll.system")
	EnrollDocker    = Define("step.enroll.docker")
	EnrollRestic    = Define("step.enroll.restic")
	EnrollAccount   = Define("step.enroll.account")
	EnrollRights    = Define("step.enroll.rights")
	EnrollEnrolled  = Define("step.enroll.enrolled")
	EnrollUnit      = Define("step.enroll.unit")
	EnrollWorkspace = Define("step.enroll.workspace")
	EnrollReady     = Define("step.enroll.ready")
)

// Les lignes de setup qui ne sont pas des étapes d'arrivée d'une machine :
// setup les coche entre les siennes, dans l'ordre de B1 §5 (Système reconnu
// et Dossier des services sont les étapes d'arrivée ci-dessus).
var (
	SetupAccount = Define("step.setup.account")
	SetupServer  = Define("step.setup.server")
	SetupAgent   = Define("step.setup.agent")
	// setup --restore (B1, E3) : la base restaurée avant le serveur, la
	// machine Kagu remplacée après l'agent.
	SetupRestore = Define("step.setup.restore")
	SetupReplace = Define("step.setup.replace")
	// Avec un domaine (B1 §5) : le nom, avant tout certificat ; le proxy de
	// Kagu, ou celui déjà en place ; le certificat et la réponse.
	SetupName         = Define("step.setup.name")
	SetupProxy        = Define("step.setup.proxy")
	SetupProxyInPlace = Define("step.setup.proxy_in_place")
	SetupCertificate  = Define("step.setup.certificate")
)

// Les coches de la montée du serveur (upgrade), dans l'ordre de B2 §5.
var (
	UpgradeFound     = Define("step.upgrade.found")
	UpgradeSpace     = Define("step.upgrade.space")
	UpgradeCopied    = Define("step.upgrade.copied")
	UpgradeReplaced  = Define("step.upgrade.replaced")
	UpgradeRestarted = Define("step.upgrade.restarted")
	UpgradeAnswers   = Define("step.upgrade.answers")
	UpgradeUnits     = Define("step.upgrade.units")
	UpgradePolicy    = Define("step.upgrade.policy")
	// Le retour arrière, quand la nouvelle version ne répond pas (R-B2-3).
	UpgradeRolledBack = Define("step.upgrade.rolled_back")
)

// Les coches de « Restaurer en place » (R-E3-9, R-VIE-10), dans l'ordre : le
// service s'arrête, l'état présent est gardé, les données reviennent, le
// service repart, sa santé est jugée.
var (
	RestoreStop   = Define("step.restore.stop")
	RestoreSafety = Define("step.restore.safety")
	RestoreData   = Define("step.restore.data")
	RestoreStart  = Define("step.restore.start")
	RestoreHealth = Define("step.restore.health")
)

// Les coches de « Remplacer par cette machine » pour un service (R-E3-11),
// dans l'ordre : le dépôt de la machine perdue ouvert à la nouvelle, data/ et
// .env restaurés, puis le service redéployé sans tirer aucun secret.
var (
	ReplaceRepository = Define("step.replace.repository")
	ReplaceData       = Define("step.replace.data")
	ReplaceDeploy     = Define("step.replace.deploy")
)

// Les étapes d'un déploiement de service (D2 §5), dans l'ordre où l'agent les
// coche : écrire le dossier, tirer les images, démarrer les conteneurs, juger
// la santé, puis, la première fois, la commande de premier démarrage
// (R-D2-15), avant que l'adresse soit mise en ligne (QA-36). Les noms sont
// ceux de l'interface (06 §8).
//
// Quand le service a une base et qu'une destination le sauvegarde, la
// sauvegarde d'avant (R-SAUV-7) est la première étape du geste, avant l'ordre.
var (
	DeployBackupBefore = Define("step.backup_before")
	DeployFiles        = Define("step.files")
	DeployImages       = Define("step.images")
	DeployStarted      = Define("step.started")
	DeployHealth       = Define("step.health")
	DeployFirstStart   = Define("step.first_start")
)

// Les maillons de la nuit de la base (R-E3-2) : l'archive reçue par l'agent de
// la machine Kagu, puis son dossier envoyé à la destination externe.
var (
	BackupDatabaseArchive = Define("step.backup.database_archive")
	BackupDatabaseFolder  = Define("step.backup.database_folder")
)
