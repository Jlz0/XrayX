// Package serverstatus generate the server system status
package serverstatus

import (
	"errors"
	"os"
	"runtime"
	"strings"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
)

// GetSystemInfo get the system info of a given periodic
//
// Every subsystem is queried independently: an unavailable metric (missing
// /proc inside a container, unsupported Windows counter, ...) degrades to 0 and
// is reported in the returned error instead of aborting the whole call.
func GetSystemInfo() (Cpu float64, Mem float64, Disk float64, Uptime uint64, err error) {
	problems := make([]string, 0, 4)

	cpuPercent, cpuErr := cpu.Percent(0, false)
	switch {
	case cpuErr != nil:
		problems = append(problems, "get cpu usage failed: "+cpuErr.Error())
	case len(cpuPercent) == 0:
		problems = append(problems, "get cpu usage failed: empty result")
	default:
		Cpu = clampPercent(cpuPercent[0])
	}

	memUsage, memErr := mem.VirtualMemory()
	if memErr != nil {
		problems = append(problems, "get mem usage failed: "+memErr.Error())
	} else if memUsage != nil {
		Mem = clampPercent(memUsage.UsedPercent)
	}

	diskUsage, diskErr := disk.Usage(diskRoot())
	if diskErr != nil {
		problems = append(problems, "get disk usage failed: "+diskErr.Error())
	} else if diskUsage != nil {
		Disk = clampPercent(diskUsage.UsedPercent)
	}

	uptime, uptimeErr := host.Uptime()
	if uptimeErr != nil {
		problems = append(problems, "get uptime failed: "+uptimeErr.Error())
	} else {
		Uptime = uptime
	}

	if len(problems) > 0 {
		// errors.New avoids the non-constant format string that fmt.Errorf flags.
		err = errors.New(strings.Join(problems, "; "))
	}

	return Cpu, Mem, Disk, Uptime, err
}

// diskRoot returns the path used to measure the disk usage. On Windows "/" is
// not a valid volume, so the system drive is used instead.
func diskRoot() string {
	if runtime.GOOS == "windows" {
		if drive := os.Getenv("SystemDrive"); drive != "" {
			return drive + `\`
		}
		return `C:\`
	}
	return "/"
}

// clampPercent keeps a usage percentage inside [0, 100] and maps NaN to 0.
func clampPercent(v float64) float64 {
	if v != v { // NaN
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
