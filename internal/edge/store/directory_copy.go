package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
)

// CopyEnvironment écrit la copie d'un environnement dans une seule
// transaction (R-C2-7) : l'environnement, puis chaque service avec ses
// unités, ses fichiers, ses noms de variables, ses adresses et ses sondes en
// pause, puis les liens re-visés. Chaque écriture passe par celle de son
// geste (déclaration, prise en main, adresse, sonde, lien) : un refus, où
// qu'il tombe, n'en laisse rien.
func (db *DB) CopyEnvironment(ctx context.Context, copy directory.EnvironmentCopy) error {
	return db.inTx(ctx, "copy environment", func(tx *sql.Tx) error {
		if err := insertNewEnvironment(ctx, tx, copy.Environment); err != nil {
			return err
		}
		for _, copied := range copy.Services {
			if err := writeServiceCopy(ctx, tx, copied, copy.At); err != nil {
				return err
			}
		}
		for _, written := range copy.Links {
			if err := insertOperatorLink(ctx, tx, written); err != nil {
				return err
			}
		}
		return nil
	})
}

func writeServiceCopy(ctx context.Context, tx *sql.Tx, copied directory.ServiceCopy, at time.Time) error {
	service := copied.Service
	if err := insertDeclaredService(ctx, tx, service); err != nil {
		return err
	}
	manage := directory.Manage{ServiceID: service.ID, Folder: copied.Folder, ComposeProject: service.ComposeProject, At: at}
	if err := manageInTx(ctx, tx, manage); err != nil {
		return err
	}
	for _, address := range copied.Addresses {
		if err := writeAddress(ctx, tx, address); err != nil {
			return err
		}
	}
	for _, written := range copied.Probes {
		if err := insertProbeUnderCeiling(ctx, tx, written); err != nil {
			return err
		}
	}
	return nil
}

// insertProbeUnderCeiling écrit la sonde si sa machine a encore une place,
// comme le fait sa création.
func insertProbeUnderCeiling(ctx context.Context, tx *sql.Tx, written probe.Probe) error {
	carried, err := countProbesOnMachine(ctx, tx, written.MachineID)
	if err != nil {
		return err
	}
	if carried >= probe.MaxProbesPerMachine {
		return probe.ErrTooMany
	}
	return insertProbe(ctx, tx, written)
}
