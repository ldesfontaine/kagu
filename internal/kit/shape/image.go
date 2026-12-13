package shape

// Les catégories qu'une image connue donne à son service ; directory.Category
// les reprend.
const (
	CategoryWeb        = "web"
	CategorySSO        = "sso"
	CategoryDatabase   = "database"
	CategorySecurity   = "security"
	CategoryMonitoring = "monitoring"
)

// Les moteurs de base dont l'agent sait lancer le dump dans le conteneur ;
// agentwire les reprend.
const (
	EnginePostgres = "postgres"
	EngineMariaDB  = "mariadb"
	EngineMySQL    = "mysql"
	EngineMongo    = "mongo"
)

// Les proxys dont Kagu sait écrire la route (proxyroute) ; ProxyUnknown dit
// que le proxy en place n'en est aucun.
const (
	ProxyTraefik = "traefik"
	ProxyNginx   = "nginx"
	ProxyCaddy   = "caddy"
	ProxyUnknown = "unknown"
)

// Les SSO dont Kagu sait écrire la vérification devant une adresse
// (proxyroute.ForwardAuthOf).
const SSOAuthelia = "authelia"

// ImageFacts est ce qu'une image connue dit d'elle : la catégorie de son
// service, le moteur dont la sauvegarde exporte la base, le proxy qu'elle
// est et le SSO qu'elle est. Engine vide : rien à exporter, même pour une
// base ; Proxy vide : pas un proxy dont on écrit la route ; SSO vide : pas
// un SSO dont on écrit la vérification.
type ImageFacts struct {
	Category string
	Engine   string
	Proxy    string
	SSO      string
}

// knownImages est la seule réponse à « cette image est-elle une base, et
// qu'en exporte-t-on ? ». Une clé est le nom court de l'image
// (registry.Reference.ShortName : « authelia/authelia » est « authelia ») ; une clé à deux segments vise un
// dépôt dont le nom court ne dirait rien (« goauthentik/server »).
var knownImages = map[string]ImageFacts{
	"traefik": {Category: CategoryWeb, Proxy: ProxyTraefik}, "nginx": {Category: CategoryWeb, Proxy: ProxyNginx}, "caddy": {Category: CategoryWeb, Proxy: ProxyCaddy},
	"haproxy": {Category: CategoryWeb}, "httpd": {Category: CategoryWeb}, "nginx-proxy-manager": {Category: CategoryWeb},
	"envoy": {Category: CategoryWeb},

	"authelia": {Category: CategorySSO, SSO: SSOAuthelia}, "authentik": {Category: CategorySSO}, "keycloak": {Category: CategorySSO},
	"zitadel": {Category: CategorySSO}, "goauthentik/server": {Category: CategorySSO},

	// postgis, timescaledb, pgvector : un PostgreSQL avec une extension ; le
	// dump de postgres les prend tels quels.
	"postgres": {Category: CategoryDatabase, Engine: EnginePostgres}, "postgresql": {Category: CategoryDatabase, Engine: EnginePostgres},
	"postgis": {Category: CategoryDatabase, Engine: EnginePostgres}, "timescaledb": {Category: CategoryDatabase, Engine: EnginePostgres},
	"pgvector": {Category: CategoryDatabase, Engine: EnginePostgres},
	"mariadb":  {Category: CategoryDatabase, Engine: EngineMariaDB}, "mysql": {Category: CategoryDatabase, Engine: EngineMySQL},
	"mongo": {Category: CategoryDatabase, Engine: EngineMongo}, "mongodb": {Category: CategoryDatabase, Engine: EngineMongo},
	// Des bases sans dump : un cache (redis, valkey, memcached) se reconstruit,
	// les autres n'ont pas d'outil d'export que l'agent sache lancer. Leurs
	// données partent avec les volumes du service.
	"redis": {Category: CategoryDatabase}, "valkey": {Category: CategoryDatabase}, "memcached": {Category: CategoryDatabase},
	"influxdb": {Category: CategoryDatabase}, "clickhouse-server": {Category: CategoryDatabase},
	"elasticsearch": {Category: CategoryDatabase}, "opensearch": {Category: CategoryDatabase},

	"crowdsec": {Category: CategorySecurity}, "fail2ban": {Category: CategorySecurity}, "wazuh": {Category: CategorySecurity},
	"crowdsec-firewall-bouncer": {Category: CategorySecurity},

	"prometheus": {Category: CategoryMonitoring}, "grafana": {Category: CategoryMonitoring}, "loki": {Category: CategoryMonitoring},
	"uptime-kuma": {Category: CategoryMonitoring}, "netdata": {Category: CategoryMonitoring},
}

// FactsOfImage rend ce que la table dit d'une image lue par registry.Parse,
// dont l'appelant passe le dépôt et le nom court (Reference.ShortName) : le
// dépôt entier d'abord (« goauthentik/server »), puis le nom court ; faux si
// l'image est inconnue.
func FactsOfImage(repository, shortName string) (ImageFacts, bool) {
	if facts, known := knownImages[repository]; known {
		return facts, true
	}
	facts, known := knownImages[shortName]
	return facts, known
}

// proxyUnits : l'unité systemd d'un proxy installé en binaire, sans image.
var proxyUnits = map[string]string{
	"traefik.service": ProxyTraefik, "nginx.service": ProxyNginx, "caddy.service": ProxyCaddy,
}

// ProxyOfSystemdUnit rend le proxy que dit une unité systemd (« nginx.service »),
// vide si elle n'est celle d'aucun.
func ProxyOfSystemdUnit(unit string) string {
	return proxyUnits[unit]
}
