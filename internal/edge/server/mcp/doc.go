// Package mcp parle le transport Streamable HTTP du Model Context Protocol :
// POST pour les messages JSON-RPC, GET pour le flux d'événements, DELETE pour
// fermer la session. Il ne juge aucun jeton : le serveur l'a fait avant
// (admitAPIToken) et lui dit seulement quel jeton parle.
//
// Écrit sur la bibliothèque standard plutôt que sur le SDK officiel : le
// transport tient en JSON-RPC sur net/http, et aucune dépendance de plus ne
// reste à suivre. Le coût : ce transport est à relire ici quand la
// spécification change.
package mcp
