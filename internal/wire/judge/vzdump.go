package judge

import (
	"strconv"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Vzdump est ce que la porte root lance pour un ordre jugé : l'invité, qui
// vient de l'ordre, et la compression, qui vient de son genre.
type Vzdump struct {
	Guest    string
	Compress string
}

// VzdumpOf lit d'un ordre déjà jugé (Judge) ce que le geste « vzdump » de la
// porte en tire, seule définition de ce qui l'ouvre : backup.produce pour le
// producteur proxmox-vzdump, restic.backup en portée « vm », et dans les deux
// cas le droit backup.produce=proxmox-vzdump, que restic.produce ne remplace
// pas. L'invité est celui que les ancres ont jugé (backup.guest) ; la
// compression est zstd pour l'archive du serveur, aucune pour restic.
func VzdumpOf(order agentwire.Order, rights []agentpolicy.Capability) (Vzdump, string) {
	var job Vzdump
	switch params := order.Params.(type) {
	case agentwire.BackupProduceParams:
		if params.Producer != agentpolicy.ProducerProxmoxVzdump {
			return Vzdump{}, agentwire.ReasonProducerUnknown
		}
		job = Vzdump{Guest: params.Target, Compress: machine.VzdumpCompressZstd}
	case agentwire.ResticBackupParams:
		if params.Scope != agentwire.ResticScopeVM {
			return Vzdump{}, agentwire.ReasonUnknownKind
		}
		if params.Validate() != nil {
			return Vzdump{}, agentwire.ReasonBadOrder
		}
		job = Vzdump{Guest: strconv.Itoa(params.VMID), Compress: machine.VzdumpCompressNone}
	default:
		return Vzdump{}, agentwire.ReasonUnknownKind
	}
	if !agentpolicy.CoversProducer(rights, agentpolicy.ProducerProxmoxVzdump) {
		return Vzdump{}, agentwire.RightMissing(agentpolicy.CapabilityBackupProduce)
	}
	if !machine.IsVzdumpGuest(job.Guest) {
		return Vzdump{}, agentwire.ReasonBadOrder
	}
	return job, ""
}
