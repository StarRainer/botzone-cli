// Package engine runs a trusted local Bot process and translates its standard
// I/O to and from the LocalAI protocol. The localai package owns the online
// match and supplies one turn at a time to Engine.Decide.
package engine

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	marker      = ">>>BOTZONE_REQUEST_KEEP_RUNNING<<<"
	outputLimit = 256 << 10
)

var errProcess = errors.New("Could not start or communicate with the local engine. Check the executable and protocol.")

// Executable resolves the path and checks the native header or interpreter.
// The caller must trust the program and any workers it starts.
func Executable(path string) (string, error) {
	bad := errors.New("Specify a trusted executable for this operating system. Check permissions and script line endings.")
	resolved, err := filepath.Abs(path)
	if err != nil {
		return "", bad
	}
	resolved, err = filepath.EvalSymlinks(resolved)
	if err != nil {
		return "", bad
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", bad
	}
	file, err := os.Open(resolved)
	if err != nil {
		return "", bad
	}
	defer file.Close()
	prefix, err := io.ReadAll(io.LimitReader(file, 512))
	if err != nil {
		return "", bad
	}
	header, _, _ := bytes.Cut(prefix, []byte("\n"))
	if !validExecutable(resolved, header) {
		return "", bad
	}
	return resolved, nil
}

// Engine retains the turn history for a single match, even across process restarts.
type Engine struct {
	path       string
	chat       *conversation
	process    *process
	persistent bool
	timeout    time.Duration
}

type process struct {
	in, out *os.File
	reader  *bufio.Reader
	stop    func()
	done    chan struct{}
	exit    error
}

// New prepares a match and defers starting the executable until the first turn.
func New(path, game, protocol string) *Engine {
	return &Engine{path: path, chat: newConversation(game, protocol), timeout: 10 * time.Second}
}

// Persistent reports whether the engine requested another turn in the same process.
func (e *Engine) Persistent() bool { return e.persistent }

// engineEnvironment copies the environment without names prefixed by BOTZONE_.
// Prefix matching ignores case. A nil slice would restore the full environment.
func engineEnvironment() []string {
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "BOTZONE_") {
			env = append(env, entry)
		}
	}
	return env
}

// start launches the engine with relay-owned pipes and waits for exit in the background.
func (e *Engine) start() error {
	cmd := exec.Command(e.path)
	cmd.Env = engineEnvironment()

	// Own the relay ends of both pipes so Wait cannot close them before the
	// final response has been read.
	stdin, in, err := os.Pipe()
	if err != nil {
		return errProcess
	}
	defer stdin.Close()
	out, stdout, err := os.Pipe()
	if err != nil {
		in.Close()
		return errProcess
	}
	defer stdout.Close()
	cmd.Stdin, cmd.Stdout = stdin, stdout
	stop, err := startGroup(cmd)
	if err != nil {
		in.Close()
		out.Close()
		return errProcess
	}

	p := &process{
		in:     in,
		out:    out,
		reader: bufio.NewReaderSize(out, outputLimit+1),
		stop:   stop,
		done:   make(chan struct{}),
	}
	e.process = p
	go func() {
		p.exit = cmd.Wait()
		close(p.done)
	}()
	return nil
}

// Close stops the process group and releases the relay's pipe handles.
// It waits up to two seconds for the direct child to exit.
func (e *Engine) Close() {
	if p := e.process; p != nil {
		e.process = nil
		p.stop()
		p.in.Close()
		p.out.Close()
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
		}
	}
}

type turn struct {
	lines []string
	keep  bool
	err   error
}

// exchange writes one turn and reads up to the per-turn output limit.
// A newline-terminated marker requests another turn in the same process. A clean exit
// ends a one-shot turn but fails a turn that began in persistent mode.
func (p *process) exchange(ctx context.Context, input string, continuing bool) turn {
	if _, err := io.WriteString(p.in, input); err != nil {
		return turn{err: errProcess}
	}
	var lines []string
	size := 0
	for {
		raw, err := p.reader.ReadSlice('\n')
		size += len(raw)
		if size > outputLimit || errors.Is(err, bufio.ErrBufferFull) {
			return turn{err: errors.New("The engine produced too much output for one turn.")}
		}
		if (err != nil && err != io.EOF) || !utf8.Valid(raw) {
			return turn{err: errProcess}
		}
		if len(raw) > 0 {
			line := strings.TrimRight(string(raw), "\r\n")
			if line == marker {
				if raw[len(raw)-1] != '\n' {
					return turn{err: errors.New("End the keep-running marker with a newline.")}
				}
				return turn{lines: lines, keep: true}
			}
			lines = append(lines, line)
		}
		if err == io.EOF {
			select {
			case <-p.done:
			case <-ctx.Done():
				return turn{err: errProcess}
			}
			if p.exit != nil || continuing {
				return turn{err: errors.New("The engine exited abnormally or failed to stay running.")}
			}
			return turn{lines: lines}
		}
	}
}

// Decide runs one turn and returns the reply in Botzone's wire format.
// Cancellation or a timeout closes the engine to interrupt blocked pipe operations.
func (e *Engine) Decide(ctx context.Context, request string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	input, err := e.chat.receive(request, e.persistent)
	if err != nil {
		return "", err
	}
	if e.process == nil {
		if e.persistent {
			return "", errProcess
		}
		if err = e.start(); err != nil {
			return "", err
		}
	}

	p, continuing := e.process, e.persistent
	if continuing {
		select {
		case <-p.done:
			return "", errors.New("The persistent engine exited early.")
		default:
		}
	}

	// Let the exchange finish even if a timeout stops the caller from receiving.
	result := make(chan turn, 1)
	go func() { result <- p.exchange(ctx, input, continuing) }()
	select {
	case <-ctx.Done():
		e.Close()
		if ctx.Err() == context.DeadlineExceeded {
			return "", errors.New("The local engine timed out. Check the protocol, line endings and output flushing.")
		}
		return "", ctx.Err()
	case reply := <-result:
		if !reply.keep {
			e.Close()
		}
		if reply.err != nil {
			return "", reply.err
		}
		e.persistent = reply.keep
		return e.chat.reply(reply.lines, reply.keep)
	}
}
