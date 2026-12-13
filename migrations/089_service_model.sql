-- D'où vient un service installé du catalogue (D6, R-D6-2) : le nom, la version
-- et l'empreinte du modèle vus à l'installation. Un service écrit à la main a
-- les trois vides ; une ligne n'en a jamais une ou deux seulement. Rien d'autre
-- ne distingue un service installé.
ALTER TABLE declared_services ADD COLUMN model_name TEXT NOT NULL DEFAULT '';
ALTER TABLE declared_services ADD COLUMN model_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE declared_services ADD COLUMN model_digest TEXT NOT NULL DEFAULT '';
CREATE TRIGGER declared_services_model_whole_insert BEFORE INSERT ON declared_services
WHEN NOT ((NEW.model_name = '' AND NEW.model_version = 0 AND NEW.model_digest = '')
       OR (NEW.model_name <> '' AND NEW.model_version >= 1 AND NEW.model_digest <> ''))
BEGIN SELECT RAISE(ABORT, 'declared_services: model_name, model_version and model_digest are all set or all empty'); END;
CREATE TRIGGER declared_services_model_whole_update BEFORE UPDATE OF model_name, model_version, model_digest ON declared_services
WHEN NOT ((NEW.model_name = '' AND NEW.model_version = 0 AND NEW.model_digest = '')
       OR (NEW.model_name <> '' AND NEW.model_version >= 1 AND NEW.model_digest <> ''))
BEGIN SELECT RAISE(ABORT, 'declared_services: model_name, model_version and model_digest are all set or all empty'); END;
