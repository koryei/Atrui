package harness

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// This file holds the stand-ins the AgentRun tests use: a small fake of
// AgentRun's /v2 web API, and a fake spending meter. The fake follows the
// published API description (routes, field names and the error envelope), so a
// test that passes here is talking the same language as the real service.

// fakeAgentRun is a fake AgentRun Cloud. Tests set the fields they care about
// before the run starts and read the records afterwards.
type fakeAgentRun struct {
	t       *testing.T
	api     *httptest.Server // the API itself, at <URL>/v2
	storage *httptest.Server // a second host that uploads can be sent to; nil unless asked for

	mu sync.Mutex

	// Behaviour. Each hook is optional; n counts calls from 1.
	onCreateAgent func(n int) (status int, body any) // nil: create it
	onStartRun    func(n int) (status int, body any) // nil: accept the run
	onReserveFile func(n int) (status int, body any) // nil: reserve the file
	maxFiles      int                                // when set, GET /capabilities says a run may carry this many files
	mintAgentIDs  bool                               // answer with an id of the server's own, not the one asked for
	onPoll        func(n int) map[string]any         // nil: the run is completed
	outFiles      map[string]string                  // files the run "wrote"
	incompleteFor int                                // list calls that answer complete=false first
	truncated     bool                               // the file list says it was cut short
	redirectAgent string                             // when set, creating an agent answers with a redirect to here

	// Records.
	agents        map[string]bool   // ids of the agents that exist
	agentAskedFor map[string]string // id asked for -> id given
	agentOwner    map[string]string // id -> the key that made it; unset: any key may use it
	agentCreates  int               // POST /agents calls
	agentBodies   []map[string]any
	runBodies     []map[string]any
	startedOn     []string // the agent id in the path of every attempt to start a run
	fileRequests  []map[string]any
	uploaded      map[string]string // file path -> content, as received
	pendingUpload map[string]string // file id -> file path
	apiAuth       []string          // Authorization header of every call to the API
	storageAuth   []string          // Authorization header of every call to the storage host
	cancels       []string
	polls         int
	listCalls     int
	hits          []string // "METHOD path" of every API call
}

func newFakeAgentRun(t *testing.T) *fakeAgentRun {
	t.Helper()
	f := &fakeAgentRun{
		t: t, agents: map[string]bool{}, agentAskedFor: map[string]string{}, agentOwner: map[string]string{}, uploaded: map[string]string{}, pendingUpload: map[string]string{},
		outFiles: map[string]string{},
	}
	f.api = httptest.NewServer(http.HandlerFunc(f.serveAPI))
	t.Cleanup(f.api.Close)
	return f
}

// endpoint is the address an account would be configured with.
func (f *fakeAgentRun) endpoint() string { return f.api.URL + "/v2" }

// useOtherUploadHost makes upload addresses point at a different server, the way
// a real service hands out addresses on a storage host.
func (f *fakeAgentRun) useOtherUploadHost() {
	f.storage = httptest.NewServer(http.HandlerFunc(f.serveStorage))
	f.t.Cleanup(f.storage.Close)
}

func (f *fakeAgentRun) record(r *http.Request) {
	f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))
	f.hits = append(f.hits, r.Method+" "+r.URL.Path)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// errorBody is AgentRun's error envelope.
func errorBody(code, message string, retryAfterMS int) map[string]any {
	e := map[string]any{"code": code, "message": message, "retryable": retryAfterMS > 0}
	if retryAfterMS > 0 {
		e["retry_after_ms"] = retryAfterMS
	}
	return map[string]any{"error": e}
}

func readBody(r *http.Request) map[string]any {
	data, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	return body
}

func (f *fakeAgentRun) serveAPI(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(r)
	path := strings.TrimPrefix(r.URL.Path, "/v2")

	switch {
	case r.Method == http.MethodPost && path == "/agents" && f.redirectAgent != "":
		http.Redirect(w, r, f.redirectAgent, http.StatusTemporaryRedirect)
	case r.Method == http.MethodPost && path == "/agents":
		f.createAgent(w, r)
	case r.Method == http.MethodGet && path == "/capabilities" && f.maxFiles > 0:
		writeJSON(w, http.StatusOK, map[string]any{"limits": map[string]any{"max_files_per_run": f.maxFiles}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/agents/") && strings.Count(path, "/") == 2:
		f.getAgent(w, r, strings.TrimPrefix(path, "/agents/"))
	case r.Method == http.MethodPost && path == "/files":
		f.reserveFile(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/uploads/"):
		f.takeUpload(w, r, strings.TrimPrefix(path, "/uploads/"))
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/agents/") && strings.HasSuffix(path, "/runs"):
		f.startRun(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/runs/") && strings.HasSuffix(path, "/cancel"):
		f.cancels = append(f.cancels, strings.TrimSuffix(strings.TrimPrefix(path, "/runs/"), "/cancel"))
		writeJSON(w, http.StatusAccepted, map[string]any{"run_id": "run_1", "status": "cancelled"})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/runs/") && strings.HasSuffix(path, "/files"):
		f.listFiles(w)
	case r.Method == http.MethodGet && strings.Contains(path, "/files/"):
		name := path[strings.Index(path, "/files/")+len("/files/"):]
		content, ok := f.outFiles[name]
		if !ok {
			writeJSON(w, http.StatusNotFound, errorBody("not_found", "no such file", 0))
			return
		}
		_, _ = io.WriteString(w, content)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/runs/"):
		f.poll(w)
	default:
		writeJSON(w, http.StatusNotFound, errorBody("not_found", "no such route "+r.Method+" "+path, 0))
	}
}

func (f *fakeAgentRun) createAgent(w http.ResponseWriter, r *http.Request) {
	f.agentCreates++
	body := readBody(r)
	f.agentBodies = append(f.agentBodies, body)
	if f.onCreateAgent != nil {
		if status, answer := f.onCreateAgent(f.agentCreates); status != 0 {
			writeJSON(w, status, answer)
			return
		}
	}
	def, _ := body["definition"].(map[string]any)
	asked, _ := def["id"].(string)
	if _, exists := f.agentAskedFor[asked]; exists {
		writeJSON(w, http.StatusConflict, errorBody("agent_exists", "an agent with this id exists", 0))
		return
	}
	id := asked
	if f.mintAgentIDs {
		id = "minted-" + asked
	}
	f.agents[id] = true
	f.agentAskedFor[asked] = id
	f.agentOwner[id] = r.Header.Get("Authorization")
	writeJSON(w, http.StatusCreated, map[string]any{"agent_id": id})
}

// hidden mirrors hosted AgentRun: agent ids are unique across the whole
// service (a second create is "agent_exists"), but a key only sees the agents
// of its own workspace and gets "not found" for anyone else's.
func (f *fakeAgentRun) hidden(r *http.Request, id string) bool {
	owner, owned := f.agentOwner[id]
	return owned && owner != r.Header.Get("Authorization")
}

func (f *fakeAgentRun) getAgent(w http.ResponseWriter, r *http.Request, asked string) {
	id, ok := f.agentAskedFor[asked]
	if !ok || f.hidden(r, id) {
		writeJSON(w, http.StatusNotFound, errorBody("not_found", "no such agent", 0))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent_id": id})
}

func (f *fakeAgentRun) reserveFile(w http.ResponseWriter, r *http.Request) {
	body := readBody(r)
	f.fileRequests = append(f.fileRequests, body)
	if f.onReserveFile != nil {
		if status, answer := f.onReserveFile(len(f.fileRequests)); status != 0 {
			writeJSON(w, status, answer)
			return
		}
	}
	id := "file_" + strconv.Itoa(len(f.fileRequests))
	f.pendingUpload[id], _ = body["path"].(string)
	base := f.api.URL + "/v2/uploads/"
	if f.storage != nil {
		base = f.storage.URL + "/blob/"
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"file":   map[string]any{"file_id": id},
		"upload": map[string]any{"method": "PUT", "url": base + id, "headers": map[string]string{}},
	})
}

func (f *fakeAgentRun) takeUpload(w http.ResponseWriter, r *http.Request, id string) {
	data, _ := io.ReadAll(r.Body)
	f.uploaded[f.pendingUpload[id]] = string(data)
	w.WriteHeader(http.StatusOK)
}

// serveStorage is the second host: it takes uploaded bytes and notes who asked.
func (f *fakeAgentRun) serveStorage(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.storageAuth = append(f.storageAuth, r.Header.Get("Authorization"))
	f.takeUpload(w, r, strings.TrimPrefix(r.URL.Path, "/blob/"))
}

func (f *fakeAgentRun) startRun(w http.ResponseWriter, r *http.Request) {
	body := readBody(r)
	f.runBodies = append(f.runBodies, body)
	agent := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/v2"), "/agents/"), "/runs")
	f.startedOn = append(f.startedOn, agent)
	if !f.agents[agent] || f.hidden(r, agent) {
		writeJSON(w, http.StatusNotFound, errorBody("not_found", "Nothing is at this path", 0))
		return
	}
	if f.onStartRun != nil {
		if status, answer := f.onStartRun(len(f.runBodies)); status != 0 {
			writeJSON(w, status, answer)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": "run_1", "status": "queued", "poll_after_ms": 1})
}

func (f *fakeAgentRun) poll(w http.ResponseWriter) {
	f.polls++
	if f.onPoll != nil {
		writeJSON(w, http.StatusOK, f.onPoll(f.polls))
		return
	}
	writeJSON(w, http.StatusOK, completedRun(0.0123))
}

func (f *fakeAgentRun) listFiles(w http.ResponseWriter) {
	f.listCalls++
	var files []map[string]any
	for name, content := range f.outFiles {
		files = append(files, map[string]any{"path": name, "size_bytes": len(content)})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"files": files, "complete": f.listCalls > f.incompleteFor, "truncated": f.truncated,
	})
}

// snapshot copies what a test wants to look at while holding the lock.
func (f *fakeAgentRun) snapshot(read func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	read()
}

// ---- run answers ------------------------------------------------------

func workingRun() map[string]any {
	return map[string]any{
		"run_id": "run_1", "status": "working", "poll_after_ms": 1,
		"cost": map[string]any{"usd": nil, "basis": "estimate"},
	}
}

// completedRun is a finished run that cost usd and used a known number of tokens.
func completedRun(usd float64) map[string]any {
	return map[string]any{
		"run_id": "run_1", "status": "completed",
		"result": map[string]any{"final_answer": "I changed the files."},
		"cost": map[string]any{
			"usd": usd, "basis": "metered",
			"tokens": map[string]any{"input": 1000, "output": 200, "cache_read": 300, "cache_write": 0, "requests": 4},
		},
	}
}

// ---- a spending meter with real arithmetic ----------------------------

// fakeRunMeter hands out whole-run spending caps from a pool of money, the way
// the ledger does: up to what was asked, whatever is left, never below the least.
type fakeRunMeter struct {
	t         *testing.T
	mu        sync.Mutex
	room      float64   // money still available
	granted   []float64 // every cap handed out
	settled   []float64 // every cost booked
	usages    []Usage
	cancelled int
	parked    map[string]float64 // run id -> the cap held for it
	booked    float64            // what has really been spent
}

func newRunMeter(t *testing.T, room float64) *fakeRunMeter {
	return &fakeRunMeter{t: t, room: room}
}

type fakeRunReservation struct {
	m    *fakeRunMeter
	cap  float64
	done bool
}

func (m *fakeRunMeter) ReserveRun(want, least float64) (RunReservation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	grant := min(want, m.room)
	if grant < least {
		return nil, ErrBudgetExhausted
	}
	m.room -= grant
	m.granted = append(m.granted, grant)
	return &fakeRunReservation{m: m, cap: grant}, nil
}

func (r *fakeRunReservation) MaxCostUSD() float64 { return r.cap }

func (r *fakeRunReservation) SettleRun(cost float64, u Usage) (float64, error) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if r.done {
		r.m.t.Errorf("a reservation was settled after it was already finished")
	}
	r.done = true
	r.m.room += r.cap - cost
	r.m.settled = append(r.m.settled, cost)
	r.m.usages = append(r.m.usages, u)
	r.m.booked += cost
	return cost, nil
}

func (r *fakeRunReservation) Park(ref string, u Usage) error {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if r.done {
		r.m.t.Errorf("a reservation was parked after it was already finished")
	}
	r.done = true
	if r.m.parked == nil {
		r.m.parked = map[string]float64{}
	}
	r.m.parked[ref] = r.cap // the cap stays held: room is not given back
	r.m.usages = append(r.m.usages, u)
	return nil
}

func (r *fakeRunReservation) Cancel() {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if r.done {
		r.m.t.Errorf("a reservation was cancelled after it was already finished")
	}
	r.done = true
	r.m.room += r.cap
	r.m.cancelled++
}
