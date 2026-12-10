// Package secretdraw tire un secret par crypto/rand, sous l'une de ses trois
// formes (password, hex, base64url) et à la longueur demandée. Le seul tireur :
// l'agent tire les secrets d'un service, le serveur les mots de passe d'un
// lien de sauvegarde. Le secret ne se journalise pas, il ne sort pas du
// processus qui l'a tiré.
package secretdraw
