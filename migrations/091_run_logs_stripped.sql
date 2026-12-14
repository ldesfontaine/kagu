-- R-G1-4 : le serveur filtre chaque ligne de sortie d'un ordre à la
-- réception ; stripped dit qu'il y a remplacé au moins un caractère. Une
-- ligne d'avant n'a pas été filtrée par lui : 0.
ALTER TABLE run_logs ADD COLUMN stripped INTEGER NOT NULL DEFAULT 0 CHECK (stripped IN (0, 1));
