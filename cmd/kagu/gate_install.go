package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/edge/gate"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/version"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La copie de root (A5, R-A5-10, R-DROIT-10) : ce qui tourne en root sur une
// machine, la porte aujourd'hui, le relais (E7) et le lanceur stable ensuite, ne
// se copie que depuis une version signée, vérifiée au moment de la copie.
// « agent grant » (première pose) et « agent gate update » suivent le même
// chemin, écrit ici une fois : SHA256SUMS, sa signature et le binaire, lus à
// l'adresse des versions ou dans un dossier à root (--from) ; la signature
// vérifiée avec les clés que CE binaire embarque (celui de root, posé à
// l'installation) moins celles que root a retirées ; la somme du binaire ; la
// version, qui ne descend ni sous la copie en place ni sous le plancher.
//
// Ce chemin ne lit JAMAIS bin/ de l'état de l'agent (/var/lib/kagu-agent/bin/),
// que le compte de l'agent peut réécrire : c'est le binaire « le plus récent
// présent sur la machine », et le mauvais (N-H1). Il ne lit pas non plus la
// liste des clés retirées de cet état : root tient la sienne, dans le dossier
// de la politique (brand.RootRetiredKeysPath).

// reasonSourceUnsafe : un dossier --from que d'autres comptes que root
// peuvent modifier. Les autres raisons sont celles de release.
const reasonSourceUnsafe = "source_unsafe"

// errSourceUnsafe : le dossier d'une version à copier n'est pas à root, ou
// d'autres peuvent y écrire.
var errSourceUnsafe = errors.New("the folder of the version is not safe")

// errNoVersion : sans --to, ce binaire n'a pas de version lisible (un binaire
// de développement) : on ne devine pas laquelle copier.
var errNoVersion = errors.New("this binary has no readable version: say which one with --to")

// errBadVersion : --to n'a pas la forme vX.Y.Z.
var errBadVersion = errors.New("the version asked is not vX.Y.Z")

// errNotHTTPS : l'adresse des versions se lit en HTTPS.
var errNotHTTPS = errors.New("the releases address is not HTTPS")

// copySource dit d'où vient la version : --to, la version visée (vide : celle
// de ce binaire pour un téléchargement, celle que le dossier porte pour
// --from) ; --from, un dossier à root.
type copySource struct {
	to   string
	from string
}

// copyHost est ce que la copie touche : un test donne les siens.
type copyHost struct {
	// embedded rend les clés de version de ce binaire (le binaire de root,
	// posé à l'installation) ; retiredDir, le dossier où root tient la liste
	// de celles qu'il ne croit plus, à retiredOwner (root) : jamais l'état de
	// l'agent.
	embedded     func() (release.Keys, error)
	retiredDir   string
	retiredOwner uint32
	// download lit une adresse HTTPS, au plus limit octets.
	download func(url string, limit int64) ([]byte, error)
	// checkFolder juge un dossier --from, ouvert : il doit être à root.
	checkFolder func(opened *os.Root, path string) error
	// versionOf rend la version d'une copie en place ; faux si elle n'y est pas
	// ou ne se lit pas.
	versionOf func(binary string) (release.Version, bool)
	// write écrit un fichier de root d'un coup.
	write func(path string, content []byte, mode fs.FileMode) error
	// L'adresse des versions, l'architecture, la version de ce binaire.
	releasesURL string
	arch        string
	own         string
	// audit écrit une ligne au journal du système (auditToSystemJournal).
	audit func(line string) error
	// Où root tient son plancher (brand.GateStateDir) et la copie (brand.GatePath).
	stateDir string
	target   string
	// owner est l'uid à qui stateDir doit appartenir : root.
	owner uint32
}

// newCopyHost est la vraie machine ; releasesURL vide : KAGU_RELEASES, puis
// l'adresse par défaut.
func newCopyHost(releasesURL string) copyHost {
	return copyHost{
		embedded:   release.TrustedPublicKeys,
		retiredDir: brand.AgentPolicyDir,
		download:   hostSetupSystem{}.Download,
		checkFolder: func(opened *os.Root, path string) error {
			return agent.CheckDirOwnedBy(opened, path, 0)
		},
		audit:       auditToSystemJournal,
		versionOf:   readCopyVersion,
		write:       writeSystemFile,
		releasesURL: cmp.Or(releasesURL, os.Getenv(brand.EnvPrefix+"RELEASES"), brand.ReleaseBaseURL),
		arch:        runtime.GOARCH,
		own:         version.Number(),
		stateDir:    brand.GateStateDir,
		target:      brand.GatePath,
	}
}

// trustedKeys rend les clés de version que root croit : celles de ce
// binaire, moins celles que root a retirées dans son dossier à lui, jamais
// celles de l'état de l'agent (Q-T14-01-1). Un dossier sans liste ne retire
// rien ; une liste qui ne se lit pas ne laisse rien croire.
func (h copyHost) trustedKeys() (release.Keys, error) {
	keys, err := h.embedded()
	if err != nil {
		return release.Keys{}, err
	}
	dir, err := os.OpenRoot(h.retiredDir)
	if errors.Is(err, fs.ErrNotExist) {
		return keys, nil
	}
	if err != nil {
		return release.Keys{}, fmt.Errorf("%w: %w", release.ErrRetiredKeysUnreadable, err)
	}
	defer dir.Close()
	if err := agent.CheckDirOwnedBy(dir, h.retiredDir, h.retiredOwner); err != nil {
		return release.Keys{}, fmt.Errorf("%w: %w", release.ErrRetiredKeysUnreadable, err)
	}
	return keys.WithoutRetired(dir)
}

// preparedCopy est une version vérifiée, prête à être posée : les octets qui
// ont été vérifiés sont ceux qui s'écrivent.
type preparedCopy struct {
	signed     release.SignedFile
	keys       release.Keys
	name       string
	target     string
	inPlace    release.Version
	hasInPlace bool
}

// digest est l'empreinte SHA-256 du binaire, telle que la version signée la
// donne.
func (p preparedCopy) digest() string {
	return p.signed.Sums[p.name]
}

// prepare lit la version, la vérifie et la juge, sans rien écrire.
func (h copyHost) prepare(source copySource) (preparedCopy, error) {
	keys, err := h.trustedKeys()
	if err != nil {
		return preparedCopy{}, err
	}
	state, err := gate.OpenStateDir(h.stateDir, h.owner)
	if err != nil {
		return preparedCopy{}, fmt.Errorf("the state of the root copy: %w", err)
	}
	defer state.Close()
	floor, err := release.ReadFloor(state)
	if err != nil {
		return preparedCopy{}, err
	}
	rule := release.Rule{Floor: floor, SameIsEnough: true}
	rule.InPlace, rule.HasInPlace = h.versionOf(h.target)
	open, asked, closeSource, err := h.open(source)
	if err != nil {
		return preparedCopy{}, err
	}
	defer closeSource()
	rule.Asked = asked
	name := release.BinaryName(h.arch)
	signed, err := release.ReadSignedFile(open, keys, rule, name, release.MaxBinarySize)
	if err != nil {
		return preparedCopy{}, err
	}
	return preparedCopy{signed: signed, keys: keys, name: name, target: h.target, inPlace: rule.InPlace, hasInPlace: rule.HasInPlace}, nil
}

// open rend où lire la version, et celle qu'on exige (vide : celle que le
// dossier porte). Un dossier --from est jugé avant d'être lu.
func (h copyHost) open(source copySource) (open release.Opener, asked string, closeSource func(), err error) {
	if source.to != "" {
		wanted, err := release.ParseVersion(source.to)
		if err != nil {
			return nil, "", nil, fmt.Errorf("%w: %w", errBadVersion, err)
		}
		asked = wanted.String()
	}
	if source.from == "" {
		if asked == "" {
			if _, err := release.ParseVersion(h.own); err != nil {
				return nil, "", nil, errNoVersion
			}
			asked = h.own
		}
		open, err := h.downloader(asked)
		return open, asked, func() {}, err
	}
	folder, err := os.OpenRoot(source.from)
	if err != nil {
		return nil, "", nil, fmt.Errorf("%w: %w", release.ErrFolderUnreadable, err)
	}
	if err := h.checkFolder(folder, source.from); err != nil {
		_ = folder.Close()
		return nil, "", nil, fmt.Errorf("%w: %w", errSourceUnsafe, err)
	}
	return release.RootOpener(folder), asked, func() { _ = folder.Close() }, nil
}

// downloader lit les fichiers de la version à l'adresse des versions :
// <adresse>/<version>/<fichier>.
func (h copyHost) downloader(number string) (release.Opener, error) {
	base := strings.TrimRight(h.releasesURL, "/")
	if !strings.HasPrefix(base, "https://") {
		return nil, errNotHTTPS
	}
	return func(name string) (io.ReadCloser, error) {
		limit := int64(maxSmallDownload)
		if release.IsBinaryName(name) {
			limit = release.MaxBinarySize
		}
		content, err := h.download(base+"/"+number+"/"+name, limit)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(bytes.NewReader(content)), nil
	}, nil
}

// maxSmallDownload borne SHA256SUMS et sa signature, qui tiennent en
// quelques centaines d'octets.
const maxSmallDownload = 1 << 20

// lay écrit la copie, d'un fichier temporaire du même dossier renommé, puis
// note le plancher de la version posée (R-B2-11). Une version signée par la
// clé de secours retire la clé courante dans la liste de root (R-B2-10), comme
// l'agent le fait dans la sienne : seul écrivain, aucune lecture de l'état de
// l'agent.
func (h copyHost) lay(prepared preparedCopy) error {
	if err := h.write(prepared.target, prepared.signed.Content, binaryMode); err != nil {
		return fmt.Errorf("write %s: %w", prepared.target, err)
	}
	state, err := gate.OpenStateDir(h.stateDir, h.owner)
	if err != nil {
		return fmt.Errorf("the state of the root copy: %w", err)
	}
	defer state.Close()
	retired := false
	if prepared.signed.ByBackup {
		retired, err = retireKeyForRoot(h.retiredDir, h.retiredOwner, prepared.keys.Current)
		if err != nil {
			return fmt.Errorf("retire the release key for root: %w", err)
		}
	}
	return release.RaiseFloor(state, prepared.signed.FloorOnceInstalled(retired))
}

// install est le chemin de « agent grant » : la copie, vérifiée puis posée,
// sans autre question que celle de grant, qui a dit ce qu'il pose.
func (h copyHost) install(source copySource) error {
	prepared, err := h.prepare(source)
	if err != nil {
		return err
	}
	return h.lay(prepared)
}

// versionProbeTimeout : « <binaire> version » répond tout de suite.
const versionProbeTimeout = 5 * time.Second

// readCopyVersion demande à la copie en place sa version (« kagu v0.0.1
// (commit) ») : la copie est à root, dans un dossier à root. Absente ou
// illisible, elle n'a pas de version : la mise à jour la corrige.
func readCopyVersion(binary string) (release.Version, bool) {
	if _, err := os.Stat(binary); err != nil {
		return release.Version{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionProbeTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "version") // #nosec G204 -- la copie de root, un chemin de brand.
	command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	output, err := command.Output()
	if err != nil {
		return release.Version{}, false
	}
	fields := strings.Fields(string(output))
	if len(fields) < 2 {
		return release.Version{}, false
	}
	parsed, err := release.ParseVersion(fields[1])
	return parsed, err == nil
}

// copyRefusalReason dit, en un mot de la liste fermée, pourquoi une copie est
// refusée ; vide quand ce n'est pas un refus de la version (réseau, disque).
func copyRefusalReason(err error) string {
	switch {
	case errors.Is(err, errBadVersion):
		return ""
	case errors.Is(err, errSourceUnsafe):
		return reasonSourceUnsafe
	case errors.Is(err, release.ErrDowngrade):
		return agentwire.ReasonDowngrade
	case errors.Is(err, release.ErrBelowFloor):
		return agentwire.ReasonBelowFloor
	case errors.Is(err, release.ErrVersionMismatch):
		return agentwire.ReasonVersionMismatch
	case errors.Is(err, release.ErrBadSignature), errors.Is(err, release.ErrWrongKey), errors.Is(err, release.ErrMalformed),
		errors.Is(err, release.ErrLegacyAlgorithm), errors.Is(err, release.ErrSignatureMissing),
		errors.Is(err, release.ErrDigestMismatch), errors.Is(err, release.ErrNotListed):
		return agentwire.ReasonSignatureInvalid
	}
	return ""
}
