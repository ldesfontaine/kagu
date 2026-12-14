package judge

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// VzdumpOf : seul le genre dit la compression ; l'invité vient de l'ordre ; le
// droit backup.produce=proxmox-vzdump est exigé des deux genres (restic.produce
// ne le remplace pas) ; une portée qui n'est pas « vm », un autre producteur,
// un invité qui n'est pas des chiffres seuls ne lancent rien.
func TestVzdumpOf_TheKindSaysTheCompressionAndEveryOtherOrderIsRefused(t *testing.T) {
	granted, err := agentpolicy.ParseCapabilities("backup.produce=proxmox-vzdump,restic.produce")
	if err != nil {
		t.Fatal(err)
	}
	resticOnly, err := agentpolicy.ParseCapabilities("restic.produce")
	if err != nil {
		t.Fatal(err)
	}
	vm := agentwire.ResticBackupParams{Target: "nas", Scope: agentwire.ResticScopeVM, VMID: 105, GuestType: agentwire.GuestQEMU}
	for _, c := range []struct {
		name   string
		params any
		rights []agentpolicy.Capability
		want   Vzdump
		reason string
	}{
		{"backup.produce", agentwire.BackupProduceParams{Producer: agentpolicy.ProducerProxmoxVzdump, Target: "312"}, granted, Vzdump{Guest: "312", Compress: machine.VzdumpCompressZstd}, ""},
		{"restic.backup, vm", vm, granted, Vzdump{Guest: "105", Compress: machine.VzdumpCompressNone}, ""},
		{"restic.backup, vm, without backup.produce", vm, resticOnly, Vzdump{}, agentwire.RightMissing(agentpolicy.CapabilityBackupProduce)},
		{"restic.backup, service", agentwire.ResticBackupParams{Target: "nas", Scope: agentwire.ResticScopeService, Service: "forgejo"}, granted, Vzdump{}, agentwire.ReasonUnknownKind},
		{"another producer", agentwire.BackupProduceParams{Producer: "other", Target: "312"}, granted, Vzdump{}, agentwire.ReasonProducerUnknown},
		{"an option as the guest", agentwire.BackupProduceParams{Producer: agentpolicy.ProducerProxmoxVzdump, Target: "312 --script /tmp/x"}, granted, Vzdump{}, agentwire.ReasonBadOrder},
		{"a name as the guest", agentwire.BackupProduceParams{Producer: agentpolicy.ProducerProxmoxVzdump, Target: "../etc"}, granted, Vzdump{}, agentwire.ReasonBadOrder},
		{"another kind", agentwire.BackupReceiveParams{}, granted, Vzdump{}, agentwire.ReasonUnknownKind},
	} {
		got, reason := VzdumpOf(agentwire.Order{Params: c.params}, c.rights)
		if got != c.want || reason != c.reason {
			t.Errorf("%s: %+v %q, want %+v %q", c.name, got, reason, c.want, c.reason)
		}
	}
}
