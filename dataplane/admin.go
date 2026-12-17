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
		fmt.Fprintln(out, "usage: data-node-admin -store <path> <status|list-unresolved|list-dead|requeue-dead|prune|resolve-unresolved|export>")
		return 2
	}
	rest := fs.Args()
	if len(rest) < 1 {
		fmt.Fprintln(out, "usage: data-node-admin -store <path> <status|list-unresolved|list-dead|requeue-dead|prune|resolve-unresolved|export>")
		return 2
	}
	store, err := OpenStore(*storePath)
	if err != nil {
		fmt.Fprintf(out, "open store: %v\n", err)
		return 1
	}
	defer func() { _ = store.Close() }()
	cmd, cmdArgs := rest[0], rest[1:]
	switch cmd {
	case "status":
		if len(cmdArgs) != 0 {
			fmt.Fprintln(out, "usage: data-node-admin -store <path> status")
			return 2
		}
		stats, err := store.Stats()
		if err != nil {
			fmt.Fprintf(out, "read stats: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "events pending=%d acked=%d dead=%d unresolved_reservations=%d\n",
			stats.Pending, stats.Acked, stats.Dead, stats.Unresolved)
	case "list-unresolved":
		if len(cmdArgs) != 0 {
			fmt.Fprintln(out, "usage: data-node-admin -store <path> list-unresolved")
			return 2
		}
		unresolved, err := store.UnresolvedReservations()
		if err != nil {
			fmt.Fprintf(out, "read executions: %v\n", err)
			return 1
		}
		for _, execution := range unresolved {
			fmt.Fprintf(out, "request_id=%s state=%s reserved_quota=%d created_at=%d\n",
				execution.RequestID, execution.State, execution.ReservedQuota, execution.CreatedAt)
		}
	case "list-dead":
		sub := flag.NewFlagSet("list-dead", flag.ContinueOnError)
		sub.SetOutput(out)
		limit := sub.Int("limit", 100, "maximum dead events to print")
		if err := sub.Parse(cmdArgs); err != nil || sub.NArg() != 0 {
			return 2
		}
		dead, err := store.DeadEvents(*limit)
		if err != nil {
			fmt.Fprintf(out, "read dead events: %v\n", err)
			return 1
		}
		for _, event := range dead {
			fmt.Fprintf(out, "id=%d request_id=%s kind=%s actual_quota=%d attempts=%d updated_at=%d last_error=%q\n",
				event.Id, event.RequestID, event.Kind, event.ActualQuota, event.Attempts, event.UpdatedAt, event.LastError)
		}
	case "requeue-dead":
		if len(cmdArgs) != 0 {
			fmt.Fprintln(out, "usage: data-node-admin -store <path> requeue-dead")
			return 2
		}
		requeued, err := store.RequeueDeadEvents(time.Now().Unix())
		if err != nil {
			fmt.Fprintf(out, "requeue dead events: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "requeued=%d\n", requeued)
	case "prune":
		sub := flag.NewFlagSet("prune", flag.ContinueOnError)
		sub.SetOutput(out)
		days := sub.Int("days", 30, "delete terminal records older than this many days")
		if err := sub.Parse(cmdArgs); err != nil || sub.NArg() != 0 || *days < 1 || *days > 3650 {
			return 2
		}
		cutoff := time.Now().AddDate(0, 0, -*days).Unix()
		eventsDeleted, executionsDeleted, err := store.PruneTerminal(cutoff)
		if err != nil {
			fmt.Fprintf(out, "prune store: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "pruned_events=%d pruned_executions=%d\n", eventsDeleted, executionsDeleted)
	case "resolve-unresolved":
		sub := flag.NewFlagSet("resolve-unresolved", flag.ContinueOnError)
		sub.SetOutput(out)
		requestID := sub.String("request-id", "", "reservation request_id to resolve")
		action := sub.String("action", "", "settle or release")
		actualQuota := sub.Int64("actual-quota", 0, "actual quota when action=settle")
		channelID := sub.Int("channel-id", 0, "optional channel id when action=settle")
		reason := sub.String("reason", "manual operator release", "release reason when action=release")
		if err := sub.Parse(cmdArgs); err != nil || sub.NArg() != 0 || *requestID == "" {
			return 2
		}
		now := time.Now().Unix()
		switch *action {
		case "settle":
			quota := *actualQuota
			if err := store.EnqueueOutcome([]string{*requestID}, &quota, *channelID, "", now); err != nil {
				fmt.Fprintf(out, "resolve reservation: %v\n", err)
				return 1
			}
			fmt.Fprintf(out, "resolved request_id=%s action=settle actual_quota=%d\n", *requestID, quota)
		case "release":
			if err := store.EnqueueOutcome([]string{*requestID}, nil, 0, *reason, now); err != nil {
				fmt.Fprintf(out, "resolve reservation: %v\n", err)
				return 1
			}
			fmt.Fprintf(out, "resolved request_id=%s action=release\n", *requestID)
		default:
			fmt.Fprintln(out, "action must be settle or release")
			return 2
		}
	case "export":
		if len(cmdArgs) != 0 {
			fmt.Fprintln(out, "usage: data-node-admin -store <path> export")
			return 2
		}
		if err := store.ExportJSONL(out); err != nil {
			fmt.Fprintf(out, "export store: %v\n", err)
			return 1
		}
	default:
		fmt.Fprintf(out, "unknown command %q\n", cmd)
		return 2
	}
	return 0
}
