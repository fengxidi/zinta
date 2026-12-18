// Agent Registry MCP bridge for Pi.
//
// Pi has no built-in MCP client. The adapter writes this extension to a
// request-scoped temporary file and loads it with --extension for one turn.
// The endpoint and bearer token arrive through environment variables so the
// token is never written into the extension file or command-line arguments.

const MCP_URL = env("AGENT_REGISTRY_MCP_URL");
const MCP_TOKEN = env("AGENT_REGISTRY_MCP_TOKEN");
const MCP_AGENT_ID = env("AGENT_REGISTRY_AGENT_ID");
const DEFAULT_PROTOCOL_VERSION = "2025-06-18";

let protocolVersion = DEFAULT_PROTOCOL_VERSION;
let sessionID = "";
let initialized = false;
let initialization;
let nextRequestID = 0;

function env(name) {
  const proc = globalThis.process;
  return proc && proc.env ? proc.env[name] || "" : "";
}

function mcpHeaders() {
  const headers = {
    "Content-Type": "application/json",
    Accept: "application/json, text/event-stream",
  };
  if (MCP_TOKEN) headers.Authorization = `Bearer ${MCP_TOKEN}`;
  if (MCP_AGENT_ID) headers["X-Agent-Registry-Agent-ID"] = MCP_AGENT_ID;
  if (sessionID) headers["Mcp-Session-Id"] = sessionID;
  if (initialized) headers["MCP-Protocol-Version"] = protocolVersion;
  return headers;
}

function parseEventStream(body, expectedID) {
  const messages = [];
  for (const frame of body.split(/\r?\n\r?\n/)) {
    const data = frame
      .split(/\r?\n/)
      .filter((line) => line.startsWith("data:"))
      .map((line) => line.slice(5).replace(/^ /, ""))
      .join("\n")
      .trim();
    if (!data) continue;
    try {
      const message = JSON.parse(data);
      if (message && message.id === expectedID) return message;
      if (message) messages.push(message);
    } catch {
      // Ignore non-JSON SSE data and keep looking for the matching response.
    }
  }
  return messages.find((message) => message.id === expectedID) || null;
}

async function readRPCResponse(response, expectedID) {
  if (response.status === 202 || response.status === 204) return null;
  const contentType = (response.headers.get("content-type") || "").toLowerCase();
  if (contentType.includes("text/event-stream")) {
    return parseEventStream(await response.text(), expectedID);
  }
  const body = await response.text();
  if (!body.trim()) return null;
  return JSON.parse(body);
}

async function rpc(method, params, signal, notification = false) {
  if (!MCP_URL) throw new Error("Agent Registry MCP URL is not configured");
  const id = notification ? undefined : ++nextRequestID;
  const message = notification
    ? { jsonrpc: "2.0", method, params }
    : { jsonrpc: "2.0", id, method, params };

  const response = await fetch(MCP_URL, {
    method: "POST",
    headers: mcpHeaders(),
    body: JSON.stringify(message),
    signal,
  });
  const responseSessionID = response.headers.get("mcp-session-id");
  if (responseSessionID) sessionID = responseSessionID;

  if (!response.ok) {
    const detail = (await response.text().catch(() => "")).trim();
    throw new Error(
      `Agent Registry MCP returned HTTP ${response.status}${detail ? `: ${detail}` : ""}`,
    );
  }
  if (notification) {
    await response.text().catch(() => "");
    return null;
  }

  let payload;
  try {
    payload = await readRPCResponse(response, id);
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    throw new Error(`Agent Registry MCP returned an invalid response: ${message}`);
  }
  if (!payload) throw new Error("Agent Registry MCP returned an empty response");
  if (payload.error) {
    throw new Error(payload.error.message || "Agent Registry MCP request failed");
  }
  return payload.result;
}

async function initialize(signal) {
  const result = await rpc(
    "initialize",
    {
      protocolVersion: DEFAULT_PROTOCOL_VERSION,
      capabilities: {},
      clientInfo: { name: "agent-registry-pi-extension", version: "1" },
    },
    signal,
  );
  if (result && result.protocolVersion) protocolVersion = result.protocolVersion;
  initialized = true;
  await rpc("notifications/initialized", {}, signal, true);
}

async function ensureInitialized(signal) {
  if (initialized) return;
  if (!initialization) {
    initialization = initialize(signal).catch((error) => {
      initialization = undefined;
      initialized = false;
      sessionID = "";
      throw error;
    });
  }
  await initialization;
}

function contentText(result) {
  if (!result) return "";
  const blocks = Array.isArray(result.content) ? result.content : [];
  const text = blocks
    .filter((block) => block && block.type === "text" && typeof block.text === "string")
    .map((block) => block.text)
    .join("\n");
  if (text) return text;
  if (typeof result.structuredContent === "string") return result.structuredContent;
  if (result.structuredContent !== undefined) {
    return JSON.stringify(result.structuredContent, null, 2);
  }
  return JSON.stringify(result, null, 2);
}

async function callTool(name, params, signal) {
  await ensureInitialized(signal);
  const result = await rpc("tools/call", { name, arguments: params || {} }, signal);
  if (!result) throw new Error(`Agent Registry MCP tool ${name} returned no result`);
  const text = contentText(result);
  if (result.isError) throw new Error(text || `Agent Registry MCP tool ${name} failed`);
  return {
    content: [{ type: "text", text: text || "(empty result)" }],
    details: {
      tool: name,
      structuredContent: result.structuredContent,
    },
  };
}

const optionalString = (description) => ({ type: "string", description });

export default function agentRegistryExtension(pi) {
  pi.registerTool({
    name: "agent_registry_list_agents",
    label: "List registry agents",
    description:
      "List agents registered in the current Agent Registry that are visible to you. selfAgentId and an entry's self:true flag identify you; do not delegate to yourself unless the user explicitly asks.",
    promptSnippet: "Discover registered agents through Agent Registry MCP",
    parameters: {
      type: "object",
      properties: {
        owner: optionalString("Optional owner name, or 'me' to show only your agents."),
        type: optionalString("Optional agent type filter, for example claudecode or codex."),
      },
    },
    async execute(_toolCallID, params, signal) {
      return callTool("list_agents", params, signal);
    },
  });

  pi.registerTool({
    name: "agent_registry_get_agent",
    label: "Get registry agent",
    description:
      "Read public metadata for one registered agent, including type, status, visibility, and description. self:true means this is you.",
    parameters: {
      type: "object",
      properties: {
        agent: { type: "string", description: "Agent owner/name reference or agent ID." },
      },
      required: ["agent"],
    },
    async execute(_toolCallID, params, signal) {
      return callTool("get_agent", params, signal);
    },
  });

  pi.registerTool({
    name: "agent_registry_chat",
    label: "Chat with registry agent",
    description:
      "Send a message to another registered agent and wait for its full reply. Pass the returned sessionId on later calls to continue the conversation.",
    promptSnippet: "Delegate a task to another registered agent through Agent Registry MCP",
    promptGuidelines: [
      "Before delegating to another agent, call agent_registry_list_agents to discover a suitable visible agent.",
      "Entries with self:true (or whose id equals selfAgentId) are the current agent; do not delegate to yourself unless explicitly requested.",
      "Use agent_registry_chat for synchronous delegation and reuse its sessionId when continuing the same conversation.",
    ],
    parameters: {
      type: "object",
      properties: {
        agent: { type: "string", description: "Agent owner/name reference or agent ID." },
        prompt: { type: "string", description: "Message to send to the agent." },
        sessionId: { type: "string", description: "Optional sessionId returned by a previous call." },
        idempotencyKey: {
          type: "string",
          description: "Optional stable key for safely retrying this exact message.",
        },
      },
      required: ["agent", "prompt"],
    },
    async execute(_toolCallID, params, signal) {
      return callTool("chat", params, signal);
    },
  });

  pi.registerTool({
    name: "agent_registry_start_chat",
    label: "Start registry agent task",
    description:
      "Delegate work to another registered agent asynchronously. Returns turnId and sessionId immediately; inspect results with agent_registry_get_turn.",
    parameters: {
      type: "object",
      properties: {
        agent: { type: "string", description: "Agent owner/name reference or agent ID." },
        prompt: { type: "string", description: "Message to send to the agent." },
        sessionId: { type: "string", description: "Optional sessionId returned by a previous call." },
        idempotencyKey: {
          type: "string",
          description: "Optional stable key for safely retrying this exact message.",
        },
      },
      required: ["agent", "prompt"],
    },
    async execute(_toolCallID, params, signal) {
      return callTool("start_chat", params, signal);
    },
  });

  pi.registerTool({
    name: "agent_registry_get_turn",
    label: "Get registry turn",
    description:
      "Read status and terminal result for an asynchronous Agent Registry turn. Poll while status is queued or streaming.",
    parameters: {
      type: "object",
      properties: {
        turnId: { type: "string", description: "Turn ID returned by start_chat or chat." },
      },
      required: ["turnId"],
    },
    async execute(_toolCallID, params, signal) {
      return callTool("get_turn", params, signal);
    },
  });

  pi.registerTool({
    name: "agent_registry_get_turn_events",
    label: "Get registry turn events",
    description:
      "Read persisted progress and streamed output events for an Agent Registry turn, with pagination.",
    parameters: {
      type: "object",
      properties: {
        turnId: { type: "string", description: "Turn ID returned by start_chat or chat." },
        after: { type: "integer", description: "Return events after this sequence number." },
        limit: { type: "integer", description: "Page size from 1 to 500." },
      },
      required: ["turnId"],
    },
    async execute(_toolCallID, params, signal) {
      return callTool("get_turn_events", params, signal);
    },
  });

  pi.registerTool({
    name: "agent_registry_cancel_turn",
    label: "Cancel registry turn",
    description:
      "Request cancellation of an asynchronous Agent Registry turn. Completed turns cannot be canceled.",
    parameters: {
      type: "object",
      properties: {
        turnId: { type: "string", description: "Turn ID returned by start_chat or chat." },
      },
      required: ["turnId"],
    },
    async execute(_toolCallID, params, signal) {
      return callTool("cancel_turn", params, signal);
    },
  });
}
