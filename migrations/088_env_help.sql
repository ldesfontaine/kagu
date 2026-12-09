-- L'aide de chaque réglage d'une unité (D3 §3, R-D3-12) : un objet JSON, nom
-- de la variable de env -> une phrase, tirée des commentaires d'un .env collé.
-- Une unité d'avant n'en a aucune : '{}'. Jamais une valeur de secret, qui
-- n'a pas de colonne (R-SEC-1).
ALTER TABLE service_units ADD COLUMN env_help TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(env_help) AND json_type(env_help) = 'object');
