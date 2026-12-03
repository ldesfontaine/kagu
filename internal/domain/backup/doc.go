// Package backup sauvegarde la base de Kagu : la paire de clés scellée
// par la phrase, les destinations, le plan, l'archive chiffrée envoyée par un
// ordre à un agent. Il ne garde lui-même aucune sauvegarde et ne connaît jamais
// la phrase au-delà d'une création. Quand une destination externe porte la
// base (R-E3-2), l'archive de la nuit reste dans le dossier database-backups de
// l'agent de la machine Kagu, que son dépôt sauvegarde ensuite (composant restic) ;
// sa nuit est alors menée une fois, par restic, et non par le plan.
package backup
