-- Un seul geste à la fois par service, tenu par la base (R-D1-6, R-VIE-5) :
-- un run ouvert par service. Le veto (docker.rollback) n'est jamais tenu ;
-- les ordres sans service (service_id NULL) non plus.
--
-- Une base en marche a pu garder deux runs ouverts pour un service : les plus
-- anciens se ferment d'abord, comme un ordre que le serveur fait expirer,
-- sinon l'index ne se pose pas et serve ne démarre plus.
UPDATE action_runs SET state = 'expired', finished_at = CAST(strftime('%s', 'now') AS INTEGER)
WHERE service_id IS NOT NULL
  AND state IN ('queued', 'sent', 'accepted')
  AND action <> 'docker.rollback'
  AND EXISTS (
    SELECT 1 FROM action_runs AS newer
    WHERE newer.service_id = action_runs.service_id
      AND newer.state IN ('queued', 'sent', 'accepted')
      AND newer.action <> 'docker.rollback'
      AND (newer.requested_at > action_runs.requested_at
           OR (newer.requested_at = action_runs.requested_at AND newer.rowid > action_runs.rowid)));

CREATE UNIQUE INDEX action_runs_service_busy ON action_runs (service_id)
    WHERE state IN ('queued', 'sent', 'accepted') AND action <> 'docker.rollback';
