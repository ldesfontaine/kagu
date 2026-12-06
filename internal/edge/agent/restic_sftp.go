package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La destination SFTP : la machine se présente avec SA clé SSH, tirée ici, une
// fois, dans external/<id>/ssh-key (0600). Seule la clé publique en sort, par
// le rapport de la mise à disposition ; la privée n'est ni dans un ordre, ni
// dans un rapport, ni dans un journal. L'hôte est celui que known_hosts épingle :
// la première fois l'empreinte vue est rapportée au serveur, qui l'épingle ; les
// fois suivantes l'ordre la porte, et un hôte qui en présente une autre est
// refusé avant toute authentification.

// prepareSFTP tire la clé si la machine n'en a pas, voit la clé de l'hôte, la
// compare à l'empreinte épinglée, écrit known_hosts, puis éprouve que l'hôte
// accepte la clé. Le rapport sort dès que la clé est tirée et l'hôte vu, même
// quand l'hôte la refuse : c'est ce que l'opérateur pose chez le fournisseur.
func (s *resticSource) prepareSFTP(ctx context.Context, dir *os.Root, params agentwire.ResticExternalProvisionParams) (*agentwire.ExternalSFTPReport, error) {
	privateKey, err := readOrDrawSSHKey(dir)
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	publicLine, err := sftpaccess.PublicLineOf(privateKey)
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	host, err := sftpaccess.ScanHostKey(ctx, params.Endpoint)
	if err != nil {
		return nil, failWith(agentwire.ReasonResticFailed, err)
	}
	fingerprint := sftpaccess.Fingerprint(host)
	if params.HostKeyFP != "" && params.HostKeyFP != fingerprint {
		return nil, failWith(agentwire.ReasonSFTPHostKeyChanged, sftpaccess.ErrHostKeyChanged)
	}
	line := sftpaccess.KnownHostsLine(params.Endpoint, host) + "\n"
	if err := fsx.WriteAtomic(dir, externalKnownHostsFile, []byte(line), resticFileMode); err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("write %s: %w", externalKnownHostsFile, err))
	}
	report := &agentwire.ExternalSFTPReport{PublicKey: publicLine, HostKeyFP: fingerprint}
	client, err := sftpaccess.Dial(ctx, params.Endpoint, params.SFTPUser, privateKey, host)
	switch {
	case errors.Is(err, sftpaccess.ErrKeyRefused):
		return report, failWith(agentwire.ReasonSFTPKeyRefused, err)
	case errors.Is(err, sftpaccess.ErrHostKeyChanged):
		return report, failWith(agentwire.ReasonSFTPHostKeyChanged, err)
	case err != nil:
		return report, failWith(agentwire.ReasonResticFailed, err)
	}
	_ = client.Close()
	return report, nil
}

// readOrDrawSSHKey rend la clé privée de la machine pour cette destination :
// celle d'avant si elle est là et privée, sinon une clé neuve. Une clé
// illisible n'est jamais remplacée en silence : la clé publique que
// l'opérateur a posée chez le fournisseur cesserait de servir.
func readOrDrawSSHKey(dir *os.Root) ([]byte, error) {
	existing, err := fsx.ReadPrivate(dir, externalSSHKeyFile, maxExternalSSHKeyBytes)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", externalSSHKeyFile, err)
	}
	drawn, _, err := sftpaccess.NewKey()
	if err != nil {
		return nil, err
	}
	if err := fsx.WriteAtomic(dir, externalSSHKeyFile, drawn, resticFileMode); err != nil {
		return nil, fmt.Errorf("write %s: %w", externalSSHKeyFile, err)
	}
	return drawn, nil
}

// dialSFTP se connecte au compte de la source avec sa clé et l'hôte épinglé
// seul, relus de son état : un hôte qui a changé de clé, ou une clé que l'hôte
// refuse, échoue l'ordre avec sa raison fermée.
func (s *resticSource) dialSFTP(ctx context.Context, id string, repository *restic.SFTPRepository) (*sftpaccess.Client, error) {
	dir, err := s.openExternalDir(id)
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	defer dir.Close()
	privateKey, err := fsx.ReadPrivate(dir, externalSSHKeyFile, maxExternalSSHKeyBytes)
	if err != nil {
		return nil, refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	known, err := fsx.ReadPrivate(dir, externalKnownHostsFile, maxExternalSSHKeyBytes)
	if err != nil {
		return nil, refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	host, err := sftpaccess.ParseKnownHosts(known)
	if err != nil {
		return nil, refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	client, err := sftpaccess.Dial(ctx, repository.Address, repository.User, privateKey, host)
	switch {
	case errors.Is(err, sftpaccess.ErrKeyRefused):
		return nil, failWith(agentwire.ReasonSFTPKeyRefused, err)
	case errors.Is(err, sftpaccess.ErrHostKeyChanged):
		return nil, failWith(agentwire.ReasonSFTPHostKeyChanged, err)
	case err != nil:
		return nil, failWith(agentwire.ReasonResticFailed, err)
	}
	return client, nil
}

// sftpNeighbourOutcome ouvre chaque dossier voisin avec le compte de la
// source : un dossier qui s'ouvre quelque part, « listed ». « refused » exige
// la preuve que le compte est enfermé (Confined) : sans elle, un chemin
// inconnu ne dit rien du vrai dossier de l'autre machine (comptes Unix
// ordinaires, /home/a et /home/b), l'issue est « inconclusive ».
func sftpNeighbourOutcome(client *sftpaccess.Client, paths []string) string {
	statuses, err := client.OpenDir(paths)
	if err != nil {
		return agentwire.NeighbourInconclusive
	}
	outcome := agentwire.NeighbourRefused
	for _, status := range statuses {
		switch status {
		case sftpaccess.ListAllowed:
			return agentwire.NeighbourListed
		case sftpaccess.ListMissing, sftpaccess.ListDenied:
		default:
			outcome = agentwire.NeighbourInconclusive
		}
	}
	if outcome != agentwire.NeighbourRefused {
		return outcome
	}
	if confined, err := client.Confined(); err != nil || !confined {
		return agentwire.NeighbourInconclusive
	}
	return outcome
}
