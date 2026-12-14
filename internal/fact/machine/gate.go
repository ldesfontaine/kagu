package machine

import (
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// La porte root (fiche A5) : une socket de root, ouverte au groupe de l'agent,
// et une unité de root par connexion, qui juge une demande et la sert. Les
// textes vivent ici, une seule fois ; docs/installation/kagu-gate.socket et
// kagu-gate@.service en sont la présentation commentée, qu'un test garde égale.
// « agent grant » les pose quand un droit passe par la porte, en copiant le
// binaire par gate_install.go, jamais depuis l'état de l'agent (R-A5-10).

// Les deux unités de la porte, la socket et son modèle par connexion.
const (
	GateSocketUnit  = brand.ID + "-gate.socket"
	GateServiceUnit = brand.ID + "-gate@.service"
)

// GateCommand est la commande du binaire que la porte lance : « kagu gate ».
const GateCommand = "gate"

// gateConnections : huit demandes au plus en même temps (R-A5-1).
const gateConnections = "8"

// GateSocketLines est la socket de la porte : à root et au groupe du compte de
// l'agent (group), 0660. Le groupe ouvre la socket, il ne dit rien du droit
// d'y parler : la porte juge l'uid du pair (R-A5-5).
func GateSocketLines(group string) []string {
	return []string{
		"[Unit]",
		"Description=" + brand.ProductName + " (porte root)",
		"Documentation=" + brand.InstallDocURL,
		"",
		"[Socket]",
		"ListenStream=" + brand.GateSocket,
		"SocketUser=root",
		"SocketGroup=" + group,
		"SocketMode=0660",
		"Accept=yes",
		"MaxConnections=" + gateConnections,
		"",
		"[Install]",
		"WantedBy=sockets.target",
	}
}

// GateServiceLines est l'unité d'une connexion : root, la copie de la porte
// que root a posée, la socket sur l'entrée. Aucune famille d'adresses hors
// AF_UNIX et AF_NETLINK : la porte n'ouvre aucune connexion réseau, et on ne
// le desserre jamais (R-A5-1, R-A5-11). Pas de ProtectSystem : elle écrit son
// état et, plus tard, kagu0 et ses tables.
func GateServiceLines() []string {
	return []string{
		"[Unit]",
		"Description=" + brand.ProductName + " (porte root, une demande)",
		"Documentation=" + brand.InstallDocURL,
		"",
		"[Service]",
		"ExecStart=" + brand.GatePath + " " + GateCommand,
		"StandardInput=socket",
		"StandardOutput=journal",
		"StandardError=journal",
		"RestrictAddressFamilies=AF_UNIX AF_NETLINK",
		"RuntimeMaxSec=2h",
	}
}
