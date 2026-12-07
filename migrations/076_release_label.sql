-- Le nom d'une version (D2 §5, R-D2-12) : celui de l'outil, « 5.96 », jamais
-- le rang. 64 caractères au plus (deploy.MaxReleaseLabel), comptés en
-- caractères : length() de SQLite compte les caractères d'un texte. Vide pour
-- une version dont l'unité principale n'a pas d'étiquette, ou dont
-- l'instantané ne se lit pas.
--
-- La suite en Go (store.labelReleases) nomme les versions existantes depuis
-- leur instantané, par deploy.MainUnitTag.
ALTER TABLE service_releases ADD COLUMN label TEXT NOT NULL DEFAULT '' CHECK (length(label) <= 64);
