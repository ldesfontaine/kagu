-- L'empreinte tirée de l'image de chaque unité, telle que l'agent la rapporte
-- (R-D2-1, T06-17) : JSON {"<unité>":"sha256:…"}, écrit à la clôture de la
-- version. NULL quand l'ordre n'a rien rapporté (version d'avant, ordre
-- refusé, image construite sur la machine).
ALTER TABLE service_releases ADD COLUMN image_digests TEXT;
