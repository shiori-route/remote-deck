export type State = 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled' | 'timed_out';
export type Job = {
  id: string; sequence: number; task_type: string; state: State;
  created_at: string; started_at: string | null; completed_at: string | null;
  exit_code: number | null; error: string;
};
export type Parameter = { name: string; min: number; max: number };
export type TaskType = { name: string; description: string; timeout_seconds: number; parameters?: Parameter[] };
export type Trial = {
  index: number; execution_id: string; started_at: string; completed_at?: string;
  elapsed_ns: number; state: State; exit_code: number | null; error?: string;
  log_start: number; log_end: number;
};
export type BenchmarkReport = {
  version: number; job_id: string; executable: string; args: string[]; environment: string[];
  input: string; input_bytes: number; requested_runs: number; timeout_seconds: number;
  timing_scope: string; state: State; complete: boolean; runs: Trial[];
};
export type BenchmarkResponse = { data: BenchmarkReport; job_state: State };
export type ResultPhase = 'loading' | 'ready' | 'pending' | 'unavailable' | 'error';

export const labels: Record<State, string> = { queued: '排队中', running: '运行中', succeeded: '已完成', failed: '失败', cancelled: '已取消', timed_out: '已超时' };
export const terminal = (state: State) => state !== 'queued' && state !== 'running';
export const taskName = (type: string) => type === 'system-info' ? '系统信息' : type === 'sha256-benchmark' ? 'SHA-256 基准' : type;
export const date = (value: string | null | undefined) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—';

// Support only forms we understand; the backend remains the validation authority.
export function supportedTasks(value: unknown): TaskType[] {
  if (!Array.isArray(value)) throw new Error('任务列表格式无效，请重试。');
  return value.filter((item): item is TaskType => {
    if (!item || !Number.isSafeInteger(item.timeout_seconds) || item.timeout_seconds <= 0) return false;
    if (item.name === 'system-info') return true;
    if (item.name !== 'sha256-benchmark' || !Array.isArray(item.parameters) || item.parameters.length !== 3) return false;
    return ['size_mib', 'repeat', 'timeout_seconds'].every(name => {
      const matches = item.parameters.filter((p: Parameter) => p?.name === name);
      return matches.length === 1 && Number.isSafeInteger(matches[0].min) && Number.isSafeInteger(matches[0].max)
        && matches[0].min > 0 && matches[0].max >= matches[0].min;
    });
  });
}

// An unreadable/corrupted report must not break the whole console or become a
// fabricated successful measurement. Rendering uses only validated fields.
export function benchmarkResponse(value: unknown, id: string): BenchmarkResponse {
  const state = (v: unknown): v is State => typeof v === 'string' && Object.hasOwn(labels, v);
  const integer = (v: unknown, min: number, max = Number.MAX_SAFE_INTEGER) => Number.isSafeInteger(v) && Number(v) >= min && Number(v) <= max;
  const time = (v: unknown) => typeof v === 'string' && Number.isFinite(Date.parse(v));
  const strings = (v: unknown) => Array.isArray(v) && v.every(x => typeof x === 'string');
  const invalid = () => { throw new Error('测量记录格式无效，无法展示结果。'); };
  if (!value || typeof value !== 'object' || !('data' in value) || !('job_state' in value) || !state(value.job_state)) return invalid();
  const r = value.data as BenchmarkReport | null;
  if (!r || r.version !== 1 || r.job_id !== id || !state(r.state) || typeof r.complete !== 'boolean'
    || typeof r.executable !== 'string' || !strings(r.args) || !strings(r.environment) || typeof r.input !== 'string'
    || typeof r.timing_scope !== 'string' || !integer(r.input_bytes, 1, 64 * 1048576)
    || !integer(r.requested_runs, 1, 10) || !integer(r.timeout_seconds, 1, 60)
    || !Array.isArray(r.runs) || r.runs.length > r.requested_runs) return invalid();
  for (const [index, run] of r.runs.entries()) {
    if (!run || run.index !== index + 1 || typeof run.execution_id !== 'string' || !/^[a-f0-9]{32}$/.test(run.execution_id)
      || !time(run.started_at) || (run.completed_at !== undefined && !time(run.completed_at))
      || !state(run.state) || !integer(run.elapsed_ns, 0) || (run.exit_code !== null && !integer(run.exit_code, -1, 255))
      || (run.error !== undefined && typeof run.error !== 'string')
      || !integer(run.log_start, 0, 4 << 20) || !integer(run.log_end, run.log_start, 4 << 20)) return invalid();
  }
  return value as BenchmarkResponse;
}
