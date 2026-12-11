// Package exposure dit, pour une machine, ce qui écoute et pourquoi (E2). Le
// relevé des ports vient de l'agent (hostconn) et vit en base ; l'explication
// d'un port ne s'y garde jamais : elle se calcule à chaque lecture, parce
// qu'elle change quand un service se déploie.
package exposure
