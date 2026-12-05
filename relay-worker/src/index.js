// The Atrui relay, as a Cloudflare Worker.
//
// What it does, in plain words: a person's computer calls out to this relay and
// keeps the line open (`atrui relay`). When somebody opens that person's
// dashboard address, the relay passes their request down the line, the
// computer answers it from the real dashboard, and the answer comes back up
// the same line. Nothing on the person's network has to be opened to the
// internet.
//
// It speaks exactly the same small JSON messages as the Go relay
// (internal/relay/impl_protocol.go), so the tunnel on people's computers does
// not change. Read that file for the message list.
//
// Layout: this Worker is the front door (checks the key, picks the room, shows
// the notice pages). Each room is one Durable Object (class Room below) that
// holds the line to one computer and the requests waiting on it.

import { DurableObject } from "cloudflare:workers";
import { HOME, ROBOTS } from "./home.js";

const MAX_REQUEST_BODY = 1 << 20; // the most a visitor may send in one request
const MAX_STREAMS = 64; // open requests per computer at once
const HEAD_TIMEOUT_MS = 30_000; // how long a visitor waits for the dashboard to start answering

// Headers that describe one network hop, not the message, are never passed on.
const HOP_BY_HOP = ["connection", "proxy-connection", "keep-alive", "proxy-authenticate",
  "proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade"];

const encoder = new TextEncoder();

export default {
  async fetch(request, env) {
    const response = await route(request, env);
    // Whatever a relay shows is somebody's private dashboard or a notice: none
    // of it belongs in a search engine. (A WebSocket handshake is left as it is.)
    if (response.status === 101) return response;
    const out = new Response(response.body, response);
    out.headers.set("X-Robots-Tag", "noindex, nofollow");
    return out;
  },
};

async function route(request, env) {
  const url = new URL(request.url);
  const path = url.pathname;

  if (path === "/connect") return connect(request, env);
  if (path === "/healthz") return text("ok\n");
  if (path === "/robots.txt") return text(ROBOTS);
  if (path === "/") {
    return new Response(HOME, {
      headers: { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "public, max-age=300" },
    });
  }

  const folder = path.match(/^\/r\/([0-9a-f]{24})(\/.*)?$/);
  if (folder) {
    const [, room, rest] = folder;
    if (rest === undefined) {
      return Response.redirect(`${url.origin}/r/${room}/${url.search}`, 308);
    }
    return forward(request, env, room, `/r/${room}`, rest + url.search);
  }
  return text("not found\n", 404);
}

// connect is where a computer opens its room.
async function connect(request, env) {
  if (request.headers.get("Upgrade") !== "websocket") {
    return text("this address is for the Atrui tunnel\n", 426);
  }
  const auth = request.headers.get("Authorization") || "";
  const secret = auth.startsWith("Bearer ") ? auth.slice(7).trim() : "";
  if (secret.length < 32) return text("a room secret is required\n", 401);

  if (env.RELAY_KEY) {
    const sent = request.headers.get("X-Atrui-Relay-Key") || "";
    if (!(await sameText(sent, env.RELAY_KEY))) {
      return text("this relay needs a registration key\n", 403);
    }
  }
  const room = await roomId(secret);
  return forward(request, env, room, "", "");
}

// forward hands a request to the Durable Object that owns the room. The room
// name and path travel in headers that this Worker always sets itself, so a
// visitor cannot choose them.
function forward(request, env, room, prefix, path) {
  const headers = new Headers(request.headers);
  headers.set("X-Atrui-Room", room);
  headers.set("X-Atrui-Prefix", prefix);
  headers.set("X-Atrui-Path", path);
  headers.set("X-Atrui-Origin", new URL(request.url).origin);
  const stub = env.ROOMS.get(env.ROOMS.idFromName(room));
  return stub.fetch(new Request(request, { headers }));
}

// roomId works out a room's public name from its secret, the same way the Go
// relay does (RoomID): the first 12 bytes of SHA-256, written in hex.
async function roomId(secret) {
  const digest = await crypto.subtle.digest("SHA-256", encoder.encode("atrui-relay-room:" + secret));
  return [...new Uint8Array(digest).slice(0, 12)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

// sameText compares two secrets without revealing, by timing, how much matched.
async function sameText(a, b) {
  const [x, y] = await Promise.all([a, b].map(async (s) =>
    new Uint8Array(await crypto.subtle.digest("SHA-256", encoder.encode(s)))));
  return crypto.subtle.timingSafeEqual(x, y);
}

function text(body, status = 200) {
  return new Response(body, { status, headers: { "Content-Type": "text/plain; charset=utf-8" } });
}

// ---------------------------------------------------------------------------
// One room: one computer's open line, and the visitors' requests waiting on it.
// ---------------------------------------------------------------------------

export class Room extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    this.nextId = 0;
    // Requests in flight. This lives in memory on purpose: a room only goes to
    // sleep when nothing is in flight, so there is nothing to lose.
    this.streams = new Map();
  }

  async fetch(request) {
    if (request.headers.get("Upgrade") === "websocket") return this.open(request);
    return this.visit(request);
  }

  // open accepts the computer's line. A newer connection replaces an older one.
  open(request) {
    for (const old of this.ctx.getWebSockets()) {
      try { old.close(1008, "this room was opened from somewhere else"); } catch { /* already closed */ }
    }
    const { 0: client, 1: server } = new WebSocketPair();
    // acceptWebSocket lets the room sleep while the line is quiet, so an idle
    // computer costs nothing.
    this.ctx.acceptWebSocket(server);

    const room = request.headers.get("X-Atrui-Room");
    const base = (this.env.PUBLIC_URL || request.headers.get("X-Atrui-Origin") || "").replace(/\/+$/, "");
    server.send(JSON.stringify({ t: "hello", text: `${base}/r/${room}/` }));
    return new Response(null, { status: 101, webSocket: client });
  }

  // visit passes one visitor's request to the computer and streams the answer back.
  async visit(request) {
    const line = this.ctx.getWebSockets()[0];
    if (!line) {
      return text("That Atrui is not connected right now. Ask its owner to run `atrui relay`.\n", 502);
    }
    if (this.streams.size >= MAX_STREAMS) {
      return text("that Atrui is busy, try again in a moment\n", 503);
    }

    const declared = Number(request.headers.get("Content-Length") || 0);
    if (declared > MAX_REQUEST_BODY) return text("that request is too large\n", 413);
    const body = new Uint8Array(await request.arrayBuffer());
    if (body.length > MAX_REQUEST_BODY) return text("that request is too large\n", 413);

    const id = ++this.nextId;
    const frame = {
      id,
      t: "req",
      method: request.method,
      path: request.headers.get("X-Atrui-Path") || "/",
      host: new URL(request.url).host,
      remote: request.headers.get("CF-Connecting-IP") || "",
      prefix: request.headers.get("X-Atrui-Prefix") || "",
      header: visitorHeaders(request.headers),
    };
    if (body.length > 0) frame.body = toBase64(body);

    return new Promise((resolve) => {
      const stream = { id, line, controller: null, started: false, noBody: false, timer: null, resolve };
      this.streams.set(id, stream);

      // If the dashboard never starts answering, give up.
      stream.timer = setTimeout(() => {
        if (stream.started) return;
        this.drop(stream, "no answer in time");
        resolve(text("that Atrui took too long to answer\n", 504));
      }, HEAD_TIMEOUT_MS);

      try {
        line.send(JSON.stringify(frame));
      } catch {
        this.streams.delete(id);
        clearTimeout(stream.timer);
        resolve(text("that Atrui is not reachable right now\n", 502));
      }
    });
  }

  // A frame arrived from the computer.
  webSocketMessage(line, message) {
    if (typeof message !== "string") return;
    let f;
    try { f = JSON.parse(message); } catch { return; }
    const stream = this.streams.get(f.id);
    if (!stream || stream.line !== line) return; // the visitor already left

    switch (f.t) {
      case "head": return this.answerHead(stream, f);
      case "data":
        if (stream.started && !stream.noBody && f.body) stream.controller.enqueue(fromBase64(f.body));
        return;
      case "end": return this.finish(stream);
      case "cancel":
        if (!stream.started) {
          this.streams.delete(stream.id);
          clearTimeout(stream.timer);
          stream.resolve(text(`that Atrui could not answer: ${f.text || "unknown reason"}\n`, 502));
        } else {
          this.finish(stream);
        }
        return;
    }
  }

  // The line closed: every request that was waiting on it is over.
  webSocketClose(line) { this.lineGone(line); }
  webSocketError(line) { this.lineGone(line); }

  lineGone(line) {
    for (const stream of [...this.streams.values()]) {
      if (stream.line !== line) continue;
      if (stream.started) {
        this.finish(stream);
      } else {
        this.streams.delete(stream.id);
        clearTimeout(stream.timer);
        stream.resolve(text("that Atrui went away\n", 502));
      }
    }
  }

  // answerHead turns the dashboard's status line and headers into the response
  // the visitor starts receiving. The body follows piece by piece.
  answerHead(stream, f) {
    if (stream.started) return;
    stream.started = true;
    clearTimeout(stream.timer);

    const status = f.status >= 200 && f.status <= 599 ? f.status : 502;
    stream.noBody = [204, 205, 304].includes(status);

    const headers = new Headers();
    for (const [name, values] of Object.entries(f.header || {})) {
      const lower = name.toLowerCase();
      // Content-Length is dropped because the answer is streamed in pieces.
      if (HOP_BY_HOP.includes(lower) || lower === "content-length") continue;
      for (const value of values) headers.append(name, value);
    }

    let readable = null;
    if (!stream.noBody) {
      readable = new ReadableStream({
        start: (controller) => { stream.controller = controller; },
        // The visitor left: tell the computer to stop working on it.
        cancel: () => this.drop(stream, "the visitor left"),
      });
    }
    stream.resolve(new Response(readable, { status, headers }));
  }

  finish(stream) {
    if (!this.streams.delete(stream.id)) return;
    clearTimeout(stream.timer);
    try { stream.controller?.close(); } catch { /* already closed */ }
  }

  // drop stops a request on this side and tells the computer to stop too.
  drop(stream, why) {
    if (!this.streams.delete(stream.id)) return;
    clearTimeout(stream.timer);
    try { stream.line.send(JSON.stringify({ id: stream.id, t: "cancel", text: why })); } catch { /* line is gone */ }
  }
}

// visitorHeaders is what the dashboard will see of the visitor's request. The
// tunnel itself removes any forwarding headers and adds its own marker, which
// is what makes the dashboard treat the visitor as a stranger who needs an invite.
function visitorHeaders(headers) {
  const out = {};
  for (const [name, value] of headers) {
    const lower = name.toLowerCase();
    if (HOP_BY_HOP.includes(lower) || lower.startsWith("x-atrui-") || lower.startsWith("cf-")) continue;
    (out[name] ||= []).push(value);
  }
  return out;
}

// The protocol carries binary parts as base64 inside JSON.
function toBase64(bytes) {
  let binary = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(binary);
}

function fromBase64(b64) {
  const binary = atob(b64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes;
}
