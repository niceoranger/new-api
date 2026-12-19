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
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createJSONStorage } from 'zustand/middleware'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { CachedPriceCell } from '../components/cached-price-cell'
import { ModelCard } from '../components/model-card'
import { ModelCardGrid } from '../components/model-card-grid'
import { ModelDetailsApi } from '../components/model-details-api'
import { PricingTable } from '../components/pricing-table'
import type { PricingModel } from '../types'

function pricingModel(overrides: Partial<PricingModel> = {}): PricingModel {
  return {
    id: 1,
    model_name: 'example-model',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 3,
    enable_groups: ['default', 'premium'],
    group_ratio: { default: 1, premium: 3 },
    ...overrides,
  }
}

let queryClient: QueryClient
const originalStorage = useSystemConfigStore.persist.getOptions().storage
beforeEach(() => {
  const storage = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
    clear: () => storage.clear(),
    key: (index: number) => [...storage.keys()][index] ?? null,
    get length() {
      return storage.size
    },
  })
  useSystemConfigStore.persist.setOptions({
    storage: createJSONStorage(() => localStorage),
  })
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
  })
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
})
afterEach(() => {
  queryClient.clear()
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
  vi.useRealTimers()
  vi.unstubAllGlobals()
  useSystemConfigStore.persist.setOptions({ storage: originalStorage })
})

describe('model cards', () => {
  it.each([
    [
      {
        public_api_base_url: 'https://api.example.com/',
        server_address: 'https://site.example.com',
      },
      'https://api.example.com',
    ],
    [
      { data: { serverAddress: 'https://legacy.example.com/proxy/' } },
      'https://legacy.example.com/proxy',
    ],
  ])(
    'copies a model API example using the configured origin %s',
    async (status, origin) => {
      const user = userEvent.setup()
      queryClient.setQueryData(['status'], status)
      render(
        <QueryClientProvider client={queryClient}>
          <ModelDetailsApi
            model={pricingModel({ supported_endpoint_types: ['openai'] })}
            endpointMap={{ openai: { path: '/v1/chat/completions' } }}
          />
        </QueryClientProvider>
      )
      await user.click(screen.getByRole('button', { name: 'Copy code' }))
      expect(await navigator.clipboard.readText()).toContain(
        `curl ${origin}/v1/chat/completions`
      )
    }
  )
  it('shows separate generic and image cache prices including a free image cache', () => {
    render(
      <CachedPriceCell
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr:
            'tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 0 + c * 30)',
        })}
        options={{ tokenUnit: 'M' }}
      />
    )
    expect(screen.getByText('Cache Read').parentElement).toHaveTextContent(
      '$1.25'
    )
    expect(screen.getByText('Image Cache').parentElement).toHaveTextContent(
      '$0'
    )
  })
  it('shows fixed prices per request in both token display units', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("request", fixed(0.01))',
    })
    const { rerender } = render(
      <ModelCard model={model} onClick={vi.fn()} tokenUnit='K' />
    )
    expect(screen.getByText('$0.01')).toBeVisible()
    expect(screen.getByText('/ request')).toBeVisible()
    rerender(<ModelCard model={model} onClick={vi.fn()} tokenUnit='M' />)
    expect(screen.getByText('$0.01')).toBeVisible()
    expect(screen.queryByText('/ 1M')).not.toBeInTheDocument()
  })
  it('shows a CNY-priced model in CNY while other models keep the console currency', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("peak", p * 2 + c * 8)',
      enable_groups: ['default'],
      group_ratio: { default: 1 },
    })
    const { rerender } = render(
      <ModelCard model={model} onClick={vi.fn()} tokenUnit='M' />
    )
    expect(screen.getByText('$2')).toBeVisible()
    expect(screen.getByText('$8')).toBeVisible()

    rerender(
      <ModelCard
        model={{ ...model, price_currency: 'CNY' }}
        onClick={vi.fn()}
        tokenUnit='M'
      />
    )
    expect(screen.getByText('¥2')).toBeVisible()
    expect(screen.getByText('¥8')).toBeVisible()
    expect(screen.queryByText('$2')).not.toBeInTheDocument()
    expect(screen.queryByText('$8')).not.toBeInTheDocument()
  })
  it('updates the current time tier at a minute boundary and after returning to the page', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-09-07T08:59:59+08:00'))
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr:
        'hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12 ? tier("peak", p * 3 + c * 9) : tier("off_peak", p * 1.5 + c * 4.5)',
    })
    render(<ModelCard model={model} onClick={vi.fn()} tokenUnit='M' />)
    expect(screen.getByText('Current period price')).toBeVisible()
    expect(screen.getByText('$1.5')).toBeVisible()
    act(() => vi.advanceTimersByTime(1000))
    expect(screen.getByText('$3')).toBeVisible()
    act(() => {
      vi.setSystemTime(new Date('2026-09-07T12:00:00+08:00'))
      fireEvent(document, new Event('visibilitychange'))
    })
    expect(screen.getByText('$1.5')).toBeVisible()
  })

  it('copies the complete long model name without opening details', async () => {
    const user = userEvent.setup()
    const onClick = vi.fn()
    const name = 'provider/model-with-a-long-name-and-a-version-suffix-20260906'
    render(
      <ModelCard model={pricingModel({ model_name: name })} onClick={onClick} />
    )
    expect(screen.getByRole('heading', { name })).toHaveAttribute('title', name)
    await user.click(screen.getByRole('button', { name: 'Copy model name' }))
    expect(await navigator.clipboard.readText()).toBe(name)
    expect(onClick).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Details' }))
    expect(onClick).toHaveBeenCalledOnce()
    expect(onClick).toHaveBeenCalledWith(name)
  })

  it('keeps details keyboard-accessible without a status or performance footer', async () => {
    const user = userEvent.setup()
    const onModelClick = vi.fn()
    render(
      <ModelCardGrid models={[pricingModel()]} onModelClick={onModelClick} />
    )

    expect(screen.queryByText('Status')).not.toBeInTheDocument()
    expect(screen.queryByTitle('Average latency')).not.toBeInTheDocument()
    expect(screen.queryByTitle('Throughput')).not.toBeInTheDocument()
    expect(screen.getByText('No description available.')).toBeVisible()
    await user.tab()
    expect(
      screen.getByRole('button', { name: 'Copy model name' })
    ).toHaveFocus()
    await user.tab()
    const details = screen.getByRole('button', { name: 'Details' })
    expect(details).toHaveFocus()
    expect(details.closest('[data-slot="card-header"]')).toContainElement(
      screen.getByRole('heading', { name: 'example-model' })
    )
    await user.keyboard('{Enter}')
    expect(onModelClick).toHaveBeenCalledWith('example-model')
  })

  it('keeps tags and prices, names only the cheapest group and omits endpoint metadata on cards', () => {
    const groups = ['default-with-a-long-group-name', 'premium', 'internal']
    const endpoints = ['openai-response', 'openai', 'claude', 'gemini', 'jina']
    const tags = [
      'video-generation',
      'high-resolution',
      'fast',
      'batch',
      'hd',
      'pro',
    ]
    render(
      <ModelCard
        model={pricingModel({
          enable_groups: groups,
          supported_endpoint_types: endpoints,
          tags: tags.join(','),
        })}
        onClick={vi.fn()}
      />
    )

    expect(screen.queryByText('Groups')).not.toBeInTheDocument()
    expect(screen.queryByText('Endpoints')).not.toBeInTheDocument()
    expect(screen.queryByText(groups[0])).not.toBeInTheDocument()
    expect(screen.queryByText(/openai-response/)).not.toBeInTheDocument()
    expect(screen.queryByText(/^\+[23]$/)).not.toBeInTheDocument()
    const tagField = screen.getByRole('group', { name: 'Tags' })
    expect(
      within(tagField).getByText('video-generation, high-resolution')
    ).toHaveAttribute('title', tags.join(', '))
    expect(within(tagField).getByText('+4')).toBeVisible()
    // The line under the name holds the type and the cheapest group only.
    // The type is uppercased by CSS; its text stays the model type key.
    const heading = screen.getByRole('heading', { name: 'example-model' })
    expect(heading.parentElement).toHaveTextContent(
      /^example-modelchat·premium$/
    )
    expect(
      within(screen.getByRole('group', { name: 'Pricing' })).getByText('Input')
    ).toBeVisible()
  })

  it('names the selected group instead of the cheapest one and follows channel discounts', () => {
    const model = pricingModel({
      supported_endpoint_types: ['openai'],
      enable_groups: ['default', 'premium'],
      group_ratio: { default: 1, premium: 3 },
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", p * 8 + c * 40)',
      channel_ratios: { premium: [0.15, 1] },
    })
    const props = { model, onClick: vi.fn() }
    const { rerender } = render(<ModelCard {...props} />)
    // premium (3 × 0.15) beats default (1 × 1), so premium is the cheapest route.
    const typeLabel = screen.getByText('chat')
    expect(typeLabel).toHaveClass('uppercase')
    expect(typeLabel.closest('p')).toHaveTextContent(/^chat·premium$/)
    rerender(<ModelCard {...props} selectedGroup='default' />)
    expect(screen.getByText('chat').closest('p')).toHaveTextContent(
      /^chat·default$/
    )
  })

  it('leaves out the type and the group when the model has neither', () => {
    render(
      <ModelCard
        model={pricingModel({ enable_groups: [] })}
        onClick={vi.fn()}
      />
    )
    expect(
      screen.getByRole('heading', { name: 'example-model' }).parentElement
    ).toHaveTextContent(/^example-model$/)
  })

  it('omits metadata fields when the model has no groups, endpoints or tags', () => {
    render(
      <ModelCard
        model={pricingModel({ enable_groups: [] })}
        onClick={vi.fn()}
      />
    )
    expect(screen.queryByText('Groups')).not.toBeInTheDocument()
    expect(screen.queryByText('Endpoints')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('group', { name: 'Tags' })
    ).not.toBeInTheDocument()
  })

  it('keeps group and recharge pricing correct when changing the token unit, including a free cache price', () => {
    const props = {
      model: pricingModel({ cache_ratio: 0 }),
      onClick: vi.fn(),
      selectedGroup: 'premium',
      showRechargePrice: true,
      priceRate: 3,
      usdExchangeRate: 6,
    }
    const { rerender } = render(<ModelCard {...props} tokenUnit='M' />)
    expect(screen.getByText('Input').parentElement).toHaveTextContent(
      /Per million tokens\$3\s*\/\s*M/
    )
    expect(screen.getByText('Output').parentElement).toHaveTextContent(
      /\$9\s*\/\s*M/
    )
    expect(screen.getByText('Cached').parentElement).toHaveTextContent(
      /\$0\s*\/\s*M/
    )
    rerender(<ModelCard {...props} tokenUnit='K' />)
    expect(screen.getByText('Input').parentElement).toHaveTextContent(
      /Per thousand tokens\$0\.003\s*\/\s*K/
    )
    expect(screen.getByText('Output').parentElement).toHaveTextContent(
      /\$0\.009\s*\/\s*K/
    )
    expect(screen.getByText('Cached').parentElement).toHaveTextContent(
      /\$0\s*\/\s*K/
    )
  })

  it('shows a per-request price with the selected group and recharge multiplier without a token unit', () => {
    render(
      <ModelCard
        model={pricingModel({ quota_type: 1, model_price: 0.4 })}
        onClick={vi.fn()}
        selectedGroup='premium'
        showRechargePrice
        priceRate={3}
        usdExchangeRate={6}
        tokenUnit='K'
      />
    )
    const pricing = within(screen.getByRole('group', { name: 'Pricing' }))
    expect(pricing.getByText('$0.6').parentElement).toHaveTextContent(
      /^\$0\.6\s*\/\s*request$/
    )
    expect(screen.queryByText(/1K|1M|tokens/)).not.toBeInTheDocument()
  })

  it('preserves expression prices and makes the selected token unit explicit', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr: 'tier("base", p * 3 + c * 15)',
        })}
        onClick={vi.fn()}
        tokenUnit='K'
        selectedGroup='premium'
        showRechargePrice
        priceRate={3}
        usdExchangeRate={6}
      />
    )
    expect(screen.getByText('Input').parentElement).toHaveTextContent(
      /Per thousand tokens\$0\.0045\s*\/\s*K/
    )
    expect(screen.getByText('Output').parentElement).toHaveTextContent(
      /\$0\.0225\s*\/\s*K/
    )
  })

  it('shows the cache read price of an expression model after its input and output prices', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr: 'tier("base", p * 0.15 + c * 0.6 + cr * 0.003)',
        })}
        onClick={vi.fn()}
        tokenUnit='M'
        selectedGroup='default'
      />
    )
    expect(screen.getByText('Input').parentElement).toHaveTextContent(
      /\$0\.15\s*\/\s*M/
    )
    expect(screen.getByText('Output').parentElement).toHaveTextContent(
      /\$0\.6\s*\/\s*M/
    )
    expect(screen.getByText('Cache Read').parentElement).toHaveTextContent(
      /\$0\.003\s*\/\s*M/
    )
    // Input, output and cache read, in this order and nothing else.
    expect(
      ['Input', 'Output', 'Cache Read'].map(
        (name) => screen.getByText(name).parentElement?.textContent
      )
    ).toEqual([
      'InputPer million tokens$0.15/M',
      'OutputPer million tokens$0.6/M',
      'Cache ReadPer million tokens$0.003/M',
    ])
  })

  it('shows the cache read price once when a plugin provider already lists it as a main price', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_plugin_variants: [
            {
              plugin_key: 'alpha',
              plugin_name: 'Alpha',
              billing_mode: 'tiered_expr',
              billing_expr: 'tier("base", p * 1 + c * 2 + cr * 0.5)',
              billing_usage_schema: {},
            },
          ],
        })}
        onClick={vi.fn()}
        tokenUnit='M'
        selectedGroup='default'
      />
    )
    expect(screen.getAllByText('Cache Read')).toHaveLength(1)
  })

  it('shows a single reduction on a line of its own above the listed prices', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", p * 8 + c * 40 + cr * 0.4)',
      channel_ratios: { default: [0.15] },
    })
    render(<ModelCard model={model} onClick={vi.fn()} tokenUnit='M' />)
    const prices = within(screen.getByRole('group', { name: 'Pricing' }))
    const badge = prices.getByText('85% off')
    expect(badge).toBeVisible()
    // Nothing else shares the badge row.
    expect(badge.parentElement).toHaveTextContent(/^85% off$/)
    expect(prices.getByText('$1.2')).toBeVisible()
    expect(prices.getByText('Original price · $8')).toBeVisible()
  })

  it('no longer labels the billing mode on the card', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr: 'tier("base", p * 8 + c * 40 + cr * 0.4)',
        })}
        onClick={vi.fn()}
        tokenUnit='M'
      />
    )
    expect(screen.queryByText('Dynamic Pricing')).not.toBeInTheDocument()
    expect(screen.queryByText('Token-based')).not.toBeInTheDocument()
    expect(screen.queryByText('Per Request')).not.toBeInTheDocument()
  })

  it('lists the original price as a muted line under the current price instead of an inline strikethrough', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", p * 8 + c * 40 + cr * 0.4)',
      channel_ratios: { default: [0.15] },
    })
    render(<ModelCard model={model} onClick={vi.fn()} tokenUnit='M' />)
    const pricing = screen.getByRole('group', { name: 'Pricing' })
    const prices = within(pricing)
    const cells = ['Input', 'Output', 'Cache Read'].map((name) => {
      const cell = prices.getByText(name).parentElement
      expect(cell).toHaveClass('grid')
      return cell
    })
    expect(
      cells.map((cell) =>
        Array.from(cell?.children ?? [], (line) => line.textContent)
      )
    ).toEqual([
      ['Input', 'Per million tokens', '$1.2/M', 'Original price · $8'],
      ['Output', 'Per million tokens', '$6/M', 'Original price · $40'],
      ['Cache Read', 'Per million tokens', '$0.06/M', 'Original price · $0.4'],
    ])
    const originals = prices.getAllByText(/^Original price · /)
    expect(originals).toHaveLength(3)
    for (const original of originals) {
      expect(original).toHaveClass('text-muted-foreground', 'text-xs')
      expect(original).not.toHaveClass('line-through')
    }
    expect(pricing.querySelector('s')).toBeNull()
  })

  it('lists the cache write before the cache read price and every higher input-length tier as a muted line', () => {
    render(
      <ModelCard
        model={pricingModel({
          model_name: 'gpt-example',
          billing_mode: 'tiered_expr',
          billing_expr:
            'len <= 272000 ? tier("standard", p * 8 + c * 40 + cc * 10 + cr * 0.4) : tier("long", p * 16 + c * 60 + cc * 20 + cr * 0.8)',
          channel_ratios: { default: [0.15] },
        })}
        onClick={vi.fn()}
        tokenUnit='M'
      />
    )
    const prices = within(screen.getByRole('group', { name: 'Pricing' }))
    const names = ['Input', 'Output', 'Cache Write (30m)', 'Cache Read']
    expect(
      names.map((name) => prices.getByText(name).parentElement?.textContent)
    ).toEqual([
      'InputPer million tokens$1.2/MOriginal price · $8>272K · $2.4',
      'OutputPer million tokens$6/MOriginal price · $40>272K · $9',
      'Cache Write (30m)Per million tokens$1.5/MOriginal price · $10>272K · $3',
      'Cache ReadPer million tokens$0.06/MOriginal price · $0.4>272K · $0.12',
    ])
  })

  it('quotes the higher tiers of the selected group with their starting price', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr:
            'len <= 200000 ? tier("short", p * 4 + c * 16) : tier("long", p * 8 + c * 32)',
          channel_ratios: { default: [0.15, 1] },
        })}
        onClick={vi.fn()}
        tokenUnit='M'
        selectedGroup='default'
      />
    )
    const prices = within(screen.getByRole('group', { name: 'Pricing' }))
    expect(prices.getByText('Input').parentElement).toHaveTextContent(
      /^InputPer million tokensMinimum \$0\.6\/MOriginal price · \$4>200K · Minimum \$1\.2$/
    )
    expect(prices.getByText('Output').parentElement).toHaveTextContent(
      /Minimum \$2\.4\/M.*>200K · Minimum \$4\.8$/
    )
  })

  it('draws a visible border and keeps every price inside one panel', () => {
    render(
      <ModelCard model={pricingModel({ cache_ratio: 0.1 })} onClick={vi.fn()} />
    )
    const card = screen
      .getByRole('heading', { name: 'example-model' })
      .closest('[data-slot="card"]')
    expect(card).toHaveClass('ring-foreground/20')
    const panel = screen.getByText('Input').closest('.bg-muted\\/50')
    expect(panel).not.toBeNull()
    expect(within(panel as HTMLElement).getByText('Cached')).toBeVisible()
  })

  it('keeps fractional discounts on per-image prices independent of the token unit', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("image", fixed(0.08)) * image_count',
      channel_ratios: { default: [0.185] },
    })
    render(<ModelCard model={model} onClick={vi.fn()} tokenUnit='K' />)
    expect(screen.getByText('81.5% off')).toBeVisible()
    expect(screen.getByText('$0.0148')).toBeVisible()
    expect(screen.getByText('Original price · $0.08')).toBeVisible()
  })

  it.each([
    { channel: 0.15, group: 0, price: 8 },
    { channel: 0.15, group: 1, price: 0 },
    { channel: 1, group: 0.5, price: 8 },
    { channel: 0.99, group: 1, price: 0.000001 },
  ])(
    'omits the reduction when channel $channel × group $group leaves no distinct reference for $price',
    ({ channel, group, price }) => {
      const model = pricingModel({
        billing_mode: 'tiered_expr',
        billing_expr: `tier("base", p * ${price.toFixed(6)})`,
        group_ratio: { default: group },
        channel_ratios: { default: [channel] },
      })
      render(
        <ModelCard
          model={model}
          onClick={vi.fn()}
          selectedGroup='default'
          tokenUnit='M'
        />
      )
      expect(screen.queryByText(/Original price/)).not.toBeInTheDocument()
      expect(screen.queryByText(/% off/)).not.toBeInTheDocument()
    }
  )

  it('compares whole group offers and restores the undiscounted card when switching groups', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr:
        'len <= 200000 ? tier("short", p * 4 + c * 16 + cr * 0.4) : tier("long", p * 8 + c * 32 + cr * 0.8)',
      channel_ratios: { premium: [0.15, 1] },
    })
    const props = { model, onClick: vi.fn(), tokenUnit: 'M' as const }
    const { rerender } = render(<ModelCard {...props} selectedGroup='all' />)
    // premium (3 × 0.15) beats default (1 × 1); neither price uses 1 × 0.15.
    expect(screen.getByText('Up to 85% off')).toBeVisible()
    expect(screen.getByText('Minimum $1.8')).toBeVisible()
    expect(screen.getByText('Minimum $7.2')).toBeVisible()
    expect(screen.getByText('Minimum $0.18')).toBeVisible()
    expect(
      screen.getAllByText(/^Original price · /).map((el) => el.textContent)
    ).toEqual([
      'Original price · $12',
      'Original price · $48',
      'Original price · $1.2',
    ])
    rerender(<ModelCard {...props} selectedGroup='default' />)
    expect(screen.getByText('$4')).toBeVisible()
    expect(screen.queryByText(/Minimum/)).not.toBeInTheDocument()
    expect(screen.queryByText(/% off/)).not.toBeInTheDocument()
    expect(screen.queryByText(/Original price/)).not.toBeInTheDocument()
    rerender(<ModelCard {...props} selectedGroup='premium' />)
    expect(screen.getByText('Up to 85% off')).toBeVisible()
    expect(screen.getByText('Minimum $1.8')).toBeVisible()
    expect(screen.getByText('Original price · $12')).toBeVisible()
  })

  it('applies a single channel discount once to table and cache prices with recharge and unit conversion', () => {
    const models = [
      pricingModel({
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", p * 4 + c * 16 + cr * 0.4 + img_cr * 0)',
        channel_ratios: { default: [0.15] },
      }),
    ]
    const props = {
      models,
      showRechargePrice: true,
      priceRate: 3,
      usdExchangeRate: 6,
    }
    const { rerender } = render(
      <PricingTable {...props} tokenUnit='K' selectedGroup='default' />
    )
    expect(screen.getByText('85% off')).toBeVisible()
    expect(screen.getByText('0.0003')).toBeVisible()
    expect(screen.getByText('0.0012')).toBeVisible()
    expect(screen.getByText('$0.00003')).toBeVisible()
    expect(screen.getByText('$0')).toBeVisible()
    expect(
      screen.getAllByTitle('Original price').map((el) => el.textContent)
    ).toEqual(['0.002', '0.008', '$0.0002'])
    expect(screen.queryByText(/Minimum/)).not.toBeInTheDocument()
    rerender(<PricingTable {...props} tokenUnit='M' selectedGroup='premium' />)
    expect(screen.getByText('6')).toBeVisible()
    expect(screen.getByText('$0.6')).toBeVisible()
    expect(screen.queryByText(/% off/)).not.toBeInTheDocument()
    expect(screen.queryByTitle('Original price')).not.toBeInTheDocument()
  })

  it('shows the reduction in the cache column when only cache reads have a price', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", cr * 0.5)',
      channel_ratios: { default: [0.2] },
    })
    render(<PricingTable models={[model]} selectedGroup='default' />)
    const cache = screen.getByRole('cell', { name: /\$0\.1/ })
    expect(within(cache).getByText('80% off')).toBeVisible()
    expect(within(cache).getByText('$0.5')).toHaveClass('line-through')
  })

  it('shows the cache read price of an expression model that prices nothing else', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr: 'tier("base", cr * 0.5)',
        })}
        onClick={vi.fn()}
        tokenUnit='M'
        selectedGroup='default'
      />
    )
    expect(screen.getByText('Cache Read').parentElement).toHaveTextContent(
      /\$0.5\s*\/\s*M/
    )
  })

  it('keeps task price ranges in their actual usage unit instead of the selected token unit', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr:
            'u("mode") == "pro" ? tier("pro", u("seconds") * 0.8) : tier("std", u("seconds") * 0.4)',
          billing_usage_schema: {
            seconds: { type: 'number', unit: 'second' },
            mode: { enum: ['std', 'pro'] },
          },
        })}
        onClick={vi.fn()}
        tokenUnit='K'
      />
    )
    expect(screen.getByText(/0.4.*0.8/)).toHaveTextContent(/0.4 – \$0.8/)
    expect(screen.getByText(/^\/\s*s$/)).toBeVisible()
    expect(screen.queryByText(/1K|1M/)).not.toBeInTheDocument()
  })

  it('hides a task usage price left at zero while another usage price is set', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr: 'tier("base", u("count") * 0 + u("seconds") * 0.7)',
          billing_usage_schema: {
            count: {
              type: 'number',
              unit: 'count',
              description: { en: 'Per-task price' },
            },
            seconds: {
              type: 'number',
              unit: 'second',
              description: { en: 'Video generation unit price' },
            },
          },
        })}
        onClick={vi.fn()}
      />
    )
    expect(screen.getByText('Video generation unit price')).toBeVisible()
    expect(screen.queryByText('Per-task price')).not.toBeInTheDocument()
  })

  it('does not show the tier name of a single-tier task price', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr: 'tier("base", u("seconds") * 0.4)',
          billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
        })}
        onClick={vi.fn()}
      />
    )
    expect(screen.getByText(/^\$0\.4$/)).toBeVisible()
    expect(screen.queryByText('(base)')).not.toBeInTheDocument()
  })

  it('shows the unconfigured usage message without inventing a token price', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
        })}
        onClick={vi.fn()}
      />
    )
    expect(
      screen.getByText('Usage-based billing · price not configured')
    ).toBeVisible()
    expect(screen.queryByText('Input')).not.toBeInTheDocument()
  })

  it('shows a spaced task token range with its unit when an example price is present', () => {
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr:
            'u("mode") == "pro" ? tier("pro", u("tokens") * 70 / 1000000) : tier("std", u("tokens") * 42 / 1000000)',
          billing_usage_schema: {
            tokens: { type: 'number', unit: 'token' },
            mode: { enum: ['std', 'pro'] },
          },
          billing_usage_examples: [
            { label: '480p · 5s', facts: { tokens: 48000, mode: 'std' } },
          ],
        })}
        onClick={vi.fn()}
        tokenUnit='K'
      />
    )
    expect(screen.getByText('$42 – $70').parentElement).toHaveTextContent(
      '$42 – $70 / 1M token'
    )
    expect(screen.getByText(/480p · 5s ≈/)).toBeVisible()
  })

  it('keeps an unrecognized expression visible with the special billing message', () => {
    const expression =
      'u("seconds") > 30 ? tier("long", u("seconds") * 0.3) : tier("short", u("seconds") * 0.4)'
    render(
      <ModelCard
        model={pricingModel({
          billing_mode: 'tiered_expr',
          billing_expr: expression,
          billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
        })}
        onClick={vi.fn()}
      />
    )
    expect(screen.getByText('Special billing expression')).toBeVisible()
    expect(screen.getByText(expression)).toBeVisible()
  })

  it('paginates the model cards and disables navigation at both boundaries', async () => {
    const models = Array.from({ length: 21 }, (_, index) =>
      pricingModel({ id: index + 1, model_name: `model-${index + 1}` })
    )
    const user = userEvent.setup()
    render(<ModelCardGrid models={models} onModelClick={vi.fn()} />)
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled()
    expect(screen.getAllByRole('heading', { level: 3 })).toHaveLength(20)
    await user.click(screen.getByRole('button', { name: 'Next page' }))
    expect(screen.getAllByRole('heading', { level: 3 })).toHaveLength(1)
    expect(screen.getByRole('heading', { name: 'model-21' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Previous page' }))
    expect(screen.getByRole('heading', { name: 'model-1' })).toBeVisible()
  })

  it('switches the card grid to three columns at the xl breakpoint instead of 2xl', () => {
    render(<ModelCardGrid models={[pricingModel()]} onModelClick={vi.fn()} />)
    const grid = screen
      .getByRole('heading', { name: 'example-model' })
      .closest('.grid')
    expect(grid).toHaveClass('xl:grid-cols-3')
    expect(grid).not.toHaveClass('2xl:grid-cols-3')
    expect(grid).not.toHaveClass('min-[1440px]:grid-cols-3')
  })
})
