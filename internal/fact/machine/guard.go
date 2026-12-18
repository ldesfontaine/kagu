package machine

import (
	"fmt"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/shell"
)

// Le lanceur stable de l'agent : une copie du binaire que root pose une fois
// hors de bin/, et que l'agent ne remplace jamais (un agent qui s'est cassé ne
// peut pas se réparer lui-même). L'unité lance cette copie, qui lance
// bin/current et rebascule sur la version d'avant si une mise à jour n'est pas
// confirmée. Les lignes ci-dessous sont celles de l'installation et de la
// migration d'un agent déjà installé ; aucune ne porte de valeur de
// l'opérateur : des constantes et le numéro de version du serveur.

// guardExecStart est ce que l'unité lance quand le lanceur est en place : la
// copie de root, sa commande guard, puis la ligne de l'agent (« agent -state
// … ») que l'unité garde telle quelle.
const guardExecStart = brand.AgentGuardPath + " guard -state " + brand.AgentStateDir + " "

// GuardInstallLines pose le lanceur à l'installation, en root : le dossier de
// root et la copie du binaire, source étant le binaire à copier.
func GuardInstallLines(source string) []string {
	return []string{
		"install -d -m 0755 -o root -g root " + brand.AgentGuardDir,
		"install -m 0755 -o root -g root " + source + " " + brand.AgentGuardPath,
	}
}

// ReleaseDownloadLines pose le binaire de la version {number} publiée à
// l'adresse des versions releasesURL (releases_url de la configuration) dans
// brand.FetchedBinary, un dossier à root : le binaire est téléchargé par le
// compte de l'opérateur, copié en root, et c'est cette copie que le bloc
// compare à l'empreinte de SHA256SUMS que le serveur a lue dans sa
// bibliothèque, signature vérifiée (signed). Rien de ce qui est téléchargé
// n'est exécuté. Le bloc s'arrête au premier échec (réseau, 404, somme
// fausse) sans rien poser d'autre. Une version signée sans binaire pour une
// architecture est refusée : release.ErrNoRelease.
func ReleaseDownloadLines(releasesURL, number string, signed release.Release, root bool) ([]string, error) {
	digests := make(map[string]string)
	for _, arch := range []string{"amd64", "arm64"} {
		digest, listed := signed.Sums[release.BinaryName(arch)]
		if !listed {
			return nil, fmt.Errorf("%w: %s has no %s", release.ErrNoRelease, signed.Version, release.BinaryName(arch))
		}
		digests[arch] = digest
	}
	binary := brand.ReleaseBinaryPrefix + "$arch"
	return []string{
		"(cd \"$(mktemp -d)\" &&",
		"base=" + shell.Quote(strings.TrimRight(releasesURL, "/")+"/"+number) + " &&",
		`arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/') &&`,
		`curl -fsSL --proto-redir '=https' -O "$base/` + binary + `" &&`,
		privilege(root) + "install -d -m 0755 -o root -g root " + brand.MigrationDir + " &&",
		privilege(root) + `install -m 0755 -o root -g root "` + binary + `" ` + brand.FetchedBinary + " &&",
		"case $arch in amd64) digest=" + digests["amd64"] + " ;; arm64) digest=" + digests["arm64"] + " ;; *) false ;; esac &&",
		`echo "$digest  ` + brand.FetchedBinary + `" | sha256sum -c -)`,
	}, nil
}

// privilege est ce qui précède une commande de root : sudo, ou rien quand
// l'opérateur l'est déjà.
func privilege(root bool) string {
	if root {
		return ""
	}
	return "sudo "
}

// GuardMigrationLines sont les lignes qu'un opérateur colle sur une machine dont
// l'agent est déjà installé : arrêter l'agent, poser le lanceur stable et la
// nouvelle version de l'agent (le binaire de {source}, la version {number} que
// ce serveur est), faire lancer le lanceur par l'unité, puis relancer. Rejouées,
// elles ne changent rien de plus (le sed ne trouve plus l'ancienne ligne).
// root : l'opérateur est root (su -), sans sudo, comme sur un hôte Proxmox ;
// le compte de l'agent se prend alors par runuser. Sinon, sudo.
func GuardMigrationLines(source, number string, root bool) []string {
	privileged, asAccount := privilege(root), "sudo -u "+brand.AgentAccount+" "
	if root {
		asAccount = "runuser -u " + brand.AgentAccount + " -- "
	}
	binDir := brand.AgentStateDir + "/" + brand.AgentBinDir
	binaryName := brand.AgentBinaryPrefix + number
	oldExecStart := "ExecStart=" + brand.AgentCurrentPath + " "
	lines := []string{
		privileged + "systemctl stop " + brand.AgentUnit,
	}
	for _, line := range GuardInstallLines(source) {
		lines = append(lines, privileged+line)
	}
	lines = append(lines,
		asAccount+"install -m 0755 "+source+" "+binDir+"/"+binaryName,
		asAccount+"ln -sfn "+binaryName+" "+binDir+"/"+brand.AgentCurrentLink,
		privileged+"sed -i 's|^"+oldExecStart+"|ExecStart="+guardExecStart+"|' "+UnitFile,
		"systemctl cat "+brand.AgentUnit+" | grep '^ExecStart='",
		privileged+"systemctl daemon-reload",
		privileged+"systemctl start "+brand.AgentUnit,
	)
	return lines
}

// GuardMigrationText est la migration en un bloc à copier : le téléchargement
// vérifié du binaire à l'adresse des versions (ReleaseDownloadLines, contre les
// sommes signées), puis GuardMigrationLines. Rien n'est supposé déjà copié.
// Chaque ligne tient à la précédente par « && » : collé d'un coup, le bloc
// s'arrête à la première qui échoue, et un binaire qui n'est pas celui de
// l'empreinte n'arrête même pas l'agent.
func GuardMigrationText(releasesURL, number string, signed release.Release, root bool) (string, error) {
	download, err := ReleaseDownloadLines(releasesURL, number, signed, root)
	if err != nil {
		return "", err
	}
	lines := append(download, GuardMigrationLines(brand.FetchedBinary, number, root)...)
	var block strings.Builder
	for i, line := range lines {
		block.WriteString(line)
		if i < len(lines)-1 && !strings.HasSuffix(line, " &&") {
			block.WriteString(" &&")
		}
		block.WriteString("\n")
	}
	return strings.TrimSuffix(block.String(), "\n"), nil
}
