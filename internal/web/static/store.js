// One small store. Views read state and subscribe; only this module writes it.
//
// The rule that matters most: a stream frame sets `status` and nothing else.
// `draft` is written by the composer on every keystroke and cleared only by a
// successful send, so a reconnecting stream can never eat half a sentence.

const listeners = new Set();

const state = {
  // The last whole picture from the daemon. A dropped connection keeps it:
  // showing a stale picture with a "Reconnecting" pill beats a blank page.
  status: null,
  // live | connecting | reconnecting | offline
  connection: "connecting",
  // "" means every project.
  selectedProject: "",
  // The goal whose tasks the rail has open, or "".
  selectedGoal: "",
  // What the inspector shows: null, or { kind: "diff", sha } / { kind: "details", text }.
  inspector: null,
  // What is typed in the composer. Never touched by a stream frame.
  draft: "",
  // The conversation with the orchestrator: { who: "you" | "atrui", text, at }.
  conversation: [],
  // Who this browser is: { role, canSubmit, loginRequired, loginOff }.
  auth: { role: "", canSubmit: false, loginRequired: false, loginOff: true },
  // One plain sentence about the last request, or null.
  toast: null,
  // Who has this dashboard open right now: [{ id, name, role, focus, you }].
  people: [],
};

export const store = {
  get state() {
    return state;
  },

  // set writes a patch and tells every subscriber. A key set to the value it
  // already had does not count as a change.
  set(patch) {
    let changed = false;
    for (const [key, value] of Object.entries(patch)) {
      if (state[key] !== value) {
        state[key] = value;
        changed = true;
      }
    }
    if (changed) for (const fn of listeners) fn(state);
  },

  // reduce is set for a patch or for a function of the current state.
  reduce(patch) {
    this.set(typeof patch === "function" ? patch(state) : patch);
  },

  // subscribe calls fn now and after every change; the returned function
  // stops it.
  subscribe(fn) {
    listeners.add(fn);
    fn(state);
    return () => listeners.delete(fn);
  },
};

// addTurn appends one line to the conversation with the orchestrator. mode
// is "talk" or "build" for a line the person sent, so the log can show which.
export function addTurn(who, text, mode) {
  store.set({ conversation: [...state.conversation, { who, text, mode: mode || "", at: Date.now() }] });
}

// projectName is the project a goal belongs to, or "" when unknown.
export function projectOf(goal) {
  const status = state.status;
  if (!status || !goal) return "";
  for (const thread of status.threads || []) {
    if (thread.id === goal) return thread.project || "";
  }
  return "";
}

// visibleThreads are the goals of the selected project (all of them when no
// project is selected).
export function visibleThreads() {
  const status = state.status;
  if (!status) return [];
  const threads = status.threads || [];
  if (!state.selectedProject) return threads;
  return threads.filter((t) => (t.project || "") === state.selectedProject || !t.project);
}
