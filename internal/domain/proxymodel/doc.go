// Package proxymodel porte le modèle du proxy (D5, R-D5-14) : le fichier que
// « Installer le proxy sur cette machine » déclare dans « socle », livré avec
// le binaire, et la règle qui dit quand l'offrir. Le modèle est écrit ici,
// une fois ; D6 le liste sans le redéfinir. Il se lit par le lecteur
// d'apply (internal/view/manifest) : ce paquet ne porte que des octets et la
// règle, parce qu'un paquet de la famille domain n'importe pas view.
package proxymodel
