package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// #nosec G101 -- le texte d'aide de la commande, pas un secret.
const releaseUsage = `Usage : {command} release <sous-commande>

  verify [-config F] [-sums F] [-sig F] <fichier>
                      vérifie qu'un fichier appartient à une version signée :
                      la signature de SHA256SUMS (cherché à côté du fichier,
                      avec SHA256SUMS.minisig), puis la somme du fichier.
                      Sur une machine {product}, les clés retirées de
                      state_dir (-config) ne sont plus crues : lancez-le en
                      root, avec le {command} installé. Un -config nommé
                      doit exister.
                      Affiche « ok <version> <nom> sha256:<somme> »
  import [-config F] <dossier>
                      pour mettre à jour les agents : vérifie une version
                      téléchargée (SHA256SUMS, sa signature et les binaires
                      dans <dossier>) puis la copie dans state_dir/releases.
                      Se lance au compte du serveur ; importer deux fois la
                      même version ne change rien
  sign -key-env NOM -version vX.Y.Z [-floor vX.Y.Z] <SHA256SUMS>
                      pour publier une version : signe le fichier de sommes
                      avec la clé privée lue dans la variable NOM et écrit
                      SHA256SUMS.minisig à côté. -floor pose le plancher de
                      sécurité : un agent qui a confirmé cette version ne
                      redescend plus sous lui
  keygen -o <fichier> pour publier une version : tire une paire de clés,
                      écrit la clé privée dans le fichier (refuse s'il
                      existe) et affiche la clé publique
`

// #nosec G101 -- le nom d'un secret, pas sa valeur.
const keygenAdvice = "Posez la clé privée dans le secret RELEASE_SIGNING_KEY de l'environnement release (jamais un secret du dépôt), gardez-en une copie dans votre coffre, puis collez la clé publique dans CurrentPublicKey (internal/kit/release/key.go)."

// kagu release : vérifier une version téléchargée, ou en signer une.
// Les clés de confiance sont celles que le binaire embarque ; les tests en
// injectent.
func runRelease(args []string) error {
	return releaseCommand(args, os.Stdout, os.Getenv, release.TrustedPublicKeys)
}

// releaseHelp rend l'aide de release, nom de la commande et du produit posés.
func releaseHelp() string {
	return strings.NewReplacer("{command}", brand.Command, "{product}", brand.ProductName).Replace(releaseUsage)
}

func releaseCommand(args []string, out io.Writer, getenv func(string) string, trusted func() (release.Keys, error)) error {
	if len(args) < 1 {
		fmt.Fprint(os.Stderr, releaseHelp())
		return &refusal{message: "sous-commande manquante"}
	}
	command := args[0]
	if !slices.Contains([]string{"verify", "import", "sign", "keygen"}, command) {
		fmt.Fprint(os.Stderr, releaseHelp())
		return &refusal{message: "sous-commande inconnue : " + command}
	}
	flags := flag.NewFlagSet("release "+command, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	sumsPath := flags.String("sums", "", "verify : le fichier de sommes (par défaut SHA256SUMS à côté du fichier)")
	signaturePath := flags.String("sig", "", "verify : la signature des sommes (par défaut SHA256SUMS.minisig à côté du fichier)")
	keyEnv := flags.String("key-env", "", "sign : la variable d'environnement qui porte la clé privée")
	version := flags.String("version", "", "sign : la version, vX.Y.Z")
	floor := flags.String("floor", "", "sign : le plancher de sécurité, vX.Y.Z, pas au-dessus de la version")
	keyFile := flags.String("o", "", "keygen : le fichier où écrire la clé privée")
	configPath := flags.String("config", config.DefaultPath, "import, verify : le fichier de configuration, qui dit où est state_dir")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	switch command {
	case "verify":
		return verifyRelease(flags.Args(), *configPath, *sumsPath, *signaturePath, out, trusted)
	case "import":
		return importRelease(flags.Args(), *configPath, out, trusted)
	case "sign":
		return signRelease(flags.Args(), *keyEnv, *version, *floor, getenv)
	}
	return generateReleaseKey(flags.Args(), *keyFile, out)
}

func verifyRelease(args []string, configPath, sumsPath, signaturePath string, out io.Writer, trusted func() (release.Keys, error)) error {
	if len(args) != 1 {
		return &refusal{message: "verify attend un fichier"}
	}
	file := args[0]
	keys, err := verifyingKeys(configPath, trusted)
	if err != nil {
		return refuseVerification(err, file)
	}
	if sumsPath == "" {
		sumsPath = filepath.Join(filepath.Dir(file), brand.ReleaseSumsFile)
	}
	if signaturePath == "" {
		signaturePath = filepath.Join(filepath.Dir(file), brand.ReleaseSignatureFile)
	}
	signed, err := release.VerifyFile(file, sumsPath, signaturePath, keys)
	if err != nil {
		return refuseVerification(err, file)
	}
	name := filepath.Base(file)
	_, err = fmt.Fprintf(out, "ok %s %s sha256:%s\n", signed.Version, name, signed.Sums[name])
	return err
}

// embeddedKeys rend les clés de version du binaire, ou le refus qui dit qu'il
// n'en a pas.
func embeddedKeys(trusted func() (release.Keys, error)) (release.Keys, error) {
	keys, err := trusted()
	if errors.Is(err, release.ErrNoTrustedKey) {
		return release.Keys{}, &refusal{message: "ce binaire n'embarque pas de clé de version : il ne peut rien vérifier"}
	}
	if err != nil {
		return release.Keys{}, fmt.Errorf("embedded release keys: %w", err)
	}
	return keys, nil
}

// verifyingKeys rend les clés que verify croit. Sur une machine Kagu, ce
// sont celles d'import et d'upgrade : celles du binaire moins celles que la
// note de state_dir retire (R-B2-10). Sans config.toml au chemin par défaut,
// un poste sans serveur, il n'y a pas de note : celles du binaire. Un -config
// nommé qui n'existe pas, une configuration ou un state_dir qui ne se lit
// pas : rien n'est cru.
func verifyingKeys(configPath string, trusted func() (release.Keys, error)) (release.Keys, error) {
	keys, err := embeddedKeys(trusted)
	if err != nil {
		return release.Keys{}, err
	}
	cfg, _, err := config.Load(configPath)
	if errors.Is(err, fs.ErrNotExist) && configPath == config.DefaultPath {
		return keys, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return release.Keys{}, &refusal{message: configPath + " n'existe pas : sans configuration, lancez verify sans -config"}
	}
	if err != nil {
		return release.Keys{}, unreadableMachineState(err)
	}
	// Pas openStateDir : verify n'a pas à créer l'état d'un serveur.
	stateDir, err := os.OpenRoot(cfg.StateDir)
	if err != nil {
		return release.Keys{}, unreadableMachineState(err)
	}
	defer stateDir.Close()
	return keys.WithoutRetired(stateDir)
}

// unreadableMachineState : sans la configuration ou state_dir, verify ne sait
// pas quelles clés la machine a retirées ; il refuse plutôt que de les croire.
func unreadableMachineState(err error) error {
	return &refusal{message: fmt.Sprintf("la configuration ou state_dir ne se lit pas (%v) : sur une machine %s, lancez verify en root, il y lit les clés de version retirées",
		err, brand.ProductName)}
}

// importRelease copie une version vérifiée dans la bibliothèque du serveur :
// c'est de là que les agents la téléchargent, sans accès à Internet. Elle
// n'ouvre pas la base, donc n'écrit pas au journal d'audit.
func importRelease(args []string, configPath string, out io.Writer, trusted func() (release.Keys, error)) error {
	if len(args) != 1 {
		return &refusal{message: "import attend le dossier de la version"}
	}
	keys, err := embeddedKeys(trusted)
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(configPath)
	if err != nil {
		return err
	}
	stateDir, err := openStateDir(cfg.StateDir)
	if err != nil {
		return err
	}
	defer stateDir.Close()
	folder, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	signed, _, err := release.NewLibrary(stateDir, keys).Import(folder)
	if err != nil {
		return refuseImport(err, args[0])
	}
	_, err = fmt.Fprintf(out, "importé %s : %s\n", signed.Version, strings.Join(signed.BinaryNames(), ", "))
	return err
}

// refuseImport dit à l'opérateur pourquoi la version n'est pas importée ; une
// erreur qui n'est pas un refus de la version reste une erreur.
func refuseImport(err error, dir string) error {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return &refusal{message: fmt.Sprintf("droits insuffisants (%v) : lancez la commande avec le compte qui lance le serveur, qui possède state_dir", err)}
	case errors.Is(err, fs.ErrNotExist):
		return &refusal{message: fmt.Sprintf("fichier introuvable (%v) : %s doit contenir %s, %s et chaque fichier que les sommes listent",
			err, dir, brand.ReleaseSumsFile, brand.ReleaseSignatureFile)}
	case errors.Is(err, release.ErrWrongKey):
		return &refusal{message: untrustedKeyMessage + " : n'importez pas cette version"}
	case errors.Is(err, release.ErrRetiredKeysUnreadable):
		return retiredKeysUnreadable(err)
	case errors.Is(err, release.ErrBadSignature):
		return &refusal{message: fmt.Sprintf("la signature de %s est fausse : le fichier a été modifié ou ne vient pas du projet, n'importez pas cette version", brand.ReleaseSumsFile)}
	case errors.Is(err, release.ErrCatalogDamaged):
		return &refusal{message: fmt.Sprintf("catalogue abîmé : %s n'a pas la somme de la version signée (%v), il est abîmé ou modifié, n'importez pas cette version", brand.ReleaseCatalogFile, err)}
	case errors.Is(err, release.ErrDigestMismatch):
		return &refusal{message: fmt.Sprintf("un binaire n'a pas la somme de la version signée (%v) : il est abîmé ou modifié, n'importez pas cette version", err)}
	case errors.Is(err, release.ErrVersionConflict):
		return &refusal{message: fmt.Sprintf("%v : une version ne se réécrit jamais, vérifiez que ce dossier est bien celui de la version", err)}
	case errors.Is(err, release.ErrMalformed), errors.Is(err, release.ErrLegacyAlgorithm):
		return &refusal{message: fmt.Sprintf("%s ou %s n'est pas une signature de version lisible (%v)", brand.ReleaseSumsFile, brand.ReleaseSignatureFile, err)}
	}
	return err
}

// untrustedKeyMessage : import et verify croient les mêmes clés (R-B2-10),
// ils disent le même refus.
const untrustedKeyMessage = "la signature n'a été faite par aucune des clés de version que ce binaire croit encore (une clé retirée n'en est plus une)"

func retiredKeysUnreadable(err error) error {
	return &refusal{message: fmt.Sprintf("la note des clés de version retirées ne se lit pas (%v) : aucune version n'est crue tant qu'elle n'est pas réparée", err)}
}

// refuseVerification dit à l'opérateur ce qui ne va pas ; une erreur qui n'est
// pas une vérification manquée (disque, droits) reste une erreur.
func refuseVerification(err error, file string) error {
	switch {
	case errors.Is(err, release.ErrRetiredKeysUnreadable):
		return retiredKeysUnreadable(err)
	case errors.Is(err, fs.ErrNotExist):
		return &refusal{message: fmt.Sprintf("fichier introuvable (%v) : %s, %s et %s doivent être côte à côte, ou donnez -sums et -sig",
			err, filepath.Base(file), brand.ReleaseSumsFile, brand.ReleaseSignatureFile)}
	case errors.Is(err, release.ErrWrongKey):
		return &refusal{message: untrustedKeyMessage + " : n'utilisez pas ce fichier"}
	case errors.Is(err, release.ErrBadSignature):
		return &refusal{message: fmt.Sprintf("la signature de %s est fausse : %s a été modifié ou ne vient pas du projet, n'utilisez pas ce fichier",
			brand.ReleaseSumsFile, brand.ReleaseSumsFile)}
	case errors.Is(err, release.ErrNotListed):
		return &refusal{message: fmt.Sprintf("%s n'est pas dans %s : gardez le nom que le fichier a sur la page de la version (%s…)",
			filepath.Base(file), brand.ReleaseSumsFile, brand.ReleaseBinaryPrefix)}
	case errors.Is(err, release.ErrDigestMismatch):
		return &refusal{message: fmt.Sprintf("la somme de %s n'est pas celle de la version signée : le fichier est abîmé ou modifié, n'utilisez pas ce fichier", filepath.Base(file))}
	case errors.Is(err, release.ErrMalformed), errors.Is(err, release.ErrLegacyAlgorithm):
		return &refusal{message: fmt.Sprintf("%s ou %s n'est pas une signature de version lisible (%v)", brand.ReleaseSumsFile, brand.ReleaseSignatureFile, err)}
	}
	return err
}

func signRelease(args []string, keyEnv, versionText, floorText string, getenv func(string) string) error {
	if len(args) != 1 {
		return &refusal{message: "sign attend le fichier de sommes"}
	}
	if keyEnv == "" || versionText == "" {
		return &refusal{message: "sign demande -key-env et -version"}
	}
	version, err := release.ParseVersion(versionText)
	if err != nil {
		return &refusal{message: "la version doit s'écrire vX.Y.Z (sans zéro de tête ni suffixe)"}
	}
	floor, err := readSignFloor(floorText, version)
	if err != nil {
		return err
	}
	keyText := strings.TrimSpace(getenv(keyEnv))
	if keyText == "" {
		return &refusal{message: fmt.Sprintf("la variable %s est vide ou absente : elle porte la clé privée de la version", keyEnv)}
	}
	// L'erreur ne reprend jamais le texte de la clé.
	key, err := release.ParsePrivateKey(keyText)
	if err != nil {
		return &refusal{message: fmt.Sprintf("la variable %s ne contient pas une clé privée de version", keyEnv)}
	}

	sumsPath := args[0]
	sums, err := os.ReadFile(sumsPath) // #nosec G304 G703 -- chemin donné par l'opérateur, qui signe ses propres fichiers
	if err != nil {
		return fmt.Errorf("read sums: %w", err)
	}
	// Signer des sommes que personne ne saurait relire publierait une version
	// inutilisable, sans retour possible.
	if _, err := release.ParseSums(sums); err != nil {
		return &refusal{message: fmt.Sprintf("%s n'est pas un fichier de sommes (%v)", filepath.Base(sumsPath), err)}
	}
	signature, err := release.Sign(sums, key, release.TrustedComment(time.Now().Unix(), version, floor))
	if err != nil {
		return fmt.Errorf("sign sums: %w", err)
	}
	return writeBesides(sumsPath, ".minisig", signature, 0o644, false)
}

// readSignFloor lit -floor : vide, pas de plancher. Un plancher au-dessus de
// la version la rendrait illisible de tous (release.VerifySums la refuse).
func readSignFloor(text string, version release.Version) (release.Version, error) {
	if text == "" {
		return release.Version{}, nil
	}
	floor, err := release.ParseVersion(text)
	if err != nil {
		return release.Version{}, &refusal{message: "le plancher doit s'écrire vX.Y.Z (sans zéro de tête ni suffixe)"}
	}
	if release.IsBelowFloor(version, floor) {
		return release.Version{}, &refusal{message: fmt.Sprintf("le plancher %s est au-dessus de la version %s", floor, version)}
	}
	return floor, nil
}

func generateReleaseKey(args []string, keyFile string, out io.Writer) error {
	if len(args) != 0 || keyFile == "" {
		return &refusal{message: "keygen demande -o <fichier> et rien d'autre"}
	}
	publicKey, privateKey, err := release.GenerateKey()
	if err != nil {
		return err
	}
	err = writeBesides(keyFile, "", []byte(privateKey.Encode()+"\n"), 0o600, true)
	if errors.Is(err, fs.ErrExist) {
		return &refusal{message: fmt.Sprintf("%s existe déjà : keygen n'écrase jamais une clé", keyFile)}
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Clé privée écrite : %s\nClé publique : %s\n%s\n", keyFile, publicKey, keygenAdvice)
	return err
}

// writeBesides écrit path+suffix : sous un os.Root du dossier de path, par le
// seul écrivain atomique du projet. exclusive refuse un fichier déjà là.
func writeBesides(path, suffix string, content []byte, perm os.FileMode, exclusive bool) error {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("open directory: %w", err)
	}
	defer dir.Close()
	name := filepath.Base(path) + suffix
	if exclusive {
		return fsx.CreateExclusive(dir, name, content, perm)
	}
	return fsx.WriteAtomic(dir, name, content, perm)
}
