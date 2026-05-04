import { SlicerClient } from '@slicervm/sdk';

const SOCKET_PATH = '../slicer.sock';
const HOST_GROUP  = 'lab';

function log(step, msg) {
  const ts = new Date().toISOString().replace('T', ' ').slice(11, 19);
  console.log(`${ts} [suspend-restore-demo] ${step} ${msg}`);
}

/** Poll vm.health() until the agent responds, with a timeout. */
async function waitForAgent(vm, timeoutMs = 30_000) {
  const deadline = Date.now() + timeoutMs;
  let attempt = 0;
  while (Date.now() < deadline) {
    try {
      await vm.health();
      return;
    } catch {
      attempt++;
      await new Promise(r => setTimeout(r, 500));
    }
  }
  throw new Error(`agent did not become ready after ${timeoutMs}ms (${attempt} attempts)`);
}

async function main() {
  const client = new SlicerClient({ baseURL: SOCKET_PATH });

  // -------------------------------------------------------------------------
  // 1. Create a persistent VM
  // -------------------------------------------------------------------------
  log('step 1/7:', `creating persistent VM in host group "${HOST_GROUP}" ...`);
  const t0 = Date.now();

  const vm = await client.vms.create(
    HOST_GROUP,
    { persistent: true },
    { wait: 'agent', waitTimeoutSec: 180 },
  );

  log('step 1/7:', `VM ready  hostname=${vm.hostname}  elapsed=${Date.now() - t0}ms`);

  // Always attempt cleanup, even on failure.
  try {
    // -----------------------------------------------------------------------
    // 2. Launch background process
    // -----------------------------------------------------------------------
    log('step 2/7:', 'launching background process (sleep 10000) ...');

    const bg = await vm.bg.exec({ command: 'sleep', args: ['10000'] });
    log('step 2/7:', `background exec started  exec_id=${bg.execId}  pid=${bg.pid}  started_at=${bg.startedAt}`);

    // -----------------------------------------------------------------------
    // 3. Verify running pre-suspend
    // -----------------------------------------------------------------------
    log('step 3/7:', 'verifying process is running (pre-suspend) ...');

    const preSuspend = await vm.bg.info(bg.execId);
    log('step 3/7:', `pre-suspend   exec_id=${preSuspend.execId}  pid=${preSuspend.pid}  running=${preSuspend.running}  exit_code=${preSuspend.exitCode ?? 'n/a'}`);

    if (!preSuspend.running) {
      throw new Error('process is not running before suspend — aborting demo');
    }

    // -----------------------------------------------------------------------
    // 4. Suspend
    // -----------------------------------------------------------------------
    log('step 4/7:', `suspending VM ${vm.hostname} ...`);
    const tSuspend = Date.now();
    await vm.suspend();
    log('step 4/7:', `VM suspended  elapsed=${Date.now() - tSuspend}ms`);

    // -----------------------------------------------------------------------
    // 5. Restore + wait for agent
    // -----------------------------------------------------------------------
    log('step 5/7:', `restoring VM ${vm.hostname} from snapshot ...`);
    const tRestore = Date.now();
    await vm.restore();
    await waitForAgent(vm, 30_000);
    log('step 5/7:', `VM restored and agent ready  elapsed=${Date.now() - tRestore}ms`);

    // -----------------------------------------------------------------------
    // 6. Verify running post-restore
    // -----------------------------------------------------------------------
    log('step 6/7:', 'verifying process is still running (post-restore) ...');

    const postRestore = await vm.bg.info(bg.execId);
    log('step 6/7:', `post-restore  exec_id=${postRestore.execId}  pid=${postRestore.pid}  running=${postRestore.running}  exit_code=${postRestore.exitCode ?? 'n/a'}`);

    // -----------------------------------------------------------------------
    // 7. Evaluate result
    // -----------------------------------------------------------------------
    log('step 7/7:', 'evaluating result ...');
    console.log('');

    let pass = true;

    if (!postRestore.running) {
      console.log(`FAIL  process is NOT running after restore  exec_id=${bg.execId}`);
      pass = false;
    }
    if (postRestore.pid !== preSuspend.pid) {
      console.log(`FAIL  PID changed after restore  before=${preSuspend.pid}  after=${postRestore.pid}`);
      pass = false;
    }

    if (pass) {
      console.log('PASS  process survived suspend/restore');
      console.log(`      exec_id=${postRestore.execId}  pid=${postRestore.pid}  running=${postRestore.running}`);
      console.log(`      pre-suspend pid=${preSuspend.pid}  post-restore pid=${postRestore.pid}  (match: ${preSuspend.pid === postRestore.pid})`);
    } else {
      process.exitCode = 1;
    }

  } finally {
    // -----------------------------------------------------------------------
    // Cleanup
    // -----------------------------------------------------------------------
    log('cleanup:', `deleting VM ${vm.hostname} ...`);
    try {
      await vm.delete();
      log('cleanup:', 'VM deleted.');
    } catch (err) {
      log('cleanup:', `WARNING: delete VM failed: ${err.message}`);
    }
  }
}

main().catch(err => {
  console.error(`FATAL: ${err.message}`);
  process.exit(1);
});
