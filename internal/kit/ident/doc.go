// Package ident tire les identifiants courts du serveur : seize
// hexadécimaux, sans rien dire de l'objet. Ni un jeton ni un secret : un
// identifiant se montre dans les adresses de l'interface. Le paquet tient
// aussi la forme d'un jeton (HashToken) et la seule comparaison en temps
// constant (ConstantTimeEqual).
package ident
