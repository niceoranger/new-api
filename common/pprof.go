package common

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/cpu"
)

// cpuProfileThreshold is the CPU usage, in percent, above which a profile is written.
const cpuProfileThreshold = 80.0

// cpuProfileDuration is how long each CPU profile records.
const cpuProfileDuration = 10 * time.Second

const maxRetainedCPUProfiles = 10

// Monitor 定时监控cpu使用率，超过阈值输出pprof文件
func Monitor() {
	for {
		percent, err := cpu.Percent(time.Second, false)
		// Sampling can fail in a constrained container; the next round retries.
		if err == nil && len(percent) > 0 && percent[0] > cpuProfileThreshold {
			fmt.Println(LogText("cpu usage too high"))
			if profileErr := writeCPUProfile(time.Now()); profileErr != nil {
				SysLog(LogText("failed to write a CPU profile: %s", profileErr.Error()))
			}
		}
		time.Sleep(30 * time.Second)
	}
}

// writeCPUProfile records one CPU profile under the log directory, the one
// place a deployment is expected to keep writable.
func writeCPUProfile(now time.Time) error {
	dir := filepath.Join(*LogDir, "pprof")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, fmt.Sprintf("cpu-%s.pprof", now.Format("20060102150405"))))
	if err != nil {
		return err
	}
	defer f.Close()
	if err := pprof.StartCPUProfile(f); err != nil {
		return err
	}
	time.Sleep(cpuProfileDuration)
	pprof.StopCPUProfile()
	pruneCPUProfiles(dir, maxRetainedCPUProfiles)
	return nil
}

func pruneCPUProfiles(dir string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var profiles []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, "cpu-") && strings.HasSuffix(name, ".pprof") {
			profiles = append(profiles, name)
		}
	}
	if len(profiles) <= keep {
		return
	}
	slices.Sort(profiles)
	for _, old := range profiles[:len(profiles)-keep] {
		_ = os.Remove(filepath.Join(dir, old))
	}
}
