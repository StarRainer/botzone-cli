package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestProtocol checks coordinate conversion in both directions for Ataxx and Amazons.
// A restarted engine must receive its saved state without debug output.
func TestProtocol(t *testing.T) {
	for _, tc := range []struct{ game, simple, json string }{
		{"Ataxx", "0 0 1 0", `{"x0":0,"y0":0,"x1":1,"y1":0}`},
		{"Amazons", "2 7 3 6 2 7", `{"x0":2,"y0":7,"x1":3,"y1":6,"x2":2,"y2":7}`},
	} {
		game, move, obj := tc.game, tc.simple, tc.json
		simpleBot := newConversation(game, "simple")
		first, err := simpleBot.receive(`{"request":`+obj+`}`, false)
		if first != "1\n"+move+"\n\n\n" || err != nil {
			t.Fatal(err, first)
		}
		wire, err := simpleBot.reply([]string{move, "debug", "data", "extra"}, false)
		expected, _ := decode(obj)
		if err != nil || wire != compact(expected) {
			t.Fatal(wire, err)
		}
		second, err := simpleBot.receive(move, false)
		if err != nil || second != "2\n"+move+"\n"+move+"\n"+move+"\ndata\nextra\n" {
			t.Fatal(second, err)
		}

		jsonBot := newConversation(game, "json")
		first, err = jsonBot.receive(move, false)
		if err != nil || !strings.Contains(first, compact(expected)) {
			t.Fatal(err, first)
		}
		wire, err = jsonBot.reply([]string{`{"response":` + obj + `,"debug":"no","data":[1]}`}, false)
		if err != nil || wire != move {
			t.Fatal(wire, err)
		}
		second, err = jsonBot.receive(move, false)
		if err != nil || !strings.Contains(second, `"data":[1]`) || strings.Contains(second, "debug") {
			t.Fatal(second, err)
		}
		for _, bad := range [][]string{
			nil, {"{}"}, {"{bad"}, {"{}", "{}"},
			{`{"response":{"x0":1}}`}, {`{"response":"bad"}`},
		} {
			if _, err := jsonBot.reply(bad, false); err == nil {
				t.Fatal(bad)
			}
		}
	}
	simpleBot := newConversation("Other", "simple")
	for _, bad := range []string{" ", "line\rb", strings.Repeat("a", 8193)} {
		if _, err := simpleBot.reply([]string{bad}, false); err == nil {
			t.Fatal("bad output accepted")
		}
	}
	jsonBot := newConversation("Other", "json")
	input, err := jsonBot.receive(`["测试",1]`, true)
	if err != nil || !json.Valid([]byte(input)) || !strings.Contains(input, `\u6d4b`) {
		t.Fatal(input, err)
	}
}

// TestPersistentJSONTurn checks that a running JSON engine gets only the new request.
// Replaying the full history would duplicate turns it has already processed.
func TestPersistentJSONTurn(t *testing.T) {
	bot := newConversation("Other", "json")
	if _, err := bot.receive(`{"turn":1}`, false); err != nil {
		t.Fatal(err)
	}
	if _, err := bot.reply([]string{`{"response":"PASS","data":"state"}`}, true); err != nil {
		t.Fatal(err)
	}
	// The running process already owns the history and the state it returned.
	input, err := bot.receive(`{"turn":2}`, true)
	if err != nil || input != `{"turn":2}`+"\n" {
		t.Fatal(input, err)
	}
}

// Keep the fixture independent of the engine's parser and output limit.
const (
	helperEnv    = "GO_TEST_BOTZONE_ENGINE_MODE"
	turnMarker   = ">>>BOTZONE_REQUEST_KEEP_RUNNING<<<"
	maxTurnBytes = 256 * 1024
)

// TestMain runs the suite or acts as its child engine in the requested mode.
// Child modes check that the relay stripped Botzone variables before launch.
func TestMain(m *testing.M) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		os.Exit(m.Run())
	}
	if os.Getenv("BOTZONE_ENGINE_SENTINEL") != "" || os.Getenv("Botzone_Mixed_Case") != "" ||
		os.Getenv("BOTZONE_COOKIE") != "" || os.Getenv("BOTZONE_LOCALAI_KEY") != "" {
		os.Exit(1)
	}
	if mode == "worker" {
		// Only the worker can acknowledge startup and keep the pipe open.
		fmt.Println("first\n" + turnMarker)
		time.Sleep(time.Minute)
		fmt.Println("worker outlived the test")
		os.Exit(1)
	}
	in := bufio.NewScanner(os.Stdin)
	if !in.Scan() {
		os.Exit(1)
	}
	switch mode {
	case "once":
		fmt.Println("response\ndebug\ndata")
	case "persistent":
		for i := 0; i < 3; i++ {
			if !in.Scan() {
				os.Exit(1)
			}
		}
		fmt.Println("first\n" + turnMarker)
		if in.Scan() && in.Text() == "next" {
			fmt.Println("second\n" + turnMarker)
		}
		time.Sleep(time.Minute)
	case "json":
		fmt.Println(`{"response":"PASS"}`)
	case "early":
		fmt.Println("first\n" + turnMarker)
	case "hang":
		time.Sleep(time.Minute)
	case "wrapper":
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), helperEnv+"=worker")
		cmd.Stdout = os.Stdout
		if cmd.Start() != nil {
			os.Exit(1)
		}
	case "error":
		os.Exit(1)
	case "limit":
		// A turn includes the reply, debug text and both line endings.
		fmt.Print("move\n")
		fmt.Println(strings.Repeat("x", maxTurnBytes-len("move\n\n")))
	case "size":
		fmt.Println(strings.Repeat("x", maxTurnBytes))
	case "bad":
		fmt.Print("move\n" + turnMarker)
	}
	os.Exit(0)
}

// TestNativeProcess exercises real pipes, persistent turns and process cleanup.
// It also covers early exits, timeouts, oversized output and malformed markers.
func TestNativeProcess(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path, err = Executable(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "bad.exe")
	os.WriteFile(bad, []byte("not native"), 0700)
	if _, err := Executable(bad); err == nil {
		t.Fatal("invalid executable")
	}
	t.Setenv("BOTZONE_ENGINE_SENTINEL", "sentinel")
	t.Setenv("Botzone_Mixed_Case", "sentinel")
	for _, mode := range []string{"once", "persistent", "early", "json", "error", "bad", "limit", "size", "hang", "wrapper"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(helperEnv, mode)
			protocol := "simple"
			if mode == "json" {
				protocol = "json"
			}
			bot := New(path, "Other", protocol)
			defer bot.Close()
			if mode == "hang" {
				bot.timeout = 250 * time.Millisecond
			}
			ctx := context.Background()
			request := "go"

			out, err := bot.Decide(ctx, request)
			switch mode {
			case "limit":
				if err != nil || out != "move" {
					t.Fatalf("turn at limit: got %d bytes, err %v", len(out), err)
				}
			case "once":
				if err != nil || out != "response" || bot.Persistent() {
					t.Fatal(out, err)
				}
			case "json":
				if err != nil || out != "PASS" {
					t.Fatal(out, err)
				}
			case "early", "persistent", "wrapper":
				if err != nil || out != "first" || !bot.Persistent() {
					t.Fatal(err, out)
				}
				if mode == "early" || mode == "wrapper" {
					select {
					case <-bot.process.done:
					case <-time.After(5 * time.Second):
						t.Fatal("wrapper still running")
					}
				}
				if mode == "wrapper" {
					checkWorkerCleanup(t, bot)
					return
				}
				out, err = bot.Decide(ctx, "next")
				if (mode == "early" && err == nil) || (mode == "persistent" && (err != nil || out != "second")) {
					t.Fatal(out, err)
				}
			default:
				want := map[string]string{
					"error": "exited abnormally",
					"bad":   "marker with a newline",
					"size":  "too much output",
					"hang":  "timed out",
				}[mode]
				if want == "" || err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("expected %q diagnostic, got %v", want, err)
				}
			}
		})
	}
}

// checkWorkerCleanup checks that closing the engine also stops a surviving worker.
// Once the wrapper exits, only the worker can keep the output pipe open.
func checkWorkerCleanup(t *testing.T, bot *Engine) {
	t.Helper()
	p := bot.process
	if p.exit != nil {
		t.Fatalf("wrapper failed: %v", p.exit)
	}
	// Keep the read end open across Close. With the wrapper gone, only the
	// worker holds a writer, so EOF confirms that group shutdown reached it.
	defer p.out.Close()
	p.out = nil
	bot.Close()

	done := make(chan error, 1)
	go func() {
		_, err := p.reader.ReadByte()
		done <- err
	}()
	select {
	case err := <-done:
		if err != io.EOF {
			t.Fatalf("expected EOF from worker, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker still holds stdout after engine shutdown")
	}
}
