package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// rewriteFiles remplace les fichiers déclarés du service par ceux de ses
// unités, dans la transaction qui écrit le service : chaque contenu une fois
// dans file_contents, puis ceux que plus rien ne cite partent.
func rewriteFiles(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM service_files WHERE service_id = ?`, service.ID); err != nil {
		return fmt.Errorf("clear service files: %w", err)
	}
	if err := insertFiles(ctx, tx, service); err != nil {
		return err
	}
	return purgeFileContents(ctx, tx)
}

// insertFiles écrit les fichiers des unités d'un service, chaque contenu une
// fois ; un service neuf n'a rien à remplacer ni à purger.
func insertFiles(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	for _, unit := range service.Units {
		for _, file := range unit.Files {
			if err := insertFile(ctx, tx, service.ID, unit.Name, file); err != nil {
				return err
			}
		}
	}
	return nil
}

func insertFile(ctx context.Context, tx *sql.Tx, serviceID, unitName string, file directory.File) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO file_contents (sha256, content, size) VALUES (?, ?, ?) ON CONFLICT (sha256) DO NOTHING`,
		file.SHA256, []byte(file.Content), file.Size)
	if err != nil {
		return fmt.Errorf("insert file content: %w", err)
	}
	id, err := directory.NewID(directory.FilePrefix)
	if err != nil {
		return fmt.Errorf("generate file id: %w", err)
	}
	refs, err := jsonText(nonNil(file.Refs))
	if err != nil {
		return fmt.Errorf("encode file refs: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO service_files (id, service_id, unit_name, name, target_path, content_sha256, size, refs, position)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, serviceID, unitName, file.Name, file.Path, file.SHA256, file.Size, refs, file.Position)
	if err != nil {
		return fmt.Errorf("insert service file: %w", err)
	}
	return nil
}

// purgeFileContents retire les contenus que ni un fichier déclaré ni
// l'instantané d'une version (deploy.SnapshotOf : units[].files[].sha256)
// ne cite. Appelée par chaque écriture qui peut en laisser : la
// déclaration, la purge des versions, la suppression d'un service.
func purgeFileContents(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM file_contents
		WHERE sha256 NOT IN (SELECT content_sha256 FROM service_files)
		AND sha256 NOT IN (
			SELECT json_extract(file.value, '$.sha256')
			FROM service_releases AS release, json_each(release.snapshot, '$.units') AS unit,
				json_each(unit.value, '$.files') AS file
		)`)
	if err != nil {
		return fmt.Errorf("purge file contents: %w", err)
	}
	return nil
}

// unitFile : un fichier lu, avec le service et l'unité qui le portent.
type unitFile struct {
	serviceID string
	unitName  string
	file      directory.File
}

// listFiles lit les fichiers déclarés des services de scope, contenus
// compris, par service, unité et position.
func listFiles(ctx context.Context, q querier, scope partsScope) ([]unitFile, error) {
	where, args := scope.where(`f.service_id`)
	query := `SELECT f.service_id, f.unit_name, f.name, f.target_path, f.content_sha256, f.size, f.refs, f.position, c.content
		FROM service_files f JOIN file_contents c ON c.sha256 = f.content_sha256` + where +
		` ORDER BY f.service_id, f.unit_name, f.position` // #nosec G202 -- des conditions fixes, les valeurs sont liées.
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list service files: %w", err)
	}
	return collect(rows, scanFile)
}

func scanFile(row scanner) (unitFile, error) {
	var read unitFile
	var refs string
	var content []byte
	err := row.Scan(&read.serviceID, &read.unitName, &read.file.Name, &read.file.Path, &read.file.SHA256, &read.file.Size,
		&refs, &read.file.Position, &content)
	if err != nil {
		return unitFile{}, err
	}
	read.file.Content = string(content)
	if err := json.Unmarshal([]byte(refs), &read.file.Refs); err != nil {
		return unitFile{}, fmt.Errorf("decode file refs: %w", err)
	}
	return read, nil
}

// attachFiles donne à chaque unité lue ses fichiers, dans leur ordre.
func attachFiles(services []directory.Service, position map[string]int, files []unitFile) {
	for _, read := range files {
		index, ok := position[read.serviceID]
		if !ok {
			continue
		}
		units := services[index].Units
		for unitIndex := range units {
			if units[unitIndex].Name == read.unitName {
				units[unitIndex].Files = append(units[unitIndex].Files, read.file)
			}
		}
	}
}

// fillFileContents rend à chaque fichier d'un instantané son texte, relu par
// son empreinte : l'instantané ne le porte pas (R-D2-1). Un contenu qui n'est
// plus là refuse (directory.ErrFileContentMissing), jamais un fichier vide.
func fillFileContents(ctx context.Context, tx *sql.Tx, definition directory.ServiceDefinition) error {
	for _, unit := range definition.Units {
		for index := range unit.Files {
			var content []byte
			err := tx.QueryRowContext(ctx, `SELECT content FROM file_contents WHERE sha256 = ?`, unit.Files[index].SHA256).Scan(&content)
			if errors.Is(err, sql.ErrNoRows) {
				return directory.ErrFileContentMissing
			}
			if err != nil {
				return fmt.Errorf("read file content: %w", err)
			}
			unit.Files[index].Content = string(content)
		}
	}
	return nil
}
