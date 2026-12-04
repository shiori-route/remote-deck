<script lang="ts">
  import { taskName, type TaskType } from './tasks';

  let { tasks, busy, error, retry, submit }: {
    tasks: TaskType[] | null; busy: boolean; error: string;
    retry: () => void; submit: (type: string, parameters: Record<string, number>) => Promise<void>;
  } = $props();
  let choice = $state('system-info');
  let size = $state<number | undefined>(16);
  let repeat = $state<number | undefined>(3);
  let timeout = $state<number | undefined>(30);
  let validation = $state('');
  const selected = $derived(tasks?.find(task => task.name === choice));
  const bounds = (name: string) => selected?.parameters?.find(p => p.name === name);
  $effect(() => { if (tasks && !tasks.some(task => task.name === choice)) choice = tasks[0]?.name ?? ''; });

  async function send(event: SubmitEvent) {
    event.preventDefault(); validation = '';
    if (busy || !selected) return;
    const parameters: Record<string, number> = {};
    if (choice === 'sha256-benchmark') {
      for (const [name, value] of [['size_mib', size], ['repeat', repeat], ['timeout_seconds', timeout]] as const) {
        const limit = bounds(name);
        if (!limit || value === undefined || !Number.isInteger(value) || value < limit.min || value > limit.max) {
          validation = '请填写范围内的整数参数。'; return;
        }
        parameters[name] = value;
      }
    }
    await submit(choice, parameters);
  }
</script>

<form class="submit-card task-form" onsubmit={send} aria-labelledby="submit-title">
  <div class="task-form-heading"><div class="task-icon" aria-hidden="true">&gt;_</div><div><span class="card-kicker">预定义任务</span><h2 id="submit-title">提交任务</h2></div></div>
  {#if error}
    <p class="error" role="alert">{error}</p><button type="button" class="quiet" onclick={retry} disabled={busy}>重试读取任务列表</button>
  {:else if tasks === null}
    <p role="status">正在读取可用任务…</p>
  {:else if !tasks.length}
    <p role="status">服务当前没有可通过此页面提交的任务。</p>
  {:else}
    <div class="task-controls">
      <div class="field"><label for="task-type">任务类型</label><div class="select-wrap"><select id="task-type" bind:value={choice} disabled={busy} onchange={() => validation = ''}>{#each tasks as task}<option value={task.name}>{taskName(task.name)}</option>{/each}</select></div></div>
      {#if choice === 'sha256-benchmark'}
        <div class="field"><label for="benchmark-size">每次数据量（MiB）</label><input id="benchmark-size" type="number" inputmode="numeric" step="1" min={bounds('size_mib')?.min} max={bounds('size_mib')?.max} bind:value={size} required disabled={busy} /><small>{bounds('size_mib')?.min}–{bounds('size_mib')?.max} MiB · 全零输入</small></div>
        <div class="field"><label for="benchmark-repeat">重复次数</label><input id="benchmark-repeat" type="number" inputmode="numeric" step="1" min={bounds('repeat')?.min} max={bounds('repeat')?.max} bind:value={repeat} required disabled={busy} /><small>{bounds('repeat')?.min}–{bounds('repeat')?.max} 次 · 顺序执行</small></div>
        <div class="field"><label for="benchmark-timeout">总超时（秒）</label><input id="benchmark-timeout" type="number" inputmode="numeric" step="1" min={bounds('timeout_seconds')?.min} max={bounds('timeout_seconds')?.max} bind:value={timeout} required disabled={busy} /><small>{bounds('timeout_seconds')?.min}–{bounds('timeout_seconds')?.max} 秒 · 所有重复共用</small></div>
      {/if}
    </div>
    <div class="task-form-footer"><p>{choice === 'sha256-benchmark' ? '测量包含启动、输入传输与清理开销。任一次失败后停止后续重复。' : `读取 Linux 内核与主机信息，最长 ${selected?.timeout_seconds ?? 10} 秒。`}</p><button class="primary" type="submit" disabled={busy || !selected}>{busy ? '处理中…' : '提交任务'}</button></div>
    {#if validation}<p class="error" role="alert">{validation}</p>{/if}
  {/if}
</form>
