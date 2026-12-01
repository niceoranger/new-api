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
import { useState, useEffect, useRef, type ReactNode } from 'react'

import { cn } from '@/lib/utils'

type AccentTone = 'emerald' | 'amber' | 'blue' | 'violet'

interface ApiDemoConfig {
  id: string
  label: string
  method: 'POST' | 'GET'
  endpoint: string
  headers: string[]
  request: string[]
  response: string[]
  responseHighlights: string[]
  tokens: number
  latency: number
  accent: AccentTone
}

const ACCENT_CLASSES: Record<
  AccentTone,
  {
    activeText: string
    activeTab: string
    badge: string
  }
> = {
  emerald: {
    activeText: 'text-teal-700 dark:text-teal-300',
    activeTab:
      'bg-teal-500/10 text-teal-700 ring-1 ring-teal-500/25 dark:bg-teal-400/15 dark:text-teal-300 dark:ring-teal-400/25',
    badge:
      'bg-teal-500/12 text-teal-700 dark:bg-teal-400/15 dark:text-teal-300',
  },
  amber: {
    activeText: 'text-amber-700 dark:text-amber-300',
    activeTab:
      'bg-amber-500/10 text-amber-700 ring-1 ring-amber-500/25 dark:bg-amber-400/15 dark:text-amber-300 dark:ring-amber-400/25',
    badge:
      'bg-amber-500/12 text-amber-700 dark:bg-amber-400/15 dark:text-amber-300',
  },
  blue: {
    activeText: 'text-[#2475E8] dark:text-[#82BFF8]',
    activeTab:
      'bg-[#EDF5FF] text-[#195DC4] ring-1 ring-[#B9D4FA] dark:bg-[#244255] dark:text-[#82BFF8] dark:ring-[#4A7BA8]/50',
    badge: 'bg-[#EDF5FF] text-[#195DC4] dark:bg-[#244255] dark:text-[#82BFF8]',
  },
  violet: {
    activeText: 'text-indigo-700 dark:text-sky-300',
    activeTab:
      'bg-indigo-500/10 text-indigo-700 ring-1 ring-indigo-500/25 dark:bg-sky-400/15 dark:text-sky-300 dark:ring-sky-400/25',
    badge:
      'bg-indigo-500/12 text-indigo-700 dark:bg-sky-400/15 dark:text-sky-300',
  },
}

const API_DEMOS: ApiDemoConfig[] = [
  {
    id: 'gpt-chat',
    label: 'Chat',
    method: 'POST',
    endpoint: '/v1/chat/completions',
    headers: ['"Authorization: Bearer sk-••••"'],
    request: [
      '"model": "your-model",',
      '"messages": [',
      '  { "role": "user", "content": "..." }',
      ']',
    ],
    response: [
      '{',
      '  "choices": [{ "message": { "content": <text> } }],',
      '  "usage": { "total_tokens": <tokens> }',
      '}',
    ],
    responseHighlights: ['<text>', '<tokens>'],
    tokens: 27,
    latency: 142,
    accent: 'emerald',
  },
  {
    id: 'responses',
    label: 'Responses',
    method: 'POST',
    endpoint: '/v1/responses',
    headers: ['"Authorization: Bearer sk-••••"'],
    request: ['"model": "your-model",', '"input": "..."'],
    response: [
      '{',
      '  "output": [{ "type": "output_text", "text": <text> }],',
      '  "usage": { "total_tokens": <tokens> }',
      '}',
    ],
    responseHighlights: ['<text>', '<tokens>'],
    tokens: 31,
    latency: 168,
    accent: 'amber',
  },
  {
    id: 'claude',
    label: 'Claude',
    method: 'POST',
    endpoint: '/v1/messages',
    headers: ['"x-api-key: sk-••••"', '"anthropic-version: 2023-06-01"'],
    request: [
      '"model": "your-model",',
      '"max_tokens": 1024,',
      '"messages": [',
      '  { "role": "user", "content": "..." }',
      ']',
    ],
    response: [
      '{',
      '  "content": [{ "type": "text", "text": <text> }],',
      '  "usage": { "input_tokens": <in>, "output_tokens": <out> }',
      '}',
    ],
    responseHighlights: ['<text>', '<in>', '<out>'],
    tokens: 29,
    latency: 156,
    accent: 'blue',
  },
  {
    id: 'gemini',
    label: 'Gemini',
    method: 'POST',
    endpoint: '/v1beta/models/{model}:generateContent',
    headers: ['"x-goog-api-key: sk-••••"'],
    request: [
      '"contents": [',
      '  { "role": "user",',
      '    "parts": [{ "text": "..." }] }',
      ']',
    ],
    response: [
      '{',
      '  "candidates": [{ "content": { "parts": [{ "text": <text> }] } }],',
      '  "usageMetadata": { "totalTokenCount": <tokens> }',
      '}',
    ],
    responseHighlights: ['<text>', '<tokens>'],
    tokens: 25,
    latency: 93,
    accent: 'violet',
  },
]

const CYCLE_INTERVAL = 4500
const TRANSITION_MS = 220

interface HeroTerminalDemoProps {
  className?: string
}

export function HeroTerminalDemo(props: HeroTerminalDemoProps) {
  const [activeIndex, setActiveIndex] = useState(0)
  const [transitioning, setTransitioning] = useState(false)
  const intervalRef = useRef<ReturnType<typeof setInterval>>(undefined)
  const timeoutRef = useRef<ReturnType<typeof setTimeout>>(undefined)

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    if (mq.matches) return

    intervalRef.current = setInterval(() => {
      setTransitioning(true)
      timeoutRef.current = setTimeout(() => {
        setActiveIndex((prev) => (prev + 1) % API_DEMOS.length)
        setTransitioning(false)
      }, TRANSITION_MS)
    }, CYCLE_INTERVAL)

    return () => {
      if (intervalRef.current) clearInterval(intervalRef.current)
      if (timeoutRef.current) clearTimeout(timeoutRef.current)
    }
  }, [])

  const handleSelect = (index: number) => {
    if (index === activeIndex) return
    if (intervalRef.current) clearInterval(intervalRef.current)
    if (timeoutRef.current) clearTimeout(timeoutRef.current)
    setTransitioning(true)
    timeoutRef.current = setTimeout(() => {
      setActiveIndex(index)
      setTransitioning(false)
    }, TRANSITION_MS)
  }

  const demo = API_DEMOS[activeIndex]
  const accent = ACCENT_CLASSES[demo.accent]

  return (
    <div className={cn('w-full', props.className)}>
      <div className='border-border bg-card overflow-hidden rounded-2xl border shadow-[0_18px_46px_-22px_rgba(25,53,74,0.16)] dark:shadow-[0_20px_54px_-22px_rgba(5,13,21,0.62)]'>
        {/* Top protocol toolbar */}
        <div className='border-border bg-muted/65 flex flex-wrap items-center gap-1.5 border-b px-3.5 py-2.5 sm:px-4'>
          <div className='flex items-center gap-1'>
            {API_DEMOS.map((item, index) => {
              const tone = ACCENT_CLASSES[item.accent]
              const isActive = index === activeIndex
              return (
                <button
                  key={item.id}
                  type='button'
                  onClick={() => handleSelect(index)}
                  className={cn(
                    'rounded-md px-2.5 py-1 font-mono text-[11.5px] font-medium transition-colors',
                    isActive
                      ? tone.activeTab
                      : 'text-muted-foreground hover:bg-background/80 hover:text-foreground'
                  )}
                >
                  {item.label}
                </button>
              )
            })}
          </div>

          <div className='ml-auto flex items-center gap-1.5 rounded-full bg-teal-500/10 px-2.5 py-0.5 font-mono text-[10.5px] font-semibold text-teal-700 dark:bg-teal-400/15 dark:text-teal-300'>
            <span className='inline-block size-1.5 rounded-full bg-[#199D95] dark:bg-teal-400' />
            <span>200 OK</span>
          </div>
        </div>

        {/* Endpoint strip */}
        <div className='border-border/80 flex items-center gap-2.5 border-b px-5 py-2.5'>
          <span
            className={cn(
              'rounded px-1.5 py-0.5 font-mono text-[10.5px] font-semibold tracking-wider',
              accent.badge
            )}
          >
            {demo.method}
          </span>
          <code
            className={cn(
              'text-foreground truncate font-mono text-[12.5px] font-medium transition-opacity duration-200 dark:text-slate-100',
              transitioning ? 'opacity-0' : 'opacity-100'
            )}
          >
            {demo.endpoint}
          </code>
        </div>

        {/* Request / Response vertical stack with crisp hairline divider */}
        <div className='divide-border/75 grid min-h-[372px] grid-rows-[232px_minmax(0,1fr)] divide-y font-mono text-[12px] leading-[1.6]'>
          <RequestBlock demo={demo} transitioning={transitioning} />
          <ResponseBlock demo={demo} transitioning={transitioning} />
        </div>

        {/* Telemetry bar + subtle mint readiness progress indicator */}
        <div className='border-border/80 bg-muted/50 border-t px-5 py-3'>
          <div className='text-muted-foreground flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] tabular-nums'>
            <div className='flex items-center gap-2.5'>
              <span className='font-semibold text-[#199D95] dark:text-teal-300'>
                {demo.latency}ms
              </span>
              <span className='text-border'>|</span>
              <span>{demo.tokens} tokens</span>
              <span className='text-border'>|</span>
              <span>${(demo.tokens * 0.00003).toFixed(5)}</span>
            </div>
            <span className='text-[10px] tracking-[0.14em] uppercase'>
              stream · sse
            </span>
          </div>
          <div className='bg-border/70 mt-2 h-1 w-full overflow-hidden rounded-full'>
            <div
              className='h-full rounded-full transition-all duration-500'
              style={{
                width: `${68 + (activeIndex + 1) * 8}%`,
                background: 'linear-gradient(90deg, #2475E8 0%, #199D95 100%)',
              }}
            />
          </div>
        </div>
      </div>
    </div>
  )
}

function RequestBlock(props: { demo: ApiDemoConfig; transitioning: boolean }) {
  const { demo, transitioning } = props

  return (
    <div className='relative px-5 py-3.5'>
      <SectionLabel>Request</SectionLabel>
      <div
        className={cn(
          'mt-1.5 transition-opacity duration-200',
          transitioning ? 'opacity-0' : 'opacity-100'
        )}
      >
        <CodeLine>
          <Command>curl</Command> <Flag>-X</Flag> <Flag>POST</Flag>{' '}
          <StringText>&quot;{demo.endpoint}&quot;</StringText>{' '}
          <Muted>{'\\'}</Muted>
        </CodeLine>
        {demo.headers.map((header) => (
          <CodeLine key={header} indent={2}>
            <Flag>-H</Flag> <StringText>{header}</StringText>{' '}
            <Muted>{'\\'}</Muted>
          </CodeLine>
        ))}
        <CodeLine indent={2}>
          <Flag>-d</Flag> <StringText>&apos;{'{'}</StringText>
        </CodeLine>
        {demo.request.map((line) => (
          <CodeLine key={`${demo.id}-req-${line}`} indent={4}>
            {renderJsonLine(line)}
          </CodeLine>
        ))}
        <CodeLine indent={2}>
          <StringText>{'}'}&apos;</StringText>
        </CodeLine>
      </div>
    </div>
  )
}

function ResponseBlock(props: { demo: ApiDemoConfig; transitioning: boolean }) {
  const { demo, transitioning } = props

  return (
    <div className='bg-muted/35 relative px-5 py-3.5'>
      <SectionLabel>Response</SectionLabel>
      <div
        className={cn(
          'mt-1.5 transition-opacity duration-200',
          transitioning ? 'opacity-0' : 'opacity-100'
        )}
      >
        {demo.response.map((line) => (
          <CodeLine key={`${demo.id}-res-${line}`}>
            {renderResponseLine(line, demo)}
          </CodeLine>
        ))}
      </div>
    </div>
  )
}

function SectionLabel(props: { children: ReactNode }) {
  return (
    <span className='text-muted-foreground/80 font-mono text-[10px] font-semibold tracking-[0.16em] uppercase'>
      {props.children}
    </span>
  )
}

const STRING_RE = /"[^"]*"/g
const PLACEHOLDER_RE = /<[a-z]+>/gi

function renderJsonLine(line: string): ReactNode {
  if (!line.trim()) return <Muted> </Muted>
  return tokenize(line)
}

function renderResponseLine(line: string, demo: ApiDemoConfig): ReactNode {
  if (!line.trim()) return <Muted> </Muted>

  const segments: ReactNode[] = []
  let cursor = 0
  const matches = [...line.matchAll(PLACEHOLDER_RE)]

  if (matches.length === 0) return tokenize(line)

  for (const match of matches) {
    const start = match.index ?? 0
    if (start > cursor) {
      segments.push(
        <span key={`pre-${start}`}>{tokenize(line.slice(cursor, start))}</span>
      )
    }
    const placeholder = match[0]
    if (placeholder === '<text>') {
      segments.push(
        <Accent key={`ph-${start}`} accent={demo.accent}>
          {`"${truncateResponse(demo)}"`}
        </Accent>
      )
    } else if (placeholder === '<tokens>') {
      segments.push(<NumberText key={`ph-${start}`}>{demo.tokens}</NumberText>)
    } else if (placeholder === '<in>') {
      segments.push(
        <NumberText key={`ph-${start}`}>
          {Math.floor(demo.tokens * 0.4)}
        </NumberText>
      )
    } else if (placeholder === '<out>') {
      segments.push(
        <NumberText key={`ph-${start}`}>
          {Math.ceil(demo.tokens * 0.6)}
        </NumberText>
      )
    } else {
      segments.push(<Muted key={`ph-${start}`}>{placeholder}</Muted>)
    }
    cursor = start + placeholder.length
  }

  if (cursor < line.length) {
    segments.push(<span key='tail'>{tokenize(line.slice(cursor))}</span>)
  }

  return segments
}

function truncateResponse(demo: ApiDemoConfig): string {
  const map: Record<string, string> = {
    'gpt-chat': 'Chat request routed.',
    responses: 'Response workflow ready.',
    claude: 'Claude message routed.',
    gemini: 'Gemini request served.',
  }
  return map[demo.id] ?? '...'
}

function tokenize(input: string): ReactNode {
  // Split string into "..." string runs and the rest, then color keys/punct.
  const segments: ReactNode[] = []
  let cursor = 0
  const matches = [...input.matchAll(STRING_RE)]

  for (const match of matches) {
    const start = match.index ?? 0
    if (start > cursor) {
      segments.push(
        <Muted key={`m-${start}`}>{input.slice(cursor, start)}</Muted>
      )
    }
    const text = match[0]
    const after = input.slice(start + text.length).trimStart()
    const isKey = after.startsWith(':')
    if (isKey) {
      segments.push(<Key key={`k-${start}`}>{text}</Key>)
    } else {
      segments.push(<StringText key={`s-${start}`}>{text}</StringText>)
    }
    cursor = start + text.length
  }

  if (cursor < input.length) {
    segments.push(<Muted key='tail'>{input.slice(cursor)}</Muted>)
  }

  return segments
}

function CodeLine(props: { children: ReactNode; indent?: number }) {
  return (
    <div className='break-words whitespace-pre-wrap'>
      {props.indent ? (
        <span
          aria-hidden
          className='inline-block'
          style={{ width: `${props.indent}ch` }}
        />
      ) : null}
      {props.children}
    </div>
  )
}

function Command(props: { children: ReactNode }) {
  return (
    <span className='font-semibold text-[#199D95] dark:text-teal-300'>
      {props.children}
    </span>
  )
}

function Flag(props: { children: ReactNode }) {
  return (
    <span className='text-[#2475E8] dark:text-[#82BFF8]'>{props.children}</span>
  )
}

function Key(props: { children: ReactNode }) {
  return (
    <span className='text-[#1D5DA8] dark:text-sky-200'>{props.children}</span>
  )
}

function StringText(props: { children: ReactNode }) {
  return (
    <span className='text-amber-700 dark:text-amber-200'>{props.children}</span>
  )
}

function NumberText(props: { children: ReactNode }) {
  return (
    <span className='font-medium text-teal-700 dark:text-emerald-300'>
      {props.children}
    </span>
  )
}

function Muted(props: { children: ReactNode }) {
  return (
    <span className='text-slate-500 dark:text-slate-300'>{props.children}</span>
  )
}

function Accent(props: { children: ReactNode; accent: AccentTone }) {
  const tone = ACCENT_CLASSES[props.accent]
  return (
    <span className={cn('font-medium', tone.activeText)}>{props.children}</span>
  )
}
