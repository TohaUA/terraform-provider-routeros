package routeros

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-routeros/routeros/v3/proto"
)

// fakeRouter answers the native API and REST from one set of handlers, so that a test runs the same scenario over both.
// It listens on a random port of the loopback interface only.
type fakeRouter struct {
	mu        sync.Mutex
	handlers  map[string]func(args map[string]string) fakeReply
	commands  []fakeCommand // everything but print
	reads     int
	stalled   int    // how many of the next reads get no answer
	stallOnly string // if set, only reads of exactly this property list count for stalled
	uptime    time.Duration
	booted    time.Time
	downUntil time.Time
	version   string
	files     []MikrotikItem
	certs     []MikrotikItem
	apps      []MikrotikItem
	clients   []MikrotikItem // of the Wi-Fi interfaces
	radios    []MikrotikItem
	update    MikrotikItem
	conns     map[net.Conn]bool // the open native API sessions
	logins    int
	rest      *httptest.Server
}

type fakeCommand struct {
	path string
	args map[string]string
}

// fakeReply is the answer to one command. The zero value is an empty success.
type fakeReply struct {
	rows     []MikrotikItem
	trap     string        // the router rejects the command
	category string        // API only: the category of the trap
	closed   bool          // the connection ends without a reply; REST can also answer "Session closed"
	delay    time.Duration // before the reply
	status   int           // REST only: the status of an error reply, 400 for a trap by default
	cut      bool          // REST only: the connection ends in the middle of the reply
}

func newFakeRouter(t *testing.T) *fakeRouter {
	t.Helper()
	isolateClientGlobals(t)

	r := &fakeRouter{
		uptime: 72 * time.Hour, booted: time.Now(), version: "7.25.3 (stable)",
		handlers: map[string]func(map[string]string) fakeReply{}, conns: map[net.Conn]bool{},
	}

	return r
}

// hostURL starts the service for one transport.
func (r *fakeRouter) hostURL(t *testing.T, transport string) string {
	t.Helper()

	if transport == "REST" {
		r.rest = httptest.NewServer(http.HandlerFunc(r.serveREST))
		t.Cleanup(r.rest.Close)
		return r.rest.URL
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
		r.endSessions()
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go r.serveAPI(conn)
		}
	}()

	return "api://" + listener.Addr().String()
}

func (r *fakeRouter) handle(path string, handler func(args map[string]string) fakeReply) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[path] = handler
}

// restart ends every session and answers nothing for a while. The uptime starts again.
func (r *fakeRouter) restart(down time.Duration) {
	r.mu.Lock()
	r.uptime, r.booted, r.downUntil = 0, time.Now(), time.Now().Add(down)
	r.mu.Unlock()
	r.endSessions()
}

func (r *fakeRouter) endSessions() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for conn := range r.conns {
		_ = conn.Close()
	}
	r.conns = map[net.Conn]bool{}
}

func (r *fakeRouter) isDown() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Now().Before(r.downUntil)
}

// sent returns the commands the router received, without the reads.
func (r *fakeRouter) sent() []fakeCommand {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.commands)
}

func (r *fakeRouter) paths() []string {
	var paths []string
	for _, command := range r.sent() {
		paths = append(paths, command.path)
	}
	return paths
}

func (r *fakeRouter) requests() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads + len(r.commands)
}

func (r *fakeRouter) execute(path string, args, query map[string]string) fakeReply {
	menu, isRead := strings.CutSuffix(path, "/print")

	r.mu.Lock()
	if isRead && r.stalled > 0 && (r.stallOnly == "" || r.stallOnly == args[".proplist"]) {
		r.stalled--
		r.mu.Unlock()
		return fakeReply{closed: true, delay: 3 * time.Second}
	}
	if !isRead {
		r.commands = append(r.commands, fakeCommand{path, args})
		handler := r.handlers[path]
		r.mu.Unlock()
		if handler == nil {
			return fakeReply{trap: "no such command"}
		}
		return handler(args)
	}
	defer r.mu.Unlock()

	r.reads++
	var rows []MikrotikItem
	switch menu {
	case "/system/resource":
		uptime := (r.uptime + time.Since(r.booted)).Truncate(time.Second)
		rows = []MikrotikItem{{"uptime": uptime.String(), "version": r.version}}
	case "/system/package/update":
		rows = []MikrotikItem{r.update}
	case "/system/identity":
		rows = []MikrotikItem{{"name": "fake"}}
	case "/file":
		rows = r.files
	case "/certificate":
		rows = r.certs
	case wifiRegistrationTable:
		rows = r.clients
	case "/app":
		rows = r.apps
	case wifiRadio:
		rows = r.radios
	default:
		return fakeReply{trap: "no such menu " + menu}
	}

	var res []MikrotikItem
	for _, row := range rows {
		matches := true
		for name, value := range query {
			matches = matches && row[name] == value
		}
		if !matches {
			continue
		}
		row = maps.Clone(row)
		if list := args[".proplist"]; list != "" {
			maps.DeleteFunc(row, func(name, _ string) bool { return !slices.Contains(strings.Split(list, ","), name) })
		}
		res = append(res, row)
	}
	return fakeReply{rows: res}
}

func (r *fakeRouter) serveAPI(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if r.isDown() {
		return
	}
	r.mu.Lock()
	r.conns[conn] = true
	r.mu.Unlock()

	reader, w := bufio.NewReader(conn), proto.NewWriter(conn)
	send := func(word string, row MikrotikItem) {
		w.BeginSentence()
		w.WriteWord(word)
		for name, value := range row {
			w.WriteWord("=" + name + "=" + value)
		}
		_ = w.EndSentence()
	}

	for {
		words, err := readAPICommandWords(reader)
		if err != nil {
			return
		}
		args, query := map[string]string{}, map[string]string{}
		for _, word := range words[1:] {
			target := args
			if rest, ok := strings.CutPrefix(word, "?"); ok {
				target, word = query, "="+strings.TrimPrefix(rest, "=")
			}
			name, value, _ := strings.Cut(word[1:], "=")
			target[name] = value
		}
		if words[0] == "/login" {
			r.mu.Lock()
			r.logins++
			r.mu.Unlock()
			send("!done", nil)
			continue
		}

		reply := r.execute(words[0], args, query)
		time.Sleep(reply.delay)
		if reply.closed {
			return
		}
		for _, row := range reply.rows {
			send("!re", row)
		}
		if reply.trap != "" {
			trap := MikrotikItem{"message": reply.trap}
			if reply.category != "" {
				trap["category"] = reply.category
			}
			send("!trap", trap)
		}
		send("!done", nil)
	}
}

func (r *fakeRouter) serveREST(w http.ResponseWriter, req *http.Request) {
	if r.isDown() {
		panic(http.ErrAbortHandler)
	}

	path := strings.TrimPrefix(req.URL.Path, "/rest")
	args, query := map[string]string{}, map[string]string{}
	if req.Method == http.MethodGet {
		path += "/print"
		for name, values := range req.URL.Query() {
			if name == ".proplist" {
				args[name] = values[0]
			} else {
				query[name] = values[0]
			}
		}
	} else if err := json.NewDecoder(req.Body).Decode(&args); err != nil && (req.Method != http.MethodDelete || err != io.EOF) {
		http.Error(w, `{"error":400,"message":"Bad Request","detail":"no JSON object"}`, http.StatusBadRequest)
		return
	}

	reply := r.execute(path, args, query)
	time.Sleep(reply.delay)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case reply.closed:
		panic(http.ErrAbortHandler)
	case reply.cut:
		w.Header().Set("Content-Length", "100")
		_, _ = fmt.Fprint(w, "[]")
	case reply.trap != "":
		status := cmp.Or(reply.status, http.StatusBadRequest)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": status, "message": http.StatusText(status), "detail": reply.trap})
	case reply.status != 0:
		w.WriteHeader(reply.status)
	case reply.rows == nil:
		_, _ = fmt.Fprint(w, "[]")
	default:
		_ = json.NewEncoder(w).Encode(reply.rows)
	}
}
