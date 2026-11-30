package directorytest

// Les deux environnements que chaque banc range sous ces noms, dans deux
// projets différents ; Unplaced est l'absence d'environnement.
const (
	Unplaced = ""
	EnvA     = "A"
	EnvB     = "B"
)

// NameCase : deux services de même nom, rangés dans Existing et Wanted. Clash
// dit si R-C1-3 refuse le second ; SameMachine faux, ils sont sur deux machines.
type NameCase struct {
	Name        string
	Existing    string
	Wanted      string
	SameMachine bool
	Clash       bool
}

var NameCases = []NameCase{
	{"two placed in the same environment", EnvA, EnvA, true, true},
	{"two placed in two environments", EnvA, EnvB, true, false},
	{"unplaced beside placed", EnvA, Unplaced, true, true},
	{"placed beside unplaced", Unplaced, EnvA, true, true},
	{"two unplaced", Unplaced, Unplaced, true, true},
	{"placed beside placed on another machine", EnvA, EnvA, false, false},
	{"unplaced beside placed on another machine", EnvA, Unplaced, false, false},
}
