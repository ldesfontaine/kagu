package main

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/edge/server"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// runningProxyDeployer joue l'agent de la machine Kagu : le proxy envoyé au
// déploiement est pris en main, son dossier créé sous la racine des
// services, et il tourne.
type runningProxyDeployer struct {
	server.Deployer
	directory *directory.Directory
	workspace string
}

func (d *runningProxyDeployer) Deploy(ctx context.Context, serviceID string, _ map[string]string, _ string, _ bool) (action.Run, error) {
	managed, err := d.directory.ManageService(ctx, serviceID, directory.ManagedByDeploy)
	if err != nil {
		return action.Run{}, err
	}
	if err := os.MkdirAll(filepath.Join(d.workspace, managed.Folder), 0o750); err != nil {
		return action.Run{}, err
	}
	return action.Run{}, d.directory.SetServiceLife(ctx, serviceID, directory.LifeRunning)
}

// freePorts : l'agent de la machine Kagu ne voit rien sur 80 et 443.
type freePorts struct{}

func (freePorts) Listening(machineID string) ([]hostconn.Listener, bool) {
	return nil, machineID == machine.LocalID
}

// R-D5-9 : en SSO, setup relit le secret de forward.secret et ne l'écrit
// que dans l'.env du proxy. Ni la route fixe déclarée, ni la base ou un autre
// fichier de state_dir, ni la sortie ne le portent : la route le cite par sa
// référence. serve connaît le secret (forward_secret_file) : il ne l'écrit
// pas pour autant.
func TestR_D5_9_TheSSOSecretGoesOnlyToTheProxyEnv(t *testing.T) {
	const witness = "temoin7f3c9d14be2a7f3c9d14be2a7f3c9d14be2a7f3c9d14be2a7f3c9d14"
	b := newSetupBench(t)
	b.paths.forwardSecret = filepath.Join(b.dir, "etc", "forward.secret")
	b.paths.workspace = filepath.Join(b.dir, "workspace")
	me := fsx.Owner{UID: os.Getuid(), GID: os.Getgid()}
	b.system.accounts[brand.ServerAccount], b.system.accounts[brand.AgentAccount] = me, me
	if err := os.WriteFile(b.paths.forwardSecret, []byte(witness+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(b.paths.workspace, 0o750); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.StateDir, cfg.Listen, cfg.PublicURL = b.paths.stateDir, "172.17.0.1:8080", "https://kagu.example.org"
	cfg.ForwardSecretFile = b.paths.forwardSecret
	deployer := &runningProxyDeployer{workspace: b.paths.workspace}
	db, parts, srv := realServerConfigured(t, cfg, slog.New(slog.DiscardHandler), func(options *server.Options) {
		deployer.Deployer = options.Deploy
		options.Deploy = deployer
		options.Listening = freePorts{}
	})
	deployer.directory = parts.declared
	storetest.EnsureLocalMachine(t, parts.machines)
	control := startControlSocket(slog.New(slog.DiscardHandler), b.paths.stateDir, srv.ControlHandler(), asRootPeer)
	if control == nil {
		t.Fatal("the control socket did not open")
	}
	t.Cleanup(func() { _ = control.Close() })

	var out bytes.Buffer
	run := setupRun{
		out: &out, text: b.text(t), paths: b.paths, system: b.system, domain: "kagu.example.org",
		sso: "http://authelia:9091/api/authz/forward-auth", control: newControlClient(b.paths.stateDir),
		proxyWait: 5 * time.Second, poll: 10 * time.Millisecond,
	}
	if drawn, err := run.ensureForwardSecret(me); err != nil || drawn {
		t.Fatalf("the secret in place was not read: drawn %v, %v", drawn, err)
	}
	if _, _, err := run.installProxy(context.Background()); err != nil {
		t.Fatal(err)
	}

	proxy, found, err := proxyOf(t, db)
	if err != nil || !found {
		t.Fatalf("no proxy declared: %v", err)
	}
	env, err := os.ReadFile(filepath.Join(b.paths.workspace, proxy.Folder, agentwire.EnvFileName))
	if err != nil || !strings.Contains(string(env), agentwire.ForwardSecretKey+"="+witness+"\n") {
		t.Fatalf("the proxy .env does not carry the secret: %q %v", env, err)
	}
	route := routeOf(proxy)
	if !strings.Contains(route, agentwire.FileRef(agentwire.ForwardSecretKey)) || strings.Contains(route, witness) {
		t.Fatalf("the fixed route:\n%s", route)
	}
	if strings.Contains(out.String(), witness) {
		t.Fatalf("the output carries the secret:\n%s", out.String())
	}
	requireWitnessNowhere(t, b.paths.stateDir, witness)
}

// proxyOf rend le proxy déclaré sur la machine Kagu.
func proxyOf(t *testing.T, db *store.DB) (directory.Service, bool, error) {
	t.Helper()
	services, err := db.ListDeclaredServices(context.Background(), directory.Filter{MachineID: machine.LocalID})
	for _, service := range services {
		if service.SeatsTheProxy() {
			return service, true, err
		}
	}
	return directory.Service{}, false, err
}

// routeOf rend la route fixe parmi les fichiers déclarés du proxy.
func routeOf(proxy directory.Service) string {
	for _, unit := range proxy.Units {
		for _, file := range unit.Files {
			if file.Name == agentwire.FixedRouteFile {
				return file.Content
			}
		}
	}
	return ""
}

// requireWitnessNowhere lit chaque fichier sous dir, base SQLite et son
// journal compris : le témoin n'y est pas.
func requireWitnessNowhere(t *testing.T, dir, witness string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, err := os.ReadFile(path) // #nosec G304,G122 -- un fichier du banc.
		if err != nil {
			return err
		}
		if bytes.Contains(content, []byte(witness)) {
			t.Errorf("%s carries the secret", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
