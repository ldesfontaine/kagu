// Package diagnosis est le dossier de diagnostic d'une machine (G1) : en un
// document versionné, ce que la personne lit en six clics sur la fiche. Il
// lit tous les domaines, donc il vit dans la famille view.
//
// Il est fait de données déjà stockées (R-G1-1) : aucune source ne parle à
// l'agent, aucune ne prend une place de lecture de journaux. Chaque section
// dit son état ; ce qui manque se dit not_observed ou withheld, jamais par une
// liste vide qui laisserait croire que tout va bien (R-G1-6). Aucune clé ne
// propose un terminal ni la saisie d'un secret (R-G1-8) : le dossier nomme ce
// qui manque, la personne agit.
package diagnosis
