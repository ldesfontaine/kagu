package server

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/sampler"
)

// Le banc des routes de lecture du catalogue : des modèles rangés dans
// catalog_models, la mémoire et le disque d'une machine.

// seededModel est une ligne de catalog_models, avec ce que la lecture du
// catalogue en montre.
type seededModel struct {
	Name        string
	Version     int
	Source      string // "release" ou "import"
	Title       string
	Summary     string
	Category    string
	Nature      string
	NeedsMemory int64 // octets ; 0 = le modèle ne dit rien
	NeedsDisk   int64
}

// modelServiceBlock est le bloc `service` d'un modèle à deux unités : une image
// web qui publie 2222 vers 22 et un dossier de données, une base avec le sien.
const modelServiceBlock = `service:
  units:
    - name: app
      image: docker.io/example/app
      version: "1.2.3"
      digest: "sha256:1111111111111111111111111111111111111111111111111111111111111111"
      ports: ["2222:22"]
      data: [{ name: data, path: /data }]
    - name: db
      image: docker.io/library/postgres
      version: "16.4"
      digest: "sha256:2222222222222222222222222222222222222222222222222222222222222222"
      data: [{ name: data, path: /var/lib/postgresql/data }]
`

// modelFile est le model.yml de la ligne, tel que l'archive le porte.
func (model seededModel) modelFile() string {
	return fmt.Sprintf("model: 1\nname: %s\nversion: %d\ntitle: %s\nsummary: %s\ncategory: %s\nnature: %s\nneeds: { memory: \"%d\", disk: \"%d\" }\n",
		model.Name, model.Version, model.Title, model.Summary, model.Category, model.Nature, model.NeedsMemory, model.NeedsDisk) + modelServiceBlock
}

const gibibyte = int64(1) << 30

// modelNeeding : un modèle officiel qui demande `memory` et `disk` octets.
func modelNeeding(name string, memory, disk int64) seededModel {
	return seededModel{
		Name: name, Version: 1, Source: "release", Title: name, Summary: "Un modèle d'essai.",
		Category: "files", Nature: "application", NeedsMemory: memory, NeedsDisk: disk,
	}
}

// seedCatalogModel range une ligne comme T08-02 le fait (une ligne importée
// aussi : T08-05 n'est pas là pour l'écrire).
func (ts *testServer) seedCatalogModel(t *testing.T, model seededModel) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(ts.state.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_, err = raw.Exec(`INSERT INTO catalog_models (name, version, source, source_ref, digest, title, summary, category, nature, needs_memory, needs_disk, fragment, imported_at)
		VALUES (?, ?, ?, 'test', 'sha256:aa', ?, ?, ?, ?, ?, ?, ?, 1)`,
		model.Name, model.Version, model.Source, model.Title, model.Summary, model.Category, model.Nature,
		fmt.Sprint(model.NeedsMemory), fmt.Sprint(model.NeedsDisk), model.modelFile())
	if err != nil {
		t.Fatal(err)
	}
}

// recordMemoryAndDisk pose un échantillon de la machine : `free` octets de
// mémoire libres sur 8 Gio, `diskFree` octets libres sur un volume « / » de
// 100 Gio. Le disque est un seul volume : l'agrégat et le volume des services
// valent la même chose.
func (ts *testServer) recordMemoryAndDisk(t *testing.T, machineID string, at time.Time, free, diskFree int64) {
	t.Helper()
	const memoryTotal, diskTotal = 8 << 30, 100 << 30
	reading := sampler.Reading{
		SampledAt: at, CPUCores: 2,
		MemTotal: memoryTotal, MemUsed: memoryTotal - free,
		DiskTotal: diskTotal, DiskUsed: diskTotal - diskFree,
		Disks: []sampler.Disk{{MountPoint: "/", Device: "/dev/vda1", Used: diskTotal - diskFree, Total: diskTotal}},
	}
	if err := ts.resources.Record(context.Background(), machineID, []sampler.Reading{reading}); err != nil {
		t.Fatal(err)
	}
}
