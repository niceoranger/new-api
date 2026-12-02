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
 * Documentation page content.
 *
 * Ported from the reference deployment's help page (structure and step-by-step
 * client guides). The body copy stays in Chinese on purpose: it is technical
 * walkthrough text that changes often, and this deployment's audience reads it
 * in Chinese. UI chrome (tabs, labels, empty states) still goes through i18n.
 *
 * `base` is the site origin at runtime and `model` is the example model the
 * reader picked; every guide interpolates both.
 */

export type EndpointKey = 'openai' | 'anthropic' | 'responses'

export interface TutorialFile {
  /** Card title: a config file path, or the name of a code sample */
  path: string
  language: string
  content: string
}

export interface TutorialStep {
  /** Group heading inside the step list; not numbered */
  heading?: string
  text: string
  commands?: string[]
  appendText?: string
  appendCommands?: string[]
  file?: TutorialFile
  /** Several samples in one step (e.g. OpenAI and Anthropic variants) */
  files?: TutorialFile[]
}

export interface TutorialGuide {
  key: string
  name: string
  /** Brand icon name understood by getLobeIcon; omitted for generic entries */
  icon?: string
  endpoint: EndpointKey
  intro?: string
  steps: TutorialStep[]
  /** Field explanations rendered after the steps */
  notes?: string[]
  extra?: { text: string; commands: string[] }
  tip?: string
}

export interface FaqItem {
  id: string
  category: 'config' | 'billing' | 'quality' | 'support'
  q: string
  a: string
}

export const FAQ_CATEGORIES = [
  'all',
  'config',
  'billing',
  'quality',
  'support',
] as const

export type FaqCategory = (typeof FAQ_CATEGORIES)[number]

interface GuideContext {
  /** Site origin, e.g. https://api.example.com (no trailing slash) */
  base: string
  /** Example model id shown in every sample */
  model: string
  /** Site name shown in provider labels */
  site: string
}

const CLAUDE_CAPABILITIES =
  'thinking,adaptive_thinking,temperature,effort,max_effort'

function claudeSettings(ctx: GuideContext): string {
  return JSON.stringify(
    {
      env: {
        ANTHROPIC_BASE_URL: ctx.base,
        ANTHROPIC_AUTH_TOKEN: 'sk-你的密钥',
        CLAUDE_CODE_ATTRIBUTION_HEADER: '0',
        CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS: '1',
        ANTHROPIC_MODEL: ctx.model,
        ANTHROPIC_DEFAULT_OPUS_MODEL: ctx.model,
        ANTHROPIC_DEFAULT_OPUS_MODEL_SUPPORTED_CAPABILITIES:
          CLAUDE_CAPABILITIES,
        ANTHROPIC_DEFAULT_SONNET_MODEL_SUPPORTED_CAPABILITIES:
          CLAUDE_CAPABILITIES,
        ANTHROPIC_DEFAULT_HAIKU_MODEL: ctx.model,
        ANTHROPIC_DEFAULT_HAIKU_MODEL_SUPPORTED_CAPABILITIES:
          CLAUDE_CAPABILITIES,
        CLAUDE_CODE_SUBAGENT_MODEL: ctx.model,
        CLAUDE_CODE_EFFORT_LEVEL: 'max',
      },
      hasCompletedOnboarding: true,
    },
    null,
    2
  )
}

function codexConfig(ctx: GuideContext): string {
  return `model = "${ctx.model}"
model_provider = "relay"
preferred_auth_method = "apikey"

[model_providers.relay]
name = "${ctx.site}"
base_url = "${ctx.base}/v1"
wire_api = "responses"
requires_openai_auth = true`
}

function grokConfig(ctx: GuideContext): string {
  return `[model."relay-build"]
model = "${ctx.model}"
base_url = "${ctx.base}/v1"
name = "${ctx.site}"
api_key = "sk-你的密钥"
api_backend = "responses"

[models]
default = "relay-build"`
}

function piModels(ctx: GuideContext): string {
  return JSON.stringify(
    {
      providers: {
        relay: {
          name: `${ctx.site} (Responses)`,
          baseUrl: `${ctx.base}/v1`,
          apiKey: 'sk-你的密钥',
          api: 'openai-responses',
          models: [
            {
              id: ctx.model,
              name: `${ctx.model} · ${ctx.site}`,
              reasoning: true,
              input: ['text', 'image'],
              cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
              contextWindow: 128000,
              maxTokens: 32000,
            },
          ],
        },
      },
    },
    null,
    2
  )
}

function opencodeConfig(ctx: GuideContext): string {
  return JSON.stringify(
    {
      $schema: 'https://opencode.ai/config.json',
      provider: {
        relay: {
          npm: '@ai-sdk/anthropic',
          name: ctx.site,
          options: {
            baseURL: `${ctx.base}/v1`,
            apiKey: 'sk-你的密钥',
          },
          models: {
            [ctx.model]: {
              name: ctx.model,
              modalities: { input: ['text', 'image'], output: ['text'] },
              options: { thinking: { type: 'enabled', budgetTokens: 8192 } },
              limit: { context: 128000, output: 32000 },
            },
          },
        },
      },
    },
    null,
    2
  )
}

function openclawConfig(ctx: GuideContext): string {
  return JSON.stringify(
    {
      models: {
        mode: 'merge',
        providers: {
          relay: {
            baseUrl: ctx.base,
            apiKey: 'sk-你的密钥',
            api: 'anthropic-messages',
            models: [
              {
                id: ctx.model,
                name: ctx.model,
                reasoning: false,
                input: ['text', 'image'],
                cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
                contextWindow: 128000,
                maxTokens: 32000,
              },
            ],
          },
        },
      },
      agents: {
        defaults: {
          model: { primary: `relay/${ctx.model}` },
          models: { [`relay/${ctx.model}`]: {} },
        },
      },
      gateway: { mode: 'local' },
    },
    null,
    2
  )
}

function hermesConfig(ctx: GuideContext): string {
  return `model:
  default: ${ctx.model}
  provider: custom
  base_url: ${ctx.base}
  api_key: sk-你的密钥
  api_mode: anthropic_messages`
}

function dshSettings(ctx: GuideContext): string {
  return `llm-pi-ai:
  providers:
    relay:
      displayName: ${ctx.site}
      apiKeyEnv: RELAY_API_KEY
      api: openai-responses
      baseURL: ${ctx.base}/v1
      models:
        - id: ${ctx.model}
          name: ${ctx.model} · ${ctx.site}
          contextWindow: 128000
          maxTokens: 32000
          input: [text, image]

agent-default-model:
  provider: relay
  model: ${ctx.model}`
}

function openaiPython(ctx: GuideContext): string {
  return `from openai import OpenAI

client = OpenAI(
    base_url="${ctx.base}/v1",
    api_key="sk-你的密钥",
)

completion = client.chat.completions.create(
    model="${ctx.model}",
    messages=[
        {"role": "system", "content": "You are a helpful assistant."},
        {"role": "user", "content": "Hello!"},
    ],
)

print(completion.choices[0].message)`
}

function openaiCurl(ctx: GuideContext): string {
  return `curl ${ctx.base}/v1/chat/completions \\
  -H "Authorization: Bearer sk-你的密钥" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${ctx.model}",
    "messages": [{"role": "user", "content": "Hello!"}]
  }'`
}

function anthropicPython(ctx: GuideContext): string {
  return `from anthropic import Anthropic

client = Anthropic(
    base_url="${ctx.base}",
    api_key="sk-你的密钥",
)

message = client.messages.create(
    model="${ctx.model}",
    max_tokens=1024,
    messages=[{"role": "user", "content": "Hello!"}],
)

print(message.content)`
}

function anthropicCurl(ctx: GuideContext): string {
  return `curl ${ctx.base}/v1/messages \\
  -H "x-api-key: sk-你的密钥" \\
  -H "anthropic-version: 2023-06-01" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${ctx.model}",
    "max_tokens": 1024,
    "messages": [{"role": "user", "content": "Hello!"}]
  }'`
}

function drawingPython(ctx: GuideContext): string {
  return `from openai import OpenAI

client = OpenAI(
    base_url="${ctx.base}/v1",
    api_key="sk-你的密钥",
)

result = client.images.generate(
    model="gpt-image-1",
    prompt="一只在自行车上骑行的鹈鹕，扁平插画风格",
    n=1,
    size="1024x1024",
)

print(result.data[0].url or result.data[0].b64_json[:80])`
}

function drawingCurl(ctx: GuideContext): string {
  return `curl ${ctx.base}/v1/images/generations \\
  -H "Authorization: Bearer sk-你的密钥" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "gpt-image-1",
    "prompt": "一只在自行车上骑行的鹈鹕，扁平插画风格",
    "n": 1,
    "size": "1024x1024"
  }'`
}

function drawingEditCurl(ctx: GuideContext): string {
  return `curl ${ctx.base}/v1/images/edits \\
  -H "Authorization: Bearer sk-你的密钥" \\
  -F model="gpt-image-1" \\
  -F image=@./input.png \\
  -F prompt="把背景换成海边日落" \\
  -F n=1`
}

/** Build the client guides for the current site and example model */
export function buildGuides(ctx: GuideContext): TutorialGuide[] {
  return [
    {
      key: 'claude-code',
      name: 'Claude Code',
      icon: 'ClaudeCode',
      endpoint: 'anthropic',
      intro:
        'Claude Code 通过 Anthropic 协议接入，本站原生支持，无需任何插件。',
      steps: [
        {
          text: '安装或更新 Node.js（v18.0 或更高版本）。已安装的可先执行 node --version 检查，满足则跳过此步。',
        },
        {
          text: '在终端中执行下列命令，安装 Claude Code。',
          commands: ['npm install -g @anthropic-ai/claude-code'],
        },
        {
          text: '运行以下命令验证安装。若有版本号输出，则表示安装成功。',
          commands: ['claude --version'],
        },
        {
          text: '创建并打开配置文件 ~/.claude/settings.json。如果 .claude 目录不存在，需要先行创建：',
          commands: ['mkdir -p ~/.claude'],
          appendText: '然后打开配置文件（不存在会自动新建）：',
          appendCommands: ['nano ~/.claude/settings.json'],
        },
        {
          text: '编辑配置文件，将以下内容写入并保存（Windows 路径为 C:\\Users\\你的用户名\\.claude\\settings.json）：',
          file: {
            path: '~/.claude/settings.json',
            language: 'json',
            content: claudeSettings(ctx),
          },
        },
        { text: '保存配置文件，重新打开一个终端即可生效。' },
        {
          text: '在终端运行 claude，看到对话界面并能正常回复即表示配置完成。',
        },
      ],
      notes: [
        `地址填 \`${ctx.base}\`，**不要带 \`/v1\` 结尾**，Claude Code 会自动请求 \`/v1/messages\`。`,
        '密钥字段是 `ANTHROPIC_AUTH_TOKEN`（**不是** `ANTHROPIC_API_KEY`）。',
        '`ANTHROPIC_MODEL` 与 `ANTHROPIC_DEFAULT_*_MODEL` 把 Claude Code 内置的 `claude-*` 默认模型名映射到本站实际模型，避免出现「模型不存在」报错。',
        '两行 `*_SUPPORTED_CAPABILITIES` 声明模型支持的思考与温度能力，`CLAUDE_CODE_EFFORT_LEVEL: "max"` 将思考强度拉满，按需可调低。',
      ],
      extra: {
        text: '**免配置文件的临时用法**：直接用环境变量启动，适合快速试用：',
        commands: [
          `export ANTHROPIC_BASE_URL="${ctx.base}"`,
          'export ANTHROPIC_AUTH_TOKEN="sk-你的密钥"',
          'claude',
        ],
      },
    },
    {
      key: 'codex',
      name: 'Codex',
      icon: 'Codex',
      endpoint: 'responses',
      intro: 'Codex 通过 OpenAI Responses 协议接入，同样原生支持。',
      steps: [
        {
          heading: '安装 Codex',
          text: '安装或更新 Node.js（v18.0 或更高版本）。',
        },
        {
          text: '在终端中执行下列命令，安装 Codex。',
          commands: ['npm install -g @openai/codex'],
        },
        {
          text: '运行以下命令验证安装。若有版本号输出，则表示安装成功。',
          commands: ['codex --version'],
        },
        {
          heading: '基础配置',
          text: '创建并打开配置文件 ~/.codex/config.toml。如果 .codex 目录不存在，需要先行创建：',
          commands: ['mkdir -p ~/.codex'],
          appendText: '然后打开配置文件：',
          appendCommands: ['nano ~/.codex/config.toml'],
        },
        {
          text: '编辑配置文件，将以下内容写入并保存：',
          file: {
            path: '~/.codex/config.toml',
            language: 'toml',
            content: codexConfig(ctx),
          },
        },
        {
          text: '创建并打开 API Key 文件 ~/.codex/auth.json（不存在会自动新建）：',
          commands: ['nano ~/.codex/auth.json'],
        },
        {
          text: '将以下内容写入并保存：',
          file: {
            path: '~/.codex/auth.json',
            language: 'json',
            content: JSON.stringify({ OPENAI_API_KEY: 'sk-你的密钥' }, null, 2),
          },
        },
        {
          text: '在终端运行 codex，发送一句话能得到正常回复，即配置完成。Windows 用户路径为 C:\\Users\\你的用户名\\.codex\\。',
        },
      ],
      notes: [
        '`base_url` 必须带 `/v1` 结尾，与 Claude Code 相反。',
        '`wire_api = "responses"` 表示走 Responses 协议；若模型只支持 Chat Completions，可改为 `chat`。',
      ],
    },
    {
      key: 'pi',
      name: 'Pi',
      icon: 'OpenAI',
      endpoint: 'responses',
      intro: 'Pi（pi-coding-agent）通过 OpenAI Responses 协议接入。',
      steps: [
        {
          text: '请先安装 Node.js 22.19 或更高版本，然后安装 Pi：',
          commands: [
            'npm install -g --ignore-scripts @earendil-works/pi-coding-agent',
          ],
        },
        {
          text: '创建 Pi 模型配置文件 ~/.pi/agent/models.json。如果目录不存在，需要先行创建：',
          commands: ['mkdir -p ~/.pi/agent'],
          appendText: '然后打开配置文件：',
          appendCommands: ['nano ~/.pi/agent/models.json'],
        },
        {
          text: '粘贴以下配置并保存。',
          file: {
            path: '~/.pi/agent/models.json',
            language: 'json',
            content: piModels(ctx),
          },
        },
        {
          text: '启动 Pi，并选择刚配置的供应商下的模型。',
          commands: [`pi --provider relay --model ${ctx.model}`],
        },
      ],
    },
    {
      key: 'dsh',
      name: 'dsh',
      endpoint: 'responses',
      intro: 'dsh（DeepSeek Harness）通过 OpenAI Responses 协议接入。',
      steps: [
        {
          text: 'dsh 需要 Node.js 22.19 或更高版本，请先安装并确认版本。',
          commands: ['node --version'],
        },
        {
          text: '在终端中执行下列命令，全局安装 dsh。',
          commands: ['npm install -g @deepseek-ai/dsh'],
        },
        {
          text: '运行以下命令验证安装。若有版本号输出，则表示安装成功。',
          commands: ['dsh --version'],
        },
        {
          text: '创建并打开配置文件 ~/.dsh/settings.yaml。如果 .dsh 目录不存在，需要先行创建：',
          commands: ['mkdir -p ~/.dsh'],
          appendText: '然后打开配置文件：',
          appendCommands: ['nano ~/.dsh/settings.yaml'],
        },
        {
          text: '将以下内容写入并保存。api 必须是 openai-responses；baseURL 末尾不要加 /responses，dsh 会自行补全。',
          file: {
            path: '~/.dsh/settings.yaml',
            language: 'yaml',
            content: dshSettings(ctx),
          },
        },
        {
          text: '创建并打开凭据文件 ~/.dsh/.credentials.yaml。API Key 不写在 settings.yaml 里，上面的 apiKeyEnv 只是引用凭据文件中的同名条目。',
          commands: ['nano ~/.dsh/.credentials.yaml'],
        },
        {
          text: '将以下内容写入并保存。',
          file: {
            path: '~/.dsh/.credentials.yaml',
            language: 'yaml',
            content: 'version: 1\n\nrefs:\n  RELAY_API_KEY: sk-你的密钥',
          },
        },
        {
          text: 'macOS / Linux 还需收紧凭据文件权限，否则 dsh 会拒绝加载该文件（Windows 无此限制）。',
          commands: ['chmod 600 ~/.dsh/.credentials.yaml'],
        },
        {
          text: '启动 dsh，浏览器会自动打开本地界面。在输入框的模型选择器中选择本站模型即可开始对话。',
          commands: ['dsh web'],
        },
      ],
    },
    {
      key: 'grok-build',
      name: 'Grok Build',
      icon: 'Grok',
      endpoint: 'responses',
      intro: 'Grok Build（x.ai 官方 CLI）通过 OpenAI Responses 协议接入。',
      steps: [
        {
          text: '在终端中执行下列命令，安装 Grok Build（Windows 请在 PowerShell 执行 irm https://x.ai/cli/install.ps1 | iex）：',
          commands: ['curl -fsSL https://x.ai/cli/install.sh | bash'],
        },
        {
          text: '运行以下命令验证安装。若有版本号输出，则表示安装成功。',
          commands: ['grok --version'],
        },
        {
          text: '创建并打开配置文件 ~/.grok/config.toml。首先创建 .grok 目录：',
          commands: ['mkdir -p ~/.grok'],
          appendText: '然后打开配置文件：',
          appendCommands: ['nano ~/.grok/config.toml'],
        },
        {
          text: '编辑配置文件，将以下内容写入并保存：',
          file: {
            path: '~/.grok/config.toml',
            language: 'toml',
            content: grokConfig(ctx),
          },
        },
        {
          text: '在终端运行 grok，看到欢迎界面并能正常回复即表示配置完成。',
          commands: ['grok'],
        },
      ],
    },
    {
      key: 'opencode',
      name: 'OpenCode',
      icon: 'OpenCode',
      endpoint: 'anthropic',
      intro:
        'OpenCode 通过 Anthropic 协议适配器（@ai-sdk/anthropic）接入，默认为模型开启 thinking。',
      steps: [
        { text: '安装或更新 Node.js（v18.0 或更高版本）。' },
        {
          text: '在终端中执行以下命令安装 OpenCode。',
          commands: ['npm install -g opencode-ai'],
        },
        {
          text: '在终端中执行以下命令，若输出版本号，则表示安装成功。',
          commands: ['opencode -v'],
        },
        {
          text: '创建并打开配置文件 ~/.config/opencode/opencode.json：',
          commands: ['mkdir -p ~/.config/opencode'],
          appendText: '然后打开配置文件：',
          appendCommands: ['nano ~/.config/opencode/opencode.json'],
        },
        {
          text: '将以下配置写入文件，保存后退出并重新启动 OpenCode 使新配置生效（Windows 路径为 C:\\Users\\你的用户名\\.config\\opencode\\opencode.json）：',
          file: {
            path: '~/.config/opencode/opencode.json',
            language: 'json',
            content: opencodeConfig(ctx),
          },
        },
        {
          text: '在终端运行 opencode，看到对话界面并能正常回复即表示配置完成。',
        },
      ],
    },
    {
      key: 'openclaw',
      name: 'OpenClaw',
      icon: 'OpenClaw',
      endpoint: 'anthropic',
      intro: 'OpenClaw 通过自定义模型供应商接入，协议选择 anthropic-messages。',
      steps: [
        {
          text: '在终端执行以下命令打开配置文件。',
          commands: ['nano ~/.openclaw/openclaw.json'],
        },
        {
          text: '首次配置：复制以下内容到配置文件，把 sk-你的密钥 替换为你的 API Key。已有配置请勿直接全量替换，按结构合并进 models 与 agents 段：',
          file: {
            path: '~/.openclaw/openclaw.json',
            language: 'json',
            content: openclawConfig(ctx),
          },
        },
        {
          text: '保存文件并退出，运行以下命令来使配置生效。',
          commands: ['openclaw gateway restart'],
        },
        { text: '启动后发送一条消息，能正常回复即配置完成。' },
      ],
    },
    {
      key: 'hermes',
      name: 'Hermes',
      endpoint: 'anthropic',
      intro:
        'Hermes 通过 hermes config 命令或 YAML 配置文件接入，api_mode 使用 anthropic_messages。',
      steps: [
        {
          text: '在终端中执行以下命令，安装脚本会自动安装 Python、Git 等依赖（Windows 不支持原生安装，请先安装 WSL2 并在 WSL2 终端中运行）：',
          commands: [
            'curl -fsSL https://raw.githubusercontent.com/NousResearch/hermes-agent/main/scripts/install.sh | bash',
          ],
        },
        {
          text: '安装完成后，重新加载终端环境（macOS 执行 source ~/.zshrc，Linux 执行 source ~/.bashrc），然后验证安装：',
          commands: ['hermes --version'],
        },
        {
          text: '在终端中依次执行以下命令，配置模型提供商、Base URL、API Key、默认模型和 api_mode：',
          commands: [
            'hermes config set model.provider custom',
            `hermes config set model.base_url ${ctx.base}`,
            'hermes config set model.api_key sk-你的密钥',
            `hermes config set model.default ${ctx.model}`,
            'hermes config set model.api_mode anthropic_messages',
          ],
        },
        {
          text: '以上命令将配置写入 ~/.hermes/config.yaml。也可以直接编辑该文件，写入以下内容：',
          file: {
            path: '~/.hermes/config.yaml',
            language: 'yaml',
            content: hermesConfig(ctx),
          },
        },
        {
          text: '配置完成后，可以通过 -m 参数在对话时切换模型。',
          commands: [`hermes chat -m ${ctx.model}`],
        },
        {
          text: '验证配置，执行以下命令发送一条测试消息。返回正常的回复即配置成功。',
          commands: ['hermes chat -q "你好"'],
        },
      ],
    },
    {
      key: 'cherry-studio',
      name: 'Cherry Studio',
      icon: 'CherryStudio',
      endpoint: 'anthropic',
      intro: 'Cherry Studio 通过 Anthropic 协议供应商接入。',
      steps: [
        { text: '在「API 密钥」页创建一个 Key。' },
        {
          text: '在 Cherry Studio 中打开 设置 → 模型服务，添加一个提供商类型为 Anthropic 的供应商。',
        },
        {
          text: `API 地址填 \`${ctx.base}\`，API 密钥填你的 sk- 密钥（客户端会自动拼接 /v1/messages 路径）。`,
        },
        {
          text: '点击「获取模型列表」，即可看到可用模型；也可手动添加模型名。',
        },
        {
          text: '选择模型后，在对话界面发送消息，看到正常回复即表示配置完成。',
        },
      ],
    },
    {
      key: 'workbuddy',
      name: 'WorkBuddy',
      endpoint: 'openai',
      intro: 'WorkBuddy 仅支持 OpenAI 兼容协议 API。',
      steps: [
        {
          text: '打开 WorkBuddy，点击左下角的账户头像，在弹出的账户菜单中点击「设置」。',
        },
        {
          text: '在设置窗口左侧选择「模型」，然后点击右上方的「+ 添加模型」。',
        },
        {
          text: `提供商选择「自定义 / Custom」，接口地址填完整路径 \`${ctx.base}/v1/chat/completions\`，API Key 填你的 sk- 密钥，模型名称填上方选中的模型。根据模型能力确认高级配置后，点击「保存」。`,
        },
        {
          text: '返回任务页面，在输入框右下角选择刚保存的模型。发送一条消息并收到正常回复，即表示配置成功。',
        },
      ],
      tip: '测试提示语可以用「你好，请确认当前模型是否连接成功。」。',
    },
    {
      key: 'zcode',
      name: 'ZCode',
      endpoint: 'openai',
      steps: [
        {
          text: `打开 ZCode 设置并进入「Model settings」，点击「+ Add provider」。供应商名称填写 ${ctx.site}，API Base URL 填 \`${ctx.base}/v1\`，API Key 填你的 sk- 密钥，然后保存。`,
        },
        {
          text: '在供应商的模型列表中点击「Add model」。Model ID 填入上方选中的模型，Context window 按所选模型填写，然后保存。',
        },
        {
          text: '返回工作区，点击输入框右下角的「Choose model」，展开该供应商并选择刚添加的模型。',
        },
        { text: '发送一条消息进行测试。看到正常回复即表示配置成功。' },
      ],
    },
    {
      key: 'cursor',
      name: 'Cursor',
      icon: 'Cursor',
      endpoint: 'openai',
      steps: [
        {
          text: '打开 Cursor Settings，进入 Network，将 HTTP Compatibility Mode 改为 HTTP/1.1。',
        },
        {
          text: '进入 Models 页面，展开 API Keys。OpenAI API Key 填入你的 sk- 密钥。',
        },
        {
          text: `打开 Override OpenAI Base URL，将输入框填入 \`${ctx.base}/v1\`。`,
        },
        {
          text: '手动添加模型名，保存设置后返回 Cursor 对话页面，选择该模型并发送一条消息，能正常回复即表示配置完成。',
        },
      ],
    },
    {
      key: 'trae',
      name: 'TRAE SOLO',
      icon: 'Trae',
      endpoint: 'openai',
      steps: [
        {
          text: '打开 TRAE SOLO 的模型设置，点击「添加模型」，展开「自定义配置」。',
        },
        {
          text: `API 格式选择「OpenAI Chat Completions 格式」。自定义请求地址填 \`${ctx.base}/v1\`，保持「完整 URL」关闭，不要在地址末尾添加斜杠（系统会自动补全 /chat/completions 路径）。`,
        },
        {
          text: '模型 ID 填上方选中的模型，API 密钥填你的 sk- 密钥。模型支持图片时，可以开启「多模态」。',
        },
        {
          text: '提交保存后回到 TRAE SOLO 对话界面，选择刚添加的模型，发送一条消息测试，能正常回复即表示配置完成。',
        },
      ],
    },
    {
      key: 'code',
      name: '代码调用',
      endpoint: 'openai',
      intro:
        '本站同时支持 Anthropic 和 OpenAI 两种接口格式，可根据需要选择。任选一种语言，把 model 换成上方选中的模型。',
      steps: [
        {
          heading: 'OpenAI 格式',
          text: '安装 OpenAI Python SDK。',
          commands: ['pip install openai'],
        },
        {
          text: '使用以下代码调用对话接口。',
          files: [
            {
              path: 'Python (OpenAI)',
              language: 'python',
              content: openaiPython(ctx),
            },
            {
              path: 'curl (OpenAI)',
              language: 'bash',
              content: openaiCurl(ctx),
            },
          ],
        },
        {
          heading: 'Anthropic 格式',
          text: '安装 Anthropic Python SDK。',
          commands: ['pip install anthropic'],
        },
        {
          text: '使用以下代码调用对话接口。',
          files: [
            {
              path: 'Python (Anthropic)',
              language: 'python',
              content: anthropicPython(ctx),
            },
            {
              path: 'curl (Anthropic)',
              language: 'bash',
              content: anthropicCurl(ctx),
            },
          ],
        },
      ],
      notes: [
        `OpenAI 兼容地址：\`${ctx.base}/v1\`，路径 \`/chat/completions\`、\`/responses\`、\`/embeddings\` 等均可用。`,
        `Anthropic 兼容地址：\`${ctx.base}\`，路径 \`/v1/messages\`；请求头需带 \`anthropic-version\`。`,
        '现有 SDK 只需替换 base_url 与密钥，无需修改业务逻辑。',
      ],
    },
    {
      key: 'drawing',
      name: '绘画',
      endpoint: 'openai',
      intro:
        '图片接口与 OpenAI 兼容：同步返回生成结果。示例模型仅作演示，实际可用的图片模型以「模型广场」为准。',
      steps: [
        {
          heading: '生成图片',
          text: '先安装 OpenAI Python SDK。',
          commands: ['pip install openai'],
        },
        {
          text: '调用 POST /v1/images/generations 生成图片。响应中返回图片地址或 b64 数据，取决于所传的 response_format。',
          files: [
            {
              path: '图片生成 (Python)',
              language: 'python',
              content: drawingPython(ctx),
            },
            {
              path: '图片生成 (curl)',
              language: 'bash',
              content: drawingCurl(ctx),
            },
          ],
        },
        {
          heading: '编辑图片',
          text: '调用 POST /v1/images/edits，以 multipart 上传原图与编辑提示词。具体编辑能力取决于所选模型。',
          file: {
            path: '图片编辑 (curl)',
            language: 'bash',
            content: drawingEditCurl(ctx),
          },
        },
        {
          heading: '使用提示',
          text: '• 不同模型支持的尺寸、质量与编辑能力不同，请以模型广场说明为准。\n• 图片生成同样按量计费，可在「使用日志」中核对每笔消耗。\n• 部分模型返回的图片地址有时效，请及时转存。',
        },
      ],
    },
    {
      key: 'read-frog',
      name: 'Read Frog',
      endpoint: 'anthropic',
      steps: [
        {
          text: '打开 Read Frog 设置页面，在左侧 API Providers 列表中选择 Anthropic 提供商。',
        },
        {
          text: `按照界面填写 API Key、Base URL（填 \`${ctx.base}\`）和 Model（勾选自定义模型名称，填上方选中的模型）。`,
        },
        { text: '点击「Test Connection」验证连接，提示成功即配置完成。' },
      ],
    },
    {
      key: 'kiss-translator',
      name: 'Kiss Translator',
      endpoint: 'anthropic',
      steps: [
        {
          text: '打开 Kiss Translator 设置页面，点击「Add」添加翻译服务，选择「Claude」。',
        },
        {
          text: `按照界面填写 URL、Key 和 Model。注意 URL 需要填写完整地址（\`${ctx.base}/v1/messages\`），Key 填 sk- 密钥，Model 填上方选中的模型。`,
        },
        { text: '保存配置后，刷新页面即可使用翻译功能。' },
      ],
    },
    {
      key: 'immersive-translate',
      name: '沉浸式翻译',
      endpoint: 'anthropic',
      steps: [
        {
          text: '打开沉浸式翻译设置页面，在「其他/自定义」中选择「Claude 1」。',
        },
        {
          text: `按照界面填写模型名称、API 接口地址和 APIKEY。勾选「输入自定义模型名称」手动输入上方选中的模型。注意 API 地址需要填写完整路径（包含 /messages，即 \`${ctx.base}/v1/messages\`）。`,
        },
        { text: '保存配置后，打开任意英文网页即可看到翻译效果。' },
      ],
    },
  ]
}

export const FAQ_ITEMS: FaqItem[] = [
  {
    id: 'invalid-key',
    category: 'config',
    q: '报错 401 / 无效密钥？',
    a: '检查请求头是否为 Authorization: Bearer sk-...（Anthropic 协议用 x-api-key）。确认密钥未过期、未禁用、未删除；密钥只在创建时完整展示一次，丢失请在「API 密钥」页重建。',
  },
  {
    id: 'model-missing',
    category: 'config',
    q: '客户端报「模型不存在」或没有可用渠道？',
    a: '客户端默认请求的模型名未必在本站开放。请到「模型广场」确认准确的模型 ID 与可用分组，再在客户端里填该 ID；分组没有对应模型时会返回该类错误。',
  },
  {
    id: 'compat',
    category: 'config',
    q: '和官方 API 格式完全兼容吗？',
    a: '兼容 OpenAI Chat Completions、Responses API 与 Anthropic Messages，现有代码只需替换 base_url 与密钥，无需修改业务逻辑。',
  },
  {
    id: 'cli-support',
    category: 'config',
    q: '支持 Claude Code、Codex 这类命令行工具吗？',
    a: '支持。Claude Code 走 Anthropic 协议、Codex CLI 走 Responses 协议，均已适配，按对应章节配置即可。',
  },
  {
    id: 'insufficient-balance',
    category: 'billing',
    q: '提示余额不足？',
    a: '请前往控制台充值后再试。充值前可先在「使用日志」中核对消费明细。',
  },
  {
    id: 'billing-how',
    category: 'billing',
    q: '计费是怎么算的？什么时候扣余额？',
    a: '按量计费：请求完成后按「模型单价 × 分组倍率」从余额扣除，输入与输出 Token 分别计价，每笔扣费都能在使用日志中逐笔核对。',
  },
  {
    id: 'price-diff',
    category: 'billing',
    q: '为什么同一个模型价格不一样？',
    a: '不同分组适用的倍率不同，最终价格以实际扣费为准。可在「模型广场」查看各分组的倍率与可用模型。',
  },
  {
    id: 'plan-vs-balance',
    category: 'billing',
    q: '充值余额和订阅套餐怎么选？',
    a: '偶尔用、模型需求多变，充余额更灵活；每天都在用、模型固定，套餐更划算。具体额度与限制以站内说明为准。',
  },
  {
    id: 'redeem-code',
    category: 'billing',
    q: '兑换码在哪里使用？充值后没到账怎么办？',
    a: '登录后进入「钱包」页的兑换码区域输入即可充值；兑换码区分大小写，通常只能使用一次。显示成功但余额未变化时先刷新页面，仍未到账请联系管理员并提供兑换码与时间。',
  },
  {
    id: 'errors-429',
    category: 'quality',
    q: '报错 429 / 5xx？',
    a: '429 多为触发了密钥或分组的并发、频率限额，降低请求频率即可；5xx 多为上游瞬时故障，系统会自动重试与切换渠道。持续报错请联系管理员。',
  },
  {
    id: 'fidelity',
    category: 'quality',
    q: '模型是原版吗？会不会降智或截断上下文？',
    a: '请求按原参数转发到对应上游，不替换模型、不改写内容、不截断上下文；按分组配置的渠道权重与失败重试可减少线路波动带来的影响。',
  },
  {
    id: 'failover',
    category: 'quality',
    q: '某个上游挂了会怎样？',
    a: '同一分组下配置了多个渠道时，系统按权重与优先级调度，单个渠道异常会自动重试并切换到健康渠道，请求不会直接失败。',
  },
  {
    id: 'refund',
    category: 'support',
    q: '使用不满意可以退款吗？',
    a: '未使用的余额可联系管理员按充值渠道申请退回；已消耗的额度无法退回。具体以站内条款与管理员确认结果为准。',
  },
  {
    id: 'contact',
    category: 'support',
    q: '遇到问题如何获得支持？',
    a: '登录后可在站内联系管理员，咨询时提供密钥名称、请求时间与报错信息能更快定位问题。',
  },
]
