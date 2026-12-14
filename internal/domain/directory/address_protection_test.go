package directory_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// protectionBench rend deux services du même projet, l'un dans
// l'environnement principal, l'autre dans « preprod », chacun avec une
// adresse ajoutée par AddAddress.
func protectionBench(t *testing.T) (b *bench, main, preprod directory.Service, mainAddress, preprodAddress directory.Address) {
	t.Helper()
	b = newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "blog")
	definition := composeDefinition(remoteID)
	definition.Name, definition.ComposeProject, definition.EnvironmentID = "blog-main", "blog-main", mainOf(t, project)
	main = mustCreate(t, b, definition)
	other := composeDefinition(remoteID)
	other.Name, other.ComposeProject = "blog-pre", "blog-pre"
	preprod, err := b.directory.CreateServiceInNewEnvironment(ctx, other, directory.NewEnvironment{ProjectID: project.ID, Name: "preprod"})
	if err != nil {
		t.Fatal(err)
	}
	if mainAddress, err = b.directory.AddAddress(ctx, main.ID, directory.AddressRequest{Host: "blog.example.org", Path: "/"}); err != nil {
		t.Fatal(err)
	}
	if preprodAddress, err = b.directory.AddAddress(ctx, preprod.ID, directory.AddressRequest{Host: "blog-preprod.example.org", Path: "/"}); err != nil {
		t.Fatal(err)
	}
	return b, main, preprod, mainAddress, preprodAddress
}

// R-ADR-10, R-D5-20 : la case naît cochée hors du principal, décochée pour
// lui ; un clic la change, l'autre adresse n'est pas touchée.
func TestR_ADR_10_TheNoIndexBoxIsBornTickedOutsideTheMainEnvironment(t *testing.T) {
	b, main, preprod, mainAddress, preprodAddress := protectionBench(t)
	if mainAddress.NoIndex || !preprodAddress.NoIndex {
		t.Fatalf("main %v, preprod %v", mainAddress.NoIndex, preprodAddress.NoIndex)
	}
	if directory.NoIndexAtBirth(true) || !directory.NoIndexAtBirth(false) {
		t.Fatal("NoIndexAtBirth does not follow the environment")
	}
	ctx := context.Background()
	before, err := b.directory.SetAddressNoIndex(ctx, preprod.ID, preprodAddress.ID, false)
	if err != nil || !before.NoIndex {
		t.Fatalf("the address of before: %+v, %v", before, err)
	}
	addresses, err := b.db.ListAddresses(ctx, preprod.ID)
	if err != nil || len(addresses) != 1 || addresses[0].NoIndex {
		t.Fatalf("after the click: %+v, %v", addresses, err)
	}
	if _, err := b.directory.SetAddressNoIndex(ctx, main.ID, preprodAddress.ID, true); err == nil {
		t.Fatal("an address of another service was changed")
	}
	if kept, _ := b.db.ListAddresses(ctx, main.ID); len(kept) != 1 || kept[0].NoIndex {
		t.Fatalf("the main address changed: %+v", kept)
	}
}

// R-D5-21 : sans SSO sur la machine, le SSO est refusé ; un mot de passe
// n'est accepté que pour une adresse que Kagu route, et jamais écrit en base.
func TestR_D5_21_APasswordIsRefusedWhereKaguWritesNoRouteAndNeverReachesTheDatabase(t *testing.T) {
	b, main, _, mainAddress, _ := protectionBench(t)
	ctx := context.Background()
	const witness = "temoin-mot-de-passe-9c41"
	if _, err := b.directory.ProtectAddress(ctx, main.ID, mainAddress.ID, directory.AddressProtection{SSO: true}, ""); !errors.Is(err, directory.ErrAddressSSOUnavailable) {
		t.Fatalf("SSO without any on the machine: %v", err)
	}
	protection := directory.AddressProtection{BasicUser: "alice"}
	if _, err := b.directory.ProtectAddress(ctx, main.ID, mainAddress.ID, protection, witness+"-long"); !errors.Is(err, directory.ErrAddressPasswordNotWritten) {
		t.Fatalf("a password for an address held by a proxy in place: %v", err)
	}
	if _, err := b.directory.ProtectAddress(ctx, main.ID, mainAddress.ID, protection, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.directory.ProtectAddress(ctx, main.ID, mainAddress.ID, directory.AddressProtection{BasicUser: "Bad User"}, ""); !errors.Is(err, directory.ErrAddressBasicUserInvalid) {
		t.Fatalf("an invalid user name: %v", err)
	}
	stored, err := b.db.ListAddresses(ctx, main.ID)
	if err != nil || len(stored) != 1 || stored[0].BasicUser != "alice" {
		t.Fatalf("stored: %+v, %v", stored, err)
	}
	if text := fmt.Sprintf("%+v", stored); strings.Contains(text, witness) || strings.Contains(text, "$2y$") {
		t.Fatalf("a password or a hash is in the address: %s", text)
	}
}

// R-D5-20 : une adresse garde sa case quand son service change
// d'environnement (service.move) ; seule la naissance lit l'environnement.
// Copier un environnement (T12-07) et promouvoir (T16-05) n'existent pas
// encore : ils devront tenir le même test.
func TestR_D5_20_MovingAServiceChangesTheBoxOfNoAddress(t *testing.T) {
	b, main, preprod, _, _ := protectionBench(t)
	ctx := context.Background()
	if _, err := b.directory.MoveService(ctx, preprod.ID, directory.Destination{EnvironmentID: main.EnvironmentID}); err != nil {
		t.Fatal(err)
	}
	moved, err := b.db.ListAddresses(ctx, preprod.ID)
	if err != nil || len(moved) != 1 || !moved[0].NoIndex {
		t.Fatalf("the preprod address moved into the main environment: %+v, %v", moved, err)
	}
	kept, err := b.db.ListAddresses(ctx, main.ID)
	if err != nil || len(kept) != 1 || kept[0].NoIndex {
		t.Fatalf("the main address: %+v, %v", kept, err)
	}
}

// B1 (T07-09) : l'adresse du service qui fournit le SSO ne se protège pas par
// lui, sa page de connexion se verrouillerait ; ses autres protections, et le
// SSO d'un autre service de la machine, restent admis.
func TestR_D5_21_TheSSOServiceCannotBeGuardedByItself(t *testing.T) {
	b, main, _, mainAddress, _ := protectionBench(t)
	ctx := context.Background()
	definition := composeDefinition(remoteID)
	definition.Name, definition.ComposeProject, definition.Nature = "auth", "auth", directory.NatureInfra
	definition.Provides = []directory.Capability{directory.CapabilitySSO}
	definition.Units = []directory.UnitDefinition{{Name: "app", Image: "authelia/authelia", Version: "4.38.17"}}
	auth := mustCreate(t, b, definition)
	authAddress, err := b.directory.AddAddress(ctx, auth.ID, directory.AddressRequest{Host: "auth.example.org", Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.directory.ProtectAddress(ctx, auth.ID, authAddress.ID, directory.AddressProtection{SSO: true}, ""); !errors.Is(err, directory.ErrAddressSSOGuardsItself) {
		t.Fatalf("the SSO guarding its own address: %v", err)
	}
	if stored, _ := b.db.ListAddresses(ctx, auth.ID); len(stored) != 1 || stored[0].SSO {
		t.Fatalf("the refused protection was written: %+v", stored)
	}
	if _, err := b.directory.ProtectAddress(ctx, main.ID, mainAddress.ID, directory.AddressProtection{SSO: true}, ""); err != nil {
		t.Fatalf("the SSO in front of another service: %v", err)
	}
}
