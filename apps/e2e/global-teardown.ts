import { execFile } from 'node:child_process';
import { readFile, rm } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { promisify } from 'node:util';

const execFileAsync = promisify(execFile);

function isProcessRunning(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

async function waitForProcessExit(pid: number, timeout = 5000): Promise<void> {
  const deadline = Date.now() + timeout;
  while (isProcessRunning(pid) && Date.now() < deadline) {
    await new Promise(resolve => setTimeout(resolve, 100));
  }
}

async function stopProcess(pid: number): Promise<void> {
  if (!isProcessRunning(pid)) return;

  if (process.platform === 'win32') {
    await execFileAsync('taskkill', ['/PID', String(pid), '/T', '/F']);
  } else {
    process.kill(pid, 'SIGTERM');
  }

  await waitForProcessExit(pid);
  if (isProcessRunning(pid)) {
    process.kill(pid, 'SIGKILL');
    await waitForProcessExit(pid);
  }
}

export default async function globalTeardown() {
  console.log('🧹 Cleaning up E2E environment...');

  try {
    const envFile = join(import.meta.dirname, '.test-env.json');
    if (!existsSync(envFile)) {
      console.log('✅ No E2E environment was started');
      return;
    }
    const { tempDbPath, apiPid } = JSON.parse(await readFile(envFile, 'utf-8'));

    // Kill API server
    if (apiPid) {
      try {
        await stopProcess(apiPid);
        console.log('✅ API server stopped');
      } catch (error) {
        console.warn('⚠️ Could not kill API process:', error);
      }
    }

    // Clean up temp database
    if (tempDbPath) {
      try {
        await rm(dirname(tempDbPath), { recursive: true, force: true, maxRetries: 6, retryDelay: 200 });
        console.log('✅ Temporary database cleaned up');
      } catch (error) {
        console.warn('⚠️ Could not remove temp database:', error);
      }
    }

    // Remove env file
    await rm(envFile, { force: true });
  } catch (error) {
    console.error('Error during teardown:', error);
  }

  console.log('✅ E2E environment teardown complete');
}
