export const meta = {
  apiVersion: 1,
  key: "zhipu-glm",
  name: "Zhipu GLM",
  icon: "Zhipu.Color",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "API key sign-in for Zhipu GLM Coding Plan",
    zh: "智谱 GLM Coding Plan API 密钥登录",
  },
  baseUrl: "https://open.bigmodel.cn",
  relay: [
    { incoming_path: "/v1/chat/completions", upstream_path: "/api/coding/paas/v4/chat/completions" },
    { incoming_path: "/v1/responses", upstream_path: "/api/v1/responses" },
    { incoming_path: "/v1/messages", upstream_path: "/api/anthropic/v1/messages" },
    { incoming_path: "/v1/messages/count_tokens", upstream_path: "/api/anthropic/v1/messages/count_tokens" },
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
    accountId: "zhipu-glm-" + keyId(key),
    label: "API key ••••" + key.slice(-4),
  };
}

export function importCredential(ctx, entry) {
  let raw = entry;
  if (entry && typeof entry === "object" && !Array.isArray(entry)) {
    raw = entry.api_key != null ? entry.api_key : entry.key;
  }
  return apiKeyCredential(raw, "Enter a valid Zhipu GLM API key");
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
            en: "Use a Zhipu GLM Coding Plan API key from the Zhipu console",
            zh: "使用智谱控制台中的 GLM Coding Plan API 密钥",
          },
        },
      ],
      session: { stage: "fields" },
    };
  }
  if (input.fields) {
    return {
      type: "done",
      ...apiKeyCredential(input.fields.api_key, "Enter a valid Zhipu GLM API key"),
    };
  }
  throw new Error("Unsupported sign-in input");
}

export function signRequest(ctx, request) {
  const key = credentialKey(ctx);
  if (!key) return {};
  const host = requestHost(request.url);
  const baseHost = requestHost(ctx.baseUrl);
  if (!host || (host !== baseHost && host !== "open.bigmodel.cn")) return {};
  const path = requestPath(request.url);
  if (path.indexOf("/api/monitor/usage/") === 0) {
    return { headers: { Authorization: key } };
  }
  const headers = {
    Authorization: "Bearer " + key,
  };
  if (path.indexOf("/api/anthropic") === 0) {
    headers["x-api-key"] = key;
  }
  return { headers: headers };
}
const QUOTA_PATH = "/api/monitor/usage/quota/limit";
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
  const number = numeric(value);
  if (number === undefined || number <= 0) return 0;
  return Math.round(number > 1e12 ? number / 1000 : number);
}

function quotaWindows(payload) {
  const data = payload && payload.data && typeof payload.data === "object" ? payload.data : {};
  const limits = Array.isArray(data.limits) ? data.limits : [];
  const windows = [];
  for (let index = 0; index < limits.length && windows.length < 32; index++) {
    const item = limits[index];
    if (!item || typeof item !== "object") continue;
    const type = String(item.type || "");
    const unit = numeric(item.unit);
    const number = numeric(item.number);
    let name = null;
    if (type === "TOKENS_LIMIT" && unit === 3 && number === 5) {
      name = localized("5-hour prompt quota", "5 小时提示词额度");
    } else if (type === "TOKENS_LIMIT" && unit === 6 && number === 1) {
      name = localized("Weekly prompt quota", "每周提示词额度");
    } else if (type === "TIME_LIMIT" && unit === 5 && number === 1) {
      name = localized("Monthly tool quota", "每月工具额度");
    }
    if (!name) continue;
    const percentage = numeric(item.percentage);
    if (percentage === undefined) continue;
    const window = {
      name: name,
      used: Math.max(0, Math.min(100, percentage)),
      limit: 100,
      unit: "%",
    };
    const resetAt = resetTime(item.nextResetTime);
    if (resetAt > 0) window.resetAt = resetAt;
    windows.push(window);
  }
  return windows;
}

function parseQuotaResponse(response) {
  if (response.status === 401 || response.status === 403) {
    return { error: "Zhipu GLM quota request was rejected with status " + response.status, auth: true };
  }
  if (response.status !== 200) {
    return { error: "Zhipu GLM quota request failed with status " + response.status };
  }
  const payload = parseBody(response.body);
  if (!payload || Object.keys(payload).length === 0) {
    return { error: "Zhipu GLM quota response is empty" };
  }
  const code = payload.code === undefined ? undefined : Number(payload.code);
  if (code !== undefined && code !== 200 && payload.success !== true) {
    return { error: "Zhipu GLM quota request failed: " + String(payload.msg || "code " + code) };
  }
  const windows = quotaWindows(payload);
  if (windows.length === 0) {
    return { error: "Zhipu GLM quota response has no readable limits" };
  }
  return { payload: payload, windows: windows };
}

export function buildBalanceRequest() {
  return { method: "GET", path: QUOTA_PATH, headers: { Accept: "application/json" } };
}

export function parseBalance(ctx, response) {
  const parsed = parseQuotaResponse(response);
  if (parsed.error) return { error: parsed.error };
  return { windows: parsed.windows };
}

function exhausted(windows) {
  for (let index = 0; index < windows.length; index++) {
    if (windows[index].limit > 0 && windows[index].used >= windows[index].limit) return true;
  }
  return false;
}

function secondsUntilReset(windows) {
  const now = utils.unixNow();
  let soonest = 0;
  for (let index = 0; index < windows.length; index++) {
    const window = windows[index];
    if (window.limit <= 0 || window.used < window.limit) continue;
    if (window.resetAt > now && (soonest === 0 || window.resetAt < soonest)) soonest = window.resetAt;
  }
  if (soonest === 0) return BALANCE_REFRESH_SECONDS;
  return Math.max(60, Math.min(86400, Math.round(soonest - now)));
}

export function scheduled(ctx) {
  const key = credentialKey(ctx);
  if (!key) return { next: BALANCE_REFRESH_SECONDS };
  const response = utils.fetch({
    url: ctx.baseUrl + QUOTA_PATH,
    method: "GET",
    headers: { Accept: "application/json", Authorization: key },
  });
  if (response.status === 401 || response.status === 403) {
    if (ctx.keyStatus !== "enabled") return { next: BALANCE_REFRESH_SECONDS };
    return {
      next: BALANCE_REFRESH_SECONDS,
      keyStatus: "auto_disabled",
      notify: localized("Zhipu GLM API key was rejected", "智谱 GLM API 密钥被拒绝"),
    };
  }
  const parsed = parseQuotaResponse(response);
  if (parsed.error) return { next: BALANCE_REFRESH_SECONDS };
  const result = { next: BALANCE_REFRESH_SECONDS, balance: { windows: parsed.windows } };
  if (exhausted(parsed.windows)) {
    result.next = secondsUntilReset(parsed.windows);
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = localized("Zhipu GLM account quota is used up", "智谱 GLM 账号额度已用尽");
    }
    return result;
  }
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = localized("Zhipu GLM account quota is available again", "智谱 GLM 账号额度已恢复");
  }
  return result;
}
