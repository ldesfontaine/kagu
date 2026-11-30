// Package restictest joue un rest-server en ajout seul pour les tests : un
// dossier par dépôt, rien ne s'écrase, rien ne s'efface hors des verrous, et
// la liste des requêtes reçues. Deux formes : New, en clair et sans contrôle ;
// NewPrivate, en TLS avec htpasswd et --private-repos. Aucun test ne joint un
// vrai rest-server. Seuls des _test.go l'importent.
package restictest
