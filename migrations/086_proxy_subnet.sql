-- Le réseau de chaque service exposé avec le proxy (D5, R-D5-15, R-ADR-9) :
-- une /28 tirée par le serveur dans la plage réservée de la machine
-- (services_range), gardée sur le service et portée par l'ordre. Vide tant
-- qu'aucune unité du service ne rejoint ce réseau. Deux services d'une
-- machine n'ont jamais la même.
--
-- services_range vaut 172.29.0.0/16 par défaut, machines d'avant comprises
-- (SQLite pose le défaut sur les lignes existantes). Une plage prise sur la
-- machine se voit à la création du réseau (compose_failed). Une seule
-- définition côté Go : deploy.DefaultServicesRange.
ALTER TABLE machines ADD COLUMN services_range TEXT NOT NULL DEFAULT '172.29.0.0/16';
ALTER TABLE declared_services ADD COLUMN proxy_subnet TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX declared_services_proxy_subnet ON declared_services (machine_id, proxy_subnet) WHERE proxy_subnet <> '';
