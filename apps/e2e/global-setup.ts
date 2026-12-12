import { randomBytes } from 'node:crypto';
import { exec, execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { tmpdir } from 'node:os';
import { dirname, join, resolve, sep } from 'node:path';
import { copyFile, mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { existsSync, readFileSync, statSync } from 'node:fs';
import http from 'node:http';

const execAsync = promisify(exec);
const execFileAsync = promisify(execFile);

const API_PORT = 18080;
const WEB_PORT = 13000;
const AI_PORT = 19090;
const PROJECT_ROOT = join(import.meta.dirname, '../..');
const SERVER_DIR = join(PROJECT_ROOT, 'apps/server');
const WEB_DIR = join(PROJECT_ROOT, 'apps/web');
const ENV_FILE = join(import.meta.dirname, '.test-env.json');

let apiProcess: ReturnType<typeof execFile> | null = null;
let webServer: http.Server | null = null;
let mockAIProvider: http.Server | null = null;
let tempDbPath: string = '';

async function closeServer(server: http.Server | null): Promise<void> {
  if (!server) return;
  await new Promise<void>((resolve) => server.close(() => resolve()));
}

async function cleanupFailedSetup(): Promise<void> {
  await closeServer(webServer);
  await closeServer(mockAIProvider);

  if (apiProcess?.pid) {
    try {
      if (process.platform === 'win32') {
        await execFileAsync('taskkill', ['/PID', String(apiProcess.pid), '/T', '/F']);
      } else {
        apiProcess.kill('SIGTERM');
      }
    } catch {
      // The process may have already exited while setup was failing.
    }
  }

  if (tempDbPath) {
    await rm(dirname(tempDbPath), { recursive: true, force: true, maxRetries: 6, retryDelay: 200 }).catch(() => undefined);
  }
  await rm(ENV_FILE, { force: true }).catch(() => undefined);
}

async function checkPortInUse(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const server = http.createServer();
    server.once('error', () => resolve(true));
    server.once('listening', () => {
      server.close();
      resolve(false);
    });
    server.listen(port);
  });
}

async function waitForHealthcheck(url: string, timeout = 30000): Promise<void> {
  const start = Date.now();
  while (Date.now() - start < timeout) {
    try {
      const response = await fetch(url);
      if (response.ok) return;
    } catch {
      // Ignore connection errors during startup
    }
    await new Promise(resolve => setTimeout(resolve, 500));
  }
  throw new Error(`Service at ${url} did not become healthy within ${timeout}ms`);
}

async function readRequestBody(request: http.IncomingMessage): Promise<string> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of request) {
    const buffer = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
    size += buffer.length;
    if (size > 2 << 20) throw new Error('mock AI request is too large');
    chunks.push(buffer);
  }
  return Buffer.concat(chunks).toString('utf8');
}

async function startMockAIProvider(): Promise<void> {
  mockAIProvider = http.createServer(async (request, response) => {
    response.setHeader('Access-Control-Allow-Origin', '*');
    if (request.method === 'OPTIONS') {
      response.writeHead(204);
      response.end();
      return;
    }
    if (request.method === 'GET' && request.url === '/health') {
      response.writeHead(200, { 'Content-Type': 'application/json' });
      response.end(JSON.stringify({ status: 'ok', provider: 'e2e-mock' }));
      return;
    }
    if (request.method !== 'POST') {
      response.writeHead(405);
      response.end();
      return;
    }

    let payload: { stream?: boolean; messages?: Array<{ role?: string; content?: unknown }>; input?: string[] };
    try {
      payload = JSON.parse(await readRequestBody(request));
    } catch {
      response.writeHead(400, { 'Content-Type': 'application/json' });
      response.end(JSON.stringify({ error: { message: 'invalid JSON' } }));
      return;
    }

    if (request.url === '/v1/embeddings') {
      const inputs = Array.isArray(payload.input) ? payload.input : [];
      response.writeHead(200, { 'Content-Type': 'application/json' });
      response.end(JSON.stringify({
        model: 'e2e-embedding',
        data: inputs.map((_, index) => ({ index, embedding: [1, 0, 0, 0] })),
      }));
      return;
    }

    const content = 'E2E AI 已连接，模型响应正常。';

    if (payload.stream) {
      response.writeHead(200, {
        'Content-Type': 'text/event-stream; charset=utf-8',
        'Cache-Control': 'no-cache',
        Connection: 'keep-alive',
      });
      const parts = content.match(/.{1,16}/gu) ?? [content];
      for (const part of parts) {
        response.write(`data: ${JSON.stringify({ model: 'e2e-model', choices: [{ delta: { content: part } }] })}\n\n`);
      }
      response.write('data: [DONE]\n\n');
      response.end();
      return;
    }

    response.writeHead(200, { 'Content-Type': 'application/json' });
    response.end(JSON.stringify({ model: 'e2e-model', choices: [{ message: { content } }] }));
  });

  await new Promise<void>((resolve, reject) => {
    mockAIProvider!.once('error', reject);
    mockAIProvider!.listen(AI_PORT, '127.0.0.1', () => resolve());
  });
  await waitForHealthcheck(`http://127.0.0.1:${AI_PORT}/health`);
  console.log('✅ Mock AI provider is ready');
}

function requireSealosDotEnv(): string {
  const envPath = join(SERVER_DIR, '.env');
  if (!existsSync(envPath)) {
    throw new Error(`E2E tests require Sealos settings in ${envPath}.`);
  }
  const content = readFileSync(envPath, 'utf8');
  const provider = content.match(/^\s*ARENA_PROVIDER\s*=\s*["']?([^\s"'#\r\n]+)["']?\s*$/m)?.[1];
  const kubeconfig = content.match(/^\s*ARENA_KUBECONFIG_B64\s*=\s*["']?([^\s"'#\r\n]+)["']?\s*$/m)?.[1];
  if (provider !== 'kubernetes' || !kubeconfig) {
    throw new Error(`E2E tests require ARENA_PROVIDER=kubernetes and ARENA_KUBECONFIG_B64 in ${envPath}.`);
  }
  return envPath;
}

async function setupEnvironment() {
  console.log('🚀 Starting E2E environment setup...');
  const serverEnvPath = process.env.LURE_E2E_SEALOS === '1' ? requireSealosDotEnv() : null;

  // Check ports
  if (await checkPortInUse(API_PORT)) {
    throw new Error(`Port ${API_PORT} is already in use. Please free it before running E2E tests.`);
  }
  if (await checkPortInUse(WEB_PORT)) {
    throw new Error(`Port ${WEB_PORT} is already in use. Please free it before running E2E tests.`);
  }
  if (await checkPortInUse(AI_PORT)) {
    throw new Error(`Port ${AI_PORT} is already in use. Please free it before running E2E tests.`);
  }

  // A previous interrupted run must not leave teardown metadata pointing at a
  // recycled PID. Port checks above ensure no active E2E service is using it.
  await rm(ENV_FILE, { force: true });

  await startMockAIProvider();

  // Create temporary database
  const tempDir = await mkdtemp(join(tmpdir(), 'lure-e2e-'));
  tempDbPath = join(tempDir, 'test.db');
  const runtimeDir = join(tempDir, 'runtime');
  await mkdir(runtimeDir);
  if (serverEnvPath) await copyFile(serverEnvPath, join(runtimeDir, '.env'));
  const serverBinary = join(runtimeDir, process.platform === 'win32' ? 'lure-server.exe' : 'lure-server');
  console.log(`📦 Temporary database: ${tempDbPath}`);

  // Build Go server
  console.log('🔨 Building Go server...');
  await execFileAsync('go', ['build', '-o', serverBinary, './cmd/api'], { cwd: SERVER_DIR });

  // Seed demo data
  const dsn = 'file:../test.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate';
  process.env.E2E_ADMIN_PASSWORD = randomBytes(24).toString('hex');
  const runtimeProcessEnv: NodeJS.ProcessEnv = {
    ...process.env,
    APP_ENV: 'test',
    HTTP_ADDR: `:${API_PORT}`,
    DATABASE_DRIVER: 'sqlite',
    DATABASE_DSN: dsn,
    DATABASE_BACKUP_DIR: 'data/backups',
    AI_ENABLED: 'true',
    AI_API_BASE_URL: `http://127.0.0.1:${AI_PORT}/v1/chat/completions`,
    AI_API_KEY: 'e2e-test-key',
    AI_MODEL: 'e2e-model',
    AI_MODEL_PRESETS: '[]',
    AI_EMBEDDING_MODEL: 'e2e-embedding',
    AUTH_SESSION_COOKIE: 'lure_session',
    AUTH_SESSION_TTL: '12h',
    AUTH_COOKIE_SECURE: 'false',
    CORS_ALLOWED_ORIGINS: `http://localhost:${WEB_PORT}`,
    TRUSTED_PROXY_CIDRS: '',
    ADMIN_PASSWORD: process.env.E2E_ADMIN_PASSWORD,
    DEMO_ACCOUNT_PASSWORD: 'lure123456',
  };
  for (const key of Object.keys(runtimeProcessEnv)) {
    if (/^(ARENA_|CHALLENGE_ASSETS_)/i.test(key)) delete runtimeProcessEnv[key];
  }
  // A disposable database must never reconcile the normal deployment's instances.
  if (serverEnvPath) runtimeProcessEnv.ARENA_DEPLOYMENT_ID = `e2e-${process.pid}-${Date.now()}`;
  else {
    runtimeProcessEnv.ARENA_PROVIDER = 'memory';
    runtimeProcessEnv.CHALLENGE_ASSETS_LOCAL_DIR = join(PROJECT_ROOT, 'deploy/challenge-assets');
  }
  console.log('🌱 Seeding demo data...');
  await execFileAsync(serverBinary, ['seed-demo'], {
    cwd: runtimeDir,
    env: runtimeProcessEnv,
  });

  // Start API server
  console.log(`🚀 Starting API server on port ${API_PORT}...`);
  apiProcess = execFile(serverBinary, {
    cwd: runtimeDir,
    env: runtimeProcessEnv,
  });

  apiProcess.stdout?.on('data', (data) => console.log(`[API] ${data.toString().trim()}`));
  apiProcess.stderr?.on('data', (data) => console.error(`[API ERROR] ${data.toString().trim()}`));

  await waitForHealthcheck(`http://localhost:${API_PORT}/api/v1/health`);
  console.log('✅ API server is ready');

  // Persist cleanup data before building the frontend so teardown can still
  // stop the API if a later setup step fails.
  await writeFile(ENV_FILE, JSON.stringify({ tempDbPath, apiPid: apiProcess.pid }));

  // Build frontend
  if (process.env.LURE_E2E_SKIP_WEB_BUILD !== '1') {
    console.log('🔨 Building frontend...');
    await execAsync('pnpm --config.verify-deps-before-run=false build', {
      cwd: WEB_DIR,
      env: {
        ...process.env,
        COREPACK_HOME: join(PROJECT_ROOT, '.build-corepack'),
        NEXT_PUBLIC_LURE_API_BASE_URL: `http://localhost:${API_PORT}/api/v1/`,
      },
    });
  }

  // Start static file server
  console.log(`🌐 Starting static file server on port ${WEB_PORT}...`);
  const outDir = join(WEB_DIR, 'out');

  webServer = http.createServer((req, res) => {
    let pathname: string;
    try {
      pathname = decodeURIComponent(new URL(req.url ?? '/', `http://localhost:${WEB_PORT}`).pathname);
    } catch {
      res.writeHead(400);
      res.end('Bad Request');
      return;
    }
    const url = pathname === '/' ? 'index.html' : pathname.replace(/^\/+/, '');
    const rootPath = resolve(outDir) + sep;
    let filePath = resolve(outDir, url);
    if (filePath !== outDir && !filePath.startsWith(rootPath)) {
      res.writeHead(400);
      res.end('Bad Request');
      return;
    }

    // Handle Next.js static export routing (trailingSlash: true)
    // Next.js exports as: /login/index.html, /student/index.html, etc.
    // Check if the URL (not full path) has an extension
    const urlParts = url.split('/');
    const lastPart = urlParts[urlParts.length - 1];
    const hasExtension = lastPart.includes('.') && lastPart.indexOf('.') > 0;

    if (!hasExtension) {
      // Remove trailing slash if present
      const cleanPath = filePath.replace(/[\\/]$/, '');

      // Try path/index.html first (Next.js default for trailingSlash: true)
      const indexPath = join(cleanPath, 'index.html');
      try {
        const stats = statSync(indexPath);
        if (stats.isFile()) {
          filePath = indexPath;
        }
      } catch {
        // indexPath doesn't exist, try .html
        const htmlPath = cleanPath + '.html';
        try {
          const stats = statSync(htmlPath);
          if (stats.isFile()) {
            filePath = htmlPath;
          }
        } catch {
          // Neither exists, leave filePath as is and let 404 handle it
        }
      }
    }

    try {
      const stats = statSync(filePath);
      if (!stats.isFile()) {
        res.writeHead(404);
        res.end('Not Found');
        return;
      }

      const content = readFileSync(filePath);
      const ext = filePath.split('.').pop();
      const contentType = {
        'html': 'text/html',
        'js': 'text/javascript',
        'css': 'text/css',
        'json': 'application/json',
        'png': 'image/png',
        'jpg': 'image/jpeg',
        'svg': 'image/svg+xml',
      }[ext || ''] || 'application/octet-stream';

      res.writeHead(200, { 'Content-Type': contentType });
      res.end(content);
    } catch (error) {
      console.error(`[Static Server Error] ${error}`);
      res.writeHead(404);
      res.end('Not Found');
    }
  });

  await new Promise<void>((resolve) => {
    webServer!.listen(WEB_PORT, () => {
      console.log('✅ Static file server is ready');
      resolve();
    });
  });

  console.log('✅ E2E environment setup complete');
}

export default async function globalSetup() {
  try {
    await setupEnvironment();
  } catch (error) {
    await cleanupFailedSetup();
    throw error;
  }
}
