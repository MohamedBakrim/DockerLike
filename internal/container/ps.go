package container

import (
	"fmt"
	"os"
	"text/tabwriter"
)

func Ps() error {
	states, err := ListStates()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tPID\tSTATUS\tCOMMAND")
	for _, s := range states {
		status := "stopped"
		if IsAlive(s.PID) {
			status = "running"
		}
		cmd := ""
		if len(s.Command) > 0 {
			cmd = s.Command[0]
		}
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\n", s.ID, s.PID, status, cmd)
	}
	return w.Flush()
}
