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
import { useMemo } from 'react'

const TOKEN_PATTERN = /(\*\*[^*]+\*\*|`[^`]+`)/g

type InlineToken =
  | { kind: 'text'; value: string; key: string }
  | { kind: 'bold'; value: string; key: string }
  | { kind: 'code'; value: string; key: string }

function tokenize(text: string): InlineToken[] {
  const tokens: InlineToken[] = []
  // Character offset doubles as a stable, unique key for the rendered nodes
  let offset = 0
  for (const part of text.split(TOKEN_PATTERN)) {
    if (part === '') continue
    const key = `${String(offset)}:${String(part.length)}`
    if (part.startsWith('**') && part.endsWith('**')) {
      tokens.push({ kind: 'bold', value: part.slice(2, -2), key })
    } else if (part.startsWith('`') && part.endsWith('`')) {
      tokens.push({ kind: 'code', value: part.slice(1, -1), key })
    } else {
      tokens.push({ kind: 'text', value: part, key })
    }
    offset += part.length
  }
  return tokens
}

/**
 * Renders the light-weight inline markup used by the guide copy: `code` spans
 * and **bold**. Everything else stays plain text, so no HTML is injected.
 */
export function InlineText(props: { text: string }) {
  const tokens = useMemo(() => tokenize(props.text), [props.text])

  return (
    <>
      {tokens.map((token) => {
        if (token.kind === 'bold') {
          return (
            <strong key={token.key} className='text-foreground font-semibold'>
              {token.value}
            </strong>
          )
        }
        if (token.kind === 'code') {
          return (
            <code
              key={token.key}
              className='bg-muted text-foreground rounded px-1 py-0.5 font-mono text-[0.92em]'
            >
              {token.value}
            </code>
          )
        }
        return <span key={token.key}>{token.value}</span>
      })}
    </>
  )
}
