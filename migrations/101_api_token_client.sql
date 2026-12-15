-- Un jeton, un client (T11-05, A4 R-A4-19, W-M3). `client` dit qui porte le
-- jeton : « Claude Code sur mon portable », « mcp-maison ». Un jeton d'avant
-- reçoit son nom, borné à 64 caractères ; la page demande de le préciser.
-- Obligatoire : la création le refuse vide. Le SQL borne la longueur seule,
-- car ADD COLUMN ne peut pas poser un CHECK que la valeur par défaut
-- violerait pour les jetons d'avant.
ALTER TABLE api_tokens ADD COLUMN client TEXT NOT NULL DEFAULT '' CHECK (length(client) <= 64);
UPDATE api_tokens SET client = CASE WHEN name = '' THEN id ELSE substr(name, 1, 64) END;
