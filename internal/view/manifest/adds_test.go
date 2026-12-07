package manifest_test

import (
	"math"
	"testing"
)

const (
	gibibyte  = int64(1) << 30
	diskFloor = 2 * gibibyte // le plancher de l'agent ; le code le lit d'agentwire, jamais d'une copie
)

func freshMachine(lowestFree int64) machineFacts {
	return machineFacts{Fresh: true, LowestFreeKnown: true, LowestFreeMemory: lowestFree, DiskKnown: true, FreeDisk: 14 * gibibyte}
}

// R-D6-9 : la mémoire demandée est comparée au plus bas libre sur 24 h. Orange
// au-delà de 70 % du libre, rouge au-delà du libre : « au-delà » est strict.
// Rien de cela ne bloque.
func TestR_D6_9_MemoryWarnsAtSeventyPercentAndNeverBlocks(t *testing.T) {
	// 1000 octets libres : les seuils se lisent à l'unité.
	cases := []struct {
		name   string
		needed int64
		want   addsLevel
	}{
		{"nothing asked", 0, levelNone},
		{"far below", 100, levelFits},
		{"exactly seventy percent is not above it", 700, levelFits},
		{"one byte above seventy percent", 701, levelTight},
		{"eighty percent", 800, levelTight},
		{"exactly the free memory is not above it", 1000, levelTight},
		{"one byte above the free memory", 1001, levelOver},
		{"twice the free memory", 2000, levelOver},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := judgeBridge(t, c.needed, 0, freshMachine(1000))
			if got.Memory != c.want {
				t.Fatalf("mémoire %d sur 1000 libres : %q, want %q", c.needed, got.Memory, c.want)
			}
			if got.Blocked || got.Reason != "" {
				t.Fatalf("la mémoire ne bloque jamais : %+v", got)
			}
		})
	}
}

// Le cas du ticket : 1,4 Gio libres au plus bas, un modèle à 1 Gio (71 %) →
// orange, rien de bloqué ; un modèle au-delà du libre → rouge, rien de bloqué.
func TestR_D6_9_TheTicketCaseOneGibOnOnePointFourGibIsOrange(t *testing.T) {
	lowest := gibibyte * 14 / 10
	orange := judgeBridge(t, gibibyte, 0, freshMachine(lowest))
	if orange.Memory != levelTight || orange.Blocked {
		t.Fatalf("1 Gio sur 1,4 Gio : %+v, want orange sans blocage", orange)
	}
	red := judgeBridge(t, 2*gibibyte, 0, freshMachine(lowest))
	if red.Memory != levelOver || red.Blocked {
		t.Fatalf("2 Gio sur 1,4 Gio : %+v, want rouge sans blocage", red)
	}
}

// Des octets énormes ne font ni paniquer ni passer au vert par débordement :
// 70 % se calcule sans multiplier la demande par dix en int64.
func TestR_D6_9_HugeNumbersDoNotOverflowIntoGreen(t *testing.T) {
	got := judgeBridge(t, math.MaxInt64, 0, freshMachine(math.MaxInt64/2))
	if got.Memory != levelOver {
		t.Fatalf("MaxInt64 demandés sur MaxInt64/2 libres : %q, want %q", got.Memory, levelOver)
	}
	got = judgeBridge(t, math.MaxInt64/2, 0, freshMachine(math.MaxInt64))
	if got.Memory != levelFits {
		t.Fatalf("MaxInt64/2 demandés sur MaxInt64 libres : %q, want %q", got.Memory, levelFits)
	}
}

// Une demande négative ou nulle ne demande rien ; un libre négatif ou nul
// ne contient aucune demande : jamais de conversion d'un négatif en uint64.
func TestR_D6_9_NegativeOrZeroBytesAreJudgedBeforeAnyConversion(t *testing.T) {
	cases := []struct {
		name   string
		needed int64
		free   int64
		want   addsLevel
	}{
		{"negative ask", -1, 1000, levelNone},
		{"minimal ask", math.MinInt64, 1000, levelNone},
		{"zero free", 1, 0, levelOver},
		{"negative free", 1, -1000, levelOver},
		{"negative ask on negative free", -5, -1000, levelNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := judgeBridge(t, c.needed, 0, freshMachine(c.free))
			if got.Memory != c.want {
				t.Fatalf("mémoire %d sur %d libres : %q, want %q", c.needed, c.free, got.Memory, c.want)
			}
		})
	}
}

// « inconnu » si la machine ne mesure plus : sans échantillon frais, ni
// vert ni rouge, et rien de bloqué ; jamais le dernier libre connu.
func TestR_D6_9_AMachineThatNoLongerMeasuresIsUnknownAndNeverBlocked(t *testing.T) {
	stale := machineFacts{Fresh: false, LowestFreeKnown: true, LowestFreeMemory: 100, DiskKnown: true, FreeDisk: 100}
	got := judgeBridge(t, 5*gibibyte, 5*gibibyte, stale)
	if got.Memory != levelUnknown {
		t.Fatalf("échantillon périmé : %q, want %q (le libre de 100 octets est vieux)", got.Memory, levelUnknown)
	}
	if got.Blocked {
		t.Fatalf("un disque inconnu ne bloque pas : l'agent jugera : %+v", got)
	}
	never := machineFacts{}
	if got := judgeBridge(t, gibibyte, gibibyte, never); got.Memory != levelUnknown || got.Blocked {
		t.Fatalf("machine sans aucun échantillon : %+v", got)
	}
	noLowest := machineFacts{Fresh: true, DiskKnown: true, FreeDisk: 14 * gibibyte}
	if got := judgeBridge(t, gibibyte, 0, noLowest); got.Memory != levelUnknown {
		t.Fatalf("plus bas libre non lu : %q, want %q (jamais un libre de 0)", got.Memory, levelUnknown)
	}
}

// R-D6-9 : seul le disque sous 2 Gio libres bloque, avec la raison de
// l'agent. 2 Gio moins un octet : bloqué ; 2 Gio : pas bloqué.
func TestR_D6_9_OnlyTheDiskUnderTwoGibBlocksWithTheAgentReason(t *testing.T) {
	cases := []struct {
		name    string
		free    int64
		blocked bool
	}{
		{"zero free", 0, true},
		{"two gibibytes minus one byte", diskFloor - 1, true},
		{"exactly two gibibytes", diskFloor, false},
		{"two gibibytes plus one byte", diskFloor + 1, false},
		{"fourteen gibibytes", 14 * gibibyte, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			facts := freshMachine(8 * gibibyte)
			facts.FreeDisk = c.free
			got := judgeBridge(t, 128<<20, gibibyte, facts)
			if got.Blocked != c.blocked {
				t.Fatalf("%d octets libres : bloqué = %v, want %v", c.free, got.Blocked, c.blocked)
			}
			if c.blocked && got.Reason != "disk_full" {
				t.Fatalf("raison %q, want disk_full (agentwire.ReasonDiskFull : l'agent refusera pour la même raison)", got.Reason)
			}
			if !c.blocked && got.Reason != "" {
				t.Fatalf("raison %q sans blocage", got.Reason)
			}
		})
	}
}

// Le disque demandé n'est jamais un motif de blocage : 20 Gio demandés sur
// 14 Gio libres s'affichent (R-D6-9 : « seul le disque sous 2 Gio bloque »).
func TestR_D6_9_AskingMoreDiskThanFreeDoesNotBlockWhileTwoGibRemain(t *testing.T) {
	facts := freshMachine(8 * gibibyte)
	facts.FreeDisk = 14 * gibibyte
	if got := judgeBridge(t, 128<<20, 20*gibibyte, facts); got.Blocked {
		t.Fatalf("20 Gio demandés sur 14 Gio libres : %+v, want non bloqué", got)
	}
}

// Un disque bloqué et une mémoire rouge sont deux verdicts séparés : le
// blocage ne change pas la ligne mémoire.
func TestR_D6_9_ABlockedDiskLeavesTheMemoryLineAlone(t *testing.T) {
	facts := freshMachine(gibibyte * 14 / 10)
	facts.FreeDisk = diskFloor - 1
	got := judgeBridge(t, gibibyte, gibibyte, facts)
	if !got.Blocked || got.Memory != levelTight {
		t.Fatalf("%+v, want bloqué (disque) et mémoire orange", got)
	}
}
