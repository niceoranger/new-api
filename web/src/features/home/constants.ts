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
/**
 * Home page constants
 * Layout tokens and provider data that carries no translatable copy.
 * Section copy lives next to its component so `t('...')` keys stay scannable.
 */

// Reference layout: 82% of the viewport, capped at 1120px (wide: 88% / 1200px)
export const HOME_CONTAINER =
  'mx-auto w-[calc(100%-3rem)] md:w-[82%] md:max-w-[1120px]'
export const HOME_WIDE_CONTAINER =
  'mx-auto w-[calc(100%-3rem)] md:w-[88%] md:max-w-[1200px]'

export const DEFAULT_DOCS_URL = 'https://docs.newapi.pro'

/** Figures shown in the hero metric strip. `stability` and `routingLatency` are
 * marketing claims the site owner asked to carry over from the reference
 * landing page — confirm them against this deployment before going live. */
export const HERO_CLAIMS = {
  stability: '99.9%',
  routingLatency: '<200ms',
  models: 'Codex / Claude / ChatGPT',
} as const

export type EcosystemProvider = {
  name: string
  icon: string
}

// Provider band under the hero; names are brands and stay untranslated
export const ECOSYSTEM_PROVIDERS: EcosystemProvider[] = [
  { name: 'OpenAI', icon: 'OpenAI' },
  { name: 'Claude', icon: 'Claude' },
  { name: 'Anthropic', icon: 'Anthropic' },
  { name: 'Gemini', icon: 'Gemini' },
  { name: 'DeepSeek', icon: 'DeepSeek' },
  { name: 'Qwen', icon: 'Qwen' },
  { name: 'Meta', icon: 'Meta' },
  { name: 'Mistral', icon: 'Mistral' },
  { name: 'xAI', icon: 'Grok' },
]

export const CAPABILITY_KEYS = {
  streaming: 'home.capability.streaming',
  tools: 'home.capability.tools',
  vision: 'home.capability.vision',
  json: 'home.capability.json',
  reasoning: 'home.capability.reasoning',
} as const

export type ObservatoryChannel = {
  code: string
  /** Protocol endpoint name; a technical term that stays untranslated */
  title: string
  route: string
  /** First request line shown in the mini terminal */
  authLine: string
  /** Second request line shown in the mini terminal */
  bodyLine: string
  /** SDKs and clients that can call this endpoint unchanged (product names) */
  clients: string
  capabilities: Array<keyof typeof CAPABILITY_KEYS>
  /** Upstream protocol families this endpoint can be translated to */
  upstream: string[]
}

export const OBSERVATORY_CHANNELS: ObservatoryChannel[] = [
  {
    code: 'CH.01',
    title: 'Chat Completions',
    route: '/v1/chat/completions',
    authLine: 'Authorization: Bearer sk-•••••••',
    bodyLine: '{ "model": "…", "stream": true }',
    clients: 'openai SDK · LangChain · LobeChat',
    capabilities: ['streaming', 'tools', 'vision', 'json'],
    upstream: ['OpenAI', 'Claude', 'Gemini', 'DeepSeek', 'Qwen', 'Mistral'],
  },
  {
    code: 'CH.02',
    title: 'Responses API',
    route: '/v1/responses',
    authLine: 'Authorization: Bearer sk-•••••••',
    bodyLine: '{ "model": "…", "input": "…" }',
    clients: 'openai SDK · Codex · Agents SDK',
    capabilities: ['streaming', 'tools', 'reasoning'],
    upstream: ['OpenAI', 'Claude', 'Gemini'],
  },
  {
    code: 'CH.03',
    title: 'Anthropic Messages',
    route: '/v1/messages',
    authLine: 'x-api-key: sk-•••••••',
    bodyLine: '{ "model": "…", "max_tokens": 1024 }',
    clients: 'anthropic SDK · Claude Code',
    capabilities: ['streaming', 'tools', 'vision'],
    upstream: ['Claude', 'OpenAI', 'Gemini'],
  },
  {
    code: 'CH.04',
    title: 'Gemini Native',
    route: '/v1beta/models/{model}:generateContent',
    authLine: 'x-goog-api-key: sk-•••••••',
    bodyLine: '{ "contents": [{ "parts": [{ "text": "…" }] }] }',
    clients: 'google-genai SDK · AI Studio',
    capabilities: ['streaming', 'tools', 'vision', 'json'],
    upstream: ['Gemini', 'OpenAI', 'Claude'],
  },
]

export type IntegrationExample = {
  id: 'python' | 'node' | 'curl'
  label: string
  code: (baseUrl: string) => string
}

// Snippets target the OpenAI-compatible endpoint of the current deployment
export const INTEGRATION_EXAMPLES: IntegrationExample[] = [
  {
    id: 'python',
    label: 'Python',
    code: (baseUrl) => `from openai import OpenAI

client = OpenAI(
    base_url="${baseUrl}/v1",
    api_key="YOUR_API_KEY",
)

response = client.chat.completions.create(
    model="YOUR_MODEL_ID",
    messages=[
        {"role": "user", "content": "Hello, gateway!"}
    ],
)

print(response.choices[0].message.content)`,
  },
  {
    id: 'node',
    label: 'Node.js',
    code: (baseUrl) => `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${baseUrl}/v1",
  apiKey: "YOUR_API_KEY",
});

const response = await client.chat.completions.create({
  model: "YOUR_MODEL_ID",
  messages: [{ role: "user", content: "Hello, gateway!" }],
});

console.log(response.choices[0].message.content);`,
  },
  {
    id: 'curl',
    label: 'cURL',
    code: (baseUrl) => `curl ${baseUrl}/v1/chat/completions \\
  -H "Authorization: Bearer YOUR_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "YOUR_MODEL_ID",
    "messages": [{"role": "user", "content": "Hello, gateway!"}]
  }'`,
  },
]
