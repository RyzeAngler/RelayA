package terminal

import "golang.org/x/sys/unix"

func processIDs() ([]int, error) {
	entries, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	processes := make([]int, 0, len(entries))
	for _, entry := range entries {
		if entry.Proc.P_pid > 0 {
			processes = append(processes, int(entry.Proc.P_pid))
		}
	}
	return processes, nil
}
