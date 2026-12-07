package restic

import (
	"context"
	"errors"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Une destination SFTP (E3) : la machine source se présente avec SA clé SSH,
// tirée sur elle (la clé privée ne la quitte jamais) ; elle n'en rapporte que
// la clé publique, à poser chez le fournisseur, et l'empreinte de la clé de
// l'hôte. Le premier « Tester » épingle cette empreinte ; les suivants
// l'envoient à l'agent, qui refuse un hôte qui en présente une autre. Un
// compte enfermé dans son dossier par machine est le travail du fournisseur :
// « Tester » l'éprouve par le voisin (R-E3-14).

// judgeSFTPReport lit ce qu'une source a rapporté de sa mise à disposition
// chez un serveur SFTP et garde la clé publique et l'empreinte épinglée. Une
// empreinte qui n'est pas celle épinglée fait échouer la mise à disposition et
// n'est pas gardée ; un rapport absent ou hors forme, après une réussite, la
// fait échouer aussi : sans clé à poser, la machine ne sauvegarderait pas.
func (s *Service) judgeSFTPReport(ctx context.Context, source ExternalSource, report *agentwire.ExternalSFTPReport, outcome ProvisionOutcome) ProvisionOutcome {
	destination, err := s.store.GetExternalDestination(ctx, source.DestinationID)
	if err != nil || destination.Kind != DestinationKindSFTP {
		return outcome
	}
	if report == nil || report.Validate() != nil {
		if outcome.State == StateSucceeded {
			return ProvisionOutcome{RunID: outcome.RunID, State: StateFailed, Reason: reasonUnknown}
		}
		return outcome
	}
	if destination.SFTPHostKeyFP != "" && destination.SFTPHostKeyFP != report.HostKeyFP {
		s.logger.Warn("sftp host key changed", "destination_id", destination.ID, "source", source.MachineID)
		return ProvisionOutcome{RunID: outcome.RunID, State: StateFailed, Reason: agentwire.ReasonSFTPHostKeyChanged}
	}
	err = s.store.NoteExternalSFTP(ctx, destination.ID, source.MachineID, report.PublicKey, report.HostKeyFP)
	if errors.Is(err, ErrHostKeyPinnedOther) {
		// Un autre rapport a épinglé son empreinte entre la lecture et l'écriture.
		s.logger.Warn("sftp host key changed", "destination_id", destination.ID, "source", source.MachineID)
		return ProvisionOutcome{RunID: outcome.RunID, State: StateFailed, Reason: agentwire.ReasonSFTPHostKeyChanged}
	}
	if err != nil {
		s.logger.Error("note external sftp", "destination_id", destination.ID, "error", err)
		return ProvisionOutcome{RunID: outcome.RunID, State: StateFailed, Reason: reasonUnknown}
	}
	return outcome
}
