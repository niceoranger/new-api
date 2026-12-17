package dataplane

import (
	"flag"
	"fmt"
	"io"
	"time"
)

// RunAdminCLI is the operator entry point for a data node's local store. It
// only touches the local SQLite file and never sends a network request.
func RunAdminCLI(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("data-node-admin", flag.ContinueOnError)
	fs.SetOutput(out)
	storePath := fs.String("store", "", "path to the data node billing store")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *storePath == "" {
		fmt.Fprintln(out, "usage: data-node-admin -store <path> <status|list-unresolved|requeue-dead>")
		return 2
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fmt.Fprintln(out, "usage: data-node-admin -store <path> <status|list-unresolved|requeue-dead>")
		return 2
	}
	store, err := OpenStore(*storePath)
	if err != nil {
		fmt.Fprintf(out, "open store: %v\n", err)
		return 1
	}
	defer func() { _ = store.Close() }()
	switch rest[0] {
	case "status":
		events, err := store.Events()
		if err != nil {
			fmt.Fprintf(out, "read outbox: %v\n", err)
			return 1
		}
		counts := map[string]int{}
		for _, event := range events {
			counts[event.State]++
		}
		unresolved, err := store.UnresolvedReservations()
		if err != nil {
			fmt.Fprintf(out, "read executions: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "events pending=%d acked=%d dead=%d unresolved_reservations=%d\n",
			counts[OutboxPending], counts[OutboxAcked], counts[OutboxDead], len(unresolved))
	case "list-unresolved":
		unresolved, err := store.UnresolvedReservations()
		if err != nil {
			fmt.Fprintf(out, "read executions: %v\n", err)
			return 1
		}
		for _, execution := range unresolved {
			fmt.Fprintf(out, "request_id=%s state=%s reserved_quota=%d created_at=%d\n",
				execution.RequestID, execution.State, execution.ReservedQuota, execution.CreatedAt)
		}
	case "requeue-dead":
		requeued, err := store.RequeueDeadEvents(time.Now().Unix())
		if err != nil {
			fmt.Fprintf(out, "requeue dead events: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "requeued=%d\n", requeued)
	default:
		fmt.Fprintf(out, "unknown command %q\n", rest[0])
		return 2
	}
	return 0
}
