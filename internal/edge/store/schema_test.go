package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Le schéma vit dans migrations/001_schema.sql, écrit à la main pour être
// lu, puis dans les migrations qui le suivent. Ces tests en sont le filet :
// 001 est le même schéma que les 33 migrations qu'il remplace, élagage
// compris (les suivantes jouées de part et d'autre) ; ses clés étrangères
// visent des clés ; chaque table et chaque colonne sert au store.

const (
	legacyMigrationsDir = "testdata/legacy_migrations"
	legacyTrimFile      = "testdata/legacy_trim.sql"
)

// La 024 lisait temp.link_migration, que son étape Go remplissait des
// conteneurs à rattacher : sur une base vide, elle est vide.
const legacyLinkTable = `CREATE TEMP TABLE link_migration (
	container_id TEXT PRIMARY KEY, unit_id TEXT NOT NULL, service_id TEXT NOT NULL, match_level TEXT NOT NULL);`

// replayLegacy rejoue les anciennes migrations puis l'élagage, comme le
// runner les jouait : chacune hors clés étrangères, vérifiées avant le COMMIT.
// Les migrations venues après 001 suivent, comme sur une base montée.
func replayLegacy(t *testing.T) *DB {
	t.Helper()
	db := replayLegacyMigrations(t)
	applyLaterMigrations(t, db)
	return db
}

// replayLegacyMigrations rejoue les 33 anciennes migrations et l'élagage : une
// base telle qu'une installation d'avant 001 la garde.
func replayLegacyMigrations(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	entries, err := os.ReadDir(legacyMigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 33 {
		t.Fatalf("%d anciennes migrations, 33 attendues", len(entries))
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(legacyMigrationsDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		version := migrationVersion(entry.Name())
		script := string(content)
		if version == 24 {
			script = legacyLinkTable + script
		}
		if err := db.applyContent(ctx, entry.Name(), version, script); err != nil {
			t.Fatal(err)
		}
	}
	trim, err := os.ReadFile(legacyTrimFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.applyContent(ctx, filepath.Base(legacyTrimFile), 1000, string(trim)); err != nil {
		t.Fatal(err)
	}
	return db
}

// applyLaterMigrations joue les migrations venues après 001.
func applyLaterMigrations(t *testing.T, db *DB) {
	t.Helper()
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); version > 1 {
			if err := db.apply(context.Background(), name, 1000+version); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// applyMigrationsAfter joue les migrations qui suivent la version after :
// une base arrêtée à une migration se lit ensuite par le code d'aujourd'hui.
func applyMigrationsAfter(t *testing.T, db *DB, after int) {
	t.Helper()
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); version > after {
			if err := db.apply(context.Background(), name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// 001_schema.sql donne, colonne par colonne, contrainte par contrainte et
// index par index, le schéma des 33 anciennes migrations suivies de
// l'élagage. On compare ce que SQLite dit du schéma, pas son texte : la
// mise en forme et l'ordre des colonnes changent, le sens non.
func TestSchema_MatchesTheLegacyMigrationsAndTheTrim(t *testing.T) {
	fresh := openTestDB(t)
	legacy := replayLegacy(t)

	want, got := describeSchema(t, legacy), describeSchema(t, fresh)

	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("anciennes migrations seulement : %s", line)
		}
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			t.Errorf("001_schema.sql seulement : %s", line)
		}
	}
	if tables := count(t, fresh, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`); tables != 103 {
		t.Errorf("%d tables, 103 attendues (102 et schema_migrations)", tables)
	}
	versions, err := fresh.AppliedVersions(context.Background())
	if err != nil || !slices.Equal(versions, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 80, 81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95, 96, 97, 100}) {
		t.Fatalf("versions notées : %v %v", versions, err)
	}
}

// Deux branches qui réservent le même numéro ne se heurtent pas dans git
// (les noms diffèrent) : sur une base neuve la seconde échoue, sur une base
// existante elle est sautée sans erreur. Le test le voit avant la fusion.
func TestMigrations_NumbersAreWellFormedAndUnique(t *testing.T) {
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`^(\d{3})_[a-z0-9_]+\.sql$`)
	seen := map[int]string{}
	for _, name := range names {
		if !pattern.MatchString(name) {
			t.Errorf("%s : le nom doit être NNN_sujet.sql", name)
			continue
		}
		version := migrationVersion(name)
		if other, taken := seen[version]; taken {
			t.Errorf("le numéro %03d est pris deux fois : %s et %s", version, other, name)
		}
		seen[version] = name
	}
}

// Une clé étrangère qui vise une colonne qui n'est ni la clé primaire ni une
// clé unique de son parent fait échouer chaque écriture (« foreign key
// mismatch ») ; SQLite ne le dit qu'à l'usage.
func TestSchema_ForeignKeysPointAtKeys(t *testing.T) {
	db := openTestDB(t)
	if violations := count(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); violations != 0 {
		t.Fatalf("%d clés étrangères pendantes sur une base neuve", violations)
	}
	for _, table := range schemaTables(t, db) {
		for _, key := range foreignKeys(t, db, table) {
			parentKeys := uniqueKeys(t, db, key.parent)
			if len(parentKeys) == 0 {
				t.Errorf("%s : le parent %s n'existe pas ou n'a pas de clé", table, key.parent)
				continue
			}
			if !slices.Contains(parentKeys, strings.Join(key.to, ",")) {
				t.Errorf("%s (%s) vise %s (%s), qui n'est pas une clé : %v",
					table, strings.Join(key.from, ","), key.parent, strings.Join(key.to, ","), parentKeys)
			}
		}
	}
}

// waitingTables sont des tables créées avant leur code. Une entrée porte la
// décision validée qui la fonde, datée ; elle sort d'ici avec le ticket qui
// écrit la table (TestSchema_WaitingTablesAreStillUntouched le dit).
var waitingTables = map[string]string{}

// readOnlyTables sont des tables que le store lit encore et n'écrit plus :
// une version d'avant les a écrites, elles restent lisibles une version
// avant leur retrait. Une entrée porte sa raison, datée ;
// TestSchema_ReadOnlyTablesAreReadNeverWritten la tient.
//
// 04/12/2026, décision de Raph : exception admise pour service_updates, car
// T06-23 l'impose (R-D2-8 : la table reste lisible une version). La version
// qui supprime la table retire cette entrée.
var readOnlyTables = map[string]string{
	"service_updates": "R-D2-8, D2 §5, X-14 (T06-23, 03/12/2026) : un seul historique écrit, service_releases ; lisible une version, retirée par un ticket à part",
}

// storeTouches dit si le Go du store lit la table et s'il l'écrit : la
// lecture que fait la garde du schéma mort, et son verdict inverse pour
// waitingTables.
func storeTouches(sources []string, table string) (read, written bool) {
	all := strings.Join(sources, "\n")
	// DELETE FROM efface, il ne lit pas.
	readable := regexp.MustCompile(`(?i)DELETE\s+FROM`).ReplaceAllString(all, "DELETE")
	reads := regexp.MustCompile(`(?i)\b(FROM|JOIN)\s+"?` + table + `\b`)
	writes := regexp.MustCompile(`(?i)\b(INTO|UPDATE)\s+"?` + table + `\b`)
	return reads.MatchString(readable), writes.MatchString(all)
}

// Une exception qui devient fausse doit partir : dès que le store lit ou
// écrit une table de waitingTables, la garde la couvre et l'entrée est de trop.
func TestSchema_WaitingTablesAreStillUntouched(t *testing.T) {
	sources := storeSources(t)
	for table := range waitingTables {
		read, written := storeTouches(sources, table)
		if read || written {
			t.Errorf("table %s : le store la touche (lecture %t, écriture %t), son entrée de waitingTables doit partir", table, read, written)
		}
	}
}

// Une table en lecture seule est lue, et jamais écrite : écrite de nouveau,
// elle sort de readOnlyTables ; plus lue, elle part avec sa migration.
func TestSchema_ReadOnlyTablesAreReadNeverWritten(t *testing.T) {
	sources := storeSources(t)
	for table := range readOnlyTables {
		read, written := storeTouches(sources, table)
		if !read || written {
			t.Errorf("table %s : lecture %t, écriture %t ; une table de readOnlyTables est lue et jamais écrite", table, read, written)
		}
	}
}

// Le garde-fou contre le schéma mort : chaque table est lue et écrite par le
// store, et chaque colonne y est nommée, dans un fichier qui nomme sa table.
// Une table ou une colonne que plus rien ne touche se retire, ou ce test le
// dit.
func TestSchema_EveryTableAndColumnIsUsedByTheStore(t *testing.T) {
	db := openTestDB(t)
	sources := storeSources(t)
	for _, table := range schemaTables(t, db) {
		if table == "schema_migrations" || waitingTables[table] != "" {
			continue
		}
		read, written := storeTouches(sources, table)
		if !read {
			t.Errorf("table %s : aucune lecture dans le store", table)
		}
		if !written && readOnlyTables[table] == "" {
			t.Errorf("table %s : aucune écriture dans le store", table)
		}
		var naming []string
		named := regexp.MustCompile(`\b` + table + `\b`)
		for _, source := range sources {
			if named.MatchString(source) {
				naming = append(naming, source)
			}
		}
		for _, column := range tableColumns(t, db, table) {
			if !regexp.MustCompile(`\b` + column + `\b`).MatchString(strings.Join(naming, "\n")) {
				t.Errorf("colonne %s.%s : nommée nulle part dans le store", table, column)
			}
		}
	}
}

// storeSources rend le Go du store, tests exclus.
func storeSources(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, string(content))
	}
	return sources
}

// describeSchema rend une ligne par fait du schéma, triées : options de
// chaque table, colonnes, contraintes CHECK, clés étrangères, index (ceux
// des contraintes UNIQUE et PRIMARY KEY compris), déclencheurs et vues.
func describeSchema(t *testing.T, db *DB) []string {
	t.Helper()
	var lines []string
	for _, table := range schemaTables(t, db) {
		if table == "schema_migrations" {
			continue
		}
		lines = append(lines, describeTable(t, db, table)...)
	}
	rows, err := db.sql.Query(`SELECT type, name, tbl_name, sql FROM sqlite_master WHERE type IN ('trigger', 'view')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name, table, body string
		if err := rows.Scan(&kind, &name, &table, &body); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("%s %s on %s: %s", kind, name, table, normalizeSQL(body)))
	}
	slices.Sort(lines)
	return lines
}

func describeTable(t *testing.T, db *DB, table string) []string {
	t.Helper()
	definition := stripComments(text(t, db, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table))
	upper := strings.ToUpper(definition)
	lines := []string{fmt.Sprintf("table %s without_rowid=%t autoincrement=%t",
		table, strings.Contains(upper, "WITHOUT ROWID"), strings.Contains(upper, "AUTOINCREMENT"))}

	columns, err := db.sql.Query(`SELECT name, type, "notnull", COALESCE(dflt_value, 'NULL'), pk FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	for columns.Next() {
		var name, kind, defaultValue string
		var notNull, primaryKey int
		if err := columns.Scan(&name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("column %s.%s %s notnull=%d default=%s pk=%d",
			table, name, strings.ToUpper(kind), notNull, defaultValue, primaryKey))
	}
	columns.Close()

	for _, check := range tableChecks(definition) {
		lines = append(lines, fmt.Sprintf("check %s %s", table, check))
	}
	for _, key := range foreignKeys(t, db, table) {
		lines = append(lines, fmt.Sprintf("fk %s (%s) -> %s (%s) update=%s delete=%s match=%s",
			table, strings.Join(key.from, ","), key.parent, strings.Join(key.to, ","), key.onUpdate, key.onDelete, key.match))
	}
	for _, index := range tableIndexes(t, db, table) {
		lines = append(lines, fmt.Sprintf("index %s %s unique=%d (%s)%s",
			table, index.key, index.unique, strings.Join(index.columns, ", "), index.where))
	}
	return lines
}

func schemaTables(t *testing.T, db *DB) []string {
	t.Helper()
	rows, err := db.sql.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	return tables
}

func tableColumns(t *testing.T, db *DB, table string) []string {
	t.Helper()
	rows, err := db.sql.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	return columns
}

type foreignKey struct {
	parent                    string
	from, to                  []string
	onUpdate, onDelete, match string
}

// foreignKeys regroupe les colonnes de chaque clé étrangère, une clé
// composée tenant sur plusieurs lignes du pragma. Le parent est rendu sans
// guillemets : une table reconstruite peut l'avoir écrit entre guillemets.
func foreignKeys(t *testing.T, db *DB, table string) []foreignKey {
	t.Helper()
	rows, err := db.sql.Query(`SELECT id, "table", "from", COALESCE("to", ''), on_update, on_delete, "match"
		FROM pragma_foreign_key_list(?) ORDER BY id, seq`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var keys []foreignKey
	last := -1
	for rows.Next() {
		var id int
		var parent, from, to, onUpdate, onDelete, match string
		if err := rows.Scan(&id, &parent, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			t.Fatal(err)
		}
		if id != last {
			keys = append(keys, foreignKey{parent: strings.Trim(parent, `"`), onUpdate: onUpdate, onDelete: onDelete, match: match})
			last = id
		}
		current := &keys[len(keys)-1]
		current.from = append(current.from, from)
		current.to = append(current.to, to)
	}
	return keys
}

type tableIndex struct {
	// Le nom d'un index déclaré ; « pk » ou « u » pour celui d'une
	// contrainte, dont SQLite tire le nom de la table.
	key     string
	unique  int
	columns []string
	where   string
}

func tableIndexes(t *testing.T, db *DB, table string) []tableIndex {
	t.Helper()
	rows, err := db.sql.Query(`SELECT name, "unique", origin, partial FROM pragma_index_list(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	type listed struct {
		name, origin    string
		unique, partial int
	}
	var all []listed
	for rows.Next() {
		var entry listed
		if err := rows.Scan(&entry.name, &entry.unique, &entry.origin, &entry.partial); err != nil {
			t.Fatal(err)
		}
		all = append(all, entry)
	}
	rows.Close()
	var indexes []tableIndex
	for _, entry := range all {
		index := tableIndex{key: entry.name, unique: entry.unique, columns: indexColumns(t, db, entry.name)}
		if entry.origin != "c" {
			index.key = entry.origin
		}
		if entry.partial == 1 {
			definition := normalizeSQL(text(t, db, `SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?`, entry.name))
			_, condition, _ := strings.Cut(definition, " WHERE ")
			index.where = " WHERE " + condition
		}
		indexes = append(indexes, index)
	}
	return indexes
}

func indexColumns(t *testing.T, db *DB, index string) []string {
	t.Helper()
	rows, err := db.sql.Query(`SELECT COALESCE(name, '<expression>'), "desc", coll FROM pragma_index_xinfo(?) WHERE key = 1 ORDER BY seqno`, index)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name, collation string
		var descending int
		if err := rows.Scan(&name, &descending, &collation); err != nil {
			t.Fatal(err)
		}
		column := name
		if descending == 1 {
			column += " DESC"
		}
		if collation != "BINARY" {
			column += " COLLATE " + collation
		}
		columns = append(columns, column)
	}
	return columns
}

// uniqueKeys rend les clés d'une table, colonnes jointes par des virgules :
// sa clé primaire et ses index uniques complets. Une table sans clé primaire
// déclarée a son rowid, que rien ici ne vise.
func uniqueKeys(t *testing.T, db *DB, table string) []string {
	t.Helper()
	var keys []string
	var primary []string
	rows, err := db.sql.Query(`SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk`, table)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		primary = append(primary, name)
	}
	rows.Close()
	if len(primary) > 0 {
		keys = append(keys, strings.Join(primary, ","))
	}
	for _, index := range tableIndexes(t, db, table) {
		if index.unique == 1 && index.where == "" {
			keys = append(keys, strings.Join(index.columns, ","))
		}
	}
	return keys
}

var (
	sqlComment = regexp.MustCompile(`--[^\n]*`)
	checkWord  = regexp.MustCompile(`(?i)\bCHECK\s*\(`)
)

func stripComments(definition string) string {
	return sqlComment.ReplaceAllString(definition, "")
}

// normalizeSQL efface ce que la mise en forme change : commentaires, blancs,
// guillemets d'identifiant.
func normalizeSQL(definition string) string {
	flat := strings.Join(strings.Fields(stripComments(definition)), " ")
	flat = strings.ReplaceAll(flat, `"`, "")
	flat = strings.ReplaceAll(flat, "( ", "(")
	return strings.ReplaceAll(flat, " )", ")")
}

// tableChecks rend les expressions CHECK d'une définition de table, chacune
// avec ses parenthèses, triées.
func tableChecks(definition string) []string {
	var checks []string
	for _, at := range checkWord.FindAllStringIndex(definition, -1) {
		open := at[1] - 1
		depth := 0
		for end := open; end < len(definition); end++ {
			switch definition[end] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				checks = append(checks, normalizeSQL(definition[open:end+1]))
				break
			}
		}
	}
	slices.Sort(checks)
	return checks
}
