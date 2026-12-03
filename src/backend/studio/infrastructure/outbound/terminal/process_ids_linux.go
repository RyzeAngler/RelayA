package terminal

import (
	"os"
	"strconv"
)

func processIDs() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	processes := make([]int, 0, len(entries))
	for _, entry := range entries {
		if processID, err := strconv.Atoi(entry.Name()); entry.IsDir() && err == nil && processID > 0 {
			processes = append(processes, processID)
		}
	}
	return processes, nil
}
