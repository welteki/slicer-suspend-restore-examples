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
	log.SetPrefix("[suspend-restore-demo] ")

	ctx := context.Background()

	client := slicer.NewSlicerClient(socketPath, "", "suspend-restore-demo/1.0", nil)

	// -------------------------------------------------------------------------
	// 1. Create a persistent VM
	// -------------------------------------------------------------------------
	log.Printf("step 1/7: creating persistent VM in host group %q ...", hostGroup)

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
	log.Printf("  VM ready  hostname=%s  ip=%s  elapsed=%s",
		node.Hostname, node.IP, time.Since(createStart).Round(time.Millisecond))

	// Defer cleanup so we always remove the VM, even on failure.
	defer func() {
		log.Printf("cleanup: deleting VM %s ...", node.Hostname)
		if _, err := client.DeleteVM(ctx, hostGroup, node.Hostname); err != nil {
			log.Printf("  WARNING: delete VM failed: %v", err)
		} else {
			log.Printf("  VM deleted.")
		}
	}()

	// -------------------------------------------------------------------------
	// 2. Launch a background process
	// -------------------------------------------------------------------------
	log.Printf("step 2/7: launching background process (sleep 10000) ...")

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
	// 3. Confirm process is running pre-suspend
	// -------------------------------------------------------------------------
	log.Printf("step 3/7: verifying process is running (pre-suspend) ...")

	preSuspendInfo, err := client.ExecInfo(ctx, node.Hostname, bgResp.ExecID)
	if err != nil {
		fatal("ExecInfo (pre-suspend): %v", err)
	}
	printExecInfo("  pre-suspend ", preSuspendInfo)

	if !preSuspendInfo.Running {
		fatal("process is not running before suspend — aborting demo")
	}

	// -------------------------------------------------------------------------
	// 4. Suspend the VM (Firecracker snapshot)
	// -------------------------------------------------------------------------
	log.Printf("step 4/7: suspending VM %s ...", node.Hostname)

	suspendStart := time.Now()
	if err := client.SuspendVM(ctx, node.Hostname); err != nil {
		fatal("SuspendVM: %v", err)
	}
	log.Printf("  VM suspended  elapsed=%s", time.Since(suspendStart).Round(time.Millisecond))

	// -------------------------------------------------------------------------
	// 5. Restore the VM from snapshot
	// -------------------------------------------------------------------------
	log.Printf("step 5/7: restoring VM %s from snapshot ...", node.Hostname)

	restoreStart := time.Now()
	if err := client.RestoreVMWithOptions(ctx, node.Hostname, slicer.SlicerRestoreVMOptions{
		Wait:    slicer.SlicerRestoreVMWaitAgent,
		Timeout: 3 * time.Minute,
	}); err != nil {
		fatal("RestoreVM: %v", err)
	}
	log.Printf("  VM restored and agent ready  elapsed=%s", time.Since(restoreStart).Round(time.Millisecond))

	// -------------------------------------------------------------------------
	// 6. Verify process is still running post-restore
	// -------------------------------------------------------------------------
	log.Printf("step 6/7: verifying process is still running (post-restore) ...")

	postRestoreInfo, err := client.ExecInfo(ctx, node.Hostname, bgResp.ExecID)
	if err != nil {
		fatal("ExecInfo (post-restore): %v", err)
	}
	printExecInfo("  post-restore", postRestoreInfo)

	// -------------------------------------------------------------------------
	// 7. Print result
	// -------------------------------------------------------------------------
	log.Printf("step 7/7: evaluating result ...")
	fmt.Println()

	ok := true
	if !postRestoreInfo.Running {
		fmt.Printf("FAIL  process is NOT running after restore  exec_id=%s\n", bgResp.ExecID)
		ok = false
	}
	if postRestoreInfo.PID != preSuspendInfo.PID {
		fmt.Printf("FAIL  PID changed after restore  before=%d  after=%d\n",
			preSuspendInfo.PID, postRestoreInfo.PID)
		ok = false
	}

	if ok {
		fmt.Printf("PASS  process survived suspend/restore\n")
		fmt.Printf("      exec_id=%s  pid=%d  running=%v\n",
			postRestoreInfo.ExecID, postRestoreInfo.PID, postRestoreInfo.Running)
		fmt.Printf("      pre-suspend pid=%d  post-restore pid=%d  (match: %v)\n",
			preSuspendInfo.PID, postRestoreInfo.PID, preSuspendInfo.PID == postRestoreInfo.PID)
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
