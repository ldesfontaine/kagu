// Package osupdate relève les mises à jour du système qui attendent sur une
// machine à apt, en lecture seule : l'agent simule « apt-get dist-upgrade »
// (rien n'est installé, rien n'est rafraîchi), lit l'âge des listes de paquets
// et compare le noyau qui tourne au plus récent des noyaux installés. Le
// serveur reprend le type du rapport et la comparaison des versions ; il ne
// lance jamais apt.
package osupdate
