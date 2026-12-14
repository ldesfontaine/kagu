// Le seul main : il aiguille vers la commande demandée.
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

const usage = `Usage : {command} <commande> [options]

Commandes :
  setup     installe le serveur et l'agent de cette machine, en root
            (option --rights observe|manage|root)
  upgrade   monte le serveur de cette machine à une version signée, en root
            (options --to <version>, --from <dossier>, --status)
  join      ajoute cette machine à un {command} distant, en root : la ligne
            de l'écran « Ajouter une machine », puis le jeton (options
            --server --server-key --rights, --token-file --yes sans terminal)
  serve     démarre le serveur web (option -config)
  agent     tourne sur une machine gérée (options -server -server-key -lang -state ; jeton d'enrôlement sur l'entrée standard) ;
            agent trust list | add | remove : les ancres de confiance locales de l'agent, en root (option -state)
            agent proxmox-token : pose le jeton Proxmox local de l'agent, en root sur l'hôte (option -state)
            agent gate update : recopie la porte root depuis une version signée, en root
            (options --to <version>, --from <dossier>, --yes sans terminal)
  guard     lanceur stable de l'agent : lance bin/current et revient à la version
            précédente si une mise à jour n'est pas confirmée (option -state)
  auth      status : état de l'authentification de l'interface (option -config)
  admin     setup-code | reset-password | auth-mode | sessions | tokens : les
            gestes de root par le serveur qui tourne (option -config)
  export    écrit l'annuaire dans un fichier YAML, par le serveur qui tourne
            (options -config -o -propose)
  apply     applique un fichier YAML à l'annuaire, après avoir montré le plan et
            demandé confirmation (options -config -prune -yes -dry-run)
  secrets   forget : clé de chiffrement perdue, repart d'une clé neuve et oublie
            les secrets qu'elle chiffrait (option -config)
  release   verify <fichier> : vérifie qu'un fichier appartient à une version signée ;
            import <dossier> : copie une version vérifiée, pour mettre à jour les agents (option -config) ;
            sign, keygen : pour publier une version
  catalog   import <archive> : range dans le catalogue les modèles d'une archive apportée
            à la main, en root, par le serveur qui tourne (option -config)
  backup    restore : restaure une sauvegarde chiffrée de la base, hors ligne
            (options -key -state ; phrase de passe sur l'entrée standard)
  version   affiche la version
`

// exitStatus est le code de sortie qu'une commande demande, sans message : le
// code 3 de l'agent dit à systemd « mis à jour, relance-moi ».
type exitStatus struct {
	code int
}

func (e *exitStatus) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, strings.ReplaceAll(usage, "{command}", brand.Command))
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "setup":
		err = runSetup(os.Args[2:])
	case "upgrade":
		err = runUpgrade(os.Args[2:])
	case "join":
		err = runJoin(os.Args[2:])
	case "serve":
		err = runServe(os.Args[2:])
	case "agent":
		err = runAgent(os.Args[2:])
	case "guard":
		err = runGuard(os.Args[2:])
	case machine.VzdumpGateCommand:
		err = runVzdumpGate(os.Args[2:])
	case machine.GateCommand:
		err = runGate(os.Args[2:])
	case "auth":
		err = runAuth(os.Args[2:])
	case "admin":
		err = runAdmin(os.Args[2:])
	case "export":
		err = runExport(os.Args[2:])
	case "apply":
		err = runApply(os.Args[2:])
	case "secrets":
		err = runSecrets(os.Args[2:])
	case "release":
		err = runRelease(os.Args[2:])
	case "catalog":
		err = runCatalog(os.Args[2:])
	case "backup":
		err = runBackup(os.Args[2:])
	case "version":
		err = runVersion()
	default:
		fmt.Fprintf(os.Stderr, "commande inconnue : %s\n\n%s", os.Args[1], strings.ReplaceAll(usage, "{command}", brand.Command))
		os.Exit(2)
	}
	if err != nil {
		// Un code de sortie voulu par la commande (l'agent mis à jour demande
		// à systemd de le relancer) n'est pas une erreur à afficher.
		var status *exitStatus
		if errors.As(err, &status) {
			os.Exit(status.code)
		}
		fmt.Fprintln(os.Stderr, brand.Command+" :", err)
		var refused *refusal
		if errors.As(err, &refused) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
