package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// Les détails de la ligne audit.purge.
const (
	PurgeLastHashDetail = "last_deleted_hash"
	PurgeCountDetail    = "deleted"
)

// Les raisons pour lesquelles la chaîne est rompue ; l'écran de la commande
// les dit par son catalogue.
const (
	// BreakAltered : la ligne ne porte plus l'empreinte de ses champs.
	BreakAltered = "altered"
	// BreakMissing : la ligne qui la précède a disparu, sans purge qui le dise.
	BreakMissing = "missing"
	// BreakUnchained : une ligne sans empreinte après le début de la chaîne.
	BreakUnchained = "unchained"
)

// ChainFields sont les champs d'une ligne que son empreinte couvre, tels que
// la base les garde : les détails sont le texte JSON écrit, pas une carte.
// Pas le passage d'apply : son lien passe à nul quand l'apply part, la ligne
// reste, et l'empreinte ne doit pas en dépendre.
type ChainFields struct {
	At         int64
	ActorKind  string
	ActorName  string
	ActorLabel string
	Action     string
	ObjectKind string
	ObjectID   string
	ObjectName string
	Details    string
}

// ChainHash est l'empreinte d'une ligne : SHA-256 de l'empreinte de la
// précédente et des champs, chacun précédé de sa longueur pour qu'aucun
// découpage ne rende deux lignes égales.
func ChainHash(prevHash string, fields ChainFields) string {
	sum := sha256.New()
	for _, part := range []string{
		prevHash, strconv.FormatInt(fields.At, 10), fields.ActorKind, fields.ActorName, fields.ActorLabel,
		fields.Action, fields.ObjectKind, fields.ObjectID, fields.ObjectName, fields.Details,
	} {
		sum.Write([]byte(strconv.Itoa(len(part)) + ":" + part))
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// ChainRow est une ligne lue pour la vérification. Hash vide : une ligne
// d'avant la chaîne.
type ChainRow struct {
	ID       int64
	PrevHash string
	Hash     string
	Fields   ChainFields
}

// ChainBreak est l'endroit où la chaîne ne tient plus.
type ChainBreak struct {
	ID     int64
	Reason string
}

func (b *ChainBreak) Error() string {
	return "audit chain broken at line " + strconv.FormatInt(b.ID, 10) + ": " + b.Reason
}

// ChainWalker relit les lignes dans l'ordre de leur identifiant. Les
// ancres sont les empreintes que des lignes audit.purge disent avoir effacées :
// le parent de la première ligne gardée peut y être.
type ChainWalker struct {
	anchors map[string]bool
	last    string
	started bool
}

func NewChainWalker(anchors []string) *ChainWalker {
	known := map[string]bool{"": true}
	for _, anchor := range anchors {
		known[anchor] = true
	}
	return &ChainWalker{anchors: known}
}

// Check rend nil si la ligne tient à la précédente.
func (w *ChainWalker) Check(row ChainRow) *ChainBreak {
	if row.Hash == "" {
		if w.started {
			return &ChainBreak{ID: row.ID, Reason: BreakUnchained}
		}
		return nil
	}
	if !w.started && !w.anchors[row.PrevHash] || w.started && row.PrevHash != w.last {
		return &ChainBreak{ID: row.ID, Reason: BreakMissing}
	}
	if ChainHash(row.PrevHash, row.Fields) != row.Hash {
		return &ChainBreak{ID: row.ID, Reason: BreakAltered}
	}
	w.started = true
	w.last = row.Hash
	return nil
}
