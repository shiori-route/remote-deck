import type { Page } from '@playwright/test';
import type { BenchmarkResponse, Job, State } from '../src/tasks';

const time = '2026-12-05T01:02:03Z';
export const firstID = 'a'.repeat(32);
export const secondID = 'b'.repeat(32);
export const fixtureLog = ('e'.repeat(64) + '  -\n').repeat(3);
export type ResultReply = { status: number; body: unknown };

export function result(id = firstID, state: State = 'succeeded', complete = true): BenchmarkResponse {
  return { job_state: state, data: {
    version: 1, job_id: id, executable: '/usr/bin/sha256sum', args: [], environment: ['PATH=/usr/bin:/bin', 'LANG=C', 'HOME=/work'],
    input: 'zero bytes on stdin', input_bytes: (id === firstID ? 1 : 4) * 1048576, requested_runs: 3, timeout_seconds: 10,
    timing_scope: 'test-only response', state: complete ? 'succeeded' : 'running', complete,
    runs: Array.from({ length: complete ? 3 : 1 }, (_, index) => ({ index: index + 1, execution_id: ['d', 'e', 'f'][index].repeat(32), started_at: time, completed_at: complete ? '2026-12-05T01:02:03.0125Z' : undefined,
      elapsed_ns: complete ? 12500000 : 0, state: complete ? 'succeeded' : 'running', exit_code: complete ? 0 : null, log_start: index * 68, log_end: complete ? (index + 1) * 68 : 0 })),
  } };
}

// Browser state fixtures only. Real execution is tested separately through a
// delegated service; these fixtures never claim to have produced measurements.
export async function benchmarkFixture(page: Page, base: string) {
  const model = {
    state: 'succeeded' as State,
    posts: [] as { task_type: string; parameters: Record<string, number> }[],
    results: async (id: string): Promise<ResultReply> => ({ status: 200, body: result(id, model.state) }),
  };
  const jobs = (): Job[] => [firstID, secondID, 'c'.repeat(32)].map((id, i) => ({
    id, sequence: i + 1, task_type: i === 2 ? 'system-info' : 'sha256-benchmark', state: model.state,
    created_at: time, started_at: time, completed_at: model.state === 'running' ? null : time,
    exit_code: model.state === 'succeeded' ? 0 : null, error: model.state === 'failed' ? 'execution outcome unknown' : '',
  }));
  await page.route(base + '/api/v1/task-types', route => route.fulfill({ json: { data: [
    { name: 'system-info', description: 'System information', timeout_seconds: 10 },
    { name: 'sha256-benchmark', description: 'SHA-256 benchmark', timeout_seconds: 60, parameters: [
      { name: 'size_mib', min: 1, max: 64 }, { name: 'repeat', min: 1, max: 10 }, { name: 'timeout_seconds', min: 1, max: 60 },
    ] },
  ] } }));
  await page.route(base + '/api/v1/jobs**', async route => {
    const url = new URL(route.request().url());
    const tail = url.pathname.slice('/api/v1/jobs'.length);
    if (!tail) {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON(); model.posts.push(body);
        return route.fulfill({ status: 201, json: { data: jobs()[body.task_type === 'system-info' ? 2 : 0] } });
      }
      return route.fulfill({ json: { data: jobs(), next_after: 3 } });
    }
    const [id, operation] = tail.slice(1).split('/');
    if (operation === 'results') {
      const response = await model.results(id);
      return route.fulfill({ status: response.status, json: response.body });
    }
    if (operation === 'logs') {
      const offset = Number(url.searchParams.get('offset') || 0);
      const bytes = Buffer.from(fixtureLog);
      return route.fulfill({ body: bytes.subarray(offset), contentType: 'application/octet-stream', headers: { 'X-Next-Offset': String(bytes.length), 'X-Job-State': model.state } });
    }
    return route.fulfill({ json: { data: jobs().find(job => job.id === id) } });
  });
  return model;
}
