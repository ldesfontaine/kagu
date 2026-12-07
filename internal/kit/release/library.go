package release

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

var (
	// ErrNoRelease : cette version, ou ce binaire de cette architecture, n'a
	// pas été importé.
	ErrNoRelease = errors.New("release: version not imported")
	// ErrVersionConflict : la version est déjà importée avec d'autres sommes.
	// Une version ne se réécrit jamais.
	ErrVersionConflict = refusal.Conflict("release.version_conflict", "release: version already imported with other files")
	// ErrFolderNotAbsolute : le dossier à importer se nomme par un chemin
	// absolu ; un chemin relatif se lirait depuis le dossier courant de serve.
	ErrFolderNotAbsolute = refusal.Invalid("release.folder_not_absolute", "release: the folder path is not absolute")
	// ErrFolderUnreadable : le dossier, ou l'un de ses fichiers, manque ou
	// n'est pas lisible du compte qui importe (serve n'a pas le /tmp de root).
	ErrFolderUnreadable = refusal.Invalid("release.folder_unreadable", "release: the folder or one of its files cannot be read")
	// ErrSignatureMissing : la version n'a pas de signature à côté de ses
	// sommes ; rien ne dit qui l'a faite.
	ErrSignatureMissing = refusal.Invalid("release.signature_missing", "release: the version has no signature")
	// ErrCatalogDamaged : le catalogue n'a pas la somme que la version signée
	// lui donne ; il contient ErrDigestMismatch.
	ErrCatalogDamaged = errors.New("release: the catalog does not match its signed sum")
	// ErrNoSpace : le disque de l'état s'est rempli pendant l'import ; la même
	// version passe une fois la place libérée.
	ErrNoSpace = refusal.Conflict("release.no_space", "release: no space left to import the version")
)

const (
	// Lisible du compte qui lance le serveur et de son groupe, pas des autres.
	libraryDirMode  = 0o750
	libraryFileMode = 0o640
	// Un binaire tient en dizaines de Mio ; au-delà, ce n'est pas le nôtre.
	maxBinarySize = 256 << 20
	// Le catalogue est du texte et de petites images ; il se lit en mémoire
	// comme un binaire, sous une borne plus basse.
	maxCatalogSize = 32 << 20
)

// Library est l'ensemble des versions importées, sous <état>/releases/<version>/ :
// SHA256SUMS, sa signature, les binaires et, s'il est listé, le catalogue. Le serveur n'y télécharge rien ;
// c'est l'opérateur qui y dépose, par Import. Les clés de confiance sont celles
// du binaire (TrustedPublicKeys, les tests en injectent), moins celles que la
// note de l'état retire, relue à chaque vérification (WithoutRetired).
type Library struct {
	root *os.Root
	keys Keys
	// writeFile est fsx.WriteAtomic ; les tests y simulent un disque plein.
	writeFile func(root *os.Root, name string, data []byte, perm os.FileMode) error
}

// NewLibrary lit et écrit sous stateDir, la racine de l'état du serveur.
func NewLibrary(stateDir *os.Root, keys Keys) *Library {
	return &Library{root: stateDir, keys: keys, writeFile: fsx.WriteAtomic}
}

// UpgradeLine est la ligne que root lance sur la machine du serveur pour
// installer la plus récente des versions importées.
func UpgradeLine() string {
	return "sudo " + brand.Command + " upgrade"
}

// BinaryName est le nom, dans une version, du binaire d'une architecture.
func BinaryName(arch string) string {
	return brand.ReleaseBinaryPrefix + arch
}

// archPattern est la seule forme d'une architecture, comme Go la nomme (amd64,
// arm64, riscv64) : install.sh la relit avec la même borne.
const archPattern = `[a-z0-9]{2,16}`

var archForm = regexp.MustCompile(`^` + archPattern + `$`)

// IsArch dit si arch a la forme d'une architecture.
func IsArch(arch string) bool {
	return archForm.MatchString(arch)
}

// binaryNameForm est la seule forme du nom d'un binaire de version : le
// préfixe de la marque, puis une architecture. install.sh la relit
// (check_sums_names). Une liste fermée plutôt qu'un filtre sur « / » et « .. ».
var binaryNameForm = regexp.MustCompile(`^` + regexp.QuoteMeta(brand.ReleaseBinaryPrefix) + archPattern + `$`)

// IsBinaryName dit si name a la forme du nom d'un binaire de version.
func IsBinaryName(name string) bool {
	return binaryNameForm.MatchString(name)
}

func versionDir(version Version) string {
	return path.Join(brand.ReleasesDir, version.String())
}

// Import copie sous l'état la version que contient dir, un chemin absolu
// (SHA256SUMS, sa signature, chaque binaire listé et le catalogue s'il l'est), après avoir tout
// vérifié (ReadVerified). Rien n'est écrit d'une version qui ne passe pas.
// Signée par la clé de secours, elle retire la courante avant d'être rangée :
// sans la note, rien n'est rangé (R-B2-10) ; retiredKey est ce que rend
// NoteRetirement. Importer deux fois la même version ne change rien ; la même
// version avec d'autres sommes est refusée.
func (library *Library) Import(dir string) (signed Release, retiredKey bool, err error) {
	if !filepath.IsAbs(dir) {
		return Release{}, false, ErrFolderNotAbsolute
	}
	source, err := os.OpenRoot(dir)
	if err != nil {
		return Release{}, false, unreadable(fmt.Errorf("open release folder: %w", err))
	}
	defer source.Close()
	keys, err := library.trustedKeys()
	if err != nil {
		return Release{}, false, err
	}
	verified, err := ReadVerified(RootOpener(source), keys)
	if err != nil {
		return Release{}, false, unreadable(err)
	}
	if err := library.refuseOtherSums(verified.Version, verified.SumsFile); err != nil {
		return Release{}, false, err
	}
	retiredKey, err = NoteRetirement(library.root, verified.Release, keys)
	if err != nil {
		return Release{}, false, err
	}
	if err := library.store(verified); err != nil {
		return Release{}, false, err
	}
	return verified.Release, retiredKey, nil
}

// Opener ouvre un fichier d'une version par son nom : dans un dossier, ou à
// l'adresse des versions.
type Opener func(name string) (io.ReadCloser, error)

// RootOpener ouvre les fichiers sous root, sans jamais en sortir.
func RootOpener(root *os.Root) Opener {
	return func(name string) (io.ReadCloser, error) {
		return root.Open(name)
	}
}

// Verified est une version lue en entier et vérifiée : ses sommes, leur
// signature, chacun de ses binaires et son catalogue, tels qu'ils ont été
// vérifiés. Catalog est vide pour une version sans catalogue.
type Verified struct {
	Release
	SumsFile  []byte
	Signature []byte
	Binaries  map[string][]byte
	Catalog   []byte
}

// ReadVerified lit SHA256SUMS et sa signature, les vérifie avec keys, puis lit
// chaque binaire listé, et le catalogue s'il l'est, et vérifie leurs sommes. Les octets rendus sont ceux qui
// ont été vérifiés : celui qui les pose ne relit rien. Rien n'est rendu d'une
// version qui ne passe pas.
func ReadVerified(open Opener, keys Keys) (Verified, error) {
	sums, err := readSmallFrom(open, brand.ReleaseSumsFile)
	if err != nil {
		return Verified{}, err
	}
	signature, err := readSmallFrom(open, brand.ReleaseSignatureFile)
	if errors.Is(err, fs.ErrNotExist) {
		return Verified{}, fmt.Errorf("%w: %s", ErrSignatureMissing, brand.ReleaseSignatureFile)
	}
	if err != nil {
		return Verified{}, err
	}
	signed, err := VerifySums(sums, signature, keys)
	if err != nil {
		return Verified{}, err
	}
	binaries, err := readBinaries(open, signed)
	if err != nil {
		return Verified{}, err
	}
	catalog, err := readCatalog(open, signed)
	if err != nil {
		return Verified{}, err
	}
	return Verified{Release: signed, SumsFile: sums, Signature: signature, Binaries: binaries, Catalog: catalog}, nil
}

// unreadable fait d'un fichier absent ou interdit du dossier importé le refus
// ErrFolderUnreadable ; toute autre erreur reste ce qu'elle est.
func unreadable(err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w: %w", ErrFolderUnreadable, err)
	}
	return err
}

// BinaryNames rend, dans l'ordre, les binaires que la version liste : le
// catalogue, listé lui aussi, n'en est pas un.
func (release Release) BinaryNames() []string {
	var names []string
	for name := range release.Sums {
		if IsBinaryName(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// HasCatalog dit si la version liste son catalogue.
func (release Release) HasCatalog() bool {
	_, listed := release.Sums[brand.ReleaseCatalogFile]
	return listed
}

// readBinaries lit chaque binaire listé et vérifie sa somme ; tous sont
// attendus dans le dossier.
func readBinaries(open Opener, signed Release) (map[string][]byte, error) {
	binaries := make(map[string][]byte, len(signed.Sums))
	for _, name := range signed.BinaryNames() {
		content, err := readListed(open, signed, name, maxBinarySize)
		if err != nil {
			return nil, err
		}
		binaries[name] = content
	}
	return binaries, nil
}

// readCatalog lit le catalogue que la version liste et vérifie sa somme ; une
// version qui n'en liste pas n'en a pas (celles d'avant le catalogue).
func readCatalog(open Opener, signed Release) ([]byte, error) {
	if !signed.HasCatalog() {
		return nil, nil
	}
	content, err := readListed(open, signed, brand.ReleaseCatalogFile, maxCatalogSize)
	if errors.Is(err, ErrDigestMismatch) {
		return nil, fmt.Errorf("%w: %w", ErrCatalogDamaged, err)
	}
	return content, err
}

// readListed lit un fichier que la version liste, sous la borne limit, et
// vérifie sa somme.
func readListed(open Opener, signed Release, name string, limit int64) ([]byte, error) {
	file, err := open(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	content, err := fsx.ReadLimited(file, limit)
	_ = file.Close()
	if errors.Is(err, fsx.ErrTooLarge) {
		return nil, fmt.Errorf("%w: %s is too long", ErrMalformed, name)
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if err := signed.Check(name, bytes.NewReader(content)); err != nil {
		return nil, err
	}
	return content, nil
}

// refuseOtherSums : une version déjà là avec d'autres sommes ne se remplace pas.
func (library *Library) refuseOtherSums(version Version, sums []byte) error {
	existing, err := library.root.ReadFile(path.Join(versionDir(version), brand.ReleaseSumsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read imported sums: %w", err)
	}
	if !bytes.Equal(existing, sums) {
		return fmt.Errorf("%w: %s", ErrVersionConflict, version)
	}
	return nil
}

// store range la version sous l'état. Un échec n'y laisse pas de dossier
// qu'il a créé ; un disque plein se dit ErrNoSpace.
func (library *Library) store(verified Verified) error {
	dir := versionDir(verified.Version)
	_, err := library.root.Lstat(dir)
	created := errors.Is(err, fs.ErrNotExist)
	err = library.writeVersion(dir, verified)
	if err == nil {
		return nil
	}
	if created {
		err = errors.Join(err, library.root.RemoveAll(dir))
	}
	if errors.Is(err, syscall.ENOSPC) {
		return fmt.Errorf("%w: %w", ErrNoSpace, err)
	}
	return err
}

// writeVersion écrit chaque fichier qui diffère de celui déjà là. Les sommes
// viennent en dernier : une coupure laisse une version sans SHA256SUMS, que
// la bibliothèque dit non importée, et que la reprise de l'import complète.
func (library *Library) writeVersion(dir string, verified Verified) error {
	if err := library.root.MkdirAll(dir, libraryDirMode); err != nil {
		return fmt.Errorf("create release folder: %w", err)
	}
	for _, name := range verified.BinaryNames() {
		if err := library.write(path.Join(dir, name), verified.Binaries[name]); err != nil {
			return err
		}
	}
	if verified.HasCatalog() {
		if err := library.write(path.Join(dir, brand.ReleaseCatalogFile), verified.Catalog); err != nil {
			return err
		}
	}
	if err := library.write(path.Join(dir, brand.ReleaseSignatureFile), verified.Signature); err != nil {
		return err
	}
	return library.write(path.Join(dir, brand.ReleaseSumsFile), verified.SumsFile)
}

func (library *Library) write(name string, content []byte) error {
	existing, err := library.root.ReadFile(name)
	if err == nil && bytes.Equal(existing, content) {
		return nil
	}
	if err := library.writeFile(library.root, name, content, libraryFileMode); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// Artifact est le binaire d'une version importée pour une architecture, tel
// que le serveur le tend à un agent. Les chemins sont relatifs à l'état.
type Artifact struct {
	Version       Version
	Name          string
	Path          string
	SumsPath      string
	SignaturePath string
	SHA256        string
	Size          int64
}

// Artifact relit et revérifie la version à chaque appel : la signature, puis
// la somme du binaire. Un octet changé depuis l'import est une erreur, jamais
// un binaire envoyé. ErrNoRelease si la version, ou ce binaire, manque.
func (library *Library) Artifact(version Version, arch string) (Artifact, error) {
	dir := versionDir(version)
	sumsPath := path.Join(dir, brand.ReleaseSumsFile)
	signaturePath := path.Join(dir, brand.ReleaseSignatureFile)
	signed, err := library.verifiedSums(version)
	if err != nil {
		return Artifact{}, err
	}
	name := BinaryName(arch)
	digest, listed := signed.Sums[name]
	if !listed {
		return Artifact{}, fmt.Errorf("%w: %s has no %s", ErrNoRelease, version, name)
	}
	binaryPath := path.Join(dir, name)
	size, err := library.checkBinary(signed, name, binaryPath)
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{
		Version: version, Name: name, Path: binaryPath, SumsPath: sumsPath, SignaturePath: signaturePath,
		SHA256: digest, Size: size,
	}, nil
}

// OpenServed ouvre un fichier d'une version importée tel que la route des
// versions le sert à une machine qui s'ajoute (R-B1-12) : les sommes, leur
// signature, ou le binaire d'une architecture, et rien d'autre. Tout est
// revérifié avant (Artifact pour un binaire) ; la machine le revérifie de
// toute façon avec les clés de son script. ErrNoRelease pour un autre nom.
func (library *Library) OpenServed(version Version, name string) (*os.File, error) {
	switch name {
	case brand.ReleaseSumsFile, brand.ReleaseSignatureFile:
		if _, err := library.verifiedSums(version); err != nil {
			return nil, err
		}
		return library.root.Open(path.Join(versionDir(version), name))
	}
	arch, isBinary := strings.CutPrefix(name, brand.ReleaseBinaryPrefix)
	if !isBinary {
		return nil, fmt.Errorf("%w: %s is not served", ErrNoRelease, name)
	}
	artifact, err := library.Artifact(version, arch)
	if err != nil {
		return nil, err
	}
	return library.root.Open(artifact.Path)
}

// Catalog rend le catalogue d'une version importée, relu et revérifié contre
// les sommes signées comme Artifact le fait d'un binaire. ErrNoRelease si la
// version, ou son catalogue, manque.
func (library *Library) Catalog(version Version) ([]byte, error) {
	signed, err := library.verifiedSums(version)
	if err != nil {
		return nil, err
	}
	if !signed.HasCatalog() {
		return nil, fmt.Errorf("%w: %s has no %s", ErrNoRelease, version, brand.ReleaseCatalogFile)
	}
	folder := RootOpener(library.root)
	return readCatalog(func(name string) (io.ReadCloser, error) { return folder(path.Join(versionDir(version), name)) }, signed)
}

// Signed rend une version importée telle que sa signature la dit (sommes,
// plancher), sans relire ses binaires.
func (library *Library) Signed(version Version) (Release, error) {
	return library.verifiedSums(version)
}

// verifiedSums relit les sommes d'une version importée et leur signature, et
// vérifie que le dossier porte bien la version qu'il nomme.
func (library *Library) verifiedSums(version Version) (Release, error) {
	dir := versionDir(version)
	sums, err := library.readImported(path.Join(dir, brand.ReleaseSumsFile))
	if err != nil {
		return Release{}, err
	}
	signature, err := library.readImported(path.Join(dir, brand.ReleaseSignatureFile))
	if err != nil {
		return Release{}, err
	}
	keys, err := library.trustedKeys()
	if err != nil {
		return Release{}, err
	}
	signed, err := VerifySums(sums, signature, keys)
	if err != nil {
		return Release{}, err
	}
	if signed.Version != version {
		return Release{}, fmt.Errorf("%w: folder %s holds %s", ErrMalformed, version, signed.Version)
	}
	return signed, nil
}

// Versions rend les versions importées, de la plus ancienne à la plus
// récente : celles dont les sommes passent la signature. Un dossier coupé
// avant ses sommes, ou qui ne passe plus la vérification, n'en est pas une.
func (library *Library) Versions() ([]Version, error) {
	folder, err := library.root.Open(brand.ReleasesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open releases folder: %w", err)
	}
	defer folder.Close()
	entries, err := folder.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("read releases folder: %w", err)
	}
	var versions []Version
	for _, entry := range entries {
		version, err := ParseVersion(entry.Name())
		if err != nil || !entry.IsDir() {
			continue
		}
		if _, err := library.verifiedSums(version); err != nil {
			continue
		}
		versions = append(versions, version)
	}
	slices.SortFunc(versions, Version.Compare)
	return versions, nil
}

// Read relit une version importée en entier et la revérifie (ReadVerified) :
// ce que la montée du serveur installe. ErrNoRelease si elle manque.
func (library *Library) Read(version Version) (Verified, error) {
	folder, err := library.root.OpenRoot(versionDir(version))
	if errors.Is(err, fs.ErrNotExist) {
		return Verified{}, fmt.Errorf("%w: %s", ErrNoRelease, version)
	}
	if err != nil {
		return Verified{}, fmt.Errorf("open %s: %w", versionDir(version), err)
	}
	defer folder.Close()
	keys, err := library.trustedKeys()
	if err != nil {
		return Verified{}, err
	}
	verified, err := ReadVerified(RootOpener(folder), keys)
	if err != nil {
		return Verified{}, err
	}
	if verified.Version != version {
		return Verified{}, fmt.Errorf("%w: folder %s holds %s", ErrMalformed, version, verified.Version)
	}
	return verified, nil
}

// trustedKeys rend les clés que la bibliothèque croit à cet instant : une clé
// retirée l'est sans redémarrer serve.
func (library *Library) trustedKeys() (Keys, error) {
	return library.keys.WithoutRetired(library.root)
}

func (library *Library) checkBinary(signed Release, name, binaryPath string) (int64, error) {
	file, err := library.root.Open(binaryPath)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, fmt.Errorf("%w: %s", ErrNoRelease, binaryPath)
	}
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat %s: %w", name, err)
	}
	if err := signed.Check(name, file); err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// readImported lit un fichier de sommes ou de signature de la bibliothèque ;
// absent, c'est que la version n'est pas importée.
func (library *Library) readImported(name string) ([]byte, error) {
	content, err := readSmallFrom(RootOpener(library.root), name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNoRelease, name)
	}
	return content, err
}

func readSmallFrom(open Opener, name string) ([]byte, error) {
	file, err := open(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer file.Close()
	return readSmall(file, name)
}
