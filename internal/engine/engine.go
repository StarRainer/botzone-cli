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

const marker = ">>>BOTZONE_REQUEST_KEEP_RUNNING<<<"
const outputLimit = 256 << 10

var errProcess = errors.New("Could not start or communicate with the local engine. Check the executable and protocol.")

func Executable(path string) (string, error) {
	bad := errors.New("Specify a trusted executable for this operating system. Check permissions and script line endings.")
	p, e := filepath.Abs(path)
	if e != nil {
		return "", bad
	}
	p, e = filepath.EvalSymlinks(p)
	if e != nil {
		return "", bad
	}
	info, e := os.Stat(p)
	if e != nil || !info.Mode().IsRegular() {
		return "", bad
	}
	f, e := os.Open(p)
	if e != nil {
		return "", bad
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 512))
	if e != nil {
		return "", bad
	}
	header, _, _ := bytes.Cut(b, []byte("\n"))
	if !validExecutable(p, header) {
		return "", bad
	}
	return p, nil
}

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

func New(path, game, protocol string) *Engine {
	return &Engine{path: path, chat: newConversation(game, protocol), timeout: 10 * time.Second}
}
func (e *Engine) Persistent() bool { return e.persistent }
func (e *Engine) start() error {
	cmd := exec.Command(e.path)
	cmd.Env = []string{}
	for _, s := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(s), "BOTZONE_") {
			cmd.Env = append(cmd.Env, s)
		}
	}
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
	p := &process{in: in, out: out, reader: bufio.NewReaderSize(out, outputLimit+1), stop: stop, done: make(chan struct{})}
	e.process = p
	go func() { p.exit = cmd.Wait(); close(p.done) }()
	return nil
}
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

func (p *process) exchange(ctx context.Context, input string, continuing bool) turn {
	if _, e := io.WriteString(p.in, input); e != nil {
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
		if err != nil && err != io.EOF || !utf8.Valid(raw) {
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
	result := make(chan turn, 1)
	go func() { result <- p.exchange(ctx, input, continuing) }()
	select {
	case <-ctx.Done():
		e.Close()
		if ctx.Err() == context.DeadlineExceeded {
			return "", errors.New("The local engine timed out. Check the protocol, line endings and output flushing.")
		}
		return "", ctx.Err()
	case r := <-result:
		if !r.keep {
			e.Close()
		}
		if r.err != nil {
			return "", r.err
		}
		e.persistent = r.keep
		return e.chat.reply(r.lines, r.keep)
	}
}
