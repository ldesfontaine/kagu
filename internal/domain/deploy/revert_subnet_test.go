package deploy_test

import (
	"context"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-D5-15 : un retour à une version antérieure garde la /28 que le service
// tient ; l'ordre la porte et la base la garde, sans second tirage.
func TestR_D5_15_ARevertKeepsTheHeld28(t *testing.T) {
	b := newRevertBench(t)
	definition := b.declaration(t, b.service.ID).Definition()
	definition.Units[0].JoinProxy = true
	b.update(t, b.service.ID, definition)

	first := b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	held := revertParamsOf(t, first).ProxySubnet
	if held == "" {
		t.Fatal("the first deployment of an exposed service holds no /28")
	}
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("e")})

	run, err := b.revert(t, b.service.ID, 1)
	if err != nil {
		t.Fatalf("revert to 1: %v", err)
	}

	if got := revertParamsOf(t, run).ProxySubnet; got != held {
		t.Errorf("the revert order carries %q, the service held %q", got, held)
	}
	after, err := b.db.GetDeclaredService(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.ProxySubnet != held {
		t.Errorf("the base keeps %q, the service held %q", after.ProxySubnet, held)
	}
}
