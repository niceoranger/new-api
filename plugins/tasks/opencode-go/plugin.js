export const meta = {
  apiVersion: 1,
  key: "opencode-go",
  name: "OpenCode Go",
  icon: "OpenCode",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "API key sign-in for OpenCode Go workspaces",
    zh: "OpenCode Go 工作区 API 密钥登录",
  },
  baseUrl: "https://opencode.ai",
  relay: [
    { incoming_path: "/v1/chat/completions", upstream_path: "/inference/go/openai/v1/chat/completions" },
    { incoming_path: "/v1/responses", upstream_path: "/inference/go/openai/v1/responses" },
    { incoming_path: "/v1/embeddings", upstream_path: "/inference/go/openai/v1/embeddings" },
    { incoming_path: "/v1/models", upstream_path: "/inference/go/openai/v1/models" },
    { incoming_path: "/v1/messages", upstream_path: "/inference/go/anthropic/v1/messages" },
    { incoming_path: "/v1/messages/count_tokens", upstream_path: "/inference/go/anthropic/v1/messages/count_tokens" },
  ],
};

function requestHost(url) {
  const match = /^[a-z][a-z0-9+.-]*:\/\/([^/?#]+)/i.exec(String(url || ""));
  if (!match) return "";
  let authority = match[1];
  const at = authority.lastIndexOf("@");
  if (at >= 0) authority = authority.slice(at + 1);
  if (authority.charAt(0) === "[") {
    const end = authority.indexOf("]");
    return end > 0 ? authority.slice(0, end + 1).toLowerCase() : "";
  }
  return authority.split(":")[0].toLowerCase();
}

function requestPath(url) {
  const match = /^[a-z][a-z0-9+.-]*:\/\/[^/?#]+([^?#]*)/i.exec(String(url || ""));
  return (match && match[1]) || "/";
}

function keyId(key) {
  let hash = 2166136261;
  for (let index = 0; index < key.length; index++) {
    hash ^= key.charCodeAt(index);
    hash = Math.imul(hash, 16777619);
  }
  const hex = (hash >>> 0).toString(16);
  return "00000000".slice(hex.length) + hex;
}

function credentialKey(ctx) {
  const data = ctx.credential || {};
  return String(data.api_key || ctx.apiKey || "").trim();
}

function apiKeyCredential(raw, message) {
  const key = String(raw == null ? "" : raw).trim();
  if (!key || /\s/.test(key)) throw new Error(message);
  return {
    credential: { api_key: key },
    accountId: "opencode-go-" + keyId(key),
    label: "API key ••••" + key.slice(-4),
  };
}

export function importCredential(ctx, entry) {
  let raw = entry;
  if (entry && typeof entry === "object" && !Array.isArray(entry)) {
    raw = entry.api_key != null ? entry.api_key : entry.key;
  }
  return apiKeyCredential(raw, "Enter a valid OpenCode Go API key");
}

export function login(ctx, input) {
  if (input === null) {
    return {
      type: "fields",
      fields: [
        {
          name: "api_key",
          label: { en: "API Key", zh: "API 密钥" },
          type: "password",
          required: true,
          placeholder: { en: "Paste the API key", zh: "粘贴 API 密钥" },
          description: {
            en: "Use a key from an OpenCode workspace with a Go subscription",
            zh: "使用已订阅 OpenCode Go 的工作区 API 密钥",
          },
        },
      ],
      session: { stage: "fields" },
    };
  }
  if (input.fields) {
    return {
      type: "done",
      ...apiKeyCredential(input.fields.api_key, "Enter a valid OpenCode Go API key"),
    };
  }
  throw new Error("Unsupported sign-in input");
}

export function signRequest(ctx, request) {
  const key = credentialKey(ctx);
  if (!key) return {};
  const host = requestHost(request.url);
  const baseHost = requestHost(ctx.baseUrl);
  if (!host || (host !== baseHost && host !== "opencode.ai")) return {};
  const headers = {
    Authorization: "Bearer " + key,
  };
  const path = requestPath(request.url);
  if (path.indexOf("/anthropic/") >= 0 || path.indexOf("/v1/messages") === 0) {
    headers["x-api-key"] = key;
  }
  return { headers: headers };
}
const USAGE_PATH = "/zen/go/v1/usage";
const BALANCE_REFRESH_SECONDS = 300;

function localized(en, zh) {
  return { en: en, zh: zh };
}

function parseBody(raw) {
  if (typeof raw === "string") {
    try {
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === "object" ? parsed : {};
    } catch (error) {
      return {};
    }
  }
  return raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
}

function numeric(value) {
  if (typeof value === "string" && value.trim() !== "") value = Number(value);
  return typeof value === "number" && isFinite(value) ? value : undefined;
}

function resetTime(value) {
  if (typeof value !== "string" || !value.trim()) return 0;
  const parsed = Date.parse(value.trim());
  return isNaN(parsed) ? 0 : Math.round(parsed / 1000);
}

function usageEntries(payload) {
  const usage = payload && payload.usage && typeof payload.usage === "object" ? payload.usage : null;
  if (!usage) return [];
  const entries = [];
  const definitions = [
    ["rolling", "Session (5 hours)", "5 小时额度"],
    ["weekly", "Weekly", "每周额度"],
    ["monthly", "Monthly", "每月额度"],
  ];
  for (let index = 0; index < definitions.length; index++) {
    const definition = definitions[index];
    const window = usage[definition[0]];
    if (!window || typeof window !== "object") continue;
    const percent = numeric(window.percent);
    if (percent === undefined) continue;
    entries.push({
      key: definition[0],
      name: localized(definition[1], definition[2]),
      percent: Math.max(0, Math.min(100, percent)),
      status: String(window.status || "ok"),
      resetAt: resetTime(window.resetsAt),
    });
  }
  return entries;
}

function usageWindows(payload) {
  const entries = usageEntries(payload);
  const windows = [];
  for (let index = 0; index < entries.length && windows.length < 32; index++) {
    const entry = entries[index];
    const window = {
      name: entry.name,
      used: entry.percent,
      limit: 100,
      unit: "%",
    };
    if (entry.resetAt > 0) window.resetAt = entry.resetAt;
    windows.push(window);
  }
  return windows;
}

function parseUsageResponse(response) {
  if (response.status !== 200) {
    return { error: "OpenCode Go usage request failed with status " + response.status };
  }
  const payload = parseBody(response.body);
  if (!payload || Object.keys(payload).length === 0) {
    return { error: "OpenCode Go usage response is empty" };
  }
  const entries = usageEntries(payload);
  if (entries.length === 0) {
    return { error: "OpenCode Go usage response has no readable windows" };
  }
  return { payload: payload, entries: entries, windows: usageWindows(payload) };
}

export function buildBalanceRequest() {
  return { method: "GET", path: USAGE_PATH, headers: { Accept: "application/json" } };
}

export function parseBalance(ctx, response) {
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { error: parsed.error };
  return { windows: parsed.windows };
}

function exhausted(entries) {
  for (let index = 0; index < entries.length; index++) {
    const entry = entries[index];
    if (entry.status === "rate-limited" || entry.percent >= 100) return true;
  }
  return false;
}

function secondsUntilReset(entries) {
  const now = utils.unixNow();
  let soonest = 0;
  for (let index = 0; index < entries.length; index++) {
    const entry = entries[index];
    if (entry.status !== "rate-limited" && entry.percent < 100) continue;
    if (entry.resetAt > now && (soonest === 0 || entry.resetAt < soonest)) soonest = entry.resetAt;
  }
  if (soonest === 0) return BALANCE_REFRESH_SECONDS;
  return Math.max(60, Math.min(86400, Math.round(soonest - now)));
}

export function scheduled(ctx) {
  const key = credentialKey(ctx);
  if (!key) return { next: BALANCE_REFRESH_SECONDS };
  const response = utils.fetch({
    url: ctx.baseUrl + USAGE_PATH,
    method: "GET",
    headers: { Accept: "application/json", Authorization: "Bearer " + key },
  });
  if (response.status === 401 || response.status === 403) {
    if (ctx.keyStatus !== "enabled") return { next: BALANCE_REFRESH_SECONDS };
    return {
      next: BALANCE_REFRESH_SECONDS,
      keyStatus: "auto_disabled",
      notify: localized("OpenCode Go API key was rejected", "OpenCode Go API 密钥被拒绝"),
    };
  }
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { next: BALANCE_REFRESH_SECONDS };
  const result = { next: BALANCE_REFRESH_SECONDS, balance: { windows: parsed.windows } };
  if (exhausted(parsed.entries)) {
    result.next = secondsUntilReset(parsed.entries);
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = localized("OpenCode Go quota is used up", "OpenCode Go 额度已用尽");
    }
    return result;
  }
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = localized("OpenCode Go quota is available again", "OpenCode Go 额度已恢复");
  }
  return result;
}
