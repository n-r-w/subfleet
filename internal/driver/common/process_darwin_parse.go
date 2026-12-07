//go:build darwin || !integration

package common

import (
	"slices"
	"strconv"
	"strings"
)

// parseDarwinPSOutput decodes `/bin/ps -ax -u <uid> -eww -o pid=,ppid=,pgid=,command=` lines.
func parseDarwinPSOutput(output, marker string) []processInfo {
	var procs []processInfo
	for line := range strings.SplitSeq(output, "\n") {
		fields := strings.Fields(line)
		const headerFields = 3
		if len(fields) < headerFields {
			continue
		}
		pid, pidErr := strconv.Atoi(fields[0])
		ppid, ppidErr := strconv.Atoi(fields[1])
		pgid, pgidErr := strconv.Atoi(fields[2])
		if pidErr != nil || ppidErr != nil || pgidErr != nil || pid <= 1 {
			continue
		}
		matched := marker != "" && slices.Contains(fields[headerFields:], marker)
		procs = append(procs, processInfo{
			pid:     pid,
			ppid:    ppid,
			pgid:    pgid,
			matched: matched,
			zombie:  false,
		})
	}
	return procs
}
