# Kagu — build, run, test, ci. Les outils sont épinglés par version ici
# et nulle part ailleurs ; la CI appelle ces mêmes cibles.

MODULE      := github.com/ldesfontaine/kagu
VERSION     ?= v0.0.1
COMMIT      := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS     := -s -w -X $(MODULE)/internal/kit/version.number=$(VERSION) -X $(MODULE)/internal/kit/version.commit=$(COMMIT)

STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.1
GOIMPORTS   := golang.org/x/tools/cmd/goimports@v0.50.0
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.8.0
GOSEC       := github.com/securego/gosec/v2/cmd/gosec@v2.29.0
DUPL        := github.com/mibk/dupl@v1.1.0

FRONT_DIR   := web

export CGO_ENABLED = 0

.PHONY: build release release-binaries run test test-tools ci light heavy fmt vet staticcheck vulncheck gosec dupl scripts-test front front-check e2e e2e-fixture clean

# Le front compilé est embarqué par go:embed : il précède tout build ou test Go.
build: front
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/kagu ./cmd/kagu

# Les binaires publiés : amd64 et arm64, statiques, avec leurs sommes. Le tag
# release refuse de compiler sans clé de secours (internal/kit/release/key_release.go).
release: front
	$(MAKE) release-binaries

# Sans npm, sur le web/dist déjà là : le job rebuild de la CI recompile ainsi,
# depuis le paquet du front que le job de construction publie. -buildvcs=false :
# le commit passe par ldflags, les octets ne dépendent pas de l'état du clone.
RELEASE_DIR ?= dist-release
release-binaries:
	rm -rf $(RELEASE_DIR) && mkdir -p $(RELEASE_DIR)
	GOARCH=amd64 go build -tags release -buildvcs=false -trimpath -ldflags '$(LDFLAGS)' -o $(RELEASE_DIR)/kagu-linux-amd64 ./cmd/kagu
	GOARCH=arm64 go build -tags release -buildvcs=false -trimpath -ldflags '$(LDFLAGS)' -o $(RELEASE_DIR)/kagu-linux-arm64 ./cmd/kagu
	$(MAKE) release-catalog
	cd $(RELEASE_DIR) && sha256sum kagu-linux-* catalog.tar.gz > SHA256SUMS

# Le catalogue des modèles : un dossier par modèle de $(CATALOG_DIR), dans une
# archive stable (mêmes options que le paquet du front, release.yml) pour que
# le job rebuild la refasse à l'octet près ; sans Node. Les entrées se nomment
# <modèle>/…, jamais « ./ ». Seuls `<nom>/` et `<nom>/model.yml` entrent dans
# l'archive (le lecteur refuse le reste) ; tout autre fichier du dossier reste
# au dépôt tant que la liste admise ne le nomme pas (R-D6-15, T08-04).
# --no-recursion : tar ne descend pas dans les dossiers listés. Sans modèle,
# c'est une archive vide, que le lecteur lit comme « aucun modèle ».
CATALOG_DIR ?= catalog
release-catalog:
	mkdir -p $(RELEASE_DIR)
	{ find $(CATALOG_DIR) -mindepth 1 -maxdepth 1 -type d -printf '%f\n' | while read -r name; do \
		echo "$$name"; \
		if [ -f "$(CATALOG_DIR)/$$name/model.yml" ] && [ ! -L "$(CATALOG_DIR)/$$name/model.yml" ]; then echo "$$name/model.yml"; fi; \
	done; } | LC_ALL=C sort | \
		LC_ALL=C tar -C $(CATALOG_DIR) --no-recursion --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner \
		--mode='u=rwX,go=rX' -cf - -T - | gzip -n > $(RELEASE_DIR)/catalog.tar.gz

# npm ci ne rejoue que si le verrou a changé ; le premier verrou se produit
# avec npx npm@10 install si le npm de la machine (9.x) plante.
$(FRONT_DIR)/node_modules/.stamp: $(FRONT_DIR)/package-lock.json
	cd $(FRONT_DIR) && npm ci && touch node_modules/.stamp

front: $(FRONT_DIR)/node_modules/.stamp
	find $(FRONT_DIR)/dist -mindepth 1 -not -name .gitkeep -delete
	cd $(FRONT_DIR) && npm run build

# L'audit précède les tests : une dépendance de production vulnérable arrête
# tout. `audit=false` du .npmrc ne coupe que l'audit de npm ci ; l'appel
# explicite interroge le registre (il faut donc le réseau).
front-check: $(FRONT_DIR)/node_modules/.stamp
	cd $(FRONT_DIR) && npm audit --omit=dev --audit-level=high
	cd $(FRONT_DIR) && npm run check

# Le parcours navigateur : Chromium sans tête contre le vrai serveur sur des
# données fictives (le test Go TestE2EFixtureServer, compilé à part pour que
# Playwright l'arrête proprement). `playwright install` ne télécharge que si
# le navigateur manque. E2E_LOCK=<fichier> : Playwright attend ce verrou
# (flock) ; sur une machine partagée, deux parcours à la fois se font tomber (#859).
E2E_LOCK ?=
e2e: e2e-fixture $(FRONT_DIR)/node_modules/.stamp
	cd $(FRONT_DIR) && npx playwright install chromium && $(if $(E2E_LOCK),flock $(E2E_LOCK)) npm run e2e

e2e-fixture: front
	go test -c -o $(FRONT_DIR)/e2e/.fixture.test ./internal/edge/server

# dev/ est ton /etc et ton /var/lib locaux : créé une fois, jamais effacé.
# serve crée dev/state lui-même, en 0700 : ouvert, il refuse de démarrer.
run: build
	@mkdir -p dev
	@test -f dev/config.toml || printf 'listen = "127.0.0.1:8080"\nstate_dir = "%s/dev/state"\n' "$(CURDIR)" > dev/config.toml
	./bin/kagu serve -config dev/config.toml

# Les trois binaires que des tests lancent pour de vrai (critères 1, 13 et 14
# d'E3 : restic contre MinIO, mc pour y poser comptes, politiques, versions et
# rétention). Version ET somme SHA-256 épinglées, la somme vérifiée avant que
# le fichier ne prenne son nom (scripts/testtools). restic : la version et les
# sommes de brand, les mêmes que celles de `setup` ; MinIO : ici, release et
# sommes, lues sur le dépôt officiel minio/minio (les binaires de dl.min.io ne
# sont plus servis, la dernière release qui en porte est celle-ci) ; mc de
# même, sur minio/mc. Ils se montent à la main : dependabot ne les suit pas.
BIN_DIR              := bin
HOST_ARCH            := $(shell go env GOARCH)
MINIO_RELEASE        := RELEASE.2025-09-07T16-13-09Z
MINIO_SHA256_amd64   := 7c5bd8512c6e966455b1d198209358b2d191c77a83ab377c4073281065fb855f
MINIO_SHA256_arm64   := 5c83cd2cf151717ba0243f73e1c7802ff36e272b67144bdd7f1f7d684fd6f03d
MINIO_BIN            := $(BIN_DIR)/minio-$(MINIO_RELEASE)
MINIO_URL            := https://github.com/minio/minio/releases/download/$(MINIO_RELEASE)/minio.linux-$(HOST_ARCH).$(MINIO_RELEASE)
MC_RELEASE           := RELEASE.2025-08-13T08-35-41Z
MC_SHA256_amd64      := 01f866e9c5f9b87c2b09116fa5d7c06695b106242d829a8bb32990c00312e891
MC_SHA256_arm64      := 14c8c9616cfce4636add161304353244e8de383b2e2752c0e9dad01d4c27c12c
MC_BIN               := $(BIN_DIR)/mc-$(MC_RELEASE)
MC_URL               := https://github.com/minio/mc/releases/download/$(MC_RELEASE)/mc.linux-$(HOST_ARCH).$(MC_RELEASE)
RESTIC_BIN           := $(BIN_DIR)/restic

# Images du banc Traefik (internal/edge/server/proxy_in_place_bench_test.go) :
# version + empreinte, tirées par podman au premier essai. Montées à la main.
BENCH_TRAEFIK_IMAGE := docker.io/library/traefik:v3.5.3@sha256:c8bcb479c8057a29b05b1f3a5dcfb580fa67bc6adc41e48eabb168512c6a8c8b
BENCH_WHOAMI_IMAGE  := docker.io/traefik/whoami:v1.11.0@sha256:4f90b33ddca9c4d4f06527070d6e503b16d71016edea036842be2a84e60c91cb

test-tools: $(MINIO_BIN) $(MC_BIN) $(RESTIC_BIN)

$(MINIO_BIN):
	go run ./scripts/testtools fetch $(MINIO_URL) $(MINIO_SHA256_$(HOST_ARCH)) $@

$(MC_BIN):
	go run ./scripts/testtools fetch $(MC_URL) $(MC_SHA256_$(HOST_ARCH)) $@

# Refait quand brand change la version de restic.
$(RESTIC_BIN): internal/kit/brand/brand.go
	go run ./scripts/testtools restic $@

test: front test-tools
	KAGU_TEST_MINIO=$(CURDIR)/$(MINIO_BIN) KAGU_TEST_MC=$(CURDIR)/$(MC_BIN) KAGU_TEST_RESTIC=$(CURDIR)/$(RESTIC_BIN) \
	KAGU_BANC_TRAEFIK_IMAGE=$(BENCH_TRAEFIK_IMAGE) KAGU_BANC_WHOAMI_IMAGE=$(BENCH_WHOAMI_IMAGE) go test ./...

# make ci : deux files, jamais deux étapes lourdes en mémoire à la fois (un
# processus de 2 Go tué par le noyau a fait tomber la VM de 8 Go, 30/11/2026).
# Pics mesurés seuls (somme des processus) : Playwright 1,9 Go ; à côté, les
# légères, 0,9 Go au plus. vet et vulncheck (1,6-1,8 Go) passent avec les
# lourdes, une par une, le parcours fini. -O garde la sortie d'un seul tenant.
ifeq ($(MAKECMDGOALS),ci)
MAKEFLAGS += -j2 --output-sync=target
endif
ci: e2e-fixture .WAIT e2e light .WAIT heavy
.NOTPARALLEL: light heavy
light: fmt front-check dupl scripts-test build
heavy: vet vulncheck staticcheck gosec test

fmt:
	@unformatted="$$(gofmt -l . ; go run $(GOIMPORTS) -l .)"; \
	if [ -n "$$unformatted" ]; then echo "à formater :"; echo "$$unformatted"; exit 1; fi

# vet et staticcheck compilent web/ : l'embed exige dist/ rempli.
vet: front
	go vet ./...

staticcheck: front
	go run $(STATICCHECK) ./...

vulncheck:
	go run $(GOVULNCHECK) ./...

gosec:
	go run $(GOSEC) -quiet ./...

# Les copies Go de 80 jetons et plus, par fichier, comparées à la liste des
# copies admises (scripts/dupl-admises.txt) : elle ne fait que raccourcir.
dupl:
	go run $(DUPL) -t 80 -plumbing internal cmd | scripts/dupl-releve.sh

# Les tests des scripts du dépôt (lancement du serveur de démo des captures)
# et de l'ordre de make ci (jamais deux étapes lourdes ensemble).
scripts-test:
	scripts/captures-serveur-test.sh
	scripts/ci-lourdes-test.sh

clean:
	rm -rf bin/kagu dist dist-release
	find $(FRONT_DIR)/dist -mindepth 1 -not -name .gitkeep -delete
