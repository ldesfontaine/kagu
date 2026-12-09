package fsx

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MountInfoPath est la table des montages du processus.
const MountInfoPath = "/proc/self/mountinfo"

const (
	// Une table des montages pèse quelques Kio ; au-delà de la borne, elle est
	// jugée illisible plutôt que lue en entier.
	maxMountBytes = 4 << 20
	maxMountLine  = 1 << 20
)

// Mount est une ligne de mountinfo : où c'est monté, et le type du système de
// fichiers.
type Mount struct {
	Point          string
	FilesystemType string
}

// ReadMounts lit une table au format de mountinfo. Une ligne mal formée est
// sautée : elle ne désigne aucun montage.
func ReadMounts(table io.Reader) ([]Mount, error) {
	content, err := ReadLimited(table, maxMountBytes)
	if err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64<<10), maxMountLine)
	var mounts []Mount
	for scanner.Scan() {
		before, after, found := strings.Cut(scanner.Text(), " - ")
		if !found {
			continue
		}
		fields := strings.Fields(before)
		filesystem := strings.Fields(after)
		if len(fields) < 5 || len(filesystem) < 1 {
			continue
		}
		mounts = append(mounts, Mount{Point: UnescapeMountField(fields[4]), FilesystemType: filesystem[0]})
	}
	return mounts, scanner.Err()
}

// UnescapeMountField défait l'échappement octal du noyau (\040 pour une espace)
// d'un champ de /proc/mounts ou de mountinfo.
func UnescapeMountField(field string) string {
	if !strings.Contains(field, `\`) {
		return field
	}
	var out strings.Builder
	for i := 0; i < len(field); i++ {
		if field[i] == '\\' && i+4 <= len(field) {
			if code, err := strconv.ParseUint(field[i+1:i+4], 8, 8); err == nil {
				out.WriteByte(byte(code))
				i += 3
				continue
			}
		}
		out.WriteByte(field[i])
	}
	return out.String()
}

// MountPointsAtOrBelow rend, dans la table de mountinfo, les points de montage
// qui sont le dossier lui-même ou dessous : ce qu'un effacement ou un
// déplacement du dossier traverserait. Lire la table évite de comparer des
// st_dev en marchant le dossier : plus lent, et un bind du même disque passerait.
func MountPointsAtOrBelow(table io.Reader, folder string) ([]string, error) {
	mounts, err := ReadMounts(table)
	if err != nil {
		return nil, err
	}
	folder = filepath.Clean(folder)
	withSlash := strings.TrimSuffix(folder, "/") + "/"
	var points []string
	for _, mount := range mounts {
		if mount.Point == folder || strings.HasPrefix(mount.Point, withSlash) {
			points = append(points, mount.Point)
		}
	}
	return points, nil
}

// CurrentMountPointsAtOrBelow lit la table du processus pour un dossier (liens déjà
// résolus par l'appelant).
func CurrentMountPointsAtOrBelow(folder string) ([]string, error) {
	table, err := os.Open(MountInfoPath)
	if err != nil {
		return nil, err
	}
	defer table.Close()
	return MountPointsAtOrBelow(table, folder)
}
