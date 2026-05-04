package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	slicer "github.com/slicervm/sdk"
)

const (
	socketPath = "../slicer.sock"
	hostGroup  = "lab"
)

func main() {
	log.SetFlags(log.Ltime | log.Lmsgprefix)
	log.SetPrefix("[fork-suspend-restore-demo] ")

	ctx := context.Background()

	client := slicer.NewSlicerClient(socketPath, "", "fork-suspend-restore-demo/1.0", nil)

	// -------------------------------------------------------------------------
	// 1. Create a persistent parent VM
	// -------------------------------------------------------------------------
	log.Printf("step 1/9: creating persistent VM in host group %q ...", hostGroup)

	createStart := time.Now()
	node, err := client.CreateVMWithOptions(ctx, hostGroup, slicer.SlicerCreateNodeRequest{
		Persistent: true,
	}, slicer.SlicerCreateNodeOptions{
		Wait:    slicer.SlicerCreateNodeWaitAgent,
		Timeout: 3 * time.Minute,
	})
	if err != nil {
		fatal("create VM: %v", err)
	}
	log.Printf("  parent VM ready  hostname=%s  ip=%s  elapsed=%s",
		node.Hostname, node.IP, time.Since(createStart).Round(time.Millisecond))

	// Defer cleanup so we always attempt to remove the parent VM.
	defer func() {
		log.Printf("cleanup: deleting parent VM %s ...", node.Hostname)
		if _, err := client.DeleteVM(ctx, hostGroup, node.Hostname); err != nil {
			log.Printf("  WARNING: delete parent VM failed: %v", err)
		} else {
			log.Printf("  parent VM deleted.")
		}
	}()

	// -------------------------------------------------------------------------
	// 2. Launch a background process on the parent
	// -------------------------------------------------------------------------
	log.Printf("step 2/9: launching background process (sleep 10000) on parent ...")

	bgResp, err := client.ExecBackground(ctx, node.Hostname, slicer.ExecBackgroundRequest{
		Command: "sleep",
		Args:    []string{"10000"},
	})
	if err != nil {
		fatal("ExecBackground: %v", err)
	}
	log.Printf("  background exec started  exec_id=%s  pid=%d  started_at=%s",
		bgResp.ExecID, bgResp.PID, bgResp.StartedAt.Format(time.RFC3339))

	// -------------------------------------------------------------------------
	// 3. Confirm process is running on parent pre-fork
	// -------------------------------------------------------------------------
	log.Printf("step 3/9: verifying process is running on parent (pre-fork) ...")

	preForkInfo, err := client.ExecInfo(ctx, node.Hostname, bgResp.ExecID)
	if err != nil {
		fatal("ExecInfo (pre-fork): %v", err)
	}
	printExecInfo("  pre-fork ", preForkInfo)

	if !preForkInfo.Running {
		fatal("process is not running before fork — aborting demo")
	}

	// -------------------------------------------------------------------------
	// 4. Fork parent → child VM (parent behavior: restore)
	// -------------------------------------------------------------------------
	log.Printf("step 4/9: forking parent VM %s ...", node.Hostname)

	childHostname := node.Hostname + "-child"
	forkStart := time.Now()
	forkResp, err := client.ForkVMWithOptions(ctx, node.Hostname, childHostname, slicer.SlicerForkVMOptions{
		Wait:           slicer.SlicerForkVMWaitAgent,
		Timeout:        3 * time.Minute,
		ParentBehavior: slicer.SlicerForkVMParentRestore,
	})
	if err != nil {
		fatal("ForkVMWithOptions: %v", err)
	}
	log.Printf("  fork complete  parent=%s  child=%s  elapsed=%s",
		forkResp.Hostname, forkResp.ChildHostname, time.Since(forkStart).Round(time.Millisecond))
	log.Printf("  fork status=%s  parent_status=%s  child_status=%s",
		forkResp.Status, forkResp.ParentStatus, forkResp.ChildStatus)

	// Defer cleanup of child VM.
	defer func() {
		log.Printf("cleanup: deleting child VM %s ...", forkResp.ChildHostname)
		if _, err := client.DeleteVM(ctx, hostGroup, forkResp.ChildHostname); err != nil {
			log.Printf("  WARNING: delete child VM failed: %v", err)
		} else {
			log.Printf("  child VM deleted.")
		}
	}()

	// -------------------------------------------------------------------------
	// 5. Verify process is running on child with same exec_id and pid
	// -------------------------------------------------------------------------
	log.Printf("step 5/9: verifying process is running on child (post-fork) ...")

	postForkInfo, err := client.ExecInfo(ctx, forkResp.ChildHostname, bgResp.ExecID)
	if err != nil {
		fatal("ExecInfo on child (post-fork): %v", err)
	}
	printExecInfo("  post-fork(child) ", postForkInfo)

	// -------------------------------------------------------------------------
	// 6. Suspend the child VM
	// -------------------------------------------------------------------------
	log.Printf("step 6/9: suspending child VM %s ...", forkResp.ChildHostname)

	suspendStart := time.Now()
	if err := client.SuspendVM(ctx, forkResp.ChildHostname); err != nil {
		fatal("SuspendVM (child): %v", err)
	}
	log.Printf("  child VM suspended  elapsed=%s", time.Since(suspendStart).Round(time.Millisecond))

	// -------------------------------------------------------------------------
	// 7. Restore the child VM from snapshot
	// -------------------------------------------------------------------------
	log.Printf("step 7/9: restoring child VM %s from snapshot ...", forkResp.ChildHostname)

	restoreStart := time.Now()
	if err := client.RestoreVMWithOptions(ctx, forkResp.ChildHostname, slicer.SlicerRestoreVMOptions{
		Wait:    slicer.SlicerRestoreVMWaitAgent,
		Timeout: 3 * time.Minute,
	}); err != nil {
		fatal("RestoreVM (child): %v", err)
	}
	log.Printf("  child VM restored and agent ready  elapsed=%s", time.Since(restoreStart).Round(time.Millisecond))

	// -------------------------------------------------------------------------
	// 8. Verify process is still running on child post-restore
	// -------------------------------------------------------------------------
	log.Printf("step 8/9: verifying process still running on child (post-restore) ...")

	postRestoreInfo, err := client.ExecInfo(ctx, forkResp.ChildHostname, bgResp.ExecID)
	if err != nil {
		fatal("ExecInfo on child (post-restore): %v", err)
	}
	printExecInfo("  post-restore(child) ", postRestoreInfo)

	// -------------------------------------------------------------------------
	// 9. Print result
	// -------------------------------------------------------------------------
	log.Printf("step 9/9: evaluating result ...")
	fmt.Println()

	ok := true

	if !postForkInfo.Running {
		fmt.Printf("FAIL  process is NOT running on child after fork  exec_id=%s\n", bgResp.ExecID)
		ok = false
	}
	if postForkInfo.PID != preForkInfo.PID {
		fmt.Printf("FAIL  PID changed after fork  parent_pid=%d  child_pid=%d\n",
			preForkInfo.PID, postForkInfo.PID)
		ok = false
	}
	if !postRestoreInfo.Running {
		fmt.Printf("FAIL  process is NOT running on child after restore  exec_id=%s\n", bgResp.ExecID)
		ok = false
	}
	if postRestoreInfo.PID != preForkInfo.PID {
		fmt.Printf("FAIL  PID changed after child restore  before=%d  after=%d\n",
			preForkInfo.PID, postRestoreInfo.PID)
		ok = false
	}

	if ok {
		fmt.Printf("PASS  process survived fork and child suspend/restore\n")
		fmt.Printf("      exec_id=%s  pid=%d\n", bgResp.ExecID, preForkInfo.PID)
		fmt.Printf("      pre-fork pid=%d  post-fork(child) pid=%d  post-restore(child) pid=%d  (all match: %v)\n",
			preForkInfo.PID, postForkInfo.PID, postRestoreInfo.PID,
			preForkInfo.PID == postForkInfo.PID && postForkInfo.PID == postRestoreInfo.PID)
	} else {
		fmt.Println()
		os.Exit(1)
	}
}

func printExecInfo(prefix string, info *slicer.ExecBackgroundInfo) {
	exitCode := "n/a"
	if info.ExitCode != nil {
		exitCode = fmt.Sprintf("%d", *info.ExitCode)
	}
	log.Printf("%s  exec_id=%s  pid=%d  running=%v  exit_code=%s",
		prefix, info.ExecID, info.PID, info.Running, exitCode)
}

func fatal(format string, args ...any) {
	log.Printf("FATAL: "+format, args...)
	os.Exit(1)
}
