-- R-G1-4 : le serveur filtre chaque ligne d'une capture à la réception ;
-- stripped dit qu'il y a remplacé au moins un caractère (même marqueur que
-- run_logs.stripped, 091). Une capture d'avant n'a pas été filtrée ainsi : 0.
ALTER TABLE service_log_captures ADD COLUMN stripped INTEGER NOT NULL DEFAULT 0 CHECK (stripped IN (0, 1));
