const MODELS_PATH = "/backend-api/codex/models";
const RESPONSES_PATH = "/backend-api/codex/responses";
const IMAGE_MODELS = ["gpt-image-2", "gpt-image-2.5", "gpt-image-2.6"];
// Codex uses the CLI version to decide which models to list.
const CLI_VERSION = "0.178.0";
// The image tool chooses the concrete GPT Image implementation upstream. The
// surrounding Responses request still needs a normal Codex chat model.
const IMAGE_CHAT_MODEL = "gpt-6.3-astra";

export const meta = {
  apiVersion: 1,
  key: "codex",
  name: "Codex",
  icon: "OpenAI",
  version: "1.1.0",
  author: { name: "QuantumNous" },
  description: {
    en: "ChatGPT subscription accounts with chat, image generation and quota rotation",
    zh: "ChatGPT 订阅账号：对话、生成与编辑图片、按额度轮换",
  },
  channelConfig: {
    type: "object",
    properties: {
      imageChatModel: { type: "string", title: { en: "Chat model for image requests", zh: "生图请求使用的对话模型" }, default: IMAGE_CHAT_MODEL },
    },
  },
  baseUrl: "https://chatgpt.com",
  allowedHosts: ["auth.openai.com"],
  relay: [
    { incoming_path: "/v1/responses", upstream_path: "/backend-api/codex/responses" },
    { incoming_path: "/v1/responses/compact", upstream_path: "/backend-api/codex/responses/compact" },
    { incoming_path: "/v1/alpha/search", upstream_path: "/backend-api/codex/alpha/search" },
    { incoming_path: "/v1/models", upstream_path: MODELS_PATH, converter: "plugin" },
    { incoming_path: "/v1/images/generations", upstream_path: RESPONSES_PATH, converter: "plugin", models: IMAGE_MODELS },
    { incoming_path: "/v1/images/edits", upstream_path: RESPONSES_PATH, converter: "plugin", models: IMAGE_MODELS },
  ],
};

// The Codex CLI OAuth client. Its authorization server only accepts the
// CLI's own redirect addresses, which is why the browser path uses paste.
const CLIENT_ID = "app_EMoamEEZ73f0CkXaXp7hrann";
const AUTH_BASE = "https://auth.openai.com";
const LOCAL_REDIRECT_URI = "http://127.0.0.1:1455/auth/callback";
const DEVICE_REDIRECT_URI = AUTH_BASE + "/deviceauth/callback";
const DEVICE_TTL_SECONDS = 900;
const BALANCE_REFRESH_SECONDS = 300;
const MIN_REFRESH_SECONDS = 60;
const MAX_REFRESH_SECONDS = 86400;
const MAX_WINDOWS = 32;
const ACCOUNTS_CHECK_PATH = "/backend-api/accounts/check/v4-2023-04-27";
const SUBSCRIPTION_CHECK_SECONDS = 86400;
const SUBSCRIPTION_RETRY_SECONDS = 3600;

function encodeQuery(pairs) {
  return pairs
    .map(function (pair) {
      return encodeURIComponent(pair[0]) + "=" + encodeURIComponent(pair[1]);
    })
    .join("&");
}

function fetchJSON(url, payload) {
  return utils.fetch({
    url: url,
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify(payload),
  });
}

function fetchForm(url, payload) {
  const pairs = [];
  Object.keys(payload).forEach(function (name) {
    pairs.push([name, payload[name]]);
  });
  return utils.fetch({
    url: url,
    method: "POST",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
      Accept: "application/json",
    },
    body: encodeQuery(pairs),
  });
}

function errorCode(body) {
  if (!body || typeof body !== "object") return "";
  if (typeof body.error === "string") return body.error;
  if (body.error && typeof body.error === "object" && typeof body.error.code === "string") {
    return body.error.code;
  }
  if (typeof body.code === "string") return body.code;
  return "";
}

function jwtClaims(token) {
  const parts = String(token || "").split(".");
  if (parts.length < 2) return {};
  try {
    const claims = JSON.parse(utils.base64URLDecode(parts[1]));
    return claims && typeof claims === "object" ? claims : {};
  } catch (e) {
    return {};
  }
}

function identityFromTokens(tokens) {
  const accessClaims = jwtClaims(tokens.access_token);
  const claims = jwtClaims(tokens.id_token);
  const auth = claims["https://api.openai.com/auth"] || accessClaims["https://api.openai.com/auth"] || {};
  const profile = claims["https://api.openai.com/profile"] || accessClaims["https://api.openai.com/profile"] || {};
  const exp = Number(accessClaims.exp);
  return {
    accountId: String(auth.chatgpt_account_id || ""),
    email: String(claims.email || profile.email || accessClaims.email || ""),
    plan: String(auth.chatgpt_plan_type || ""),
    expiresAt: isFinite(exp) && exp > 0 ? Math.round(exp) : 0,
  };
}

function buildCredential(tokens, previous) {
  const base = previous || {};
  const identity = identityFromTokens(tokens);
  const accountId = identity.accountId || String(base.account_id || "");
  if (!accountId) throw new Error("ChatGPT sign-in did not return a ChatGPT account id");
  const refreshToken = String(tokens.refresh_token || base.refresh_token || "");
  if (!refreshToken) throw new Error("ChatGPT sign-in did not return a refresh token");
  const data = {
    access_token: String(tokens.access_token || ""),
    refresh_token: refreshToken,
    id_token: String(tokens.id_token || base.id_token || ""),
    account_id: accountId,
    email: identity.email || String(base.email || ""),
    plan_type: identity.plan || String(base.plan_type || ""),
    expires_at: identity.expiresAt || 0,
  };
  return {
    data: data,
    headers: {
      Authorization: "Bearer " + data.access_token,
      "chatgpt-account-id": accountId,
    },
    expiresAt: identity.expiresAt,
  };
}

function doneStep(tokens, previous) {
  const credential = buildCredential(tokens, previous);
  const result = {
    type: "done",
    credential: credential.data,
    headers: credential.headers,
    accountId: credential.data.account_id,
    label: credential.data.email || credential.data.account_id,
  };
  if (credential.expiresAt > 0) result.expiresAt = credential.expiresAt;
  return result;
}

function exchangeAuthorizationCode(code, codeVerifier, redirectUri) {
  const response = fetchForm(AUTH_BASE + "/oauth/token", {
    grant_type: "authorization_code",
    client_id: CLIENT_ID,
    code: code,
    redirect_uri: redirectUri,
    code_verifier: codeVerifier,
  });
  if (response.status !== 200) {
    throw new Error("ChatGPT token exchange failed with status " + response.status);
  }
  const body = response.body;
  if (!body || typeof body !== "object" || !body.access_token) {
    throw new Error("ChatGPT token exchange returned an incomplete response");
  }
  return body;
}

function firstEntryValue(object, names) {
  if (!object || typeof object !== "object" || Array.isArray(object)) return "";
  for (let index = 0; index < names.length; index++) {
    const value = object[names[index]];
    if (value != null && String(value).trim() !== "") return String(value).trim();
  }
  return "";
}

function parseCodexEntry(entry) {
  if (typeof entry === "string") return { access_token: entry.trim() };
  if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
    throw new Error("Unsupported Codex credential");
  }
  const tokens = entry.tokens && typeof entry.tokens === "object" ? entry.tokens : {};
  return {
    access_token: firstEntryValue(tokens, ["access_token", "accessToken"]) || firstEntryValue(entry, ["access_token", "accessToken"]),
    refresh_token: firstEntryValue(tokens, ["refresh_token", "refreshToken"]) || firstEntryValue(entry, ["refresh_token", "refreshToken"]),
    id_token: firstEntryValue(tokens, ["id_token", "idToken"]) || firstEntryValue(entry, ["id_token", "idToken"]),
    account_id:
      firstEntryValue(tokens, ["account_id", "accountId"]) || firstEntryValue(entry, ["account_id", "accountId", "chatgpt_account_id", "chatgptAccountId"]),
    email: firstEntryValue(entry, ["email"]) || firstEntryValue(tokens, ["email"]),
    plan_type: firstEntryValue(entry, ["plan_type", "planType"]) || firstEntryValue(tokens, ["plan_type", "planType"]),
  };
}

function looksLikeAccessToken(value) {
  const text = String(value || "");
  if (text.split(".").length !== 3) return false;
  const claims = jwtClaims(text);
  return Boolean(claims.exp || claims.sub || claims["https://api.openai.com/auth"]);
}

function exchangeImportRefreshToken(refreshToken) {
  const response = fetchJSON(AUTH_BASE + "/oauth/token", {
    grant_type: "refresh_token",
    refresh_token: refreshToken,
    client_id: CLIENT_ID,
  });
  if (response.status !== 200) {
    const code = errorCode(response.body);
    const safeCode = /^[A-Za-z0-9_.-]{1,64}$/.test(code) ? code : "";
    throw new Error("ChatGPT refresh token was rejected with status " + response.status + (safeCode ? ": " + safeCode : ""));
  }
  const body = response.body || {};
  if (!body.access_token) {
    throw new Error("ChatGPT refresh returned no access token");
  }
  return {
    access_token: String(body.access_token),
    refresh_token: String(body.refresh_token || refreshToken),
    id_token: String(body.id_token || ""),
  };
}

function buildImportedCredential(tokens, previous) {
  const base = previous || {};
  const identity = identityFromTokens(tokens);
  const accountId = String(identity.accountId || base.account_id || "");
  if (!accountId) {
    throw new Error("Codex credential is missing a ChatGPT account id");
  }
  const accessToken = String(tokens.access_token || "");
  if (!accessToken) {
    throw new Error("Codex credential is missing an access token");
  }
  const refreshToken = String(tokens.refresh_token || base.refresh_token || "");
  const expiresAt = identity.expiresAt || 0;
  if (!refreshToken && expiresAt > 0 && expiresAt <= utils.unixNow()) {
    throw new Error("Codex access token has expired and has no refresh token");
  }
  const data = {
    access_token: accessToken,
    refresh_token: refreshToken,
    id_token: String(tokens.id_token || base.id_token || ""),
    account_id: accountId,
    email: identity.email || String(base.email || ""),
    plan_type: identity.plan || String(base.plan_type || ""),
    expires_at: expiresAt,
  };
  const result = {
    credential: data,
    headers: {
      Authorization: "Bearer " + data.access_token,
      "chatgpt-account-id": accountId,
    },
    accountId: accountId,
    label: data.email || accountId,
  };
  if (expiresAt > 0) result.expiresAt = expiresAt;
  return result;
}

function importCodexObject(entry) {
  const item = parseCodexEntry(entry);
  const tokens = {
    access_token: item.access_token,
    refresh_token: item.refresh_token,
    id_token: item.id_token,
    account_id: item.account_id,
    email: item.email,
    plan_type: item.plan_type,
  };
  const identity = identityFromTokens(tokens);
  const accountId = identity.accountId || item.account_id;
  const expired = identity.expiresAt > 0 && identity.expiresAt <= utils.unixNow() + 60;
  if (tokens.refresh_token && (!tokens.access_token || expired || !accountId)) {
    const fresh = exchangeImportRefreshToken(tokens.refresh_token);
    return buildImportedCredential(fresh, {
      account_id: item.account_id,
      email: item.email,
      plan_type: item.plan_type,
      refresh_token: tokens.refresh_token,
    });
  }
  if (!tokens.access_token && !tokens.refresh_token) {
    throw new Error("Codex credential is missing an access token or refresh token");
  }
  return buildImportedCredential(tokens, item);
}

export function importCredential(ctx, entry) {
  if (typeof entry === "string") {
    const text = entry.trim();
    if (!text) throw new Error("Codex credential is empty");
    if (looksLikeAccessToken(text)) {
      return buildImportedCredential({ access_token: text });
    }
    return buildImportedCredential(exchangeImportRefreshToken(text));
  }
  return importCodexObject(entry);
}

function parseInterval(raw) {
  const value = parseInt(String(raw == null ? "" : raw).trim(), 10);
  if (!isFinite(value) || value <= 0) return 5;
  return Math.max(1, Math.min(3600, value));
}

function authorizationUrl(ctx) {
  const query = encodeQuery([
    ["response_type", "code"],
    ["client_id", CLIENT_ID],
    ["redirect_uri", LOCAL_REDIRECT_URI],
    ["code_challenge", ctx.login.codeChallenge],
    ["code_challenge_method", "S256"],
    ["state", ctx.login.state],
    ["scope", "openid profile email offline_access api.connectors.read api.connectors.invoke"],
    ["id_token_add_organizations", "true"],
    ["codex_cli_simplified_flow", "true"],
    ["originator", "codex_cli_rs"],
  ]);
  return AUTH_BASE + "/oauth/authorize?" + query;
}

// Device sign-in is unavailable on the gateway: the administrator signs in
// through the browser, which only redirects to the CLI's localhost address,
// and pastes the address bar URL the browser ends on.
function pasteStep(ctx) {
  return {
    type: "paste",
    url: authorizationUrl(ctx),
    hint: {
      en: "Sign in to ChatGPT, then paste the full address bar URL from the redirect page",
      zh: "登录 ChatGPT 后，把跳转页地址栏里的完整 URL 粘贴到这里",
    },
    session: { stage: "paste" },
  };
}

export function login(ctx, input) {
  if (input === null) {
    const response = fetchJSON(AUTH_BASE + "/api/accounts/deviceauth/usercode", {
      client_id: CLIENT_ID,
    });
    if (response.status === 403 || response.status === 404) return pasteStep(ctx);
    if (response.status !== 200) {
      throw new Error("ChatGPT device code request failed with status " + response.status);
    }
    const body = response.body || {};
    const deviceAuthId = String(body.device_auth_id || "");
    const userCode = String(body.user_code || body.usercode || "");
    if (!deviceAuthId || !userCode) {
      throw new Error("ChatGPT device code response is incomplete");
    }
    const interval = parseInterval(body.interval);
    return {
      type: "device",
      userCode: userCode,
      verificationUri: AUTH_BASE + "/codex/device",
      interval: interval,
      expiresIn: DEVICE_TTL_SECONDS,
      session: {
        stage: "device",
        device_auth_id: deviceAuthId,
        user_code: userCode,
        interval: interval,
      },
    };
  }
  if (input.poll) {
    const session = ctx.login.session || {};
    if (session.stage !== "device") {
      throw new Error("This sign-in is not waiting for a device code");
    }
    const response = fetchJSON(AUTH_BASE + "/api/accounts/deviceauth/token", {
      device_auth_id: session.device_auth_id,
      user_code: session.user_code,
    });
    if (response.status === 403 || response.status === 404) {
      return { type: "pending", interval: parseInterval(session.interval) };
    }
    if (response.status !== 200) {
      throw new Error("ChatGPT device authorization failed with status " + response.status);
    }
    const body = response.body || {};
    const code = String(body.authorization_code || "");
    const codeVerifier = String(body.code_verifier || "");
    if (!code || !codeVerifier) {
      throw new Error("ChatGPT device authorization response is incomplete");
    }
    return doneStep(exchangeAuthorizationCode(code, codeVerifier, DEVICE_REDIRECT_URI), ctx.credential);
  }
  if (input.callback) {
    const code = String(input.callback.code || "");
    if (!code) throw new Error("The sign-in redirect has no authorization code");
    return doneStep(exchangeAuthorizationCode(code, ctx.login.codeVerifier, LOCAL_REDIRECT_URI), ctx.credential);
  }
  throw new Error("Unsupported sign-in input");
}

export function refresh(ctx) {
  const data = ctx.credential || {};
  const refreshToken = String(data.refresh_token || "");
  if (!refreshToken) return { relogin: true };
  const response = fetchJSON(AUTH_BASE + "/oauth/token", {
    grant_type: "refresh_token",
    refresh_token: refreshToken,
    client_id: CLIENT_ID,
  });
  if (response.status === 400 || response.status === 401 || response.status === 403) {
    const code = errorCode(response.body);
    if (response.status === 401 || code === "invalid_grant" || code === "invalid_token" || code === "refresh_token_reused" || code === "unauthorized") {
      return { relogin: true };
    }
    throw new Error("ChatGPT refresh failed with status " + response.status);
  }
  if (response.status !== 200) {
    throw new Error("ChatGPT refresh failed with status " + response.status);
  }
  const body = response.body || {};
  if (!body.access_token) throw new Error("ChatGPT refresh returned no access token");
  const credential = buildCredential(
    {
      access_token: body.access_token,
      refresh_token: body.refresh_token || refreshToken,
      id_token: body.id_token || data.id_token || "",
    },
    data
  );
  const result = { credential: credential.data, headers: credential.headers };
  if (credential.expiresAt > 0) result.expiresAt = credential.expiresAt;
  if (credential.data.email) result.label = credential.data.email;
  return result;
}

function hasHeader(headers, name) {
  const lower = name.toLowerCase();
  return Object.keys(headers || {}).some(function (key) {
    return key.toLowerCase() === lower;
  });
}

// Static headers the Codex backend expects, matching the built-in type-57
// channel. Credential headers carry Authorization and chatgpt-account-id.
export function signRequest(ctx, request) {
  const headers = {};
  if (!hasHeader(request.headers, "originator")) headers["originator"] = "codex_cli_rs";
  if (request.method === "GET" && request.url.split("?")[0].endsWith(MODELS_PATH)) {
    if (!hasHeader(request.headers, "Accept")) headers.Accept = "application/json";
    if (!hasHeader(request.headers, "User-Agent")) headers["User-Agent"] = "codex-cli/" + CLI_VERSION;
    return { headers: headers, query: { client_version: CLI_VERSION } };
  }
  if (!hasHeader(request.headers, "OpenAI-Beta")) {
    headers["OpenAI-Beta"] = "responses=experimental";
  }
  return { headers: headers };
}

function imageSource(value) {
  if (value && typeof value === "object") value = value.image_url || value.url;
  if (value && typeof value === "object") value = value.url;
  if (typeof value !== "string" || !/^(https?:\/\/\S+|data:image\/(png|jpeg|jpg|webp);base64,\S+)$/i.test(value.trim())) {
    throw new Error("invalid_request: Expected an image URL or a PNG, JPEG or WebP data URL");
  }
  return value.trim();
}

function imageError(error) {
  const quota = [error && error.code, error && error.type].some(function (code) {
    return /^(?:image|image_gen|image_generation|imagegen)_(?:quota_exhausted|limit_reached|rate_limit_exceeded|usage_limit_reached)$/.test(code);
  });
  return {
    error: {
      status: quota ? 429 : 502,
      type: quota ? "rate_limit_error" : "upstream_error",
      code: quota ? "codex_image_quota_exhausted" : "codex_image_generation_failed",
      message: quota ? "Codex image generation quota exhausted" : "Codex returned no completed image",
    },
  };
}

// Codex puts the Base64 payload on output_item.done and often leaves the
// terminal output empty. Some backends repeat the same item in both places.
function collectImages(state, items) {
  const images = state.images.slice();
  for (const item of items) {
    if (!item || item.type !== "image_generation_call" || (item.status && item.status !== "completed")) continue;
    if (typeof item.result !== "string" || !item.result.trim()) continue;
    if (images.some(function (image) { return (item.id && item.id === image.id) || image.b64_json === item.result; })) continue;
    const image = { id: item.id || "", b64_json: item.result };
    for (const key of ["revised_prompt", "size", "quality", "background", "output_format"]) {
      if (typeof item[key] === "string" && item[key]) image[key] = item[key];
    }
    images.push(image);
    if (images.length >= state.count) break;
  }
  return images;
}

function imageResponse(state, response) {
  const output = Array.isArray(response.output) ? response.output : [];
  const images = state.images.length >= state.count ? state.images : collectImages(state, output);
  if (!images.length) return imageError(response.error);
  const created = response.created_at || utils.unixNow();
  const data = images.map(function (image) {
    const entry = { b64_json: image.b64_json };
    if (image.revised_prompt) entry.revised_prompt = image.revised_prompt;
    return entry;
  });
  const body = { created: created, data: data };
  for (const key of ["size", "quality", "background", "output_format"]) {
    if (images[0][key]) body[key] = images[0][key];
  }
  // Never substitute the orchestrating chat model's usage for image usage.
  const usage = response.tool_usage && response.tool_usage.image_gen;
  if (usage) body.usage = usage;
  if (!state.stream) return { body: body };
  const events = data.map(function (image, index) {
    const payload = { type: state.event, created_at: created, b64_json: image.b64_json };
    for (const key of ["revised_prompt", "size", "quality", "background", "output_format"]) {
      if (images[index][key]) payload[key] = images[index][key];
    }
    if (usage && index === data.length - 1) payload.usage = usage;
    return { event: state.event, data: payload };
  });
  events.push({ data: "[DONE]" });
  return { events: events, state: { finished: true } };
}

export function convertRequest(ctx, request) {
  const edit = ctx.path === "/v1/images/edits";
  const req = request.form ? request.form.fields : request.body;
  if (!req || typeof req.prompt !== "string" || !req.prompt.trim()) throw new Error("invalid_request: prompt is required");
  if (req.response_format && req.response_format !== "b64_json") throw new Error("invalid_request: Codex images require response_format b64_json");
  // The host validates and reserves n for JSON and form requests (dto.MaxImageN).
  let count = req.n == null ? 1 : req.n;
  if (request.form && typeof count === "string") count = Number(count);
  if (count === 0) count = 1;
  if (!Number.isInteger(count) || count < 1 || count > 128) throw new Error("invalid_request: n must be an integer between 1 and 128");

  const content = [{ type: "input_text", text: req.prompt }];
  for (const field of ["image", "images", "image[]"]) {
    if (req[field] == null) continue;
    const values = Array.isArray(req[field]) ? req[field] : [req[field]];
    for (const value of values) content.push({ type: "input_image", image_url: imageSource(value) });
  }
  let mask = req.mask == null ? null : imageSource(req.mask);
  if (request.form) {
    const indexes = {};
    for (const file of request.form.files) {
      const name = file.field;
      if (name !== "mask" && !/^image(\[\d*\])?$/.test(name)) throw new Error("invalid_request: Unsupported image upload field");
      const index = indexes[name] || 0;
      indexes[name] = index + 1;
      const ref = { $file: index ? name + "#" + index : name, encoding: "dataUrl" };
      if (name === "mask") {
        if (mask) throw new Error("invalid_request: Only one mask is allowed");
        mask = ref;
      } else {
        content.push({ type: "input_image", image_url: ref });
      }
    }
  }
  if ((edit || mask) && content.length === 1) throw new Error("invalid_request: An input image is required for edits");
  const toolModel = typeof request.model === "string" && IMAGE_MODELS.includes(request.model) ? request.model : IMAGE_MODELS[0];
  const tool = { type: "image_generation", model: toolModel, action: content.length > 1 ? "edit" : "generate" };
  if (mask) tool.input_image_mask = { image_url: mask };
  for (const key of ["quality", "background", "output_format", "input_fidelity", "moderation", "complexity"]) {
    if (req[key] == null) continue;
    if (typeof req[key] !== "string") throw new Error("invalid_request: " + key + " must be a string");
    tool[key] = req[key];
  }
  if (req.output_compression != null) {
    const compression = request.form ? Number(req.output_compression) : req.output_compression;
    if (!Number.isInteger(compression) || compression < 0 || compression > 100) throw new Error("invalid_request: Invalid output_compression");
    tool.output_compression = compression;
  }
  if (req.partial_images != null) {
    const partial = request.form ? Number(req.partial_images) : req.partial_images;
    if (!Number.isInteger(partial) || partial < 0 || partial > 3) throw new Error("invalid_request: partial_images must be between 0 and 3");
    tool.partial_images = partial;
  }
  // Responses has no Images API n parameter. Ask for separate calls in one
  // turn; only completed payloads are returned to the host's image counter.
  let instructions = "Use the image_generation tool exactly " + count + " time(s), one separate image per call. Do not reply with text.";
  if (req.size != null && req.size !== "auto") {
    if (typeof req.size !== "string" || !/^[1-9]\d{0,4}x[1-9]\d{0,4}$/.test(req.size)) throw new Error("invalid_request: Invalid image size");
    tool.size = req.size;
    // Codex can reset tool.size to auto. A canvas hint preserves the intended
    // aspect ratio better; report the actual size, never the requested value.
    const dimensions = req.size.split("x");
    instructions += " Use a " + (dimensions[0] === dimensions[1] ? "square 1:1 " : "") + "canvas, " + req.size + " pixels.";
  }
  return {
    headers: { Accept: "text/event-stream", "User-Agent": "codex-cli/" + CLI_VERSION },
    contentType: "application/json",
    stream: true,
    body: {
      model: (ctx.config && ctx.config.imageChatModel) || IMAGE_CHAT_MODEL,
      input: [{ type: "message", role: "user", content: content }],
      instructions: instructions,
      store: false,
      stream: true,
      parallel_tool_calls: count > 1,
      tools: [tool],
      tool_choice: { type: "image_generation" },
    },
    state: { count: count, images: [], stream: request.stream, event: edit ? "image_edit.completed" : "image_generation.completed" },
  };
}

export function convertStreamEvent(ctx, event) {
  const state = ctx.state;
  if (state.finished) return {};
  if (event.done || event.data === "[DONE]") return imageError();
  if (!event.data || event.event === "keepalive") return {};
  let payload;
  try {
    payload = JSON.parse(event.data);
  } catch (e) {
    return imageError();
  }
  if (!payload || typeof payload !== "object") return imageError();
  const type = payload.type || event.event;
  const response = payload.response || payload;
  if (type === "error" || type === "response.failed" || type === "response.incomplete" || response.error) {
    return imageError(response.error || payload);
  }
  if (type === "response.output_item.done" && state.images.length < state.count) {
    const images = collectImages(state, [payload.item]);
    if (images.length > state.images.length) return { state: { ...state, images: images } };
    if (payload.item && payload.item.error) return imageError(payload.item.error);
  }
  if (type === "response.completed" || (response.status === "completed" && Array.isArray(response.output))) {
    return imageResponse(state, response);
  }
  return {};
}

export function convertResponse(ctx, response) {
  // Images request a stream even for synchronous clients. Leave HTTP errors
  // intact so the host can refresh credentials and inspect Retry-After.
  if (ctx.path !== "/v1/models") return { body: {} };
  if (response.status !== 200) {
    return { error: { message: "Codex model list request failed with status " + response.status } };
  }
  let payload;
  try {
    payload = JSON.parse(response.body);
  } catch (e) {
    return { error: { message: "Codex model list response is not valid JSON" } };
  }
  if (!payload || payload.error || !Array.isArray(payload.models)) {
    return { error: { message: "Invalid Codex model list response" } };
  }
  const data = [];
  let valid = false;
  for (const model of payload.models) {
    if (!model || typeof model.slug !== "string" || !model.slug.trim()) continue;
    valid = true;
    const id = model.slug.trim();
    if (!IMAGE_MODELS.includes(id) && id !== "gpt-image-2-codex") data.push({ id: id, object: "model" });
  }
  // All three spellings resolved to gpt-image-2-codex in live Responses.
  // Publish one billable entry and never mask an empty upstream model list.
  if (valid) data.push({ id: IMAGE_MODELS[0], object: "model" });
  return { body: { object: "list", data: data } };
}

// The Codex backend rejects fields the standard Responses API accepts; keep
// the same normalization as relay/channel/codex/adaptor.go.
export function prepareRequest(ctx, request) {
  const path = request.path || ctx.path || "";
  if (path !== "/v1/responses") return;
  const body = request.body || {};
  const ops = [];
  const removed = ["max_output_tokens", "temperature", "frequency_penalty", "presence_penalty"];
  for (let index = 0; index < removed.length; index++) {
    const name = removed[index];
    if (Object.prototype.hasOwnProperty.call(body, name)) {
      ops.push({ op: "remove", path: "/" + name });
    }
  }
  if (body.store !== false) ops.push({ op: "add", path: "/store", value: false });
  if (body.instructions == null) ops.push({ op: "add", path: "/instructions", value: "" });
  if (ops.length === 0) return;
  return { effects: [{ type: "json.patch", ops: ops }] };
}

function localized(en, zh) {
  return { en: en, zh: zh };
}

function windowName(seconds, fallbackEn, fallbackZh) {
  const value = Number(seconds);
  if (isFinite(value) && value >= 86400) return localized("Weekly window", "每周窗口");
  if (isFinite(value) && value >= 3600) {
    const hours = Math.round(value / 3600);
    return localized(hours + "-hour window", hours + " 小时窗口");
  }
  return localized(fallbackEn, fallbackZh);
}

function collectWindows(windows, rateLimit, prefix, prefixZh) {
  if (!rateLimit || typeof rateLimit !== "object") return;
  const entries = [
    ["primary_window", "Primary window", "主窗口"],
    ["secondary_window", "Secondary window", "次窗口"],
  ];
  for (let index = 0; index < entries.length && windows.length < MAX_WINDOWS; index++) {
    const entry = entries[index];
    const window = rateLimit[entry[0]];
    if (!window || typeof window !== "object") continue;
    const used = Number(window.used_percent);
    if (!isFinite(used)) continue;
    const label = windowName(window.limit_window_seconds, entry[1], entry[2]);
    const name = prefix ? localized(prefix + " " + label.en, (prefixZh || prefix) + " " + label.zh) : label;
    const windowResult = {
      name: name,
      used: Math.max(0, used),
      limit: 100,
      unit: "%",
    };
    const resetAt = Number(window.reset_at);
    if (isFinite(resetAt) && resetAt > 0) windowResult.resetAt = Math.round(resetAt);
    windows.push(windowResult);
  }
}

function imageLimit(item) {
  return [item.limit_name, item.metered_feature].some(function (name) {
    return typeof name === "string" && /^(?:codex[ _-])?(?:gpt[ _-])?image(?:s|gen|[ _-]gen(?:eration)?)?(?:[ _-]|$)/i.test(name.trim());
  });
}

// The host uses the tightest balance window to route ordinary conversations.
// Keep an image-only restriction out of both that score and account disabling.
function usageWindows(payload) {
  const windows = [];
  collectWindows(windows, payload.rate_limit, "", "");
  const additional = Array.isArray(payload.additional_rate_limits) ? payload.additional_rate_limits : [];
  for (let index = 0; index < additional.length && windows.length < MAX_WINDOWS; index++) {
    const item = additional[index] || {};
    if (imageLimit(item)) continue;
    const label = String(item.limit_name || "").trim();
    const rateLimit = item.rate_limit && typeof item.rate_limit === "object" ? item.rate_limit : item;
    collectWindows(windows, rateLimit, label, label);
  }
  return windows;
}

function imageQuotaReset(payload, now) {
  let reset = 0;
  const limits = Array.isArray(payload.additional_rate_limits) ? payload.additional_rate_limits.filter(function (item) {
    return item && imageLimit(item);
  }) : [];
  if (payload.image_generation_rate_limit) limits.push(payload.image_generation_rate_limit);
  for (const item of limits) {
    const limit = item.rate_limit || item;
    let exhausted = limit.limit_reached === true || limit.allowed === false;
    let until = timestampSeconds(limit.reset_at);
    for (const window of [limit.primary_window, limit.secondary_window]) {
      if (!window || !(window.used_percent >= 100)) continue;
      exhausted = true;
      until = Math.max(until, timestampSeconds(window.reset_at));
    }
    if (exhausted) reset = Math.max(reset, until > now ? until : now + BALANCE_REFRESH_SECONDS);
  }
  return reset;
}

function usageBalance(payload) {
  const windows = usageWindows(payload);
  if (windows.length > 0) return { windows: windows };
  if (payload.unlimited === true || (payload.credits && payload.credits.unlimited === true)) {
    return { unlimited: true };
  }
  return null;
}

function parseUsageResponse(response) {
  if (response.status !== 200) {
    return { error: "ChatGPT usage request failed with status " + response.status };
  }
  let payload = response.body;
  if (typeof payload === "string") {
    try {
      payload = JSON.parse(payload);
    } catch (e) {
      return { error: "ChatGPT usage response is not valid JSON" };
    }
  }
  if (!payload || typeof payload !== "object") {
    return { error: "ChatGPT usage response is empty" };
  }
  const balance = usageBalance(payload);
  if (!balance) return { error: "ChatGPT usage response has no quota windows" };
  return { payload: payload, balance: balance };
}

export function buildBalanceRequest() {
  return { method: "GET", path: "/backend-api/wham/usage", headers: { Accept: "application/json" } };
}

export function parseBalance(ctx, response) {
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { error: parsed.error };
  return parsed.balance;
}

function usageExhausted(payload) {
  if (payload.spend_control && payload.spend_control.reached === true) return true;
  const rateLimit = payload.rate_limit || {};
  if (rateLimit.limit_reached === true) return true;
  const windows = usageWindows(payload);
  for (let index = 0; index < windows.length; index++) {
    if (windows[index].used >= windows[index].limit) return true;
  }
  return false;
}

function clampNext(seconds) {
  const value = Math.round(Number(seconds));
  if (!isFinite(value)) return BALANCE_REFRESH_SECONDS;
  return Math.max(MIN_REFRESH_SECONDS, Math.min(MAX_REFRESH_SECONDS, value));
}

// A provider time as unix seconds: a number in seconds or milliseconds, or a
// date string. Python timestamps carry microseconds, which Date.parse may not
// read, so they are cut to milliseconds first.
function timestampSeconds(value) {
  if (typeof value === "number") {
    if (!isFinite(value) || value <= 0) return 0;
    return Math.round(value > 1e12 ? value / 1000 : value);
  }
  if (typeof value !== "string") return 0;
  const parsed = Date.parse(value.trim().replace(/(\.\d{3})\d+/, "$1"));
  return isNaN(parsed) ? 0 : Math.round(parsed / 1000);
}

// The end of the paid subscription in an accounts/check response, which holds
// each workspace's entitlement by account id and repeats the default one under
// "default". Only the entry naming this account is read, so another workspace's
// cycle is never kept. expires_at is when paid access ends; the cancel and
// renewal dates stand in when the provider leaves it out.
function subscriptionEnd(payload, accountId) {
  const accounts = payload && typeof payload === "object" ? payload.accounts : null;
  if (!accounts || typeof accounts !== "object") return 0;
  const keys = Object.keys(accounts);
  for (let index = 0; index < keys.length; index++) {
    const key = keys[index];
    const node = accounts[key];
    const account = node && node.account && typeof node.account === "object" ? node.account : {};
    if (key !== accountId && String(account.account_id || "") !== accountId) continue;
    const entitlement = node && node.entitlement;
    if (!entitlement || typeof entitlement !== "object") return 0;
    const names = ["expires_at", "cancels_at", "renews_at"];
    for (let position = 0; position < names.length; position++) {
      const seconds = timestampSeconds(entitlement[names[position]]);
      if (seconds > 0) return seconds;
    }
    return 0;
  }
  return 0;
}

// Reads the subscription end into the credential's plugin data, which keeps
// when the next read is due: once a day, an hour after the known end passes so
// a renewal shows the same day, and an hour after a failed read. Returns the
// end in unix seconds, 0 for none, or undefined when the read failed and the
// stored end stays.
function refreshSubscription(updated, baseUrl, accessToken, accountId, now) {
  const response = utils.fetch({
    url: baseUrl + ACCOUNTS_CHECK_PATH,
    method: "GET",
    headers: {
      Authorization: "Bearer " + accessToken,
      "chatgpt-account-id": accountId,
      Accept: "application/json",
      originator: "codex_cli_rs",
    },
  });
  if (response.status !== 200) {
    updated.subscription_check_at = now + SUBSCRIPTION_RETRY_SECONDS;
    return undefined;
  }
  const expiresAt = subscriptionEnd(response.body, accountId);
  let next = now + SUBSCRIPTION_CHECK_SECONDS;
  if (expiresAt > now) next = Math.min(next, expiresAt + SUBSCRIPTION_RETRY_SECONDS);
  updated.subscription_check_at = next;
  return expiresAt;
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

// Keeps each account's quota reading current, records when its subscription
// ends, and lets an account whose quota is used up skip requests until its
// window resets.
export function scheduled(ctx) {
  const data = ctx.credential || {};
  const accessToken = String(data.access_token || "");
  const accountId = String(data.account_id || "");
  if (!accessToken || !accountId) return { next: BALANCE_REFRESH_SECONDS };
  const now = utils.unixNow();
  const updated = {};
  Object.keys(data).forEach(function (key) {
    updated[key] = data[key];
  });
  // The subscription is read on its own schedule. A failing read waits an hour
  // instead of failing the quota check with it.
  let changed = false;
  let subscriptionEndAt;
  if (!(Number(updated.subscription_check_at) > now)) {
    changed = true;
    try {
      subscriptionEndAt = refreshSubscription(updated, ctx.baseUrl, accessToken, accountId, now);
    } catch (e) {
      updated.subscription_check_at = now + SUBSCRIPTION_RETRY_SECONDS;
    }
  }
  const response = utils.fetch({
    url: ctx.baseUrl + "/backend-api/wham/usage",
    method: "GET",
    headers: {
      Authorization: "Bearer " + accessToken,
      "chatgpt-account-id": accountId,
      Accept: "application/json",
      originator: "codex_cli_rs",
    },
  });
  const parsed = parseUsageResponse(response);
  const result = { next: BALANCE_REFRESH_SECONDS };
  if (subscriptionEndAt !== undefined) result.subscriptionExpiresAt = subscriptionEndAt;
  if (changed) result.credential = updated;
  if (parsed.error) return result;
  const payload = parsed.payload;
  result.balance = parsed.balance;
  const imageReset = imageQuotaReset(payload, now);
  if (imageReset !== (data.image_quota_reset_at || 0)) {
    if (imageReset) updated.image_quota_reset_at = imageReset;
    else delete updated.image_quota_reset_at;
    result.credential = updated;
  }

  const planType = String(payload.plan_type || (payload.rate_limit && payload.rate_limit.plan_type) || "");
  const email = String(payload.email || "");
  if ((planType && planType !== String(data.plan_type || "")) || (email && email !== String(data.email || ""))) {
    if (planType) updated.plan_type = planType;
    if (email) updated.email = email;
    result.credential = updated;
  }

  if (usageExhausted(payload)) {
    result.next = secondsUntilReset(payload);
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = {
        en: "ChatGPT account quota is used up",
        zh: "ChatGPT 账号额度已用尽",
      };
    }
    return result;
  }
  // A disable trigger only records the fresh quota; the next timer decides
  // whether the account has room again, so a failing request does not flap it.
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = {
      en: "ChatGPT account quota is available again",
      zh: "ChatGPT 账号额度已恢复",
    };
  }
  return result;
}
