/**
 * SeasAGI local gateway client (TypeScript, fetch only, no dependencies).
 *
 * The SeasAGI desktop app (or its headless mode) serves an
 * OpenAI-compatible API on http://127.0.0.1:4318/v1. This wrapper knows
 * the default base URL, sends the local access token, and surfaces
 * gateway errors plainly. It deliberately does not hide the wire
 * format: anything beyond these helpers is one fetch away.
 *
 *   const gw = new SeasAGI({ token: "..." });
 *   console.log(await gw.chatText("Summarize this repo in one line."));
 */

export interface ChatMessage {
  role: "system" | "user" | "assistant" | "tool";
  content: string;
}

export interface ChatCompletion {
  choices: Array<{ message: { role: string; content: string } }>;
  [key: string]: unknown;
}

export class SeasAGIError extends Error {
  constructor(public status: number, public body: string) {
    super(`SeasAGI gateway returned ${status}: ${body.slice(0, 200)}`);
    this.name = "SeasAGIError";
  }
}

const DEFAULT_BASE_URL = "http://127.0.0.1:4318/v1";

export class SeasAGI {
  private baseUrl: string;
  private token: string;

  constructor(opts: { baseUrl?: string; token?: string } = {}) {
    this.baseUrl = (
      opts.baseUrl ??
      (typeof process !== "undefined" ? process.env.SEASAGI_BASE_URL : undefined) ??
      DEFAULT_BASE_URL
    ).replace(/\/+$/, "");
    // The local access token is shown in the app under Settings ->
    // Local Access Token. There is no default: an unauthenticated
    // local gateway would be reachable by every local process.
    this.token =
      opts.token ??
      (typeof process !== "undefined" ? process.env.SEASAGI_TOKEN : undefined) ??
      "";
  }

  private async request<T>(method: string, path: string, payload?: unknown): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (this.token) headers.Authorization = `Bearer ${this.token}`;
    let body: string | undefined;
    if (payload !== undefined) {
      headers["Content-Type"] = "application/json";
      body = JSON.stringify(payload);
    }
    const resp = await fetch(this.baseUrl + path, { method, headers, body });
    const text = await resp.text();
    if (!resp.ok) throw new SeasAGIError(resp.status, text);
    return (text ? JSON.parse(text) : {}) as T;
  }

  /** Models the gateway can currently serve. */
  models(): Promise<{ data: Array<{ id: string }> }> {
    return this.request("GET", "/models");
  }

  /** One chat completion through the gateway's routing. */
  chat(
    messages: ChatMessage[],
    opts: { model?: string; [key: string]: unknown } = {},
  ): Promise<ChatCompletion> {
    const { model, ...rest } = opts;
    return this.request("POST", "/chat/completions", {
      ...(model ? { model } : {}),
      messages,
      ...rest,
    });
  }

  /** Single-turn convenience: prompt in, assistant text out. */
  async chatText(
    prompt: string,
    opts: { model?: string; [key: string]: unknown } = {},
  ): Promise<string> {
    const reply = await this.chat([{ role: "user", content: prompt }], opts);
    return reply.choices[0].message.content;
  }
}
