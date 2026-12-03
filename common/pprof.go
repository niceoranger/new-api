package common

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"time"

	"github.com/shirou/gopsutil/cpu"
)

// cpuProfileThreshold is the CPU usage, in percent, above which a profile is written.
const cpuProfileThreshold = 80.0

// cpuProfileDuration is how long each CPU profile records.
const cpuProfileDuration = 10 * time.Second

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
	if err := os.MkdirAll(dir, os.ModePerm); err != nil {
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
	return nil
}
