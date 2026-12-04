import { test, expect, type Page } from '@playwright/test';
import { benchmarkFixture, firstID, fixtureLog, result } from './benchmark-fixture';
import { spawn, spawnSync, execFileSync, type ChildProcess } from 'node:child_process';
import { mkdtemp, chmod, readFile, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { once } from 'node:events';
import { createServer } from 'node:net';

let process: ChildProcess;
let base: string;
let directory: string;
let token: string;
let serviceLogs = '';
let secure = false;
let cookieName = 'remotedeck_session';
const sandbox = globalThis.process.env.REMOTEDECK_BROWSER_SANDBOX === '1';
let unit = '';

test.beforeAll(async ({}, testInfo) => {
  secure = testInfo.project.name.startsWith('https-');
  cookieName = secure ? '__Host-remotedeck_session' : 'remotedeck_session';
  directory = await mkdtemp(join(tmpdir(), 'remotedeck-browser-'));
  await chmod(directory, 0o700);
  const args = ['-addr', '127.0.0.1:0', '-data-dir', directory];
  if (secure) {
    const reservation = createServer();
    reservation.listen(0, '127.0.0.1');
    await once(reservation, 'listening');
    const address = reservation.address();
    if (!address || typeof address === 'string') throw new Error('missing port');
    const port = address.port;
    await new Promise<void>((resolve, reject) => reservation.close(err => err ? reject(err) : resolve()));
    const cert = join(directory, 'cert.pem');
    const key = join(directory, 'key.pem');
    execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256', '-nodes', '-days', '1', '-subj', '/CN=RemoteDeck browser test', '-addext', 'subjectAltName=IP:127.0.0.1', '-keyout', key, '-out', cert], { stdio: 'ignore' });
    await chmod(key, 0o600);
    args[1] = `127.0.0.1:${port}`;
    args.push('-origin', `https://127.0.0.1:${port}`, '-tls-cert', cert, '-tls-key', key);
  }
  const binary = globalThis.process.env.REMOTEDECK_BIN || resolve('../bin/remotedeck');
  if (sandbox) {
    args.push('-task-cgroups', '-task-sandbox', '-workspace-dir', directory + '-work');
    unit = `remotedeck-browser-${globalThis.process.pid}-${Date.now()}.service`;
    process = spawn('systemd-run', ['--user', '--quiet', '--wait', '--pipe', '--collect', '--unit=' + unit,
      '--property=Delegate=yes', '--property=ProtectControlGroups=no', '--property=KillMode=mixed',
      '--property=NoNewPrivileges=yes', '--property=TimeoutStopSec=5s', '--property=RuntimeMaxSec=120s', binary, ...args], { stdio: ['ignore', 'ignore', 'pipe'] });
  } else process = spawn(binary, args, { stdio: ['ignore', 'ignore', 'pipe'] });
  const lines = createInterface({ input: process.stderr! });
  base = await new Promise<string>((resolveReady, reject) => {
    const timeout = setTimeout(() => reject(new Error('service readiness timed out')), 10_000);
    process.once('error', error => { clearTimeout(timeout); reject(error); });
    process.once('exit', () => { clearTimeout(timeout); reject(new Error('service exited: ' + serviceLogs)); });
    lines.on('line', line => {
      serviceLogs += line + '\n';
      try {
        const entry = JSON.parse(line);
        if (entry.msg === 'service listening') { clearTimeout(timeout); resolveReady(entry.origin); }
      } catch { /* Non-JSON diagnostics are retained for the leak check. */ }
    });
  });
  token = (await readFile(join(directory, 'auth.token'), 'utf8')).trim();
});

test.afterAll(async () => {
  const running = process?.pid !== undefined && process.exitCode === null && process.signalCode === null;
  const exited = running ? once(process, 'exit') : Promise.resolve();
  if (unit) {
    // The systemd-run client can die before the owned service. Always stop the
    // unit; only a verified already-unloaded unit is an acceptable stop error.
    try {
      execFileSync('systemctl', ['--user', 'stop', unit], { timeout: 10_000, env: { ...globalThis.process.env, LC_ALL: 'C' } });
    } catch (error) {
      const failure = error as { status?: number; stderr?: Buffer };
      if (!Number.isInteger(failure.status) || failure.status === 0 || !String(failure.stderr).includes(`Unit ${unit} not loaded`)) throw error;
    }
  } else if (running) {
    process.kill('SIGTERM');
  }
  await exited;
  if (unit) {
    // Independent postcondition: keep outside the client's running condition so
    // skipping stop after client death cannot produce a passing cleanup test.
    const stopped = spawnSync('systemctl', ['--user', 'is-active', unit], { encoding: 'utf8', timeout: 10_000, env: { ...globalThis.process.env, LC_ALL: 'C' } });
    expect(stopped.error).toBeUndefined();
    expect(stopped.signal).toBeNull();
    expect(stopped.status).not.toBeNull();
    expect(stopped.status).not.toBe(0);
    expect(['inactive', 'unknown']).toContain(stopped.stdout.trim());
  }
  expect(serviceLogs.includes(token)).toBe(false);
});

test('login, submit, logs, resume, CSRF and logout', async ({ page, context }, testInfo) => {
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', msg => { if (msg.type() === 'error' && !msg.text().includes('status of 401') && !msg.text().includes('status of 403')) errors.push(msg.text()); });
  await page.goto(base);
  await expect(page.getByRole('heading', { name: '欢迎回来' })).toBeVisible();
  await page.getByLabel('访问令牌', { exact: true }).fill('invalid');
  await page.getByRole('button', { name: '进入控制台' }).click();
  await expect(page.getByRole('alert')).toContainText('令牌无效');
  await page.getByLabel('访问令牌', { exact: true }).fill(token);
  await page.getByRole('button', { name: '进入控制台' }).click();
  await expect(page.getByRole('heading', { name: '任务工作台' })).toBeVisible();
  if (!sandbox) await expect(page.locator('#task-type option')).toHaveCount(1);
  expect(await page.evaluate(() => [localStorage.length, sessionStorage.length])).toEqual([0,0]);
  const cookies = await context.cookies();
  const session = cookies.find(cookie => cookie.name === cookieName);
  expect(session?.httpOnly).toBe(true);
  expect(session?.secure).toBe(secure);
  expect(session?.path).toBe(secure ? '/' : '/api/v1');
  if (secure) await expect(page.getByText('HTTPS 连接', { exact: true })).toBeVisible();
  expect(session?.sameSite).toBe('Strict');
  expect(await page.evaluate(() => document.cookie.includes('remotedeck_session'))).toBe(false);

  const denied = await context.request.post(base + '/api/v1/jobs', { data: { task_type: 'system-info', parameters: {} }, headers: { Origin: base } });
  expect(denied.status()).toBe(403);
  const crossOrigin = await context.request.get(base + '/api/v1/session', { headers: { Origin: 'http://127.0.0.1:9' } });
  expect(crossOrigin.status()).toBe(403);

  await page.getByRole('button', { name: '提交任务' }).click();
  await expect(page.getByRole('textbox', { name: '任务输出日志' })).toHaveValue(/Linux/);
  await expect(page.getByText('读取完成', { exact: false })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('heading', { name: '任务工作台' })).toBeVisible();
  const row = page.locator('.job-row').first();
  await expect(row).toContainText('已完成');
  await row.click();
  await expect(page.getByRole('textbox', { name: '任务输出日志' })).toHaveValue(/Linux/);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await page.screenshot({ path: `/tmp/remotedeck-${testInfo.project.name}.png`, fullPage: true });

  const submissions = await Promise.all(Array.from({ length: 20 }, () => context.request.post(base + '/api/v1/jobs', {
    headers: { Authorization: `Bearer ${token}` }, data: { task_type: 'system-info', parameters: {} },
  })));
  expect(submissions.every(response => response.status() === 201)).toBe(true);
  await expect(page.locator('.job-row')).toHaveCount(20);
  await page.getByRole('button', { name: '下一页' }).click();
  await expect(page.getByText('第 2 页', { exact: true })).toBeVisible();
  await expect(page.locator('.job-row')).toHaveCount(1);
  await page.getByRole('button', { name: '上一页' }).click();
  await expect(page.locator('.job-row')).toHaveCount(20);

  // Output must remain literal text even when a job emits HTML.
  const history = await (await context.request.get(base + '/api/v1/jobs')).json();
  const payload = '<img src=x onerror="window.pwned=true">\n中文日志';
  await writeFile(join(directory, history.data[0].id + '.log'), payload);
  await row.click();
  await expect(page.getByRole('textbox', { name: '任务输出日志' })).toHaveValue(payload);
  expect(await page.evaluate(() => 'pwned' in window)).toBe(false);

  // Deliberately split a UTF-8 character across the API's 64 KiB boundary.
  await writeFile(join(directory, history.data[0].id + '.log'), 'x'.repeat(65535) + '中🙂\n尾部');
  await row.click();
  const output = page.getByRole('textbox', { name: '任务输出日志' });
  await expect.poll(async () => (await output.inputValue()).endsWith('中🙂\n尾部')).toBe(true);
  expect((await output.inputValue()).includes('\uFFFD')).toBe(false);
  await writeFile(join(directory, history.data[0].id + '.log'), 'x'.repeat(240000) + 'bounded-tail');
  await row.click();
  await expect.poll(async () => (await output.inputValue()).endsWith('bounded-tail')).toBe(true);
  expect((await output.inputValue()).length).toBe(200000);
  await expect(page.getByText('页面仅显示最后 200,000 个字符', { exact: false })).toBeVisible();

  await page.getByRole('button', { name: '退出登录' }).click();
  await expect(page.getByRole('heading', { name: '欢迎回来' })).toBeVisible();
  const replay = await context.request.get(base + '/api/v1/jobs', { headers: { Cookie: `${cookieName}=${session!.value}` } });
  expect(replay.status()).toBe(401);
  await page.reload();
  await expect(page.getByRole('heading', { name: '欢迎回来' })).toBeVisible();
  expect(errors).toEqual([]);
});

async function login(page: Page) {
  await page.goto(base);
  await page.getByLabel('访问令牌', { exact: true }).fill(token);
  await page.getByRole('button', { name: '进入控制台' }).click();
  await expect(page.getByRole('heading', { name: '任务工作台' })).toBeVisible();
}

test('benchmark form validates parameters and shows trial evidence', async ({ page }, testInfo) => {
  const model = await benchmarkFixture(page, base);
  await login(page);
  await page.getByLabel('任务类型', { exact: true }).selectOption('sha256-benchmark');
  const size = page.getByLabel('每次数据量（MiB）', { exact: true });
  for (const invalid of ['0', '65', '1.5', '']) {
    await size.fill(invalid);
    await page.getByRole('button', { name: '提交任务', exact: true }).click();
    expect(await size.evaluate((element: HTMLInputElement) => element.validity.valid)).toBe(false);
    expect(model.posts).toHaveLength(0);
  }
  await size.fill('1');
  await page.getByLabel('重复次数', { exact: true }).fill('3');
  await page.getByLabel('总超时（秒）', { exact: true }).fill('10');
  await page.getByRole('button', { name: '提交任务', exact: true }).click();
  await expect(page.getByRole('table', { name: '逐次测量记录' })).toBeVisible();
  expect(model.posts).toEqual([{ task_type: 'sha256-benchmark', parameters: { size_mib: 1, repeat: 3, timeout_seconds: 10 } }]);
  await expect(page.locator('.job-row').first()).toContainText('SHA-256 基准');
  await expect(page.getByRole('heading', { name: 'SHA-256 基准', exact: true })).toBeVisible();
  await expect(page.getByRole('cell', { name: '12.5 ms', exact: true })).toHaveCount(3);
  await expect(page.getByText('原始日志字节区间 [0, 68)', { exact: true })).toBeVisible();
  await expect(page.getByRole('textbox', { name: '任务输出日志' })).toHaveValue(fixtureLog);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await page.screenshot({ path: `/tmp/remotedeck-benchmark-${testInfo.project.name}.png`, fullPage: true });
  await page.getByLabel('任务类型', { exact: true }).selectOption('system-info');
  await page.getByRole('button', { name: '提交任务', exact: true }).click();
  await expect(page.getByRole('heading', { name: '基准结果', exact: true })).toHaveCount(0);
  expect(model.posts[1]).toEqual({ task_type: 'system-info', parameters: {} });
});

test('benchmark pending, unavailable, corrupt and interrupted records stay distinct', async ({ page }) => {
  const model = await benchmarkFixture(page, base);
  model.state = 'running';
  model.results = async () => ({ status: 409, body: { error: { code: 'results_pending' } } });
  await login(page);
  await page.locator('.job-row').first().click();
  await expect(page.getByText('等待首条测量记录，稍后自动更新。', { exact: true })).toBeVisible();
  model.state = 'failed';
  model.results = async () => ({ status: 404, body: { error: { code: 'results_unavailable' } } });
  await expect(page.getByText('未保存测量记录。', { exact: false })).toBeVisible();
  model.results = async () => ({ status: 200, body: { data: { ...result().data, job_id: 'wrong' }, job_state: 'failed' } });
  await expect(page.getByRole('alert')).toContainText('测量记录格式无效');
  await expect(page.getByRole('table')).toHaveCount(0);
  model.results = async id => ({ status: 200, body: result(id, 'failed', false) });
  await expect(page.getByText('任务已结束，但测量记录不完整。', { exact: false })).toBeVisible();
  await expect(page.getByRole('cell', { name: '未确认结束', exact: true })).toBeVisible();
  await expect(page.locator('.result-heading')).toContainText('任务：失败');
  model.results = async () => ({ status: 500, body: { error: { message: '<img src=x onerror="window.pwned=true">' } } });
  await expect(page.getByRole('alert')).toContainText('下方保留上次读取的记录');
  expect(await page.evaluate(() => 'pwned' in window)).toBe(false);
  await expect(page.locator('.benchmark-results img')).toHaveCount(0);
  model.results = async id => ({ status: 200, body: result(id, 'failed', true) });
  await expect(page.getByText('以下是已保存的测量记录，不代表任务成功。', { exact: false })).toBeVisible();
  await expect(page.locator('.result-heading')).toContainText('任务：失败');
  model.results = async () => ({ status: 401, body: { error: { code: 'unauthorized' } } });
  await expect(page.getByRole('heading', { name: '欢迎回来' })).toBeVisible();
  await expect(page.getByRole('table')).toHaveCount(0);
});

test('late benchmark response cannot overwrite another selected job', async ({ page }) => {
  const model = await benchmarkFixture(page, base);
  let releaseFirst!: () => void; let releaseSecond!: () => void;
  let firstRequested!: () => void; let secondRequested!: () => void;
  const firstWaiting = new Promise<void>(resolve => { firstRequested = resolve; });
  const secondWaiting = new Promise<void>(resolve => { secondRequested = resolve; });
  const firstGate = new Promise<void>(resolve => { releaseFirst = resolve; });
  const secondGate = new Promise<void>(resolve => { releaseSecond = resolve; });
  model.results = async id => {
    if (id === firstID) { firstRequested(); await firstGate; }
    else { secondRequested(); await secondGate; }
    return { status: 200, body: result(id) };
  };
  try {
    await login(page);
    await page.locator('.job-row').first().click();
    await firstWaiting;
    await page.locator('.job-row').nth(1).click();
    releaseFirst();
    await secondWaiting;
    await expect(page.getByText('正在读取测量记录…', { exact: true })).toBeVisible();
    await expect(page.getByRole('table')).toHaveCount(0);
    releaseSecond();
    await expect(page.locator('.result-summary')).toContainText('每次 4 MiB');
    await expect(page.locator('.job-id')).toHaveText('b'.repeat(32));
  } finally { releaseFirst(); releaseSecond(); }
});

test('catalog failures do not enable a fallback task', async ({ page }) => {
  let available = false;
  await page.route(base + '/api/v1/task-types', route => available ? route.continue() : route.fulfill({ status: 503, json: { error: { message: '任务列表暂不可用' } } }));
  await login(page);
  await expect(page.getByRole('alert')).toContainText('任务列表暂不可用');
  await expect(page.getByRole('button', { name: '提交任务', exact: true })).toHaveCount(0);
  available = true;
  await page.getByRole('button', { name: '重试读取任务列表' }).click();
  await expect(page.getByLabel('任务类型', { exact: true })).toBeVisible();
  await expect(page.locator('#task-type option')).toHaveCount(sandbox ? 2 : 1);
});

test('real sandbox benchmark submits through browser and survives reload', async ({ page }, testInfo) => {
  test.skip(!sandbox, 'requires opt-in delegated user systemd and Bubblewrap');
  await login(page);
  await page.getByLabel('任务类型', { exact: true }).selectOption('sha256-benchmark');
  await page.getByLabel('每次数据量（MiB）', { exact: true }).fill('1');
  await page.getByLabel('重复次数', { exact: true }).fill('3');
  await page.getByLabel('总超时（秒）', { exact: true }).fill('10');
  await page.getByRole('button', { name: '提交任务', exact: true }).click();
  await expect(page.locator('.result-heading')).toContainText('任务：已完成');
  await expect(page.locator('.result-summary')).toContainText('已保存 3 / 3 次记录');
  const log = page.getByRole('textbox', { name: '任务输出日志' });
  await expect(log).toHaveValue(/^[a-f0-9]{64}  -\n[a-f0-9]{64}  -\n[a-f0-9]{64}  -\n$/);
  const original = await log.inputValue();
  await page.reload();
  await page.locator('.job-row').first().click();
  await expect(page.locator('.result-summary')).toContainText('已保存 3 / 3 次记录');
  await expect(log).toHaveValue(original);
  await page.getByLabel('任务类型', { exact: true }).selectOption('sha256-benchmark');
  await page.getByLabel('每次数据量（MiB）', { exact: true }).fill('1');
  await page.getByLabel('重复次数', { exact: true }).fill('3');
  await page.getByLabel('总超时（秒）', { exact: true }).fill('10');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await page.screenshot({ path: `/tmp/remotedeck-benchmark-real-${testInfo.project.name}.png`, fullPage: true });
  // Regression: losing the systemd-run client must not skip service cleanup.
  const exited = once(process, 'exit');
  process.kill('SIGKILL');
  await exited;
  expect(process.signalCode).toBe('SIGKILL');
  expect(execFileSync('systemctl', ['--user', 'show', unit, '--property=ActiveState', '--value'], { encoding: 'utf8', timeout: 10_000 }).trim()).toBe('active');
});
