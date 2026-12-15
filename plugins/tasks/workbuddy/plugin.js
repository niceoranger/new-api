export const meta = {
  apiVersion: 1,
  key: "workbuddy",
  name: "WorkBuddy",
  icon: "CodeBuddy.Color",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "API key sign-in for WorkBuddy (China)",
    zh: "WorkBuddy 国内版 API 密钥登录",
  },
  baseUrl: "https://copilot.tencent.com",
  relay: [
    { incoming_path: "/v1/chat/completions", upstream_path: "/v2/chat/completions" },
    { incoming_path: "/v1/messages", upstream_path: "/v1/messages" },
    { incoming_path: "/v1/messages/count_tokens", upstream_path: "/v1/messages/count_tokens" },
  ],
};

const VERSION = "5.13.1";
const CLI_VERSION = "2.185.0";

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

function hasHeader(headers, name) {
  const lower = String(name).toLowerCase();
  return Object.keys(headers || {}).some(function (key) {
    return key.toLowerCase() === lower;
  });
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
            en: "Create an API key at workbuddy.cn/profile/keys",
            zh: "在 workbuddy.cn/profile/keys 创建 API 密钥",
          },
        },
      ],
      session: { stage: "fields" },
    };
  }
  if (input.fields) {
    const key = String(input.fields.api_key || "").trim();
    if (!key || /\s/.test(key)) throw new Error("Enter a valid WorkBuddy API key");
    return {
      type: "done",
      credential: { api_key: key },
      accountId: "workbuddy-" + keyId(key),
      label: "API key ••••" + key.slice(-4),
    };
  }
  throw new Error("Unsupported sign-in input");
}

export function signRequest(ctx, request) {
  const key = credentialKey(ctx);
  if (!key) return {};
  const host = requestHost(request.url);
  const baseHost = requestHost(ctx.baseUrl);
  if (!host || (host !== baseHost && host !== "copilot.tencent.com")) return {};
  const headers = {
    Authorization: "Bearer " + key,
    "X-API-Key": key,
    "X-User-Id": "anonymous_" + key.slice(-8),
  };
  const defaults = {
    "X-Product": "SaaS",
    "X-IDE-Type": "WorkBuddy",
    "User-Agent": "WorkBuddy/" + VERSION + " WorkBuddy/" + VERSION + " CLI/" + CLI_VERSION,
    "X-Requested-With": "XMLHttpRequest",
    "X-Agent-Intent": "craft",
    "X-Agent-Purpose": "conversation",
    "X-IDE-Name": "WorkBuddy",
    "X-IDE-Version": VERSION,
  };
  Object.keys(defaults).forEach(function (name) {
    if (!hasHeader(request.headers, name)) headers[name] = defaults[name];
  });
  return { headers: headers };
}
