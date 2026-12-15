package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/pelican"
)

// Art is larger than a system task's portable TEXT column. Use a private
// directory on the data volume, shared by the serving nodes in a cluster.
func pelicanArtDir() string {
	return common.GetEnvOrDefaultString("PELICAN_ART_DIR", "data/pelican")
}

func pelicanArtID(svg string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(svg)))
}

func storePelicanArt(svg string) (string, error) {
	dir := pelicanArtDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	id := pelicanArtID(svg)
	temp := id + ".tmp"
	if err := root.WriteFile(temp, []byte(svg), 0600); err != nil {
		return "", err
	}
	defer root.Remove(temp)
	if err := root.Rename(temp, id+".svg"); err != nil {
		return "", err
	}

	// Keep the most recent 8 MiB, but never evict a preview that a retained
	// check still points to. Only files named by this store are eligible.
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		common.SysError(common.LogText("failed to scan pelican previews: %v", err))
		return id, nil
	}
	var files []fs.FileInfo
	var total int64
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".svg")
		if !ok || len(name) != 64 || !entry.Type().IsRegular() {
			continue
		}
		if _, err := hex.DecodeString(name); err != nil {
			continue
		}
		file, err := entry.Info()
		if err != nil {
			continue
		}
		total += file.Size()
		if name != id {
			files = append(files, file)
		}
	}
	if total <= 8<<20 {
		return id, nil
	}
	referenced := map[string]bool{}
	for offset := 0; offset < pelicanScanTasks; offset += pelicanPageSize {
		tasks, err := model.ListPelicanTaskSnapshots(offset, pelicanPageSize)
		if err != nil {
			common.SysError(common.LogText("failed to read pelican preview references: %v", err))
			return id, nil
		}
		for _, task := range tasks {
			var states []struct {
				ArtID string `json:"art_id"`
			}
			if task.DecodeState(&states) != nil {
				continue
			}
			for _, sample := range states {
				if len(sample.ArtID) == 64 {
					referenced[sample.ArtID] = true
				}
			}
		}
		if len(tasks) < pelicanPageSize {
			break
		}
	}
	unreferenced := files[:0]
	for _, file := range files {
		if name, _ := strings.CutSuffix(file.Name(), ".svg"); !referenced[name] {
			unreferenced = append(unreferenced, file)
		}
	}
	slices.SortFunc(unreferenced, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, file := range unreferenced {
		if total <= 8<<20 {
			break
		}
		if err := root.Remove(file.Name()); err != nil {
			common.SysError(common.LogText("failed to remove old pelican preview: %v", err))
			break
		}
		total -= file.Size()
	}
	return id, nil
}

// Only a digest from an authorized check is used as a file name. Verify
// the bytes again so a file replaced on disk cannot become a new preview.
func readPelicanArt(id string) (string, error) {
	if _, err := hex.DecodeString(id); len(id) != 64 || err != nil {
		return "", fs.ErrNotExist
	}
	file, err := os.OpenInRoot(pelicanArtDir(), id+".svg")
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, pelican.MaxSVGBytes+1))
	if err != nil || len(data) > pelican.MaxSVGBytes || id != pelicanArtID(string(data)) {
		return "", fs.ErrInvalid
	}
	return string(data), nil
}
