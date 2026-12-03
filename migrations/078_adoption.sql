-- Ce que la prise en main d'un service observé lit du relevé (R-MODE-5,
-- T06-14, ARB-77) : chaque montage (type, nom d'un volume, source sur la
-- machine, chemin dans le conteneur), les capacités ajoutées, les
-- périphériques de l'hôte, une image construite sur la machine. Jamais les
-- noms ni les valeurs d'un .env : ils se lisent à la demande, et ne se
-- gardent pas. Une fiche d'avant n'a rien de tout cela.
ALTER TABLE containers ADD COLUMN mounts TEXT NOT NULL DEFAULT '[]';
ALTER TABLE containers ADD COLUMN cap_add TEXT NOT NULL DEFAULT '[]';
ALTER TABLE containers ADD COLUMN devices TEXT NOT NULL DEFAULT '[]';
ALTER TABLE containers ADD COLUMN image_built_here INTEGER NOT NULL DEFAULT 0 CHECK (image_built_here IN (0, 1));

-- Le projet Compose et le dossier d'un service avant sa prise en main
-- (ARB-77, P10) : l'ancien conteneur s'y rattache tant que le service n'a pas
-- démarré dans son dossier, et « Rendre la main » les rend. NULL hors de cet
-- entre-deux, effacés au premier « Démarrer » réussi.
ALTER TABLE declared_services ADD COLUMN former_compose_project TEXT;
ALTER TABLE declared_services ADD COLUMN former_compose_dir TEXT;
