package machine

import (
	"regexp"
	"strings"
)

// Le type de l'invité que vzdump sauvegarde.
const (
	GuestQEMU = "qemu"
	GuestLXC  = "lxc"
)

// maxGuestLine borne la ligne que GuestKindWriter garde en lisant.
const maxGuestLine = 4 << 10

// La ligne où vzdump nomme le type de l'invité qu'il sauvegarde.
var vzdumpGuestLine = regexp.MustCompile(`Starting Backup of VM \d+ \((qemu|lxc)\)`)

// CommandEnvironment est l'environnement d'une commande du système lancée par
// l'agent ou par la porte : remplacé, jamais hérité.
func CommandEnvironment() []string {
	return []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
}

// GuestKindWriter lit la sortie d'erreur de vzdump ligne à ligne pour y trouver
// le type de l'invité. À défaut de la ligne qui le nomme, une machine
// virtuelle (qemu), sauf si une ligne parle de lxc : le type ne fait que
// nommer l'entrée du tar, le contenu ne change pas.
type GuestKindWriter struct {
	line   []byte
	named  string
	sawLXC bool
}

func (g *GuestKindWriter) Write(data []byte) (int, error) {
	for _, b := range data {
		if b == '\n' || b == '\r' {
			g.scan()
			continue
		}
		if len(g.line) < maxGuestLine {
			g.line = append(g.line, b)
		}
	}
	return len(data), nil
}

func (g *GuestKindWriter) scan() {
	line := string(g.line)
	g.line = g.line[:0]
	if match := vzdumpGuestLine.FindStringSubmatch(line); match != nil && g.named == "" {
		g.named = match[1]
	}
	if strings.Contains(strings.ToLower(line), GuestLXC) {
		g.sawLXC = true
	}
}

// Kind rend le type trouvé, GuestQEMU à défaut.
func (g *GuestKindWriter) Kind() string {
	g.scan()
	switch {
	case g.named != "":
		return g.named
	case g.sawLXC:
		return GuestLXC
	}
	return GuestQEMU
}
