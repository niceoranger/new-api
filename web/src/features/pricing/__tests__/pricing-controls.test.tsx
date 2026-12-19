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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { PricingSidebar } from '../components/pricing-sidebar'
import {
  PricingToolbar,
  type PricingToolbarProps,
} from '../components/pricing-toolbar'
import type { PricingModel } from '../types'

function toolbarProps(): PricingToolbarProps {
  return {
    filteredCount: 2,
    totalCount: 2,
    sortBy: 'name',
    tokenUnit: 'M',
    showRechargePrice: false,
    viewMode: 'card',
    onSortChange: vi.fn(),
    onTokenUnitChange: vi.fn(),
    onRechargePriceChange: vi.fn(),
    onViewModeChange: vi.fn(),
    activeFilterCount: 0,
    filters: {
      vendorFilter: 'all',
      groupFilter: 'all',
      modelTypeFilter: 'all',
      tagFilter: 'all',
      onVendorChange: vi.fn(),
      onGroupChange: vi.fn(),
      onModelTypeChange: vi.fn(),
      onTagChange: vi.fn(),
      vendors: [],
      groups: ['default', 'premium'],
      groupRatios: { default: 1, premium: 3 },
      models: [],
      hasActiveFilters: false,
      onClearFilters: vi.fn(),
    },
  }
}

const baseModel: PricingModel = {
  id: 1,
  model_name: 'text-model',
  vendor_name: 'Vendor A',
  quota_type: 0,
  model_ratio: 1,
  completion_ratio: 1,
  enable_groups: ['default'],
  tags: 'Chat,chat',
  supported_endpoint_types: ['openai', 'openai-response', 'anthropic'],
}

describe('pricing controls', () => {
  it('orders the four filter sections and collapses them independently', async () => {
    const user = userEvent.setup()
    render(<PricingSidebar {...toolbarProps().filters} />)
    const sidebar = within(screen.getByRole('complementary'))
    const sections = sidebar.getAllByRole('button', { expanded: true })
    expect(sections.map((section) => section.textContent)).toEqual([
      'Model vendors',
      'Groups',
      'Type',
      'Tags',
    ])
    expect(sidebar.getByText('No tags')).toBeVisible()
    const groups = sidebar.getByRole('button', { name: 'Groups' })
    groups.focus()
    await user.keyboard('{Enter}')
    expect(groups).toHaveAttribute('aria-expanded', 'false')
    expect(sidebar.queryByRole('button', { name: 'All groups' })).toBeNull()
    expect(sidebar.getByRole('button', { name: 'Type' })).toHaveAttribute(
      'aria-expanded',
      'true'
    )
  })

  it('counts each model once per type and tag and lists only vendors with models', () => {
    const props = toolbarProps().filters
    const models: PricingModel[] = [
      {
        ...baseModel,
        input_modalities: ['text', 'image'],
        output_modalities: ['text'],
      },
      {
        ...baseModel,
        id: 2,
        model_name: 'image-model',
        tags: 'chat,Image',
        supported_endpoint_types: ['openai', 'image-generation'],
      },
      {
        ...baseModel,
        id: 3,
        model_name: 'video-model',
        vendor_name: 'Vendor B',
        tags: 'Video',
        supported_endpoint_types: ['openai-video'],
      },
      {
        ...baseModel,
        id: 4,
        tags: '',
        supported_endpoint_types: ['embeddings'],
      },
    ]
    const sidebarProps = {
      ...props,
      vendors: [
        { id: 1, name: 'Vendor A' },
        { id: 2, name: 'Vendor B' },
      ],
    }
    const { rerender } = render(
      <PricingSidebar {...sidebarProps} models={models} />
    )

    expect(screen.getByRole('button', { name: 'Vendor A' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Vendor B' })).toBeVisible()
    const types = within(screen.getByRole('group', { name: 'Type' }))
    expect(types.getByRole('button', { name: /^CHAT\s*1$/ })).toBeVisible()
    expect(types.getByRole('button', { name: /^IMAGE\s*1$/ })).toBeVisible()
    expect(types.getByRole('button', { name: /^VIDEO\s*1$/ })).toBeVisible()
    expect(screen.getByRole('button', { name: /^Chat\s*2$/ })).toBeVisible()

    rerender(<PricingSidebar {...sidebarProps} models={[models[1]]} />)
    expect(screen.queryByRole('button', { name: 'Vendor B' })).toBeNull()
    expect(types.getByRole('button', { name: /^CHAT\s*0$/ })).toBeDisabled()
    const tags = within(screen.getByRole('group', { name: 'Tags' }))
    expect(tags.getByRole('button', { name: /^chat\s*1$/i })).toBeVisible()
  })

  it('shows six lowest ratios first and keeps the selected group visible after collapsing', async () => {
    const props = toolbarProps().filters
    const user = userEvent.setup()
    const groupRatios = {
      premium: 3,
      a: 0.185,
      b: 0.2,
      c: 0.25,
      d: 0.5,
      e: 1,
      free: 0,
    }
    const filters = { ...props, groups: Object.keys(groupRatios), groupRatios }
    const { rerender } = render(<PricingSidebar {...filters} />)
    const groups = within(screen.getByRole('group', { name: 'Groups' }))
    expect(groups.getByRole('button', { name: 'All groups' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(groups.getByRole('button', { name: /^free\s*×0$/ })).toBeVisible()
    expect(groups.getByRole('button', { name: /^a\s*×0\.185$/ })).toBeVisible()
    expect(groups.queryByRole('button', { name: /premium/ })).toBeNull()
    const expand = groups.getByRole('button', { name: 'Show all 7 groups' })
    await user.click(expand)
    expect(expand).toHaveAttribute('aria-expanded', 'true')
    await user.click(groups.getByRole('button', { name: /premium/ }))
    expect(props.onGroupChange).toHaveBeenCalledWith('premium')
    rerender(
      <PricingSidebar {...filters} groupFilter='premium' hasActiveFilters />
    )
    await user.click(groups.getByRole('button', { name: 'Show less' }))
    expect(expand).toHaveAttribute('aria-expanded', 'false')
    expect(groups.getByRole('button', { name: /premium/ })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
  })

  it('changes the token unit and keeps the selected unit pressed when clicked again', async () => {
    const props = toolbarProps()
    const user = userEvent.setup()
    const { rerender } = render(<PricingToolbar {...props} />)
    await user.click(screen.getByRole('button', { name: '/1K' }))
    expect(props.onTokenUnitChange).toHaveBeenCalledWith('K')
    rerender(<PricingToolbar {...props} tokenUnit='K' />)
    const selected = screen.getByRole('button', { name: '/1K' })
    expect(selected).toHaveAttribute('aria-pressed', 'true')
    await user.click(selected)
    expect(selected).toHaveAttribute('aria-pressed', 'true')
    expect(props.onTokenUnitChange).toHaveBeenCalledTimes(1)
  })

  it('changes the recharge display mode with an accessible selected state', async () => {
    const props = toolbarProps()
    const user = userEvent.setup()
    const { rerender } = render(<PricingToolbar {...props} />)
    await user.click(screen.getByRole('button', { name: 'Recharge' }))
    expect(props.onRechargePriceChange).toHaveBeenCalledWith(true)
    rerender(<PricingToolbar {...props} showRechargePrice />)
    expect(screen.getByRole('button', { name: 'Recharge' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: 'Standard' })).toHaveAttribute(
      'aria-pressed',
      'false'
    )
  })

  it('switches to table view with the keyboard and exposes the selected view', async () => {
    const props = toolbarProps()
    const user = userEvent.setup()
    const { rerender } = render(<PricingToolbar {...props} />)
    const tableButton = screen.getByRole('button', { name: 'Table view' })
    tableButton.focus()
    await user.keyboard('{Enter}')
    expect(props.onViewModeChange).toHaveBeenCalledWith('table')
    rerender(<PricingToolbar {...props} viewMode='table' />)
    expect(tableButton).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'Card view' })).toHaveAttribute(
      'aria-pressed',
      'false'
    )
  })

  it('selects price sorting from the shared dropdown', async () => {
    const props = toolbarProps()
    const user = userEvent.setup()
    render(<PricingToolbar {...props} />)
    await user.click(screen.getByRole('button', { name: 'Name' }))
    await user.click(
      screen.getByRole('menuitem', { name: 'Input Price: Low to High' })
    )
    expect(props.onSortChange).toHaveBeenCalledWith('input-price-low')
  })

  it('lists the model order sorts above the name and price sorts', async () => {
    const props = { ...toolbarProps(), sortBy: 'recommended' }
    const user = userEvent.setup()
    render(<PricingToolbar {...props} />)
    await user.click(screen.getByRole('button', { name: 'Recommended' }))
    const [orderGroup, otherGroup] = within(
      await screen.findByRole('menu')
    ).getAllByRole('group')
    expect(
      within(orderGroup)
        .getAllByRole('menuitem')
        .map((item) => item.textContent)
    ).toEqual(['Recommended', 'Most requests', 'Most tokens'])
    expect(within(otherGroup).getAllByRole('menuitem')[0]).toHaveTextContent(
      'Name'
    )
    await user.click(
      within(orderGroup).getByRole('menuitem', { name: 'Most requests' })
    )
    expect(props.onSortChange).toHaveBeenCalledWith('requests')
  })

  it('opens mobile filters from the left, selects a group, and restores focus on close', async () => {
    const props = toolbarProps()
    const user = userEvent.setup()
    const { rerender } = render(<PricingToolbar {...props} />)
    await user.click(screen.getByRole('button', { name: 'Filter' }))
    const dialog = await screen.findByRole('dialog', { name: 'Filter' })
    expect(dialog).toHaveAttribute('data-side', 'left')
    expect(
      within(dialog).getAllByRole('button', { expanded: true })
    ).toHaveLength(4)
    expect(within(dialog).getByRole('button', { name: 'Reset' })).toBeDisabled()
    await user.click(within(dialog).getByRole('button', { name: /premium/ }))
    expect(props.filters.onGroupChange).toHaveBeenCalledWith('premium')
    rerender(
      <PricingToolbar
        {...props}
        filters={{
          ...props.filters,
          groupFilter: 'premium',
          hasActiveFilters: true,
        }}
        activeFilterCount={1}
      />
    )
    expect(
      within(dialog).getByRole('button', { name: /premium/ })
    ).toHaveAttribute('aria-pressed', 'true')
    await user.click(within(dialog).getByRole('button', { name: 'Reset' }))
    expect(props.filters.onClearFilters).toHaveBeenCalledOnce()
    await user.keyboard('{Escape}')
    expect(await screen.findByRole('button', { name: /Filter/ })).toHaveFocus()
  })
})
