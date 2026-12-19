/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  screen,
  within,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  pricingOptions,
  applyPriceSyncSelections,
  pricingValuesByModel,
} from '@/features/model-pricing/pricing'
import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { SyncPriceCell } from '../models/upstream-price-cells'
import { UpstreamRatioSync } from '../models/upstream-ratio-sync'
import {
  getSyncExpressionPricing,
  getSyncPriceLines,
  type PricingSourceSelections,
} from '../models/upstream-ratio-sync-helpers'
import { UpstreamRatioSyncTable } from '../models/upstream-ratio-sync-table'
import type { PricingSyncModels } from '../types'

const expression = 'tier("base", p * 2 + cr * 0 + c * 8)'
const sources = [
  {
    id: -201,
    name: 'OpenAI',
    base_url: 'https://developers.openai.com/api/docs/pricing.md',
    status: 1,
    type: 0,
  },
  {
    id: -202,
    name: 'DeepSeek',
    base_url: 'https://api-docs.deepseek.com/zh-cn/quick_start/pricing/',
    status: 1,
    type: 0,
  },
]
const checkRequest = { channel_ids: [-201, -202], include_unchanged: true }
const differences = {
  m: {
    model_ratio: {
      current: 0.5,
      upstreams: { upstream: 1 },
      confidence: { upstream: true },
    },
    completion_ratio: {
      current: 2,
      upstreams: { upstream: 4 },
      confidence: { upstream: true },
    },
  },
}
const prices: PricingSyncModels = {
  m: {
    current: { model_ratio: 0.5, completion_ratio: 2, billing_mode: 'ratio' },
    upstreams: {
      upstream: {
        model_ratio: 1,
        completion_ratio: 4,
        cache_ratio: 0,
        billing_mode: 'ratio',
      },
    },
  },
}
function TableFixture(props: { prices: PricingSyncModels }) {
  const [selectedSources, setSelectedSources] =
    useState<PricingSourceSelections>({})
  return (
    <UpstreamRatioSyncTable
      prices={props.prices}
      differences={differences}
      selectedSources={selectedSources}
      isDisabled={false}
      isSyncing={false}
      onSelectPrices={(selections) =>
        setSelectedSources((previous) => ({
          ...previous,
          ...Object.fromEntries(
            selections.map((selection) => [selection.model, selection.source])
          ),
        }))
      }
      onUnselectPrices={(models) =>
        setSelectedSources((previous) =>
          Object.fromEntries(
            Object.entries(previous).filter(
              ([model]) => !models.includes(model)
            )
          )
        )
      }
    />
  )
}
function renderSync() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <UpstreamRatioSync />
    </QueryClientProvider>
  )
  return { user: userEvent.setup(), client }
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useSystemConfigStore
    .getState()
    .setConfig({ currency: DEFAULT_CURRENCY_CONFIG })
})

describe('pricing synchronization', () => {
  it('shows every dollar price inline, including explicit zero cache and audio prices', () => {
    render(<TableFixture prices={prices} />)
    expect(screen.queryAllByText('Model ratio')).toHaveLength(0)
    expect(screen.getAllByText('$2')).toHaveLength(2)
    expect(screen.getByText('$8')).toBeVisible()
    expect(screen.getByText('$0')).toBeVisible()
    expect(screen.getByText('Cache Read')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: /details/i })
    ).not.toBeInTheDocument()
    expect(
      getSyncPriceLines(
        {
          model_ratio: 2,
          audio_ratio: 3,
          audio_completion_ratio: 4,
          image_ratio: 0,
        },
        (key) => key
      )
    ).toEqual([
      { label: 'Input', value: '$4' },
      { label: 'Image input', value: '$0' },
      { label: 'Audio input', value: '$12' },
      { label: 'Audio output', value: '$48' },
    ])
  })

  it('parses expression prices inline while copying the unchanged source expression', async () => {
    render(
      <TableFixture
        prices={{
          m: {
            current: {},
            upstreams: {
              upstream: {
                billing_mode: 'tiered_expr',
                billing_expr: expression,
              },
            },
          },
        }}
      />
    )
    expect(screen.queryByText(expression)).not.toBeInTheDocument()
    expect(screen.getByText('$2')).toBeVisible()
    expect(screen.getByText('$8')).toBeVisible()
    expect(screen.getByText('$0')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Copy billing expression' })
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: /details/i })
    ).not.toBeInTheDocument()
    const user = userEvent.setup()
    const copy = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue()
    await user.click(
      screen.getByRole('button', { name: 'Copy billing expression' })
    )
    expect(copy).toHaveBeenCalledWith(expression)
  })

  it('shows every parsed tier and falls back to the full expression when pricing cannot be parsed safely', () => {
    const tiered =
      'len <= 272000 ? tier("0_272k", p * 2 + cr * 0.2 + cc * 2.5 + cc12h * 5 + c * 12) : tier("272k_plus", p * 4 + cr * 0.4 + cc * 5 + cc12h * 10 + c * 18)'
    const custom = 'tier("custom", p * 2 + c * 8) * max(1, param("factor"))'
    render(
      <TableFixture
        prices={{
          tiered: {
            current: {},
            upstreams: {
              upstream: { billing_mode: 'tiered_expr', billing_expr: tiered },
            },
          },
          custom: {
            current: {},
            upstreams: {
              upstream: { billing_mode: 'tiered_expr', billing_expr: custom },
            },
          },
        }}
      />
    )
    expect(screen.queryByText(tiered)).not.toBeInTheDocument()
    expect(screen.getByText('Full input length <= 272,000')).toBeVisible()
    expect(screen.getByText('272k_plus')).toBeVisible()
    expect(screen.getAllByText('Cache Write (12h)')).toHaveLength(2)
    expect(
      screen.getAllByRole('definition').map((cell) => cell.textContent)
    ).toEqual([
      '$2',
      '$12',
      '$0.2',
      '$2.5',
      '$5',
      '$4',
      '$18',
      '$0.4',
      '$5',
      '$10',
    ])
    expect(screen.getByText(custom)).toBeVisible()
  })

  it('shows an explicit zero price only in the tier that defines it', () => {
    const parsed = getSyncExpressionPricing(
      'len <= 100 ? tier("short", p * 2 + c * 8 + cr * 0) : tier("long", p * 4 + c * 12)',
      (key) => key
    )
    expect(
      parsed?.tiers.map((tier) =>
        tier.lines.filter((line) => line.label === 'Cache Read')
      )
    ).toEqual([[{ label: 'Cache Read', value: '$0' }], []])
  })

  it('updates the tier threshold when the interface language changes', async () => {
    const billingExpr =
      'len <= 272000 ? tier("short", p * 1) : tier("long", p * 2)'
    render(
      <SyncPriceCell
        values={{ billing_mode: 'tiered_expr', billing_expr: billingExpr }}
      />
    )
    const thresholds = {
      en: '272,000',
      zhCN: '272,000',
      zhTW: '272,000',
      fr: '272\u202f000',
      ja: '272,000',
      ru: '272\u00a0000',
      vi: '272.000',
      'invalid locale': (272000).toLocaleString(),
    }
    try {
      for (const [language, threshold] of Object.entries(thresholds)) {
        await act(() => i18next.changeLanguage(language))
        expect(screen.getByText(/^Full input length/).textContent).toBe(
          `Full input length <= ${threshold}`
        )
      }
    } finally {
      await act(() => i18next.changeLanguage('en'))
    }
  })

  it.each([
    'tier("invalid", p * 1e309 + c * 8)',
    'tier("base", p * 2) * (header("speed") == "fast" ? 1e309 : 1)',
    'len <= 100 ? tier("token", p * 2) : tier("request", fixed(0.1))',
    'tier("base", p * 2 + c * 8) * image_count',
  ])(
    'keeps the source when it cannot be quoted per million tokens: %s',
    (source) => {
      expect(getSyncExpressionPricing(source, (key) => key)).toBeNull()
    }
  )

  it('shows a mobile comparison list and preserves source-wide selection', async () => {
    const original = window.matchMedia
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
      ...original(query),
      matches: query === '(max-width: 640px)',
    }))
    render(<TableFixture prices={prices} />)
    const user = userEvent.setup()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    expect(screen.getByText('m')).toBeVisible()
    await user.click(
      screen.getByRole('checkbox', { name: 'Select all prices from upstream' })
    )
    const source = screen.getByRole('checkbox', {
      name: 'Select price for m from upstream',
    })
    expect(source).toBeChecked()
    source.focus()
    await user.keyboard(' ')
    expect(source).not.toBeChecked()
    expect(source).toHaveFocus()
  })

  it('selects one complete source per model and keeps filtered-out selections', async () => {
    const candidates: PricingSyncModels = {
      ...prices,
      z: {
        current: { model_ratio: 1, billing_mode: 'ratio' },
        upstreams: { upstream: { model_price: 0, billing_mode: 'ratio' } },
      },
    }
    candidates.m = {
      ...candidates.m,
      upstreams: {
        ...candidates.m.upstreams,
        alternative: { billing_mode: 'tiered_expr', billing_expr: expression },
      },
    }
    render(<TableFixture prices={candidates} />)
    const user = userEvent.setup()
    const first = screen.getByRole('checkbox', {
      name: 'Select price for m from upstream',
    })
    await user.click(first)
    await user.click(
      screen.getByRole('checkbox', {
        name: 'Select price for m from alternative',
      })
    )
    expect(first).not.toBeChecked()
    expect(
      screen.getByRole('checkbox', {
        name: 'Select price for m from alternative',
      })
    ).toBeChecked()
    await user.click(
      screen.getByRole('checkbox', { name: 'Select all prices from upstream' })
    )
    expect(first).toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: 'Select price for z from upstream' })
    ).toBeChecked()
    await user.type(screen.getByRole('textbox', { name: 'Search models' }), 'm')
    await waitFor(() =>
      expect(
        screen.queryByRole('checkbox', {
          name: 'Select price for z from upstream',
        })
      ).not.toBeInTheDocument()
    )
    await user.click(
      screen.getByRole('checkbox', { name: 'Select all prices from upstream' })
    )
    await user.clear(screen.getByRole('textbox', { name: 'Search models' }))
    expect(
      await screen.findByRole('checkbox', {
        name: 'Select price for z from upstream',
      })
    ).toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: 'Select price for m from upstream' })
    ).not.toBeChecked()
  })

  it('replaces the selected pricing bundle without mixing legacy fields into expressions', () => {
    const options = pricingOptions({
      ModelRatio: '{"m":1,"untouched":2}',
      CompletionRatio: '{"m":2}',
      CacheRatio: '{"m":0.5}',
    })
    const applied = applyPriceSyncSelections(options, {
      m: {
        billing_mode: 'tiered_expr',
        billing_expr: expression,
        model_ratio: 9,
        model_price: 1,
      },
    })
    expect(pricingValuesByModel(applied).get('m')).toEqual({
      'billing_setting.billing_mode': 'tiered_expr',
      'billing_setting.billing_expr': expression,
    })
    expect(pricingValuesByModel(applied).get('untouched')).toEqual({
      ModelRatio: 2,
    })
    const legacy = applyPriceSyncSelections(applied, {
      m: { model_ratio: 1, completion_ratio: 4, cache_ratio: 0 },
    })
    expect(pricingValuesByModel(legacy).get('m')).toEqual({
      'billing_setting.billing_mode': 'ratio',
      ModelRatio: 1,
      CompletionRatio: 4,
      CacheRatio: 0,
    })
  })

  it('previews the expression, rejects a stale save and reloads before applying without residual ratio differences', async () => {
    let version = 'v1'
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/ratio_sync/channels') {
        return { data: { success: true, data: sources } }
      }
      return {
        data: {
          success: true,
          data: {
            entries: [
              {
                model_name: 'm',
                version,
                configured: { ModelRatio: 1, CompletionRatio: 2 },
                effective: { ModelRatio: 1, CompletionRatio: 2 },
              },
            ],
            empty_version: 'empty',
            options: pricingOptions({
              ModelRatio: '{"m":1,"untouched":2}',
              CompletionRatio: '{"m":2}',
            }),
          },
        },
      }
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          differences: {
            m: {
              billing_expr: {
                current: null,
                upstreams: { 'OpenAI(-201)': expression },
                confidence: { 'OpenAI(-201)': true },
              },
            },
          },
          prices: {
            m: {
              current: {
                model_ratio: 1,
                completion_ratio: 2,
                billing_mode: 'ratio',
              },
              upstreams: {
                'OpenAI(-201)': {
                  billing_mode: 'tiered_expr',
                  billing_expr: expression,
                },
              },
            },
          },
          test_results: [{ name: 'OpenAI(-201)', status: 'success' }],
        },
      },
    })
    const patch = vi
      .spyOn(api, 'patch')
      .mockResolvedValueOnce({
        data: {
          success: false,
          message: 'Model pricing changed; reload before saving',
        },
      })
      .mockResolvedValue({ data: { success: true } })
    const { user, client } = renderSync()
    await user.click(
      await screen.findByRole('button', { name: 'Check official prices' })
    )
    await user.click(
      await screen.findByRole('checkbox', {
        name: 'Select price for m from OpenAI',
      })
    )
    expect(screen.getByText('1 selected models')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Clear selection' }))
    expect(screen.getByRole('button', { name: 'Apply Sync' })).toBeDisabled()
    await user.click(
      screen.getByRole('checkbox', {
        name: 'Select price for m from OpenAI',
      })
    )
    await user.click(screen.getByRole('button', { name: 'Apply Sync' }))
    const preview = screen.getByRole('alertdialog', {
      name: 'Preview price changes',
    })
    expect(within(preview).getByText(/Expression pricing/)).toHaveTextContent(
      'Input: $2'
    )
    expect(within(preview).getByText(/Expression pricing/)).toHaveTextContent(
      'Output: $8'
    )
    expect(within(preview).queryByText(expression)).not.toBeInTheDocument()
    expect(patch).not.toHaveBeenCalled()
    await user.click(
      within(preview).getByRole('button', { name: 'Confirm Changes' })
    )
    expect(
      await screen.findByText('Model pricing changed; reload before saving')
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Confirm Changes' })
    ).toBeDisabled()
    version = 'v2'
    await user.click(screen.getByRole('button', { name: 'Reload pricing' }))
    await user.click(
      await screen.findByRole('checkbox', {
        name: 'Select price for m from OpenAI',
      })
    )
    await user.click(screen.getByRole('button', { name: 'Apply Sync' }))
    await user.click(screen.getByRole('button', { name: 'Confirm Changes' }))
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(await screen.findByText('No price differences found')).toBeVisible()
    expect(patch).toHaveBeenLastCalledWith('/api/option/model_pricing', {
      changes: [
        {
          model_name: 'm',
          expected_version: 'v2',
          pricing: {
            'billing_setting.billing_mode': 'tiered_expr',
            'billing_setting.billing_expr': expression,
          },
        },
      ],
    })
    expect(post).toHaveBeenCalledTimes(2)
    expect(
      get.mock.calls.filter(([url]) => url === '/api/option/model_pricing')
        .length
    ).toBeGreaterThanOrEqual(2)
    client.clear()
  })
})

it('preserves upstream expression text so a repeated comparison remains unchanged', () => {
  const source =
    'tier("base", p * 2 + c * 8) * (header("service-tier") == "fast" ? 2 : 1)'
  const after = applyPriceSyncSelections(pricingOptions({}), {
    model: { billing_mode: 'tiered_expr', billing_expr: source },
  })
  expect(
    pricingValuesByModel(after).get('model')?.['billing_setting.billing_expr']
  ).toBe(source)
})

it('shows immutable vendor links and fetches only official source IDs after a manual check', async () => {
  const docs = [
    ...sources,
    {
      id: 7,
      name: 'User channel',
      base_url: 'https://example.test',
      status: 1,
      type: 1,
    },
    {
      id: -100,
      name: 'Legacy preset',
      base_url: 'https://example.test',
      status: 1,
      type: 0,
    },
    {
      id: -101,
      name: 'Other preset',
      base_url: 'https://example.test',
      status: 1,
      type: 0,
    },
  ]
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/ratio_sync/channels'
          ? docs
          : {
              entries: [],
              options: pricingOptions({}),
              empty_version: 'empty',
            },
    },
  }))
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        differences: {},
        prices: {},
        test_results: [
          { name: 'OpenAI(-201)', status: 'success' },
          { name: 'DeepSeek(-202)', status: 'success' },
        ],
      },
    },
  })
  const { user, client } = renderSync()
  for (const source of sources) {
    const link = await screen.findByRole('link', { name: source.name })
    expect(link).toHaveAttribute('href', source.base_url)
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  }
  expect(screen.getAllByRole('link')).toHaveLength(2)
  expect(screen.queryByText(/User channel|preset/)).not.toBeInTheDocument()
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Select price sources' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('No price differences found')
  ).not.toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
  await user.click(
    screen.getByRole('button', { name: 'Check official prices' })
  )
  expect(await screen.findByText('No price differences found')).toBeVisible()
  expect(post).toHaveBeenCalledExactlyOnceWith(
    '/api/ratio_sync/fetch',
    checkRequest
  )
  expect(screen.getByRole('button', { name: 'Apply Sync' })).toBeDisabled()
  client.clear()
})

it('keeps the original currency and expression for both known and newly discovered models through confirmation', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'CNY',
      usdExchangeRate: 7,
    },
  })
  const deepSeek = 'tier("base", p * 2 + cr * 0.2 + c * 3)'
  const current = 'tier("base", p * 1.5 + c * 2.5)'
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/ratio_sync/channels'
          ? sources
          : {
              entries: [
                {
                  model_name: 'deepseek-chat',
                  version: 'd1',
                  price_currency: 'CNY',
                  configured: {},
                  effective: {},
                },
              ],
              empty_version: 'empty',
              options: pricingOptions({}),
            },
    },
  }))
  vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        differences: {},
        prices: {
          'gpt-test': {
            current: {},
            upstreams: {
              'OpenAI(-201)': {
                billing_mode: 'tiered_expr',
                billing_expr: expression,
              },
            },
          },
          'deepseek-chat': {
            current: { billing_mode: 'tiered_expr', billing_expr: current },
            upstreams: {
              'DeepSeek(-202)': {
                billing_mode: 'tiered_expr',
                billing_expr: deepSeek,
              },
            },
          },
          'deepseek-new': {
            current: {},
            upstreams: {
              'DeepSeek(-202)': {
                billing_mode: 'tiered_expr',
                billing_expr: deepSeek,
              },
            },
          },
        },
        test_results: [
          { name: 'OpenAI(-201)', status: 'success' },
          { name: 'DeepSeek(-202)', status: 'success' },
        ],
      },
    },
  })
  const patch = vi
    .spyOn(api, 'patch')
    .mockResolvedValue({ data: { success: true } })
  const { user, client } = renderSync()
  await user.click(
    await screen.findByRole('button', { name: 'Check official prices' })
  )
  expect(await screen.findByText('$8')).toBeVisible()
  expect(screen.getByText('¥1.5')).toBeVisible()
  expect(screen.getAllByText('¥0.2')).toHaveLength(2)
  expect(screen.queryByText(/exchange rate/i)).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /Price adjustment/ })
  ).not.toBeInTheDocument()
  await user.click(
    screen.getByRole('checkbox', { name: 'Select all prices from DeepSeek' })
  )
  await user.click(
    screen.getByRole('checkbox', { name: 'Select all prices from OpenAI' })
  )
  await user.click(screen.getByRole('button', { name: 'Apply Sync' }))
  const preview = screen.getByRole('alertdialog')
  expect(
    within(preview).getByText('deepseek-chat').closest('tr')
  ).toHaveTextContent('Input: ¥1.5')
  expect(
    within(preview).getByText('deepseek-new').closest('tr')
  ).toHaveTextContent('CNY / 1M token Input: ¥2')
  expect(within(preview).getByText('gpt-test').closest('tr')).toHaveTextContent(
    'USD / 1M token Input: $2'
  )
  expect(patch).not.toHaveBeenCalled()
  await user.click(
    within(preview).getByRole('button', { name: 'Confirm Changes' })
  )
  await waitFor(() =>
    expect(patch).toHaveBeenCalledWith('/api/option/model_pricing', {
      changes: expect.arrayContaining([
        {
          model_name: 'deepseek-chat',
          expected_version: 'd1',
          pricing: {
            'billing_setting.billing_mode': 'tiered_expr',
            'billing_setting.billing_expr': deepSeek,
          },
        },
        {
          model_name: 'deepseek-new',
          expected_version: 'empty',
          pricing: {
            'billing_setting.billing_mode': 'tiered_expr',
            'billing_setting.billing_expr': deepSeek,
          },
        },
        {
          model_name: 'gpt-test',
          expected_version: 'empty',
          pricing: {
            'billing_setting.billing_mode': 'tiered_expr',
            'billing_setting.billing_expr': expression,
          },
        },
      ]),
    })
  )
  expect(await screen.findByText('No price differences found')).toBeVisible()
  client.clear()
})

it('reports partial failures alongside available prices and removes the warning on retry', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/ratio_sync/channels'
          ? sources
          : {
              entries: [],
              empty_version: 'empty',
              options: pricingOptions({}),
            },
    },
  }))
  vi.spyOn(api, 'post')
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          differences: {},
          prices: {
            m: {
              current: {},
              upstreams: {
                'OpenAI(-201)': {
                  billing_mode: 'tiered_expr',
                  billing_expr: expression,
                },
              },
            },
          },
          test_results: [
            { name: 'OpenAI(-201)', status: 'success' },
            {
              name: 'DeepSeek(-202)',
              status: 'error',
              error: 'Pricing table missing',
            },
          ],
        },
      },
    })
    .mockResolvedValue({
      data: {
        success: true,
        data: {
          prices: {},
          differences: {},
          test_results: [
            { name: 'OpenAI(-201)', status: 'success' },
            { name: 'DeepSeek(-202)', status: 'success' },
          ],
        },
      },
    })
  const { user, client } = renderSync()
  await user.click(
    await screen.findByRole('button', { name: 'Check official prices' })
  )
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'DeepSeek: Pricing table missing'
  )
  await user.click(
    screen.getByRole('checkbox', { name: 'Select price for m from OpenAI' })
  )
  expect(screen.getByRole('button', { name: 'Apply Sync' })).toBeEnabled()
  await user.click(
    screen.getByRole('button', { name: 'Check official prices' })
  )
  expect(await screen.findByText('No price differences found')).toBeVisible()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Apply Sync' })).toBeDisabled()
  client.clear()
})

it.each([
  { success: false, message: 'Source unavailable' },
  {
    success: true,
    data: {
      prices: {},
      differences: {},
      test_results: [
        { name: 'OpenAI(-201)', status: 'error', error: 'Source unavailable' },
        { name: 'DeepSeek(-202)', status: 'error', error: 'Timeout' },
      ],
    },
  },
])(
  'shows failure instead of no differences and retries the same documents (API success: $success)',
  async (failure) => {
    vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data:
          url === '/api/ratio_sync/channels'
            ? sources
            : {
                entries: [],
                empty_version: 'empty',
                options: pricingOptions({}),
              },
      },
    }))
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce({ data: failure })
      .mockResolvedValue({
        data: {
          success: true,
          data: {
            prices: {},
            differences: {},
            test_results: [
              { name: 'OpenAI(-201)', status: 'success' },
              { name: 'DeepSeek(-202)', status: 'success' },
            ],
          },
        },
      })
    const { user, client } = renderSync()
    await user.click(
      await screen.findByRole('button', { name: 'Check official prices' })
    )
    expect(await screen.findByText(/Source unavailable/)).toBeVisible()
    expect(
      screen.queryByText('No price differences found')
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Apply Sync' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('No price differences found')).toBeVisible()
    expect(post.mock.calls).toEqual([
      ['/api/ratio_sync/fetch', checkRequest],
      ['/api/ratio_sync/fetch', checkRequest],
    ])
    client.clear()
  }
)

it('does not fetch prices without official documents and retries the source list', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({ data: { success: true, data: [] } })
    .mockResolvedValue({ data: { success: true, data: sources } })
  const post = vi.spyOn(api, 'post')
  const { user, client } = renderSync()
  expect(
    await screen.findByText('No official model documentation is available')
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Check official prices' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(
    await screen.findByRole('button', { name: 'Check official prices' })
  ).toBeEnabled()
  expect(post).not.toHaveBeenCalled()
  client.clear()
})

it('shows matching prices on mobile without offering to overwrite them', async () => {
  const original = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...original(query),
    matches: query === '(max-width: 640px)',
  }))
  const matching = { billing_mode: 'tiered_expr', billing_expr: expression }
  render(
    <TableFixture
      prices={{
        same: { current: matching, upstreams: { 'OpenAI(-201)': matching } },
      }}
    />
  )
  expect(screen.queryByText('same')).not.toBeInTheDocument()
  await userEvent
    .setup()
    .click(
      screen.getByRole('checkbox', { name: 'Show models with matching prices' })
    )
  expect(screen.getByText('same')).toBeVisible()
  expect(screen.getByText('Same as Local')).toBeVisible()
  expect(
    screen.queryByRole('checkbox', {
      name: 'Select price for same from OpenAI',
    })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('checkbox', { name: 'Select all prices from OpenAI' })
  ).toHaveAttribute('aria-disabled', 'true')
})

it('shows a positive price below display precision without labeling it free', () => {
  expect(getSyncPriceLines({ model_price: 1e-17 }, (key) => key)).toEqual([
    { label: 'Per-request', value: '$1e-17' },
  ])
})
