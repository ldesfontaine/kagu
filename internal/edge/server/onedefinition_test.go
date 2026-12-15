package server

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Les gardes « une logique, une définition » (17-conventions-code.md) :
// elles lisent le source et refusent la deuxième écriture d'un geste qui a
// déjà sa maison. Une exception se déclare ici, avec sa raison.

// forEachGoFile parcourt le source Go du module (le front et .git exclus) ;
// withTests dit s'il faut aussi les _test.go.
func forEachGoFile(t *testing.T, root string, withTests bool, visit func(path string, fileSet *token.FileSet, file *ast.File)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "web" || entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if !withTests && strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fileSet := token.NewFileSet()
		file, err := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		visit(path, fileSet, file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func moduleRoot() string { return filepath.Join("..", "..", "..") }

// Où vit chaque outil de test : seuls ses fichiers peuvent porter le geste.
const (
	waittestDir   = "internal/kit/wait/waittest/"
	goldentestDir = "internal/kit/goldentest/"
	testkitDir    = "internal/kit/testkit/"
)

// oneDefinitionExceptions : les endroits où le geste s'écrit encore à la
// main, avec la raison. Chemin du fichier (relatif au module) → raison.
//
// Les `&http.Transport{` : un client gardé s'écrit egress.Client ; ces
// quatre-là n'ont pas de racines à donner mais une empreinte à épingler.
// Une entrée dispense le fichier de toutes les gardes TestOneDefinition_*,
// pas de la seule garde des transports.
var oneDefinitionExceptions = map[string]string{
	"internal/fact/firewall/opnsense/client.go": "TLS épinglé par empreinte, pas par racines (egress.Client ne le sait pas) ; jusqu'à T18-01",
	"internal/domain/proxmox/client.go":         "TLS épinglé par empreinte, pas par racines (egress.Client ne le sait pas) ; jusqu'à T18-01",
	"internal/edge/agent/proxmox_api.go":        "TLS épinglé par proxmox.PinnedTLSConfig, vers l'API locale de la machine : pas de garde d'adresse à poser",
	"internal/edge/agent/restic_target.go":      "TLS 1.3 épinglé sur un certificat, vers le relais local de l'agent : pas de garde d'adresse à poser",
}

func isException(path string) bool {
	relative := filepath.ToSlash(strings.TrimPrefix(path, moduleRoot()+string(filepath.Separator)))
	_, excepted := oneDefinitionExceptions[relative]
	return excepted
}

// handWrittenDeadlines relève les `deadline := time.Now().Add(…)` : la
// boucle d'attente écrite à la main dans un test.
func handWrittenDeadlines(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		name, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || name.Name != "deadline" || !isNowPlus(assign.Rhs[0]) {
			return true
		}
		found = append(found, fileSet.Position(assign.Pos()).String())
		return true
	})
	return found
}

// isNowPlus dit si l'expression est `time.Now().Add(…)`.
func isNowPlus(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	add, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || add.Sel.Name != "Add" {
		return false
	}
	now, ok := add.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	nowFunc, ok := now.Fun.(*ast.SelectorExpr)
	if !ok || nowFunc.Sel.Name != "Now" {
		return false
	}
	pkg, ok := nowFunc.X.(*ast.Ident)
	return ok && pkg.Name == "time"
}

// relayedWaits relève les fonctions `wait…` qui ne font que passer
// l'attente à waittest.Until : l'appelant nomme lui-même ce qu'il attend.
func relayedWaits(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil || !strings.HasPrefix(strings.ToLower(function.Name.Name), "wait") {
			continue
		}
		if onlyCallsUntil(function) {
			found = append(found, fileSet.Position(function.Pos()).String()+": "+function.Name.Name+" relaie waittest.Until, l'appeler directement")
		}
	}
	return found
}

// onlyCallsUntil dit si le corps se réduit à `waittest.Until(…)`, avec ou
// sans `t.Helper()`, et si la condition est celle que la fonction a reçue :
// un helper qui bâtit sa propre condition (un compteur, un fichier) nomme
// une attente, il ne relaie rien.
func onlyCallsUntil(function *ast.FuncDecl) bool {
	calls := 0
	for _, statement := range function.Body.List {
		expression, ok := statement.(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := expression.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		switch {
		case selector.Sel.Name == "Helper":
		case selector.Sel.Name == "Until" && isIdent(selector.X, "waittest") && len(call.Args) > 0 && isParameter(function, call.Args[len(call.Args)-1]):
			calls++
		default:
			return false
		}
	}
	return calls == 1
}

func isParameter(function *ast.FuncDecl, expr ast.Expr) bool {
	ident, ok := expr.(*ast.Ident)
	if !ok {
		return false
	}
	for _, field := range function.Type.Params.List {
		for _, name := range field.Names {
			if name.Name == ident.Name {
				return true
			}
		}
	}
	return false
}

func isIdent(expr ast.Expr, name string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == name
}

// copiedTestHelpers : les petits gestes de test qui ont une maison. Nom →
// où il vit.
var copiedTestHelpers = map[string]string{
	"ptr":                "new(valeur) (Go 1.26)",
	"compareGolden":      "goldentest.Compare",
	"closedPort":         "testkit.ClosedPort",
	"closedLoopbackPort": "testkit.ClosedPort",
	"mustJSON":           "testkit.MustJSON",
	"sumOf":              "testkit.SHA256Hex",
	"sha256Hex":          "testkit.SHA256Hex",
	"sumHex":             "testkit.SHA256Hex",
	"newRoot":            "testkit.EmptyRoot",
	"openRoot":           "testkit.EmptyRoot",
	"openEmptyRoot":      "testkit.EmptyRoot",
	"emptyStateDir":      "testkit.EmptyRoot",
	"listenLoopback":     "testkit.AcceptingLoopback",
	"listenOnLoopback":   "testkit.AcceptingLoopback",
	"newFakeRestServer":  "restictest.New ou restictest.NewPrivate",
}

// copiedHelpers relève les fonctions libres (sans receveur) qui recopient
// un geste de testkit ou de goldentest.
func copiedHelpers(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv != nil {
			continue
		}
		if home, copied := copiedTestHelpers[function.Name.Name]; copied {
			found = append(found, fileSet.Position(function.Pos()).String()+": "+function.Name.Name+" (utiliser "+home+")")
		}
	}
	return found
}

// redefinedUpdateFlags relève les `flag.Bool("update", …)` : le drapeau
// -update appartient à goldentest.
func redefinedUpdateFlags(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Bool" {
			return true
		}
		if pkg, ok := selector.X.(*ast.Ident); !ok || pkg.Name != "flag" {
			return true
		}
		if literal, ok := call.Args[0].(*ast.BasicLit); ok && literal.Value == `"update"` {
			found = append(found, fileSet.Position(call.Pos()).String())
		}
		return true
	})
	return found
}

// Une attente de test se dit `waittest.Until`, jamais une boucle à délai
// écrite à la main : les bornes courtes cassent sous une CI chargée.
func TestOneDefinition_TestWaitsGoThroughWaittest(t *testing.T) {
	checked := 0
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		if !strings.HasSuffix(path, "_test.go") || strings.Contains(filepath.ToSlash(path), waittestDir) || isException(path) {
			return
		}
		checked++
		for _, at := range handWrittenDeadlines(fileSet, file) {
			t.Errorf("%s: boucle d'attente écrite à la main, utiliser waittest.Until", at)
		}
		for _, at := range relayedWaits(fileSet, file) {
			t.Errorf("%s", at)
		}
	})
	if checked == 0 {
		t.Fatal("no test file seen: the guard no longer sees the code")
	}
}

// Un petit geste de test (pointeur, golden, port fermé, JSON, empreinte,
// racine vide) a une seule définition.
func TestOneDefinition_TestHelpersLiveInTheirKit(t *testing.T) {
	checked := 0
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		slashed := filepath.ToSlash(path)
		if !strings.HasSuffix(path, "_test.go") || strings.Contains(slashed, testkitDir) || strings.Contains(slashed, goldentestDir) || isException(path) {
			return
		}
		checked++
		for _, at := range copiedHelpers(fileSet, file) {
			t.Errorf("%s", at)
		}
		for _, at := range redefinedUpdateFlags(fileSet, file) {
			t.Errorf("%s: le drapeau -update est déclaré par goldentest", at)
		}
	})
	if checked == 0 {
		t.Fatal("no test file seen: the guard no longer sees the code")
	}
}

// machineFactKey reconnaît la clé d'un fait de machine (hors ligne, inconnue,
// sans agent) déclarée sous le nom d'un autre domaine : « backup.machine_offline ».
var machineFactKey = regexp.MustCompile(`^"([a-z_]+)\.(machine_offline|machine_unknown|machine_invalid|no_agent)"$`)

// machineFactKeyExceptions : les clés de même suffixe qui disent autre chose
// que le fait de machine, avec la raison.
var machineFactKeyExceptions = map[string]string{
	"manifest.machine_unknown": "une ligne du manifeste nomme une machine absente : la clé porte la ligne et la valeur, ce n'est pas le refus d'une machine visée",
}

// machineFactKeys relève les littéraux qui déclarent le refus d'un fait de
// machine hors de `machine`.
func machineFactKeys(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		match := machineFactKey.FindStringSubmatch(literal.Value)
		if match == nil || match[1] == "machine" {
			return true
		}
		if _, excepted := machineFactKeyExceptions[strings.Trim(literal.Value, `"`)]; excepted {
			return true
		}
		found = append(found, fileSet.Position(literal.Pos()).String()+": "+literal.Value)
		return true
	})
	return found
}

// Un fait de machine (hors ligne, inconnue, sans agent) se refuse avec la
// sentinelle de `machine`, jamais avec une copie sous la clé d'un domaine.
func TestOneDefinition_MachineFacts(t *testing.T) {
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		if isException(path) {
			return
		}
		checked++
		for _, at := range machineFactKeys(fileSet, file) {
			t.Errorf("%s : utiliser machine.ErrOffline, machine.ErrUnknown ou machine.ErrNoAgent", at)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
}

// identDir : la seule maison du tirage d'un identifiant.
const identDir = "internal/kit/ident/"

// secretDrawExceptions : les fonctions qui tirent un aléa et l'écrivent en
// hexadécimaux sans passer par ident, avec la raison. Clé : « fichier
// fonction », fichier relatif au module.
var secretDrawExceptions = map[string]string{
	"internal/domain/restic/proxy.go Start": "le jeton du mandataire local ouvre le dépôt à qui le connaît : un secret, pas un identifiant (128 bits, dans l'URL donnée à restic)",
}

// handWrittenIdentifierDraws relève les fonctions qui appellent rand.Read puis
// hex.EncodeToString : l'identifiant tiré à la main, sans ident.New.
func handWrittenIdentifierDraws(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		draws, encodes := false, false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if _, ok := isSelectorCall(node, "rand", "Read"); ok {
				draws = true
			}
			if _, ok := isSelectorCall(node, "hex", "EncodeToString"); ok {
				encodes = true
			}
			return true
		})
		if draws && encodes {
			found = append(found, fileSet.Position(function.Pos()).String()+": "+function.Name.Name)
		}
	}
	return found
}

// Un identifiant se tire par ident.New (ou ident.NewSized), jamais par un
// rand.Read suivi de hex.EncodeToString. Un secret garde son tirage et sa
// raison dans secretDrawExceptions.
func TestOneDefinition_IdentifiersAreDrawnByIdent(t *testing.T) {
	checked := 0
	seenExceptions := map[string]bool{}
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		relative := filepath.ToSlash(strings.TrimPrefix(path, moduleRoot()+string(filepath.Separator)))
		if strings.HasPrefix(relative, identDir) {
			return
		}
		checked++
		for _, at := range handWrittenIdentifierDraws(fileSet, file) {
			name := at[strings.LastIndex(at, ": ")+2:]
			key := relative + " " + name
			if _, excepted := secretDrawExceptions[key]; excepted {
				seenExceptions[key] = true
				continue
			}
			t.Errorf("%s : un identifiant se tire par ident.New ou ident.NewSized ; un secret se déclare dans secretDrawExceptions", at)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	for key := range secretDrawExceptions {
		if !seenExceptions[key] {
			t.Errorf("exception %q : plus aucun tirage à la main, la retirer", key)
		}
	}
}

// untrustedDir : la seule maison du jugement d'un texte venu d'ailleurs.
const untrustedDir = "internal/kit/untrusted/"

// controlCheckExceptions : les fonctions qui appellent encore
// unicode.IsControl, avec la raison : elles jugent autrement que
// untrusted.HasControl. Clé : « fichier fonction », fichier relatif au module.
var controlCheckExceptions = map[string]string{
	"internal/domain/alert/payload.go flatten":       "remplace par une espace, sans refuser, et traite aussi U+2028 et U+2029 : le nom reste lisible dans le message",
	"internal/kit/audit/actor.go cleanLabel":         "nettoie et coupe un libellé : retire aussi U+FFFD, il ne refuse pas",
	"internal/edge/server/api_manifest.go printable": "nettoie et coupe un nom indicatif : retire aussi U+FFFD, il ne refuse pas",
	"internal/kit/hostinfo/detect.go readText":       "rogne les espaces et les contrôles aux deux bouts d'un fichier du noyau : il coupe, il ne juge pas",
}

// controlChecks relève les fonctions qui nomment unicode.IsControl, appelé
// ou passé en valeur (strings.ContainsFunc(texte, unicode.IsControl)) :
// « position: fonction ».
func controlChecks(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		name := "(niveau du paquet)"
		if function, ok := declaration.(*ast.FuncDecl); ok {
			name = function.Name.Name
		}
		ast.Inspect(declaration, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if ok && selector.Sel.Name == "IsControl" && isIdent(selector.X, "unicode") {
				found = append(found, fileSet.Position(selector.Pos()).String()+": "+name)
			}
			return true
		})
	}
	return found
}

// Un texte venu d'ailleurs se juge par untrusted.HasControl, jamais par un
// unicode.IsControl écrit à la main : l'UTF-8 cassé et les caractères bidi
// ne passeraient pas. Une fonction qui juge autrement se déclare dans
// controlCheckExceptions, avec sa raison.
func TestOneDefinition_UntrustedText(t *testing.T) {
	checked := 0
	seenExceptions := map[string]bool{}
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		relative := relativeToModule(path)
		if strings.HasPrefix(relative, untrustedDir) {
			return
		}
		checked++
		for _, at := range controlChecks(fileSet, file) {
			name := at[strings.LastIndex(at, ": ")+2:]
			key := relative + " " + name
			if _, excepted := controlCheckExceptions[key]; excepted {
				seenExceptions[key] = true
				continue
			}
			t.Errorf("%s : utiliser untrusted.HasControl ; un autre sens se déclare dans controlCheckExceptions", at)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	for key := range controlCheckExceptions {
		if !seenExceptions[key] {
			t.Errorf("exception %q : plus d'appel à unicode.IsControl, la retirer", key)
		}
	}
}

// tokenHashHandWritten relève les fonctions qui rendent, tel quel en texte
// (hex, base64 ou %x), le SHA-256 d'un de leurs paramètres chaîne : une
// deuxième empreinte de jeton, quel que soit le nombre de paramètres et la
// façon de hacher (Sum256, ou New puis Write). Un site qui hache autre chose
// qu'un jeton (contenu, clé, plan) ne convertit pas un paramètre chaîne, ou
// rend l'empreinte coupée ou suivie d'un autre texte.
func tokenHashHandWritten(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		params := stringParams(function)
		if len(params) == 0 || !hashesParamAsText(function, params) {
			continue
		}
		found = append(found, fileSet.Position(function.Pos()).String()+": "+function.Name.Name)
	}
	return found
}

// stringParams rend les noms des paramètres de type string.
func stringParams(function *ast.FuncDecl) []string {
	var names []string
	for _, field := range function.Type.Params.List {
		if !isIdent(field.Type, "string") {
			continue
		}
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	return names
}

// hashesParamAsText dit si le corps hache un paramètre par SHA-256 (Sum256 sur
// []byte(paramètre), ou New puis Write) et rend tel quel l'encodage texte du
// résultat.
func hashesParamAsText(function *ast.FuncDecl, params []string) bool {
	usesNew := false
	ast.Inspect(function.Body, func(node ast.Node) bool {
		_, isNew := isSelectorCall(node, "sha256", "New")
		usesNew = usesNew || isNew
		return true
	})
	hashes, returnsText := false, false
	ast.Inspect(function.Body, func(node ast.Node) bool {
		if returned, ok := node.(*ast.ReturnStmt); ok && len(returned.Results) == 1 {
			returnsText = returnsText || isTextEncoding(returned.Results[0])
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		_, isSum := isSelectorCall(call, "sha256", "Sum256")
		selector, isMethod := call.Fun.(*ast.SelectorExpr)
		isWrite := usesNew && isMethod && selector.Sel.Name == "Write"
		if isSum || isWrite {
			hashes = hashes || convertsParamToBytes(call.Args, params)
		}
		return true
	})
	return hashes && returnsText
}

// convertsParamToBytes dit si un des arguments contient []byte(…) d'une
// expression qui nomme un des paramètres.
func convertsParamToBytes(args []ast.Expr, params []string) bool {
	found := false
	for _, arg := range args {
		ast.Inspect(arg, func(node ast.Node) bool {
			convert, ok := node.(*ast.CallExpr)
			if !ok || len(convert.Args) != 1 {
				return true
			}
			if array, ok := convert.Fun.(*ast.ArrayType); ok && isIdent(array.Elt, "byte") {
				found = found || namesAny(convert.Args[0], params)
			}
			return true
		})
	}
	return found
}

// namesAny dit si l'expression nomme un des identifiants.
func namesAny(expr ast.Expr, names []string) bool {
	found := false
	ast.Inspect(expr, func(node ast.Node) bool {
		if ident, ok := node.(*ast.Ident); ok && slices.Contains(names, ident.Name) {
			found = true
		}
		return true
	})
	return found
}

// isTextEncoding dit si l'expression rend des octets en texte :
// hex.EncodeToString, base64.<codage>.EncodeToString ou fmt.Sprintf("%x", …).
func isTextEncoding(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	if _, isHex := isSelectorCall(call, "hex", "EncodeToString"); isHex {
		return true
	}
	if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "EncodeToString" {
		if encoding, ok := selector.X.(*ast.SelectorExpr); ok && isIdent(encoding.X, "base64") {
			return true
		}
	}
	if _, isSprintf := isSelectorCall(call, "fmt", "Sprintf"); isSprintf && len(call.Args) > 0 {
		if format, ok := call.Args[0].(*ast.BasicLit); ok {
			return format.Value == `"%x"` || format.Value == `"%X"`
		}
	}
	return false
}

// Une empreinte de jeton s'écrit par ident.HashToken, nulle part ailleurs :
// la changer rendrait faux tous les jetons en base. Les tests ont
// testkit.SHA256Hex, qui prend un contenu, pas un jeton.
func TestOneDefinition_TokenHash(t *testing.T) {
	checked := 0
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		if isUnder(path, identDir, testkitDir) {
			return
		}
		checked++
		if isException(path) {
			return
		}
		for _, at := range tokenHashHandWritten(fileSet, file) {
			t.Errorf("%s : l'empreinte d'un jeton est ident.HashToken ; une autre forme se déclare dans oneDefinitionExceptions", at)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
}

// secretCompareExceptions : les fonctions qui appellent encore
// subtle.ConstantTimeCompare ou hmac.Equal hors de internal/kit, avec la
// raison. Clé : « fichier fonction », fichier relatif au module.
var secretCompareExceptions = map[string]string{
	"internal/domain/restic/proxy.go stripToken": "compare le début d'un chemin au jeton, sans empreinte : la longueur du préfixe est celle du jeton, connue d'avance ; une autre question que l'égalité de deux textes (ARB-19)",
	"internal/domain/alert/notifier.go Verify":   "vérifie la signature HMAC d'un corps, dont la forme est publique (« sha256= » et 64 hexadécimaux) : hmac.Equal est la comparaison que crypto/hmac prévoit pour une signature, pas l'égalité de deux secrets saisis (FIX-REVUE-HMAC)",
}

// secretCompares relève les fonctions qui appellent
// subtle.ConstantTimeCompare ou hmac.Equal : « position: fonction ».
func secretCompares(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		name := "(niveau du paquet)"
		if function, ok := declaration.(*ast.FuncDecl); ok {
			name = function.Name.Name
		}
		ast.Inspect(declaration, func(node ast.Node) bool {
			if call, ok := isSelectorCall(node, "subtle", "ConstantTimeCompare"); ok {
				found = append(found, fileSet.Position(call.Pos()).String()+": "+name)
			}
			if call, ok := isSelectorCall(node, "hmac", "Equal"); ok {
				found = append(found, fileSet.Position(call.Pos()).String()+": "+name)
			}
			return true
		})
	}
	return found
}

// Deux textes se comparent en temps constant par ident.ConstantTimeEqual :
// subtle.ConstantTimeCompare et hmac.Equal ne s'appellent que dans
// internal/kit (ARB-19, N-4 ; FIX-REVUE-HMAC).
func TestOneDefinition_SecretCompare(t *testing.T) {
	checked := 0
	seenExceptions := map[string]bool{}
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		if isUnder(path, "internal/kit/") {
			return
		}
		checked++
		relative := relativeToModule(path)
		for _, at := range secretCompares(fileSet, file) {
			key := relative + " " + at[strings.LastIndex(at, ": ")+2:]
			if _, excepted := secretCompareExceptions[key]; excepted {
				seenExceptions[key] = true
				continue
			}
			t.Errorf("%s : deux textes se comparent par ident.ConstantTimeEqual ; une autre comparaison se déclare dans secretCompareExceptions", at)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	for key := range secretCompareExceptions {
		if !seenExceptions[key] {
			t.Errorf("exception %q : plus aucune comparaison à la main, la retirer", key)
		}
	}
}

// doorJudge est la maison de « ce projet, cet environnement est-il du socle ? »
// (R-GESTE-6, ARB-23) : seul ce fichier compare un nom à BaseProjectName.
const doorJudge = "internal/domain/directory/door.go"

// baseProjectNameExceptions : les fonctions qui comparent encore un nom à
// BaseProjectName hors de door.go, avec la raison. Clé : « fichier fonction »,
// fichier relatif au module.
var baseProjectNameExceptions = map[string]string{
	"internal/domain/directory/shown.go ListShown":                  "affichage : range le socle en dernier sur l'écran Projets, aucune garde n'y lit (ARB-23)",
	"internal/edge/store/migration_environments.go freeProjectName": "proposition de rangement de la migration : ne propose pas « socle » à un service ordinaire, avant tout jeton (ARB-23)",
}

// baseProjectNameCompares relève les comparaisons à BaseProjectName (==, !=,
// case d'un switch, strings.EqualFold) : « position: fonction ».
func baseProjectNameCompares(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		name := "(niveau du paquet)"
		if function, ok := declaration.(*ast.FuncDecl); ok {
			name = function.Name.Name
		}
		note := func(node ast.Node) {
			found = append(found, fileSet.Position(node.Pos()).String()+": "+name)
		}
		ast.Inspect(declaration, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BinaryExpr:
				if (node.Op == token.EQL || node.Op == token.NEQ) && (namesBaseProject(node.X) || namesBaseProject(node.Y)) {
					note(node)
				}
			case *ast.SwitchStmt:
				if node.Tag == nil {
					return true
				}
				for _, clause := range node.Body.List {
					if slices.ContainsFunc(clause.(*ast.CaseClause).List, namesBaseProject) {
						note(clause)
					}
				}
			case *ast.CallExpr:
				if _, ok := isSelectorCall(node, "strings", "EqualFold"); ok && slices.ContainsFunc(node.Args, namesBaseProject) {
					note(node)
				}
			}
			return true
		})
	}
	return found
}

// namesBaseProject : BaseProjectName, nu (dans son paquet) ou qualifié.
func namesBaseProject(expression ast.Expr) bool {
	switch expression := expression.(type) {
	case *ast.Ident:
		return expression.Name == "BaseProjectName"
	case *ast.SelectorExpr:
		return expression.Sel.Name == "BaseProjectName"
	}
	return false
}

// Qui est du socle, seul internal/domain/directory/door.go le juge : le
// serveur, les gardes des jetons et tout autre paquet lui demandent
// (IsTheBase, NamesTheBase, EnvironmentOfTheBase), sans comparer eux-mêmes un
// nom à BaseProjectName (ARB-23, FIX-REVUE-PORTE). Les tests comparent leurs
// attentes : ils ne sont pas lus.
func TestOneDefinition_TheDoorIsJudgedOnce(t *testing.T) {
	checked := 0
	seenExceptions := map[string]bool{}
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		relative := relativeToModule(path)
		checked++
		if relative == doorJudge {
			return
		}
		for _, at := range baseProjectNameCompares(fileSet, file) {
			key := relative + " " + at[strings.LastIndex(at, ": ")+2:]
			if _, excepted := baseProjectNameExceptions[key]; excepted {
				seenExceptions[key] = true
				continue
			}
			t.Errorf("%s : « est du socle ? » se demande à %s ; une autre comparaison se déclare dans baseProjectNameExceptions", at, doorJudge)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	for key := range baseProjectNameExceptions {
		if !seenExceptions[key] {
			t.Errorf("exception %q : plus aucune comparaison à BaseProjectName, la retirer", key)
		}
	}
}

// importsOf rend les imports du fichier qui sont ce paquet ou l'un de ses
// sous-paquets.
func importsOf(file *ast.File, pkg string) []string {
	var found []string
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err == nil && (path == pkg || strings.HasPrefix(path, pkg+"/")) {
			found = append(found, path)
		}
	}
	return found
}

// Les maisons des bibliothèques de chiffrement (17-conventions-code.md, ARB-24) :
// crypto/hpke n'a qu'une porte, agentwire.SealSecret/OpenSecret ; filippo.io/age
// a la sienne, internal/domain/backup. Les autres usages d'age se déclarent ici,
// avec leur raison ; une exception dont le fichier n'importe plus age se retire.
var (
	hpkeHome = "internal/wire/agentwire/seal.go"
	ageHome  = "internal/domain/backup/"
	// Chemin du fichier → raison.
	ageExceptions = map[string]string{
		"internal/fact/anchor/anchor.go": "juge la forme d'un destinataire de sauvegarde posé par l'administrateur (age.ParseX25519Recipient) : il n'écrit aucune boîte ; fact n'importe pas domain/backup (familles), ARB-31",
	}
)

// Hors tests, crypto/hpke n'a qu'un importateur et filippo.io/age une maison
// (ARB-24, T09-05) : deux primitives de boîte scellée côte à côte se
// dériveraient.
func TestOneDefinition_SealingLibrariesHaveOneHome(t *testing.T) {
	seen := map[string]bool{}
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		relative := relativeToModule(path)
		if len(importsOf(file, "crypto/hpke")) > 0 && relative != hpkeHome {
			t.Errorf("%s : crypto/hpke ne s'importe que dans %s (SealSecret, OpenSecret)", relative, hpkeHome)
		}
		if len(importsOf(file, "filippo.io/age")) == 0 || strings.HasPrefix(relative, ageHome) {
			return
		}
		if _, excepted := ageExceptions[relative]; excepted {
			seen[relative] = true
			return
		}
		t.Errorf("%s : filippo.io/age ne s'importe que dans %s ; une autre maison se déclare dans ageExceptions", relative, ageHome)
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	for path := range ageExceptions {
		if !seen[path] {
			t.Errorf("exception %q : le fichier n'importe plus age, la retirer", path)
		}
	}
}

// scheduleDir : la seule maison de l'heure d'une tâche qui revient chaque jour.
const scheduleDir = "internal/kit/schedule/"

// hourOfDayDates relève les `time.Date(…, heure, …)` dont l'heure n'est pas
// un littéral : un réglage comme dailyAtHour posé sur le jour. Minuit écrit
// en clair (le début d'un jour) n'est pas une nuit réglée.
func hourOfDayDates(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := isSelectorCall(node, "time", "Date")
		if !ok || len(call.Args) < 4 {
			return true
		}
		if _, literal := call.Args[3].(*ast.BasicLit); !literal {
			found = append(found, fileSet.Position(call.Pos()).String())
		}
		return true
	})
	return found
}

// L'heure de la nuit se pose sur le jour par schedule.Daily, nulle part
// ailleurs : la base et restic avaient chacune sa copie de la règle, à deux
// heures différentes (X-25). Les tests en sont libres : ils écrivent leurs
// instants.
func TestOneDefinition_DailyHourLivesInSchedule(t *testing.T) {
	requireNoneOutside(t, scheduleDir, hourOfDayDates,
		"une heure du jour réglée passe par schedule.Daily ; une autre forme se déclare dans oneDefinitionExceptions")
}

// clockToleranceDir : la seule maison de l'écart d'horloge qu'on tolère à un
// agent.
const clockToleranceDir = "internal/kit/clocksync/"

// minuteTolerances relève chaque const ou var dont le nom dit un écart
// (« skew », « tolerance ») et dont la valeur compte en time.Minute : une
// seconde copie de l'écart d'horloge de l'agent.
func minuteTolerances(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for index, name := range spec.Names {
			lower := strings.ToLower(name.Name)
			if !strings.Contains(lower, "skew") && !strings.Contains(lower, "tolerance") {
				continue
			}
			if index < len(spec.Values) && countsInMinutes(spec.Values[index]) {
				found = append(found, fileSet.Position(name.Pos()).String())
			}
		}
		return true
	})
	return found
}

func countsInMinutes(expr ast.Expr) bool {
	minutes := false
	ast.Inspect(expr, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == "Minute" && isIdent(selector.X, "time") {
			minutes = true
		}
		return !minutes
	})
	return minutes
}

// L'écart d'horloge toléré à un agent (preuve, état, mesure, capture) se lit
// dans clocksync.AgentClockTolerance : six paquets en avaient chacun leur
// « 5 minutes » (ARB-359).
func TestOneDefinition_AgentClockToleranceLivesOnce(t *testing.T) {
	requireNoneOutside(t, clockToleranceDir, minuteTolerances,
		"l'écart d'horloge d'un agent se lit dans clocksync.AgentClockTolerance ; une autre forme se déclare dans oneDefinitionExceptions")
}

// digestsWrittenByHand relève chaque `"sha256:" + hex.EncodeToString(…)` et
// chaque `"sha256:" + agentpolicy.Digest(…)` : l'empreinte d'un contenu
// recomposée à la main.
func digestsWrittenByHand(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		sum, ok := node.(*ast.BinaryExpr)
		if !ok || sum.Op != token.ADD || !isStringLiteral(sum.X, "sha256:") {
			return true
		}
		_, encoded := isSelectorCall(sum.Y, "hex", "EncodeToString")
		_, plain := isSelectorCall(sum.Y, "agentpolicy", "Digest")
		if encoded || plain {
			found = append(found, fileSet.Position(sum.Pos()).String())
		}
		return true
	})
	return found
}

// L'empreinte d'un contenu reçu s'écrit par shape.DigestOf, à côté de
// shape.Digest qui la reconnaît : le catalogue, le manifeste, le registre et
// les fichiers déclarés en avaient chacun une copie. Les tests en sont
// libres : ils écrivent leurs empreintes.
func TestOneDefinition_DigestIsWrittenOnce(t *testing.T) {
	requireNoneOutside(t, shapeDir, digestsWrittenByHand,
		"l'empreinte d'un contenu reçu s'écrit par shape.DigestOf ; une autre forme se déclare dans oneDefinitionExceptions")
}

// requireNoneOutside échoue pour chaque geste que find relève dans le code du
// module hors de home, le dossier de la définition unique, et hors des
// exceptions déclarées ; il échoue aussi s'il ne voit aucun fichier source.
func requireNoneOutside(t *testing.T, home string, find func(*token.FileSet, *ast.File) []string, message string) {
	t.Helper()
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		if isUnder(path, home) {
			return
		}
		checked++
		if isException(path) {
			return
		}
		for _, at := range find(fileSet, file) {
			t.Errorf("%s : %s", at, message)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
}

// Les paquets qui jugent l'hôte écrit d'un registre (R-D1-16, N-6) : la
// découpe hôte:port et « localhost » y passent par egress.PrivateHost,
// egress.LoopbackHost et egress.HostName ; la résolution d'un hôte, par le
// seul resolve de address_verdict.go (ARB-54).
var (
	registryHostJudges    = []string{"internal/kit/registry/", "internal/domain/directory/"}
	registryHostResolver  = "internal/domain/directory/"
	registryHostLookups   = 1
	registryHostException = map[string]string{
		"internal/domain/directory/address_verdict.go": "découpe les adresses d'une machine (publicAddresses), pas l'hôte d'un registre",
		"internal/kit/registry/reference.go":           "grammaire d'une référence d'image : « localhost » y nomme un registre, comme pour Docker",
	}
)

// registryHostCuts relève, dans un fichier, chaque net.SplitHostPort et
// chaque littéral "localhost" : « position: geste ».
func registryHostCuts(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		if call, ok := isSelectorCall(node, "net", "SplitHostPort"); ok {
			found = append(found, fileSet.Position(call.Pos()).String()+": net.SplitHostPort")
		}
		if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			if value, err := strconv.Unquote(literal.Value); err == nil && strings.EqualFold(value, "localhost") {
				found = append(found, fileSet.Position(literal.Pos()).String()+": \"localhost\"")
			}
		}
		return true
	})
	return found
}

// hostLookups relève chaque appel à une méthode LookupIPAddr.
func hostLookups(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "LookupIPAddr" {
			found = append(found, fileSet.Position(call.Pos()).String())
		}
		return true
	})
	return found
}

// « Cet hôte de registre est-il local ? » a un juge (ARB-54) : la découpe et
// « localhost » vivent dans kit/egress, la résolution une fois dans
// internal/domain/directory. Les tests en sont libres : ils écrivent leurs
// hôtes et leurs résolveurs.
func TestOneDefinition_RegistryHostIsJudgedOnce(t *testing.T) {
	checked := 0
	var lookups []string
	seen := map[string]bool{}
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		if !isUnder(path, registryHostJudges...) {
			return
		}
		checked++
		relative := relativeToModule(path)
		if isUnder(path, registryHostResolver) {
			lookups = append(lookups, hostLookups(fileSet, file)...)
		}
		cuts := registryHostCuts(fileSet, file)
		if _, excepted := registryHostException[relative]; excepted {
			seen[relative] = len(cuts) > 0
			return
		}
		for _, at := range cuts {
			t.Errorf("%s : l'hôte d'un registre se découpe et se compare par egress.PrivateHost, egress.LoopbackHost, egress.HostName ; une autre forme se déclare dans registryHostException", at)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	if len(lookups) != registryHostLookups {
		t.Errorf("LookupIPAddr dans %s : %v, want %d (resolve, address_verdict.go)", registryHostResolver, lookups, registryHostLookups)
	}
	for path := range registryHostException {
		if !seen[path] {
			t.Errorf("exception %q : plus aucune découpe ni « localhost », la retirer", path)
		}
	}
}

// Les gardes ne valent que si elles échouent sur la faute : on leur donne
// un source fautif.
func TestOneDefinition_GuardsCatchTheirFault(t *testing.T) {
	const faulty = `package faulty

import (
	"context"
	"crypto/hpke"
	"filippo.io/age"
	"flag"
	"net"
	"regexp"
	"time"
	"unicode"
)

var first = regexp.MustCompile("^[0-9a-f]{64}$")
var second = regexp.MustCompile("^[0-9a-f]{64}\x24")

var update = flag.Bool("update", false, "")

func ptr(days int) *int { return &days }

func wait() {
	deadline := time.Now().Add(2 * time.Second)
	_ = deadline
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	waittest.Until(t, "condition", condition)
}

var ErrOffline = refusal.Conflict("backup.machine_offline", "offline")

func hasControl(text string) bool {
	return strings.ContainsFunc(text, unicode.IsControl)
}

func newID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func hashToken(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func hashTokenPercent(s string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s)))
}

func hashTokenUpper(s string) string {
	return fmt.Sprintf("%X", sha256.Sum256([]byte(s)))
}

func hashTokenBase64(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func hashTokenStream(s string) string {
	hasher := sha256.New()
	hasher.Write([]byte(s))
	return hex.EncodeToString(hasher.Sum(nil))
}

const maxFutureSkew = 5 * time.Minute

func guardedByHand() *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
}

func hashTokenSalted(token, salt string) string {
	sum := sha256.Sum256([]byte(salt + token))
	return hex.EncodeToString(sum[:])
}

// Pas une faute : un contenu, une empreinte coupée, un texte suivi d'un préfixe.
func hashContent(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func hashShort(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

func hashPrefixed(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "auto_" + hex.EncodeToString(sum[:8])
}

func sameSecret(given, expected []byte) bool {
	return subtle.ConstantTimeCompare(given, expected) == 1
}

func sameCode(given, stored string) bool {
	return hmac.Equal([]byte(hashToken(given)), []byte(stored))
}

func isTheBase(name string) bool {
	switch name {
	case directory.BaseProjectName:
		return true
	}
	return name != "" && (BaseProjectName == name || strings.EqualFold(name, directory.BaseProjectName))
}

func isPrivate(host string) bool {
	name, _, _ := net.SplitHostPort(host)
	return name == "localhost"
}

func resolveByHand(ctx context.Context, resolver *net.Resolver, host string) {
	_, _ = resolver.LookupIPAddr(ctx, host)
}

func lastThreshold(now time.Time) time.Time {
	midnight := time.Date(2026, 10, 21, 0, 0, 0, 0, now.Location())
	_ = midnight
	return time.Date(now.Year(), now.Month(), now.Day(), dailyAtHour, 0, 0, 0, now.Location())
}

func digestByHand(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func digestOfTheHexForm(content []byte) string {
	return "sha256:" + agentpolicy.Digest(content)
}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty_test.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := handWrittenDeadlines(fileSet, file); len(got) != 1 {
		t.Errorf("hand-written deadline not caught: %v", got)
	}
	if got := relayedWaits(fileSet, file); len(got) != 1 {
		t.Errorf("relayed wait not caught: %v", got)
	}
	if got := copiedHelpers(fileSet, file); len(got) != 1 {
		t.Errorf("copied helper not caught: %v", got)
	}
	if got := redefinedUpdateFlags(fileSet, file); len(got) != 1 {
		t.Errorf("redefined -update flag not caught: %v", got)
	}
	if got := machineFactKeys(fileSet, file); len(got) != 1 {
		t.Errorf("machine fact key outside machine not caught: %v", got)
	}
	if got := handWrittenIdentifierDraws(fileSet, file); len(got) != 1 {
		t.Errorf("hand-drawn identifier not caught: %v", got)
	}
	if got := controlChecks(fileSet, file); len(got) != 1 {
		t.Errorf("hand-written control check not caught: %v", got)
	}
	if got := secretCompares(fileSet, file); len(got) != 2 {
		t.Errorf("hand-written secret compare (subtle, hmac) not caught: %v", got)
	}
	if len(importsOf(file, "crypto/hpke")) != 1 || len(importsOf(file, "filippo.io/age")) != 1 {
		t.Error("import of a sealing library not caught")
	}
	// hashToken, puis %x, %X, base64, New + Write, deux paramètres ; les trois
	// dernières fonctions ne sont pas des empreintes de jeton.
	if got := tokenHashHandWritten(fileSet, file); len(got) != 6 {
		t.Errorf("copied token hash (hex, %%x, %%X, base64, New+Write, two params) not caught: %v", got)
	}
	if got := minuteTolerances(fileSet, file); len(got) != 1 {
		t.Errorf("minute tolerance not caught: %v", got)
	}
	if got := hourOfDayDates(fileSet, file); len(got) != 1 {
		t.Errorf("hand-written daily hour not caught: %v", got)
	}
	if got := digestsWrittenByHand(fileSet, file); len(got) != 2 {
		t.Errorf("hand-written digest (hex.EncodeToString, agentpolicy.Digest) not caught: %v", got)
	}
	if got := handBuiltTransports(fileSet, file); len(got) != 1 {
		t.Errorf("hand-built transport not caught: %v", got)
	}
	if got := registryHostCuts(fileSet, file); len(got) != 2 {
		t.Errorf("hand-cut registry host (SplitHostPort, \"localhost\") not caught: %v", got)
	}
	if got := hostLookups(fileSet, file); len(got) != 1 {
		t.Errorf("host lookup not caught: %v", got)
	}
	if got := baseProjectNameCompares(fileSet, file); len(got) != 3 {
		t.Errorf("comparison to BaseProjectName (case, ==, EqualFold) not caught: %v", got)
	}
	// Le même motif écrit autrement (« \x24 » pour « $ ») : une seule valeur.
	if got := regexpLiterals(fileSet, file); len(got["^[0-9a-f]{64}$"]) != 2 {
		t.Errorf("repeated regexp literal not caught: %v", got)
	}
}

var orderCount = regexp.MustCompile(`(?i)\b(un|deux|trois|quatre|cinq|six|sept|huit|neuf|dix|onze|douze|treize|\d+) ordres existent\b`)

// La liste des ordres vit dans agentwire.OrderKinds : la documentation y
// renvoie, elle ne la compte pas (le compte périme à chaque ordre ajouté).
func TestOneDefinition_DocDoesNotCountTheOrders(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join(moduleRoot(), "docs", "projet", "22-fonctionnement.md"))
	if err != nil {
		t.Fatal(err)
	}
	if found := orderCount.FindString(string(doc)); found != "" {
		t.Errorf("22-fonctionnement.md compte les ordres (%q) : renvoyer à agentwire.OrderKinds", found)
	}
	if !orderCount.MatchString("Huit ordres existent") {
		t.Error("the order-count pattern no longer matches what it must refuse")
	}
}

// Les gardes de copies (T00-04) : deux gestes qui ont chacun une maison,
// et que le code d'aujourd'hui écrit encore plusieurs fois. Chaque inventaire
// dit, par fichier, combien d'écritures
// restent : il ne fait que descendre. Un fichier qui monte ou qui apparaît est
// refusé ; un fichier qui baisse oblige à baisser son entrée, jusqu'à la
// retirer. Un échange (une faute ajoutée, une autre retirée ailleurs) ne passe pas.
var (
	handBoundedReadInventory = map[string]int{}
)

// Les maisons des gestes : seuls ces chemins (relatifs au module) les écrivent.
var (
	transportHomes  = []string{"internal/kit/egress/", "internal/kit/dockerapi/", "cmd/kagu/control.go"}
	boundedReadHome = "internal/kit/fsx/"
)

func relativeToModule(path string) string {
	return filepath.ToSlash(strings.TrimPrefix(path, moduleRoot()+string(filepath.Separator)))
}

func isUnder(path string, homes ...string) bool {
	relative := relativeToModule(path)
	for _, home := range homes {
		if strings.HasPrefix(relative, home) {
			return true
		}
	}
	return false
}

func isSelectorCall(node ast.Node, pkg, name string) (*ast.CallExpr, bool) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return nil, false
	}
	return call, isIdent(selector.X, pkg)
}

// regexpLiterals relève chaque `regexp.MustCompile("…")` : la valeur du
// littéral (guillemets ou accents graves, c'est la même) et sa place.
func regexpLiterals(fileSet *token.FileSet, file *ast.File) map[string][]string {
	found := map[string][]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := isSelectorCall(node, "regexp", "MustCompile")
		if !ok || len(call.Args) != 1 {
			return true
		}
		literal, ok := call.Args[0].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		pattern, err := strconv.Unquote(literal.Value)
		if err != nil {
			pattern = literal.Value
		}
		found[pattern] = append(found[pattern], fileSet.Position(literal.Pos()).String())
		return true
	})
	return found
}

// handBuiltTransports relève les `&http.Transport{` : un client HTTP gardé
// se construit par egress.
func handBuiltTransports(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		selector, ok := literal.Type.(*ast.SelectorExpr)
		if ok && selector.Sel.Name == "Transport" && isIdent(selector.X, "http") {
			found = append(found, fileSet.Position(literal.Pos()).String())
		}
		return true
	})
	return found
}

// handBoundedReads relève les `io.LimitReader(x, limite+1)` : une lecture
// plafonnée passe par fsx.
func handBoundedReads(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := isSelectorCall(node, "io", "LimitReader")
		if !ok || len(call.Args) != 2 {
			return true
		}
		sum, ok := call.Args[1].(*ast.BinaryExpr)
		if !ok || sum.Op != token.ADD {
			return true
		}
		if one, ok := sum.Y.(*ast.BasicLit); ok && one.Kind == token.INT && one.Value == "1" {
			found = append(found, fileSet.Position(call.Pos()).String())
		}
		return true
	})
	return found
}

// perFile compte les relevés par fichier (chemin relatif au module) : un
// relevé commence par sa position, « chemin:ligne:colonne ».
func perFile(found []string) map[string]int {
	counts := map[string]int{}
	for _, position := range found {
		counts[relativeToModule(strings.SplitN(position, ":", 2)[0])]++
	}
	return counts
}

// inventoryProblems compare les comptes du jour à l'inventaire : même logique
// que ceilingProblems du front (composition.test.ts).
func inventoryProblems(counts, inventory map[string]int) []string {
	var problems []string
	for key := range counts {
		if _, listed := inventory[key]; !listed {
			problems = append(problems, fmt.Sprintf("%s : %d, absent de l'inventaire", key, counts[key]))
		}
	}
	for key, listed := range inventory {
		switch found := counts[key]; {
		case found > listed:
			problems = append(problems, fmt.Sprintf("%s : %d, l'inventaire dit %d", key, found, listed))
		case found < listed:
			problems = append(problems, fmt.Sprintf("%s : %d, l'inventaire dit encore %d : le baisser (ou retirer l'entrée)", key, found, listed))
		}
	}
	sort.Strings(problems)
	return problems
}

func checkInventory(t *testing.T, gesture, home string, counts, inventory map[string]int) {
	t.Helper()
	if problems := inventoryProblems(counts, inventory); len(problems) > 0 {
		t.Errorf("%s (utiliser %s) :\n%s", gesture, home, strings.Join(problems, "\n"))
	}
}

// secretDrawInventory compte, par fichier, les tirages de secretDrawExceptions :
// le geste « rand.Read puis hex » n'a pas d'autre inventaire.
func secretDrawInventory() map[string]int {
	inventory := map[string]int{}
	for key := range secretDrawExceptions {
		inventory[strings.SplitN(key, " ", 2)[0]]++
	}
	return inventory
}

func TestOneDefinition_NoGestureWrittenAgain(t *testing.T) {
	var reads, identifiers []string
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		if !isUnder(path, boundedReadHome) {
			reads = append(reads, handBoundedReads(fileSet, file)...)
		}
		if !isUnder(path, identDir) {
			identifiers = append(identifiers, handWrittenIdentifierDraws(fileSet, file)...)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	checkInventory(t, "io.LimitReader(…+1)", "fsx", perFile(reads), handBoundedReadInventory)
	checkInventory(t, "rand.Read puis hex", "ident", perFile(identifiers), secretDrawInventory())
}

// repeatedRegexpExceptions : les motifs qui s'écrivent encore plusieurs fois,
// avec la raison. Un motif qui sert à deux endroits vit dans `shape` (ou dans
// la maison de son domaine) et s'appelle.
var repeatedRegexpExceptions = map[string]string{}

// Un même littéral de regexp.MustCompile n'apparaît qu'une fois hors tests :
// la deuxième écriture d'une forme est une deuxième définition. Deux
// littéraux différents qui reconnaissent le même langage sur regexpCases en
// sont une aussi, comme une boucle qui refait [a-z0-9-] à la main.
func TestOneDefinition_RegexpLiteralOnce(t *testing.T) {
	places := map[string][]string{}
	var loops []string
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		for pattern, found := range regexpLiterals(fileSet, file) {
			places[pattern] = append(places[pattern], found...)
		}
		loops = append(loops, handWrittenShortNameLoops(fileSet, file)...)
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	for pattern, found := range places {
		_, excepted := repeatedRegexpExceptions[pattern]
		switch {
		case len(found) > 1 && !excepted:
			sort.Strings(found)
			t.Errorf("le motif %s s'écrit %d fois (%s) : un seul littéral, dans internal/kit/shape ou chez son domaine ; sinon une exception dans repeatedRegexpExceptions, avec sa raison", pattern, len(found), strings.Join(found, ", "))
		case len(found) == 1 && excepted:
			t.Errorf("exception %s : le motif n'est plus répété, la retirer", pattern)
		}
	}
	for pattern := range repeatedRegexpExceptions {
		if _, seen := places[pattern]; !seen {
			t.Errorf("exception %s : le motif a disparu, la retirer", pattern)
		}
	}
	for _, group := range equivalentRegexps(slices.Collect(maps.Keys(places))) {
		var where []string
		for _, pattern := range group {
			where = append(where, pattern+" ("+strings.Join(places[pattern], ", ")+")")
		}
		t.Errorf("ces motifs reconnaissent le même langage : %s ; un seul littéral, dans internal/kit/shape ou chez son domaine", strings.Join(where, " ; "))
	}
	for _, place := range loops {
		t.Errorf("%s : une boucle refait [a-z0-9-] à la main ; appeler la forme de internal/kit/shape (Slug, ProjectName…)", place)
	}
}

// regexpCases : les chaînes sur lesquelles deux motifs se comparent : toutes
// celles de un à trois signes sur un alphabet qui sépare les formes de noms,
// puis des suites de 4 à 300 signes, pour que deux bornes différentes
// donnent deux langages différents.
func regexpCases() []string {
	alphabet := []string{"a", "f", "z", "A", "Z", "0", "9", "-", "_", ".", ",", ":", "/", "@", "+", "$", " ", "é"}
	cases := []string{""}
	previous := []string{""}
	for range 3 {
		var longer []string
		for _, prefix := range previous {
			for _, sign := range alphabet {
				longer = append(longer, prefix+sign)
			}
		}
		cases = append(cases, longer...)
		previous = longer
	}
	for length := 4; length <= 300; length++ {
		for _, sign := range []string{"a", "A", "0", "-", "_"} {
			cases = append(cases, strings.Repeat(sign, length), "a"+strings.Repeat(sign, length-2)+"a")
		}
	}
	return cases
}

// equivalentRegexps rend les groupes de motifs distincts qui acceptent et
// refusent les mêmes regexpCases. Un motif qui les refuse toutes (une
// empreinte, un chemin) ou les accepte toutes ne se compare pas : la table
// ne dit rien de lui.
func equivalentRegexps(patterns []string) [][]string {
	cases := regexpCases()
	bySignature := map[string][]string{}
	for _, pattern := range patterns {
		compiled := regexp.MustCompile(pattern)
		signature := make([]byte, len(cases))
		matched := 0
		for index, text := range cases {
			signature[index] = '0'
			if compiled.MatchString(text) {
				signature[index] = '1'
				matched++
			}
		}
		if matched == 0 || matched == len(cases) {
			continue
		}
		bySignature[string(signature)] = append(bySignature[string(signature)], pattern)
	}
	var groups [][]string
	for _, group := range bySignature {
		if len(group) > 1 {
			sort.Strings(group)
			groups = append(groups, group)
		}
	}
	return groups
}

// handWrittenShortNameLoops relève les boucles `for … range` qui comparent
// leurs signes à 'a'–'z', '0'–'9' et '-' sans les majuscules : [a-z0-9-]
// réécrit à la main.
func handWrittenShortNameLoops(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		loop, ok := node.(*ast.RangeStmt)
		if !ok {
			return true
		}
		signs := map[string]bool{}
		ast.Inspect(loop.Body, func(inner ast.Node) bool {
			if literal, ok := inner.(*ast.BasicLit); ok && literal.Kind == token.CHAR {
				signs[literal.Value] = true
			}
			return true
		})
		shortName := signs["'a'"] && signs["'z'"] && signs["'0'"] && signs["'9'"] && signs["'-'"]
		if shortName && !signs["'A'"] {
			found = append(found, fileSet.Position(loop.Pos()).String())
		}
		return true
	})
	return found
}

// La garde des formes voit ses deux fautes (N-5, N-9 d'ARB-19) : un motif
// réécrit autrement, une boucle [a-z0-9-] ; une borne différente n'est pas
// la même forme.
func TestOneDefinition_ShapeGuardsCatchTheirFault(t *testing.T) {
	groups := equivalentRegexps([]string{
		`^[a-z0-9][a-z0-9-]{0,62}$`,
		`^[a-z\d][a-z\d-]{0,62}$`,
		`^[a-z0-9][a-z0-9-]{0,39}$`,
	})
	if len(groups) != 1 || len(groups[0]) != 2 || slices.Contains(groups[0], `^[a-z0-9][a-z0-9-]{0,39}$`) {
		t.Errorf("rewritten pattern not caught, or bound mistaken for the same form: %v", groups)
	}
	const faulty = `package faulty

func validSlug(slug string) bool {
	for index, char := range slug {
		isLower := char >= 'a' && char <= 'z'
		isDigit := char >= '0' && char <= '9'
		if !isLower && !isDigit && (char != '-' || index == 0) {
			return false
		}
	}
	return true
}

func header(name string) bool {
	for _, char := range name {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-') {
			return false
		}
	}
	return true
}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := handWrittenShortNameLoops(fileSet, file); len(got) != 1 || !strings.HasPrefix(got[0], "faulty.go:4:") {
		t.Errorf("hand-written [a-z0-9-] loop not caught alone: %v", got)
	}
}

func TestOneDefinition_CopyGuardsCatchTheirFault(t *testing.T) {
	const faulty = `package faulty

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"slices"
	"sort"
)

func read(r io.Reader, limit int64) { io.ReadAll(io.LimitReader(r, limit+1)) }

func draw() string {
	raw := make([]byte, 8)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := handBoundedReads(fileSet, file); len(got) != 1 {
		t.Errorf("hand-bounded read not caught: %v", got)
	}
	if got := handWrittenIdentifierDraws(fileSet, file); len(got) != 1 {
		t.Errorf("hand-drawn identifier not caught: %v", got)
	}
	// Un échange (une faute ailleurs, une autre retirée) n'est pas un total constant.
	if got := inventoryProblems(map[string]int{"new.go": 1}, map[string]int{"old.go": 1}); len(got) != 2 {
		t.Errorf("swapped fault not caught: %v", got)
	}
	if got := inventoryProblems(map[string]int{"a.go": 2}, map[string]int{"a.go": 1}); len(got) != 1 {
		t.Errorf("raised count not caught: %v", got)
	}
	if got := inventoryProblems(map[string]int{"a.go": 1}, map[string]int{"a.go": 2}); len(got) != 1 {
		t.Errorf("lowered count not caught: %v", got)
	}
}

// Les clés de version embarquées, avant que la note de state_dir en retire
// une : TrustedPublicKeys, et embeddedKeys qui l'appelle dans cmd/kagu.
var embeddedReleaseKeySources = []string{"TrustedPublicKeys", "embeddedKeys"}

// Ce qui croit une signature de version avec les clés qu'on lui donne.
var releaseSignatureVerifiers = []string{"VerifySums", "VerifyFile", "ReadVerified"}

// calledName rend le nom de la fonction appelée, paquet ou receveur ôté.
func calledName(call *ast.CallExpr) string {
	switch callee := call.Fun.(type) {
	case *ast.Ident:
		return callee.Name
	case *ast.SelectorExpr:
		return callee.Sel.Name
	}
	return ""
}

// unfilteredReleaseKeys relève les fonctions qui prennent les clés embarquées
// et vérifient une signature sans passer par WithoutRetired (R-B2-10, ARB-13).
// sign et keygen n'y tombent pas : ils signent ou tirent une paire, sans
// tenir de clé de confiance.
func unfilteredReleaseKeys(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		var embedded, verifies, filtered bool
		ast.Inspect(function.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := calledName(call)
			embedded = embedded || slices.Contains(embeddedReleaseKeySources, name)
			verifies = verifies || slices.Contains(releaseSignatureVerifiers, name)
			filtered = filtered || name == "WithoutRetired"
			return true
		})
		if embedded && verifies && !filtered {
			found = append(found, fmt.Sprintf("%s (%s)", fileSet.Position(function.Pos()), function.Name.Name))
		}
	}
	return found
}

func TestOneDefinition_ReleaseKeysAreOnlyTrustedThroughWithoutRetired(t *testing.T) {
	var found []string
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		found = append(found, unfilteredReleaseKeys(fileSet, file)...)
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	if len(found) > 0 {
		t.Errorf("clés de version crues sans release.Keys.WithoutRetired (R-B2-10) :\n%s", strings.Join(found, "\n"))
	}

	const faulty = `package faulty

func verify(file string) error {
	keys, err := embeddedKeys(trusted)
	if err != nil {
		return err
	}
	_, err = release.VerifyFile(file, "SHA256SUMS", "SHA256SUMS.minisig", keys)
	return err
}

func verifyFiltered(file string, stateDir *os.Root) error {
	keys, _ := release.TrustedPublicKeys()
	keys, _ = keys.WithoutRetired(stateDir)
	_, err := release.VerifyFile(file, "SHA256SUMS", "SHA256SUMS.minisig", keys)
	return err
}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := unfilteredReleaseKeys(fileSet, file); len(got) != 1 || !strings.Contains(got[0], "(verify)") {
		t.Errorf("unfiltered release keys not caught, or filtered ones caught: %v", got)
	}
}

// rootFileWriters relève les fonctions qui créent un dossier, l'ouvrent en
// racine et y écrivent un fichier d'un coup : le corps de writeSystemFile.
func rootFileWriters(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		called := map[string]bool{}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				called[calledName(call)] = true
			}
			return true
		})
		if called["MkdirAll"] && called["OpenRoot"] && called["WriteAtomic"] {
			found = append(found, fmt.Sprintf("%s (%s)", fileSet.Position(function.Pos()), function.Name.Name))
		}
	}
	return found
}

// Un fichier de root s'écrit par writeSystemFile (cmd/kagu/setup_docker.go),
// pas par un second corps MkdirAll + OpenRoot + WriteAtomic (FIX-REVUE-E4-6).
func TestOneDefinition_RootFilesAreWrittenOnce(t *testing.T) {
	var found []string
	checked := 0
	forEachGoFile(t, filepath.Join(moduleRoot(), "cmd", "kagu"), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		found = append(found, rootFileWriters(fileSet, file)...)
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	if len(found) != 1 || !strings.HasSuffix(found[0], "(writeSystemFile)") {
		t.Errorf("un fichier de root s'écrit par writeSystemFile, seul corps MkdirAll + OpenRoot + WriteAtomic de cmd/kagu ; trouvé : %v", found)
	}
}

func TestOneDefinition_RootFileGuardCatchesItsFault(t *testing.T) {
	const faulty = `package faulty

func writeSystemFile(path string) {
	os.MkdirAll(path, 0o755)
	os.OpenRoot(path)
	fsx.WriteAtomic(nil, path, nil, 0o644)
}

func writeAgain(path string) {
	os.MkdirAll(path, 0o755)
	os.OpenRoot(path)
	fsx.WriteAtomic(nil, path, nil, 0o755)
}

func other(path string) { os.OpenRoot(path) }
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := rootFileWriters(fileSet, file); len(got) != 2 {
		t.Errorf("copy of writeSystemFile not caught: %v", got)
	}
}
