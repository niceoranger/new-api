export const meta = {
  apiVersion: 1,
  key: "xai-api",
  name: "xAI",
  icon: "XAI",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "API key sign-in for xAI Grok",
    zh: "xAI Grok API 密钥登录",
  },
  baseUrl: "https://api.x.ai",
  relay: [
    { incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions" },
    { incoming_path: "/v1/responses", upstream_path: "/v1/responses" },
    { incoming_path: "/v1/models", upstream_path: "/v1/models" },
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
    accountId: "xai-api-" + keyId(key),
    label: "API key ••••" + key.slice(-4),
  };
}

export function importCredential(ctx, entry) {
  let raw = entry;
  if (entry && typeof entry === "object" && !Array.isArray(entry)) {
    raw = entry.api_key != null ? entry.api_key : entry.key;
  }
  return apiKeyCredential(raw, "Enter a valid xAI API key");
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
            en: "Create an API key in the xAI console at console.x.ai",
            zh: "在 xAI 控制台 console.x.ai 创建 API 密钥",
          },
        },
      ],
      session: { stage: "fields" },
    };
  }
  if (input.fields) {
    return {
      type: "done",
      ...apiKeyCredential(input.fields.api_key, "Enter a valid xAI API key"),
    };
  }
  throw new Error("Unsupported sign-in input");
}

export function signRequest(ctx, request) {
  const key = credentialKey(ctx);
  if (!key) return {};
  const host = requestHost(request.url);
  const baseHost = requestHost(ctx.baseUrl);
  if (!host || (host !== baseHost && host !== "api.x.ai")) return {};
  return { headers: { Authorization: "Bearer " + key } };
}
const KEY_INFO_PATH = "/v1/api-key";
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

function nonNegative(value) {
  const number = numeric(value);
  return number !== undefined && number >= 0 ? number : undefined;
}

function parseKeyResponse(response) {
  if (response.status === 401 || response.status === 403) {
    return { error: "xAI API key was rejected with status " + response.status, auth: true };
  }
  if (response.status !== 200) {
    return { error: "xAI balance request failed with status " + response.status };
  }
  const payload = parseBody(response.body);
  if (!payload || Object.keys(payload).length === 0) {
    return { error: "xAI balance response is empty" };
  }
  let remaining = nonNegative(payload.remaining_balance);
  const spent = nonNegative(payload.spent_balance);
  const granted = nonNegative(payload.total_granted);
  if (remaining === undefined && spent === undefined && granted === undefined) {
    return { error: "xAI balance response has no readable credits" };
  }
  let limit = granted;
  if (limit === undefined) {
    if (remaining !== undefined && spent !== undefined) limit = remaining + spent;
    else if (remaining !== undefined) limit = remaining;
    else if (spent !== undefined) limit = spent;
  }
  let used = spent;
  if (used === undefined && limit !== undefined && remaining !== undefined) {
    used = Math.max(0, limit - remaining);
  }
  if (remaining === undefined && limit !== undefined && used !== undefined) {
    remaining = Math.max(0, limit - used);
  }
  if (used === undefined) used = 0;
  const balance = { windows: [] };
  if (limit !== undefined && limit > 0) {
    if (remaining !== undefined) {
      balance.amount = remaining;
      balance.currency = "USD";
    }
    balance.windows.push({
      name: localized("Credits", "额度"),
      used: Math.max(0, Math.min(limit, used)),
      limit: limit,
      unit: "USD",
    });
  } else if (remaining !== undefined) {
    balance.windows.push({
      name: remaining > 0 ? localized("Remaining credits", "剩余额度") : localized("Credits", "额度"),
      used: remaining > 0 ? 0 : 1,
      limit: remaining > 0 ? remaining : 1,
      unit: "USD",
    });
  }
  return { payload: payload, remaining: remaining, balance: balance };
}

export function buildBalanceRequest() {
  return { method: "GET", path: KEY_INFO_PATH, headers: { Accept: "application/json" } };
}

export function parseBalance(ctx, response) {
  const parsed = parseKeyResponse(response);
  if (parsed.error) return { error: parsed.error };
  return parsed.balance;
}

export function scheduled(ctx) {
  const key = credentialKey(ctx);
  if (!key) return { next: BALANCE_REFRESH_SECONDS };
  const response = utils.fetch({
    url: ctx.baseUrl + KEY_INFO_PATH,
    method: "GET",
    headers: { Accept: "application/json", Authorization: "Bearer " + key },
  });
  if (response.status === 401 || response.status === 403) {
    if (ctx.keyStatus !== "enabled") return { next: BALANCE_REFRESH_SECONDS };
    return {
      next: BALANCE_REFRESH_SECONDS,
      keyStatus: "auto_disabled",
      notify: localized("xAI API key was rejected", "xAI API 密钥被拒绝"),
    };
  }
  const parsed = parseKeyResponse(response);
  if (parsed.error) return { next: BALANCE_REFRESH_SECONDS };
  const result = { next: BALANCE_REFRESH_SECONDS, balance: parsed.balance };
  if (parsed.remaining !== undefined && parsed.remaining <= 0) {
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = localized("xAI account credits are used up", "xAI 账号额度已用尽");
    }
    return result;
  }
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = localized("xAI account credits are available again", "xAI 账号额度已恢复");
  }
  return result;
}
