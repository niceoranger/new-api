export const meta = {
  apiVersion: 1,
  key: "ollama-cloud",
  name: "Ollama Cloud",
  icon: "Ollama",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "API key sign-in for Ollama Cloud with quota-aware rotation",
    zh: "Ollama Cloud API 密钥登录与按额度自动分流",
  },
  baseUrl: "https://ollama.com",
  relay: [
    { incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions" },
    { incoming_path: "/v1/responses", upstream_path: "/v1/responses" },
    { incoming_path: "/v1/messages", upstream_path: "/v1/messages" },
    { incoming_path: "/v1/messages/count_tokens", upstream_path: "/v1/messages/count_tokens" },
    { incoming_path: "/v1/embeddings", upstream_path: "/v1/embeddings" },
    { incoming_path: "/v1/models", upstream_path: "/v1/models" },
  ],
};

const BALANCE_REFRESH_SECONDS = 300;
const MIN_REFRESH_SECONDS = 60;
const MAX_REFRESH_SECONDS = 86400;
const MAX_WINDOWS = 32;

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
    accountId: "ollama-cloud-" + keyId(key),
    label: "API key ••••" + key.slice(-4),
  };
}

export function importCredential(ctx, entry) {
  let raw = entry;
  if (entry && typeof entry === "object" && !Array.isArray(entry)) {
    raw = entry.api_key != null ? entry.api_key : entry.key;
  }
  return apiKeyCredential(raw, "Enter a valid Ollama Cloud API key");
}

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

function nonNegative(value) {
  const number = numeric(value);
  return number !== undefined && number >= 0 ? number : undefined;
}

function resetTime(value) {
  if (typeof value !== "string" || !value.trim()) return 0;
  const parsed = Date.parse(value.trim());
  return isNaN(parsed) ? 0 : Math.round(parsed / 1000);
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
            en: "Create an API key in your Ollama account",
            zh: "在 Ollama 账号中创建 API 密钥",
          },
        },
      ],
      session: { stage: "fields" },
    };
  }
  if (input.fields) {
    return {
      type: "done",
      ...apiKeyCredential(input.fields.api_key, "Enter a valid Ollama Cloud API key"),
    };
  }
  throw new Error("Unsupported sign-in input");
}

export function signRequest(ctx, request) {
  const key = credentialKey(ctx);
  if (!key) return {};
  const host = requestHost(request.url);
  const baseHost = requestHost(ctx.baseUrl);
  if (!host || (host !== baseHost && host !== "ollama.com")) return {};
  return { headers: { Authorization: "Bearer " + key } };
}

function usageWindows(payload) {
  const windows = [];
  const included = payload.included && typeof payload.included === "object" ? payload.included : null;
  if (included) {
    const entries = [
      ["session", "Session limit", "会话额度"],
      ["weekly", "Weekly limit", "每周额度"],
    ];
    for (let index = 0; index < entries.length && windows.length < MAX_WINDOWS; index++) {
      const entry = entries[index];
      const limit = included[entry[0]];
      if (!limit || typeof limit !== "object") continue;
      const remaining = numeric(limit.remaining_percent);
      if (remaining === undefined) continue;
      const window = {
        name: localized(entry[1], entry[2]),
        used: Math.max(0, Math.min(100, 100 - remaining)),
        limit: 100,
        unit: "%",
      };
      const resetAt = resetTime(limit.resets_at);
      if (resetAt > 0) window.resetAt = resetAt;
      windows.push(window);
    }
    const allowance = nonNegative(included.allowance_usd);
    const left = nonNegative(included.balance_usd);
    if (allowance !== undefined && allowance > 0 && left !== undefined) {
      const window = {
        name: localized("Included allowance", "套餐额度"),
        used: Math.max(0, Math.min(allowance, allowance - left)),
        limit: allowance,
        unit: "USD",
      };
      const period = included.period;
      if (period && typeof period === "object") {
        const resetAt = resetTime(period.until);
        if (resetAt > 0) window.resetAt = resetAt;
      }
      windows.push(window);
    }
  }
  return windows;
}

function purchasedBalance(payload) {
  const purchased = payload.purchased && typeof payload.purchased === "object" ? payload.purchased : null;
  if (!purchased) return undefined;
  return nonNegative(purchased.balance_usd);
}

function parseUsageResponse(response) {
  if (response.status !== 200) {
    return { error: "Ollama Cloud balance request failed with status " + response.status };
  }
  const payload = parseBody(response.body);
  if (!payload || Object.keys(payload).length === 0) {
    return { error: "Ollama Cloud balance response is empty" };
  }
  const windows = usageWindows(payload);
  if (windows.length > 0) {
    return { payload: payload, balance: { windows: windows } };
  }
  const purchased = purchasedBalance(payload);
  if (purchased !== undefined) {
    return { payload: payload, balance: { amount: purchased, currency: "USD" } };
  }
  return { error: "Ollama Cloud balance response has no readable balance" };
}

export function buildBalanceRequest() {
  return {
    method: "GET",
    path: "/api/balance",
    headers: { Accept: "application/json" },
  };
}

export function parseBalance(ctx, response) {
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { error: parsed.error };
  return parsed.balance;
}

function clampNext(seconds) {
  const value = Math.round(Number(seconds));
  if (!isFinite(value)) return BALANCE_REFRESH_SECONDS;
  return Math.max(MIN_REFRESH_SECONDS, Math.min(MAX_REFRESH_SECONDS, value));
}

function exhausted(payload) {
  const purchased = purchasedBalance(payload);
  if (purchased !== undefined && purchased > 0) return false;
  const windows = usageWindows(payload);
  if (windows.length === 0) return false;
  return windows.some(function (window) {
    return window.used >= window.limit;
  });
}

function secondsUntilReset(payload) {
  const now = utils.unixNow();
  const windows = usageWindows(payload);
  let soonest = 0;
  for (let index = 0; index < windows.length; index++) {
    const resetAt = windows[index].resetAt || 0;
    if (resetAt > now && (soonest === 0 || resetAt < soonest)) soonest = resetAt;
  }
  if (soonest === 0) return BALANCE_REFRESH_SECONDS;
  return clampNext(soonest - now);
}

export function scheduled(ctx) {
  const key = credentialKey(ctx);
  if (!key) return { next: BALANCE_REFRESH_SECONDS };
  const response = utils.fetch({
    url: ctx.baseUrl + "/api/balance",
    method: "GET",
    headers: {
      Accept: "application/json",
      Authorization: "Bearer " + key,
    },
  });
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { next: BALANCE_REFRESH_SECONDS };
  const result = {
    next: BALANCE_REFRESH_SECONDS,
    balance: parsed.balance,
  };
  if (exhausted(parsed.payload)) {
    result.next = secondsUntilReset(parsed.payload);
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = localized("Ollama Cloud account quota is used up", "Ollama Cloud 账号额度已用尽");
    }
    return result;
  }
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = localized("Ollama Cloud account quota is available again", "Ollama Cloud 账号额度已恢复");
  }
  return result;
}
