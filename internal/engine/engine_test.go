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

func TestProtocol(t *testing.T) {
	for _, tc := range [][3]string{{"Ataxx", "0 0 1 0", `{"x0":0,"y0":0,"x1":1,"y1":0}`}, {"Amazons", "2 7 3 6 2 7", `{"x0":2,"y0":7,"x1":3,"y1":6,"x2":2,"y2":7}`}} {
		game, move, obj := tc[0], tc[1], tc[2]
		s := newConversation(game, "simple")
		first, e := s.receive(`{"request":`+obj+`}`, false)
		if first != "1\n"+move+"\n\n\n" || e != nil {
			t.Fatal(e, first)
		}
		wire, e := s.reply([]string{move, "debug", "data", "extra"}, false)
		expected, _ := decode(obj)
		if e != nil || wire != compact(expected) {
			t.Fatal(wire, e)
		}
		second, e := s.receive(move, false)
		if e != nil || second != "2\n"+move+"\n"+move+"\n"+move+"\ndata\nextra\n" {
			t.Fatal(second, e)
		}
		j := newConversation(game, "json")
		first, e = j.receive(move, false)
		if e != nil || !strings.Contains(first, compact(expected)) {
			t.Fatal(e, first)
		}
		wire, e = j.reply([]string{`{"response":` + obj + `,"debug":"no","data":[1]}`}, false)
		if e != nil || wire != move {
			t.Fatal(wire, e)
		}
		second, e = j.receive(move, false)
		if e != nil || !strings.Contains(second, `"data":[1]`) || strings.Contains(second, "debug") {
			t.Fatal(second, e)
		}
		for _, bad := range [][]string{nil, {"{}"}, {"{bad"}, {"{}", "{}"}, {`{"response":{"x0":1}}`}, {`{"response":"bad"}`}} {
			if _, e := j.reply(bad, false); e == nil {
				t.Fatal(bad)
			}
		}
	}
	s := newConversation("Other", "simple")
	for _, bad := range []string{" ", "line\rb", strings.Repeat("a", 8193)} {
		if _, e := s.reply([]string{bad}, false); e == nil {
			t.Fatal("bad output accepted")
		}
	}
	j := newConversation("Other", "json")
	input, e := j.receive(`["测试",1]`, true)
	if e != nil || !json.Valid([]byte(input)) || !strings.Contains(input, `\u6d4b`) {
		t.Fatal(input, e)
	}
}

const helperEnv = "GO_TEST_BOTZONE_ENGINE_MODE"

func TestMain(m *testing.M) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		os.Exit(m.Run())
	}
	if os.Getenv("BOTZONE_ENGINE_SENTINEL") != "" || os.Getenv("BOTZONE_COOKIE") != "" || os.Getenv("BOTZONE_LOCALAI_KEY") != "" {
		os.Exit(1)
	}
	if mode == "worker" {
		// Only the worker can acknowledge startup and keep the pipe open.
		fmt.Println("first\n" + marker)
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
		fmt.Println("first\n" + marker)
		if in.Scan() && in.Text() == "next" {
			fmt.Println("second\n" + marker)
		}
		time.Sleep(time.Minute)
	case "json":
		fmt.Println(`{"response":"PASS"}`)
	case "early":
		fmt.Println("first\n" + marker)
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
	case "size":
		fmt.Println(strings.Repeat("x", outputLimit+1))
	case "bad":
		fmt.Print("move\n" + marker)
	}
	os.Exit(0)
}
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
	if _, e := Executable(bad); e == nil {
		t.Fatal("invalid executable")
	}
	t.Setenv("BOTZONE_ENGINE_SENTINEL", "sentinel")
	for _, mode := range []string{"once", "persistent", "early", "json", "error", "bad", "size", "hang", "wrapper"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(helperEnv, mode)
			protocol := "simple"
			if mode == "json" {
				protocol = "json"
			}
			e := New(path, "Other", protocol)
			defer e.Close()
			if mode == "hang" {
				e.timeout = 250 * time.Millisecond
			}
			ctx := context.Background()
			request := "go"

			out, err := e.Decide(ctx, request)
			switch mode {
			case "once":
				if err != nil || out != "response" || e.Persistent() {
					t.Fatal(out, err)
				}
			case "json":
				if err != nil || out != "PASS" {
					t.Fatal(out, err)
				}
			case "early", "persistent", "wrapper":
				if err != nil || out != "first" || !e.Persistent() {
					t.Fatal(err, out)
				}
				if mode == "early" || mode == "wrapper" {
					select {
					case <-e.process.done:
					case <-time.After(5 * time.Second):
						t.Fatal("wrapper still running")
					}
				}
				if mode == "wrapper" {
					checkWorkerCleanup(t, e)
					return
				}
				out, err = e.Decide(ctx, "next")
				if mode == "early" && err == nil || mode == "persistent" && (err != nil || out != "second") {
					t.Fatal(out, err)
				}
			default:
				if err == nil {
					t.Fatal(mode, "accepted")
				}
			}
		})
	}
}

func checkWorkerCleanup(t *testing.T, e *Engine) {
	t.Helper()
	p := e.process
	if p.exit != nil {
		t.Fatalf("wrapper failed: %v", p.exit)
	}
	// Keep the read end open across Close. With the wrapper gone, only the
	// worker holds a writer, so EOF confirms that group shutdown reached it.
	defer p.out.Close()
	p.out = nil
	e.Close()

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
