// Package egress est la garde de sortie de Kagu : tout ce que le
// serveur ou l'agent compose vers une adresse donnée par l'opérateur, une
// cible de sonde ou l'URL d'un canal, passe par lui. Il résout lui-même,
// écarte le lien-local, puis compose sur l'adresse retenue ; la boucle
// locale et les adresses privées restent ouvertes, c'est l'usage voulu.
//
// Un client HTTP gardé s'écrit par Client, nulle part ailleurs : aucune
// redirection suivie sauf demande, et à chaque saut la garde d'adresse.
package egress
