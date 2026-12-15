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
    const key = String(input.fields.api_key || "").trim();
    if (!key || /\s/.test(key)) throw new Error("Enter a valid OpenCode Go API key");
    return {
      type: "done",
      credential: { api_key: key },
      accountId: "opencode-go-" + keyId(key),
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
