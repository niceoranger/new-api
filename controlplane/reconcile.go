package controlplane

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
)

// RunReconcileCLI compares a JSONL export produced by `data-node-admin export`
// against control-plane reservations for a single data node. It exits 0 when
// clean, 3 when discrepancies are found, 2 on usage errors, and 1 on I/O or DB errors.
func RunReconcileCLI(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("data-node-reconcile", flag.ContinueOnError)
	fs.SetOutput(out)
	nodeID := fs.String("node", "", "data node id to reconcile")
	inputPath := fs.String("input", "", "path to JSONL export produced by data-node-admin export")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *inputPath == "" {
		fmt.Fprintln(out, "usage: data-node-reconcile -node <node-id> -input <export.jsonl>")
		return 2
	}
	if err := nodebilling.ValidateNodeID(*nodeID); err != nil {
		fmt.Fprintf(out, "invalid node id: %v\n", err)
		return 2
	}
	file, err := os.Open(*inputPath)
	if err != nil {
		fmt.Fprintf(out, "open input: %v\n", err)
		return 1
	}
	defer file.Close()
	discrepancies, err := ReconcileReader(*nodeID, file, out)
	if err != nil {
		fmt.Fprintf(out, "reconcile failed: %v\n", err)
		return 1
	}
	if discrepancies > 0 {
		return 3
	}
	return 0
}

// ReconcileReader reads sanitized ReconcileRecord JSONL lines and compares them
// with model.DB's data_node_reservations table for nodeID.
func ReconcileReader(nodeID string, r io.Reader, out io.Writer) (int, error) {
	if err := nodebilling.ValidateNodeID(nodeID); err != nil {
		return 0, err
	}
	if model.DB == nil {
		return 0, fmt.Errorf("control-plane database is not initialized")
	}
	executions := make(map[string]nodebilling.ReconcileRecord)
	outbox := make(map[string]nodebilling.ReconcileRecord)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec nodebilling.ReconcileRecord
		if err := common.Unmarshal(line, &rec); err != nil {
			return 0, fmt.Errorf("line %d: %w", lineNum, err)
		}
		if rec.NodeID != "" && rec.NodeID != nodeID {
			return 0, fmt.Errorf("line %d: record belongs to node %q, expected %q", lineNum, rec.NodeID, nodeID)
		}
		switch rec.RecordType {
		case "execution":
			executions[rec.RequestID] = rec
		case "outbox":
			outbox[rec.RequestID] = rec
		default:
			return 0, fmt.Errorf("line %d: unknown record_type %q", lineNum, rec.RecordType)
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}

	reqIDSet := make(map[string]struct{}, len(executions)+len(outbox))
	for id := range executions {
		reqIDSet[id] = struct{}{}
	}
	for id := range outbox {
		reqIDSet[id] = struct{}{}
	}
	reqIDs := make([]string, 0, len(reqIDSet))
	for id := range reqIDSet {
		reqIDs = append(reqIDs, id)
	}
	slices.Sort(reqIDs)

	control := make(map[string]model.DataNodeReservation, len(reqIDs))
	for chunk := range slices.Chunk(reqIDs, snapshotQueryBatchSize) {
		var rows []model.DataNodeReservation
		if err := model.DB.Where("node_id = ? AND request_id IN ?", nodeID, chunk).Find(&rows).Error; err != nil {
			return 0, err
		}
		for _, row := range rows {
			control[row.RequestID] = row
		}
	}

	discrepancies := 0
	report := func(kind, requestID, detail string) {
		discrepancies++
		fmt.Fprintf(out, "discrepancy=%s request_id=%s %s\n", kind, requestID, detail)
	}

	for _, id := range reqIDs {
		ex, hasEx := executions[id]
		row, hasControl := control[id]
		if hasEx {
			switch ex.State {
			case "reserve_rejected", "reserve_pending":
				if hasControl && row.Status == nodebilling.ReservationSettled {
					report("status_mismatch", id, fmt.Sprintf("node_state=%s control_status=%s", ex.State, row.Status))
				} else if hasControl && row.Status == nodebilling.ReservationReserved {
					report("open_on_control_for_pending_or_rejected", id, fmt.Sprintf("node_state=%s reserved_quota=%d", ex.State, row.ReservedQuota))
				}
			case "reserved":
				if !hasControl {
					report("missing_on_control", id, fmt.Sprintf("node_state=%s reserved_quota=%d", ex.State, ex.ReservedQuota))
				} else {
					report("unresolved_on_node", id, fmt.Sprintf("control_status=%s reserved_quota=%d", row.Status, row.ReservedQuota))
				}
			case "settle_pending", "release_pending":
				controlStatus := "missing"
				if hasControl {
					controlStatus = row.Status
				}
				report("pending_on_node", id, fmt.Sprintf("node_state=%s control_status=%s", ex.State, controlStatus))
			case "settled":
				if !hasControl {
					report("missing_on_control", id, "node_state=settled")
				} else if row.Status != nodebilling.ReservationSettled {
					report("status_mismatch", id, fmt.Sprintf("node_state=settled control_status=%s", row.Status))
				} else if ex.ActualQuota != nil && (row.ActualQuota == nil || *row.ActualQuota != *ex.ActualQuota) {
					controlActual := "nil"
					if row.ActualQuota != nil {
						controlActual = fmt.Sprintf("%d", *row.ActualQuota)
					}
					report("amount_mismatch", id, fmt.Sprintf("node_actual=%d control_actual=%s", *ex.ActualQuota, controlActual))
				}
			case "released":
				if !hasControl {
					report("missing_on_control", id, "node_state=released")
				} else if row.Status != nodebilling.ReservationReleased {
					report("status_mismatch", id, fmt.Sprintf("node_state=released control_status=%s", row.Status))
				}
			}
		}
		if ev, hasEv := outbox[id]; hasEv && ev.State == "dead" {
			controlStatus := "missing"
			if hasControl {
				controlStatus = row.Status
			}
			report("dead_outbox", id, fmt.Sprintf("kind=%s control_status=%s last_error=%q", ev.Kind, controlStatus, ev.LastError))
		}
	}

	var openOnly []model.DataNodeReservation
	if err := model.DB.Where("node_id = ? AND status = ?", nodeID, nodebilling.ReservationReserved).Order("id ASC").Find(&openOnly).Error; err != nil {
		return 0, err
	}
	for _, row := range openOnly {
		if _, seen := executions[row.RequestID]; !seen {
			report("open_only_on_control", row.RequestID, fmt.Sprintf("reserved_quota=%d created_at=%d", row.ReservedQuota, row.CreatedAt))
		}
	}

	fmt.Fprintf(out, "checked_executions=%d checked_outbox=%d discrepancies=%d\n", len(executions), len(outbox), discrepancies)
	return discrepancies, nil
}
