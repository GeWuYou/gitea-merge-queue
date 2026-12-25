import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { AnalyticsResponse, OverviewResponse } from '@/api/client'
import { useUIStore } from '@/stores/uiStore'
import { PlatformImpactCard } from './PlatformImpactCard'

const ANALYTICS: AnalyticsResponse = {
  window: '30d',
  bucket_unit: 'day',
  generated_at: '2026-12-20T12:00:00Z',
  data_since: '2026-11-20T00:00:00Z',
  summary: {
    merged_by_queue: 58,
    merged_externally: 2,
    automation_rate: 96.7,
    removed_total: 0,
    enqueued_total: 61,
    branch_updates: 14,
    ejected_total: 3,
    merge_success_rate: 95.1,
    cancelled_main_ci: 9,
    cancelled_superseded_main_ci: 2,
    cancelled_queued_pr_ci: 6,
    cancelled_candidate_ci: 1,
    speculative_trains_promoted: 5,
    batch_ci_runs_saved: 6,
    batches_created: 4,
    batches_merged: 3,
    avg_lead_time_sec: 420,
    p50_lead_time_sec: 360,
    p95_lead_time_sec: 900,
    lead_time_samples: 58,
    avg_wait_time_sec: 120,
    p50_wait_time_sec: 90,
    p95_wait_time_sec: 300,
    avg_ci_time_sec: 300,
    p95_ci_time_sec: 600,
    oldest_queued_age_sec: 1800,
    automated_actions: 90,
  },
  runtime: {
    started_at: '2026-11-20T00:00:00Z',
    uptime_sec: 86400,
    managed_repos: 5,
    paused_repos: 1,
    unprotected_repos: 0,
  },
  trends: [],
  repos: [],
  ejection_reasons: [],
  webhook: { received_24h: 0, accepted_24h: 0, ignored_24h: 0, invalid_sig_24h: 0, failed_24h: 0 },
}

const OVERVIEW: OverviewResponse = {
  version: '0.15.0',
  bot_login: 'mr-bot',
  forge_type: 'gitea',
  forge_url: 'https://gitea.example.invalid',
  global_enabled: true,
  global_dry_run: false,
  active_heads: 2,
  total_queued: 4,
  merged_24h: 8,
  ejected_24h: 1,
  managed_repos: 5,
  pools: [],
}

describe('PlatformImpactCard', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('zh-CN')
  })

  afterEach(() => {
    cleanup()
  })

  it('removes inline subtext from all 8 KPI cards and exposes breakdown in click/hover popover', async () => {
    render(<PlatformImpactCard analytics={ANALYTICS} overview={OVERVIEW} isLoading={false} windowLabel="30 天" />)

    // All 8 KPI cards render cleanly with a single <dd> value each (no inline subtext).
    const cardKeys = [
      'auto_merged',
      'branch_updates',
      'ejected',
      'saved_ci',
      'live_load',
      'lead_time',
      'wait_vs_ci',
      'automated_actions',
    ]
    for (const key of cardKeys) {
      const card = screen.getByTestId(`kpi-card-${key}`)
      expect(card.querySelectorAll('dd')).toHaveLength(1)
    }

    // Previously shown inline subtexts are hidden until popover opens.
    expect(screen.queryByText(/外部手动 2/)).not.toBeInTheDocument()
    expect(screen.queryByText(/免去人工逐个同步主干并重跑 CI/)).not.toBeInTheDocument()

    // Clicking the info trigger opens structured breakdown popover.
    const autoMergedTrigger = screen.getByRole('button', { name: /自动合入 PR/ })
    fireEvent.click(autoMergedTrigger)

    const popover = await screen.findByTestId('kpi-popover-auto_merged')
    expect(popover).toHaveTextContent('外部手动')
    expect(popover).toHaveTextContent('96.7%')
    expect(popover).toHaveTextContent('2')

    // Saved CI popover includes batch ROI rows.
    fireEvent.click(autoMergedTrigger)
    const savedCITrigger = screen.getByRole('button', { name: /取消冗余 main CI/ })
    fireEvent.click(savedCITrigger)
    const savedPopover = await screen.findByTestId('kpi-popover-saved_ci')
    expect(savedPopover).toHaveTextContent('9')
    expect(savedPopover).toHaveTextContent('6')
    expect(savedPopover).toHaveTextContent('3')
    expect(savedPopover).toHaveTextContent('投机列车晋升')
    expect(savedPopover).toHaveTextContent('5')
    expect(savedPopover).toHaveTextContent('取代的 main CI')

    // SLO latency strip renders P95 lead time, wait P50/P95, and oldest queued age.
    const sloStrip = screen.getByTestId('slo-latency-strip')
    expect(sloStrip).toHaveTextContent('15m')
    expect(sloStrip).toHaveTextContent('1m 30s / 5m')
    expect(sloStrip).toHaveTextContent('30m')
  })
})
