-- Numéro provisoire (T07-09) : 085 et 086 sont pris par T06-24 et T07-08
-- en vol ; le train le confirme à la fusion.
-- Ce qu'une adresse demande devant son service (D5 R-D5-20, R-D5-21,
-- R-ADR-10). sso : le proxy fait passer chaque requête par le SSO de la
-- machine (forwardAuth). noindex : le proxy pose X-Robots-Tag: noindex,
-- nofollow ; une adresse naît avec la valeur de son environnement, que le
-- composant calcule. basic_user : l'identifiant de l'authentification HTTP
-- simple, vide sans mot de passe ; le mot de passe n'a pas de colonne.
-- Les adresses d'avant gardent ce qu'elles servaient : rien de posé.
ALTER TABLE service_addresses ADD COLUMN sso INTEGER NOT NULL DEFAULT 0 CHECK (sso IN (0, 1));
ALTER TABLE service_addresses ADD COLUMN noindex INTEGER NOT NULL DEFAULT 0 CHECK (noindex IN (0, 1));
ALTER TABLE service_addresses ADD COLUMN basic_user TEXT NOT NULL DEFAULT '';
