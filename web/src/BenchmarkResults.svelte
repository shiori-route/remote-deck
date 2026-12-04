<script lang="ts">
  import { date, labels, terminal, type BenchmarkReport, type ResultPhase, type State } from './tasks';
  let { report, phase, error, jobState }: { report: BenchmarkReport | null; phase: ResultPhase; error: string; jobState: State } = $props();
  const duration = (ns: number) => `${(ns / 1_000_000).toLocaleString('zh-CN', { maximumFractionDigits: 2 })} ms`;
</script>

<section class="benchmark-results" aria-labelledby="results-title">
  <div class="result-heading"><h3 id="results-title">基准结果</h3><span>任务：{labels[jobState]}</span></div>
  {#if phase === 'loading'}<p role="status">正在读取测量记录…</p>
  {:else if phase === 'pending'}<p role="status">等待首条测量记录，稍后自动更新。</p>
  {:else if phase === 'unavailable'}<p role="status">未保存测量记录。可查看任务状态和原始日志了解原因。</p>
  {:else if phase === 'error'}<p class="error" role="alert">{error} {report ? '下方保留上次读取的记录。' : ''} 将自动重试。</p>{/if}
  {#if report}
    {#if terminal(jobState) && !report.complete}
      <p class="result-notice" role="status">任务已结束，但测量记录不完整。未确认结束的记录不能视为成功，也不表示进程仍在运行。</p>
    {:else if terminal(jobState) && jobState !== 'succeeded'}
      <p class="result-notice" role="status">以下是已保存的测量记录，不代表任务成功。请以任务最终状态为准。</p>
    {:else if !terminal(jobState) && report.complete}
      <p class="result-notice" role="status">测量记录已写完，等待任务最终状态。</p>
    {/if}
    <p class="result-summary">每次 {report.input_bytes / 1048576} MiB · 已保存 {report.runs.length} / {report.requested_runs} 次记录 · 总超时 {report.timeout_seconds} 秒</p>
    {#if report.runs.length}
      <table class="trial-table"><caption>逐次测量记录</caption><thead><tr><th scope="col">次数</th><th scope="col">记录状态</th><th scope="col">耗时</th><th scope="col">退出码</th></tr></thead><tbody>
        {#each report.runs as run}
          <tr><th scope="row">{run.index}</th><td>{run.state === 'running' && terminal(jobState) ? '未确认结束' : labels[run.state]}</td><td>{run.completed_at ? duration(run.elapsed_ns) : '—'}</td><td>{run.exit_code ?? '—'}</td></tr>
          <tr class="trial-evidence"><td colspan="4"><span>原始日志字节区间 [{run.log_start}, {run.log_end})</span>{#if run.error}<p class="error">{run.error}</p>{/if}<details><summary>执行时间与标识</summary><p>开始：{date(run.started_at)}<br />结束：{date(run.completed_at)}<br />执行 ID：<code>{run.execution_id}</code></p></details></td></tr>
        {/each}
      </tbody></table>
    {:else}<p>尚无逐次测量记录。</p>{/if}
    <p class="result-method">计时包含沙箱启动、输入传输和清理；不含记录写盘开销，不代表纯算法吞吐率。</p>
    <details class="result-command"><summary>执行配置</summary><p>程序：<code>{report.executable}</code><br />参数：<code>{JSON.stringify(report.args)}</code><br />输入：{report.input}<br />环境：<code>{report.environment.join(' · ')}</code></p></details>
  {/if}
</section>
