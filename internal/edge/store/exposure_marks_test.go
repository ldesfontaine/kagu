package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/exposure"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
)

const marksFingerprint = "SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8"

func TestExpectedPorts_AMarkReplacesItsNoteKeepsItsDateAndGoesWithItsMachine(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	mark := exposure.Expected{MachineID: "m1", Port: 9100, Protocol: hostconn.ProtocolTCP, Note: "exporter", CreatedBy: "lucas", CreatedAt: time.Unix(100, 0)}
	if err := db.MarkPortExpected(ctx, mark); err != nil {
		t.Fatal(err)
	}
	mark.Note, mark.CreatedBy, mark.CreatedAt = "node exporter", "autre", time.Unix(200, 0)
	if err := db.MarkPortExpected(ctx, mark); err != nil {
		t.Fatal(err)
	}
	// Le même numéro en UDP est une autre ligne.
	udp := exposure.Expected{MachineID: "m1", Port: 9100, Protocol: hostconn.ProtocolUDP, CreatedBy: "lucas", CreatedAt: time.Unix(300, 0)}
	if err := db.MarkPortExpected(ctx, udp); err != nil {
		t.Fatal(err)
	}
	marks, err := db.ExpectedPorts(ctx, "m1")
	if err != nil || len(marks) != 2 {
		t.Fatalf("%v %+v", err, marks)
	}
	if marks[0].Protocol != hostconn.ProtocolTCP || marks[0].Note != "node exporter" || marks[0].CreatedBy != "lucas" || marks[0].CreatedAt.Unix() != 100 {
		t.Errorf("la note change, l'auteur et la date restent : %+v", marks[0])
	}

	if err := db.UnmarkPortExpected(ctx, "m1", 9100, hostconn.ProtocolTCP); err != nil {
		t.Fatal(err)
	}
	if err := db.UnmarkPortExpected(ctx, "m1", 9100, hostconn.ProtocolTCP); !errors.Is(err, exposure.ErrNotMarked) {
		t.Errorf("retirer deux fois : %v", err)
	}
	exec(t, db, `DELETE FROM machines WHERE id = 'm1'`)
	if marks, _ := db.ExpectedPorts(ctx, "m1"); len(marks) != 0 {
		t.Errorf("la machine retirée emporte ses ports : %+v", marks)
	}
}

func TestKnownKeys_AKeyIsRecognizedOnceAndForgotten(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	key := exposure.KnownKey{Fingerprint: marksFingerprint, Label: "portable", CreatedBy: "lucas", CreatedAt: time.Unix(100, 0)}
	if err := db.RecogniseKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	key.Label, key.CreatedAt = "portable de Lucas", time.Unix(200, 0)
	if err := db.RecogniseKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	known, err := db.KnownKeys(ctx)
	if err != nil || len(known) != 1 || known[0].Label != "portable de Lucas" || known[0].CreatedAt.Unix() != 100 {
		t.Fatalf("%v %+v", err, known)
	}
	if err := db.ForgetKey(ctx, marksFingerprint); err != nil {
		t.Fatal(err)
	}
	if err := db.ForgetKey(ctx, marksFingerprint); !errors.Is(err, exposure.ErrNotMarked) {
		t.Errorf("oublier deux fois : %v", err)
	}
}

// Le schéma lui-même refuse un port hors bornes ou un protocole inconnu.
func TestExpectedPorts_TheSchemaRefusesAnImpossiblePort(t *testing.T) {
	db := listeningBench(t)
	for _, bad := range []exposure.Expected{
		{MachineID: "m1", Port: 0, Protocol: hostconn.ProtocolTCP, CreatedBy: "x", CreatedAt: time.Unix(1, 0)},
		{MachineID: "m1", Port: 65536, Protocol: hostconn.ProtocolTCP, CreatedBy: "x", CreatedAt: time.Unix(1, 0)},
		{MachineID: "m1", Port: 22, Protocol: "sctp", CreatedBy: "x", CreatedAt: time.Unix(1, 0)},
		{MachineID: "inconnue", Port: 22, Protocol: hostconn.ProtocolTCP, CreatedBy: "x", CreatedAt: time.Unix(1, 0)},
	} {
		if err := db.MarkPortExpected(context.Background(), bad); err == nil {
			t.Errorf("écrit malgré le schéma : %+v", bad)
		}
	}
}
