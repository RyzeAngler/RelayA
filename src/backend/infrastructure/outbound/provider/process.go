package provider

import (
	"errors"
	"os/exec"

	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
)

// processTree keeps cancellation ownership local to the provider runner.
type processTree = proctree.Tree

func newProcessTree(command *exec.Cmd) (processTree, error) { return proctree.New(command) }
func isProcessGone(err error) bool                          { return proctree.IsProcessGone(err) }
func processAlive(pid int) (bool, error)                    { return proctree.Alive(pid) }

func attachStartedProcess(command *exec.Cmd, tree processTree) error {
	if err := tree.Attach(command); err != nil {
		// Assignment failed, so the tree may not own this process. Kill the
		// process directly before Wait instead of relying on the unattached tree.
		return errors.Join(err, command.Process.Kill(), command.Wait(), tree.Close())
	}
	return nil
}
