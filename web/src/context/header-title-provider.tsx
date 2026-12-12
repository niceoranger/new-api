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
import { createContext, useContext, useMemo, useState } from 'react'

/**
 * The place in the console header where the current page puts its title.
 * The header registers the element (`setContainer`); a page renders into it
 * through `PageTitle`.
 */
type HeaderTitleSlot = {
  container: HTMLDivElement | null
  setContainer: (container: HTMLDivElement | null) => void
}

const HeaderTitleContext = createContext<HeaderTitleSlot | null>(null)

type HeaderTitleProviderProps = {
  children: React.ReactNode
}

export function HeaderTitleProvider(props: HeaderTitleProviderProps) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  const slot = useMemo<HeaderTitleSlot>(
    () => ({ container, setContainer }),
    [container]
  )

  return <HeaderTitleContext value={slot}>{props.children}</HeaderTitleContext>
}

// eslint-disable-next-line react-refresh/only-export-components
export function useHeaderTitleSlot() {
  return useContext(HeaderTitleContext)
}
