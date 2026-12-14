package osupdate

import (
	"bufio"
	"bytes"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

const (
	instPrefix     = "Inst "
	securitySuffix = "-security"
)

// Parse lit la sortie de « apt-get -s dist-upgrade » : une ligne
// « Inst <paquet> [<ancienne>] (<nouvelle> <dépôts> [<arch>]) » par paquet.
// Chaque ligne « Inst » compte, une mise à jour de sécurité quand l'un de ses
// dépôts finit par « -security » (R-E1-3). Les autres lignes (Conf, Remv,
// bilan) sont jetées sans être regardées. Seul ce qui a la forme d'un paquet
// et d'une version entre dans la liste ; sécurité en tête, au plus MaxPackages.
func Parse(output []byte) Report {
	report := Report{PackageManager: PackageManagerApt, Packages: []Package{}}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line, isInst := strings.CutPrefix(scanner.Text(), instPrefix)
		if !isInst {
			continue
		}
		update, isListable := parseInst(line)
		report.Pending++
		if update.Security {
			report.Security++
		}
		if isListable {
			report.Packages = append(report.Packages, update)
		}
	}
	if scanner.Err() != nil {
		// Une ligne trop longue ou une lecture coupée n'est pas « à jour » (E1 §5).
		return Report{PackageManager: PackageManagerApt, Packages: []Package{}, Failed: true, Reason: ReasonUnreadable}
	}
	slices.SortStableFunc(report.Packages, comparePackages)
	if len(report.Packages) > MaxPackages {
		report.Packages = report.Packages[:MaxPackages]
	}
	return report
}

func comparePackages(a, b Package) int {
	switch {
	case a.Security != b.Security && a.Security:
		return -1
	case a.Security != b.Security:
		return 1
	}
	return strings.Compare(a.Name, b.Name)
}

// parseInst lit une ligne « Inst » sans son préfixe. Le paquet rendu porte
// toujours son drapeau de sécurité ; isListable dit si le nom et les versions
// ont la forme qui peut voyager.
func parseInst(line string) (update Package, isListable bool) {
	name, rest, _ := strings.Cut(line, " ")
	update.Name = name
	if after, isUpgrade := strings.CutPrefix(rest, "["); isUpgrade {
		from, remaining, _ := strings.Cut(after, "]")
		update.From = from
		rest = strings.TrimPrefix(remaining, " ")
	}
	inner, isDescribed := strings.CutPrefix(rest, "(")
	if !isDescribed {
		return update, false
	}
	inner, _, _ = strings.Cut(inner, ")")
	to, origins, _ := strings.Cut(inner, " ")
	update.To = to
	update.Security = hasSecurityOrigin(origins)
	isListable = shape.DebianPackage(update.Name) && shape.DebianVersion(update.To) && (update.From == "" || shape.DebianVersion(update.From))
	return update, isListable
}

// hasSecurityOrigin cherche un dépôt de sécurité dans « Origine:Suite, … [arch] ».
// Un nom d'origine peut porter des espaces (« Proxmox Debian Repository »).
func hasSecurityOrigin(origins string) bool {
	if i := strings.LastIndex(origins, " ["); i >= 0 {
		origins = origins[:i]
	}
	for origin := range strings.SplitSeq(origins, ",") {
		if strings.HasSuffix(strings.TrimSpace(origin), securitySuffix) {
			return true
		}
	}
	return false
}
