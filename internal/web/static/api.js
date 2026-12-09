// Every request to the daemon goes through here, so there is one error shape
// and one place a path is built.

// ApiError carries the daemon's own sentence and the HTTP status, so a view
// can tell "that goal moved on" (409) from "the code was wrong" (401).
export class ApiError extends Error {
  constructor(message, status, data) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    // data is the daemon's JSON body, when there was one: the login view reads
    // retry_after_seconds from it while a lockout counts down.
    this.data = data;
    this.retryAfterSeconds = (data && (data.retry_after_seconds || data.retryAfter)) || 0;
  }
}

// plainError is what to say when the daemon answered with no JSON error.
function plainError(status) {
  if (status === 401) return "You need to sign in first.";
  if (status === 403) return "Your invite lets you look, not change the work.";
  if (status === 404) return "That is not there any more.";
  if (status === 409) return "That goal has already moved on.";
  if (status === 429) return "Too many tries; wait a moment and try again.";
  if (status >= 500) return "The daemon could not do that just now.";
  return "That did not work (HTTP " + status + ").";
}

async function request(method, path, body) {
  const options = { method, credentials: "same-origin", headers: {} };
  if (body !== undefined) {
    options.headers["Content-Type"] = "application/json";
    options.body = JSON.stringify(body);
  }
  let response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new ApiError("The daemon is not answering. Is Atrui still running?", 0);
  }
  const text = await response.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = null;
  }
  if (!response.ok) {
    const message = data && data.error ? data.error : plainError(response.status);
    throw new ApiError(message, response.status, data);
  }
  return data;
}

export function get(path) {
  return request("GET", path);
}

export function post(path, body = {}) {
  return request("POST", path, body);
}

// The named calls, so a view never builds an API path itself.
// mode is "talk" (never starts coding) or "build" (starts a goal); empty
// leaves the decision to the daemon, as older clients did.
export function say(text, project, mode) {
  return post("api/say", { text, project: project || "", mode: mode || "" });
}

export function answer(goal, choice) {
  return post(`api/goals/${encodeURIComponent(goal)}/answer`, { choice });
}

export function steer(goal, action, task) {
  return post(`api/goals/${encodeURIComponent(goal)}/steer`, { action, task: task || "" });
}

export function recover(goal, choice) {
  return post(`api/goals/${encodeURIComponent(goal)}/recover`, { choice });
}

export function setBudget(project, usd) {
  return post("api/budget", { project, usd });
}

export function login(code) {
  return post("api/login", { code });
}

export function logout() {
  // An empty body, so the request carries the JSON content type the daemon
  // requires of every state-changing call.
  return post("api/logout", {});
}

export function submitGoal(text) {
  return post("api/goals", { text });
}

// ship and rollback are the two deliberate controls on a finished goal. Both
// take two taps in the view; the daemon checks the rest.
export function ship(goal) {
  return post(`api/goals/${encodeURIComponent(goal)}/ship`, {});
}

export function rollback(goal) {
  return post(`api/goals/${encodeURIComponent(goal)}/rollback`, {});
}

// presence says "I am here, looking at this goal" and answers who else is.
export function presence(focus) {
  return post("api/presence", { focus: focus || "" });
}

// diff returns the change a commit made as plain text.
export async function diff(sha) {
  const response = await fetch("api/diff?sha=" + encodeURIComponent(sha));
  if (!response.ok) {
    const body = await response.text();
    throw new ApiError(body.trim() || plainError(response.status), response.status);
  }
  return response.text();
}

export function replay(goal) {
  return get(`api/goals/${encodeURIComponent(goal)}/replay`);
}

// stream listens to the whole-status stream. onStatus gets each complete
// picture; onState gets "connecting", "live" or "reconnecting". The returned
// function stops it.
//
// EventSource retries by itself, but its delay is not ours to choose and it
// cannot be stopped mid-retry, so the source is closed on error and reopened
// with our own backoff (1s doubling to 10s).
export function stream(onStatus, onState) {
  let source = null;
  let timer = null;
  let retry = 0;
  let closed = false;

  function connect() {
    if (closed) return;
    onState(retry === 0 ? "connecting" : "reconnecting");
    source = new EventSource("api/stream");
    source.onopen = () => {
      retry = 0;
      onState("live");
    };
    source.onmessage = (event) => {
      try {
        onStatus(JSON.parse(event.data));
      } catch {
        // A frame that cannot be read is ignored: the next one is complete.
      }
    };
    source.onerror = () => {
      if (closed) return;
      onState("reconnecting");
      source.close();
      const wait = Math.min(1000 * 2 ** retry, 10000);
      retry += 1;
      timer = setTimeout(connect, wait);
    };
  }

  connect();
  return () => {
    closed = true;
    clearTimeout(timer);
    if (source) source.close();
  };
}
