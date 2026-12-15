package controller

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type pelicanTarget struct {
	Group string `json:"group"`
	Model string `json:"model"`
	Mode  string `json:"mode"`
}

type pelicanRow struct {
	pelicanTarget
	pelicanSample
	Verdict  string         `json:"verdict"`
	Baseline *float64       `json:"baseline,omitempty"`
	ArtAt    int64          `json:"art_at,omitempty"`
	Stale    bool           `json:"stale"`
	History  []pelicanPoint `json:"history"`
}

// Only finished, scorable drawings enter a baseline. A timeout or rejection
// interrupts the consecutive-drop signal even when older scores are available.
func pelicanMedian(points []pelicanPoint) *float64 {
	scores := make([]int, 0, 5)
	for _, p := range points {
		if p.Status == "complete" && p.Score != nil {
			scores = append(scores, *p.Score)
			if len(scores) == 5 {
				break
			}
		}
	}
	if len(scores) < 3 {
		return nil
	}
	slices.Sort(scores)
	return new(float64(scores[(len(scores)-1)/2]+scores[len(scores)/2]) / 2)
}

func (row *pelicanRow) evaluate(now int64, schedule pelicanSchedule) {
	row.Verdict = "unknown"
	if row.Status == "queued" || row.Status == "running" {
		return
	}
	maxAge := int64(24 * 3600)
	if schedule.Enabled && schedule.Group == row.Group && schedule.Mode == row.Mode && slices.Contains(schedule.Models, row.Model) {
		maxAge = int64(schedule.IntervalMinutes) * 120
	}
	row.Stale = row.CheckedAt <= 0 || now-row.CheckedAt > maxAge
	if row.Stale || row.Status != "complete" || row.Score == nil || len(row.History) == 0 {
		return
	}
	row.Baseline = pelicanMedian(row.History[1:])
	if row.Baseline == nil {
		row.Verdict = "baseline"
		return
	}
	row.Verdict = "stable"
	if *row.Baseline-float64(*row.Score) < 2 {
		return
	}
	row.Verdict = "watch"
	previous := row.History[1]
	if previous.Status != "complete" || previous.Score == nil || row.CheckedAt-previous.CheckedAt > maxAge {
		return
	}
	if baseline := pelicanMedian(row.History[2:]); baseline != nil && *baseline-float64(*previous.Score) >= 2 {
		row.Verdict = "suspect"
	}
}

// The returned slice is immutable. Permissions are checked on every request,
// after loading the shared snapshot, including requests for an individual SVG.
var pelicanSnapshot struct {
	sync.Mutex
	expires time.Time
	rows    []pelicanRow
}

func clearPelicanSnapshot() {
	pelicanSnapshot.Lock()
	defer pelicanSnapshot.Unlock()
	pelicanSnapshot.expires = time.Time{}
}

func pelicanRows() ([]pelicanRow, error) {
	pelicanSnapshot.Lock()
	defer pelicanSnapshot.Unlock()
	now := time.Now()
	if now.Before(pelicanSnapshot.expires) {
		return pelicanSnapshot.rows, nil
	}
	rows := make([]pelicanRow, 0)
	indices := make(map[pelicanTarget]int)
	for offset := 0; offset < pelicanScanTasks; offset += pelicanPageSize {
		tasks, err := model.ListPelicanTaskSnapshots(offset, pelicanPageSize)
		if err != nil {
			return nil, err
		}
		for _, task := range tasks {
			active := task.Status == model.SystemTaskStatusRunning || task.Status == model.SystemTaskStatusPending
			var run pelicanPayload
			var state []pelicanSample
			if task.DecodePayload(&run) != nil || !run.valid() || task.DecodeState(&state) != nil {
				continue
			}
			for i, name := range run.Models {
				sample := pelicanSample{pelicanPoint: pelicanPoint{Status: "queued"}}
				if i < len(state) {
					sample = state[i]
				}
				inFlight := sample.Status == "queued" || sample.Status == "running"
				if inFlight && !active {
					sample.Status, sample.CheckedAt = "failed", task.UpdatedAt
					inFlight = false
				}
				target := pelicanTarget{Group: run.Group, Model: name, Mode: run.Mode}
				idx, found := indices[target]
				if !found {
					idx = len(rows)
					indices[target] = idx
					rows = append(rows, pelicanRow{pelicanTarget: target, pelicanSample: sample, History: []pelicanPoint{}})
					rows[idx].ArtID = ""
				}
				row := &rows[idx]
				if !inFlight && len(row.History) < pelicanRetention {
					row.History = append(row.History, sample.pelicanPoint)
				}
				if row.ArtID == "" && sample.Status == "complete" && len(sample.ArtID) == 64 {
					if _, err := os.Stat(filepath.Join(pelicanArtDir(), sample.ArtID+".svg")); err == nil {
						row.ArtID, row.ArtAt = sample.ArtID, sample.CheckedAt
					}
				}
			}
		}
		if len(tasks) < pelicanPageSize {
			break
		}
	}
	schedule := currentPelicanSchedule()
	for i := range rows {
		rows[i].evaluate(now.Unix(), schedule)
	}
	pelicanSnapshot.rows = rows
	pelicanSnapshot.expires = now.Add(2 * time.Second)
	return rows, nil
}

func visiblePelicanRows(c *gin.Context) ([]pelicanRow, error) {
	rows, err := pelicanRows()
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	var groups []string
	if c.GetInt("role") != common.RoleRootUser || c.GetBool("use_access_token") {
		group := c.GetString("user_group")
		if group == "" {
			group = "default"
		}
		allowed := service.GetUserUsableGroups(group)
		groups = []string{}
		for _, row := range rows {
			if _, ok := allowed[row.Group]; ok {
				groups = append(groups, row.Group)
				delete(allowed, row.Group)
			}
		}
	}
	models, err := model.PelicanModels(groups)
	if err != nil {
		return nil, err
	}
	visible := make([]pelicanRow, 0, len(rows))
	for _, row := range rows {
		if _, found := slices.BinarySearch(models[row.Group], row.Model); found {
			visible = append(visible, row)
		}
	}
	return visible, nil
}

func GetPelicanChecks(c *gin.Context) {
	rows, err := visiblePelicanRows(c)
	if err != nil {
		common.ApiErrorT(c, "Failed to load")
		return
	}
	running := slices.ContainsFunc(rows, func(row pelicanRow) bool {
		return row.Status == "queued" || row.Status == "running"
	})
	common.ApiSuccess(c, gin.H{"rows": rows, "running": running})
}

func GetPelicanArt(c *gin.Context) {
	rows, err := visiblePelicanRows(c)
	if err != nil {
		common.ApiErrorT(c, "Failed to load")
		return
	}
	target := pelicanTarget{Group: c.Query("group"), Model: c.Query("model"), Mode: c.Query("mode")}
	for _, row := range rows {
		if row.pelicanTarget == target && row.ArtID != "" && row.ArtID == c.Param("id") {
			if svg, err := readPelicanArt(row.ArtID); err == nil {
				common.ApiSuccess(c, gin.H{"svg": svg})
				return
			}
			break
		}
	}
	common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("No data available"))
}
