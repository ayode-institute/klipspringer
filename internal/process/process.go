// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package process owns a guardian group and captures complete output lines.
package process

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var ErrProcess = errors.New("owned process or output capture failed")

type Process struct {
	child                   owned.Identity
	mu                      sync.Mutex
	cmd                     *exec.Cmd
	identity                owned.Identity
	name                    string
	store                   *journal.Store
	stdout, stderr, control *os.File
	readers                 sync.WaitGroup
	done                    chan struct{}
	waitErr, error          error
	prefix                  map[string][]byte
	stopOnce                sync.Once
	stopErr                 error
}

func value(v any) (any, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	return rawjson.Decode(b)
}
func Start(binary, name string, argv, env []string, cwd string, store *journal.Store) (*Process, error) {
	if len(argv) == 0 || store == nil {
		return nil, ErrProcess
	}
	parent, e := owned.Current()
	if e != nil {
		return nil, e
	}
	args := []string{"__guardian", strconv.Itoa(parent.PID), parent.TicksSinceBoot, parent.BootID, "--"}
	args = append(args, argv...)
	cmd := exec.Command(binary, args...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	outR, outW, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	errR, errW, e := os.Pipe()
	if e != nil {
		outR.Close()
		outW.Close()
		return nil, e
	}
	controlR, controlW, e := os.Pipe()
	if e != nil {
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		return nil, e
	}
	cmd.ExtraFiles = []*os.File{controlW}
	cmd.Stdout = outW
	cmd.Stderr = errW
	if e = cmd.Start(); e != nil {
		controlR.Close()
		controlW.Close()
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		return nil, e
	}
	outW.Close()
	errW.Close()
	controlW.Close()
	identity, e := owned.ReadIdentity(cmd.Process.Pid)
	if e != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		outR.Close()
		errR.Close()
		controlR.Close()
		return nil, e
	}
	p := &Process{cmd: cmd, identity: identity, name: name, store: store, stdout: outR, stderr: errR, control: controlR, done: make(chan struct{}), prefix: map[string][]byte{}}
	go func() { e := cmd.Wait(); p.mu.Lock(); p.waitErr = e; p.mu.Unlock(); close(p.done) }()
	v, e := value(map[string]any{"name": name, "guardian": identity, "command": argv, "cwd": cwd})
	if e == nil {
		// The id carries the process: a start that is retried after a refused
		// gateway claim is a second process, and the same id with a different pid
		// is a conflict the journal rightly refuses.
		_, e = store.Emit("process.started", v, "process-start:"+name+":"+strconv.Itoa(identity.PID))
	}
	if e != nil {
		_ = p.Stop(context.Background())
		return nil, e
	}
	for channel, pipe := range map[string]*os.File{"stdout": outR, "stderr": errR, "control": controlR} {
		p.readers.Add(1)
		go p.read(channel, pipe)
	}
	return p, nil
}
func (p *Process) signal(sig syscall.Signal) error {
	select {
	case <-p.done:
		return nil
	default:
	}
	if !p.identity.Matches() {
		return ErrProcess
	}
	group, e := syscall.Getpgid(p.identity.PID)
	if e != nil || group != p.identity.PID {
		return ErrProcess
	}
	if sig == syscall.SIGTERM || sig == syscall.SIGINT {
		// The guardian relays once to its group; sending to the group here
		// would make native children receive TERM twice during graceful drain.
		return syscall.Kill(p.identity.PID, sig)
	}
	return syscall.Kill(-group, sig)
}
func (p *Process) fail(e error) {
	p.mu.Lock()
	p.error = errors.Join(p.error, e)
	p.mu.Unlock()
	_ = p.signal(syscall.SIGTERM)
}
func (p *Process) read(channel string, pipe *os.File) {
	defer p.readers.Done()
	defer pipe.Close()
	reader := bufio.NewReaderSize(pipe, 64<<10)
	line := []byte{}
	ordinal := 0
	for {
		part, e := reader.ReadSlice('\n')
		if len(line)+len(part) > rawjson.MaxBytes {
			p.fail(fmt.Errorf("%w: %s line is %d bytes, over the %d-byte capture limit",
				ErrProcess, channel, len(line)+len(part), rawjson.MaxBytes))
			return
		}
		line = append(line, part...)
		if errors.Is(e, bufio.ErrBufferFull) {
			continue
		}
		if len(line) > 0 {
			p.mu.Lock()
			remaining := (64 << 10) - len(p.prefix[channel])
			if remaining > len(line) {
				remaining = len(line)
			}
			if remaining > 0 {
				p.prefix[channel] = append(p.prefix[channel], line[:remaining]...)
			}
			p.mu.Unlock()
			ordinal++
			// The process is part of the id: a start retried after a refused claim
			// is another process, and its first captured line is not the same event
			// as the dead attempt's.
			id := "process:" + p.name + ":" + strconv.Itoa(p.identity.PID) + ":" + channel + ":" + strconv.Itoa(ordinal)
			if channel != "control" {
				if _, err := p.store.ProcessOutput(p.name, channel, line, id); err != nil {
					p.fail(err)
					return
				}
			} else {
				matched := false
				for prefix, kind := range map[string]string{"KLIP_PROCESS_STARTED ": "process.child.started", "KLIP_PROCESS_EXIT ": "process.child.exit"} {
					if bytes.HasPrefix(line, []byte(prefix)) {
						matched = true
						v, err := rawjson.Decode(bytes.TrimSpace(line[len(prefix):]))
						if err != nil {
							p.fail(err)
							return
						}
						if kind == "process.child.started" {
							b, _ := json.Marshal(v)
							var child owned.Identity
							if json.Unmarshal(b, &child) != nil || child.PID <= 0 {
								p.fail(fmt.Errorf("%w: the guardian reported an unusable child identity %q", ErrProcess, string(b)))
								return
							}
							p.mu.Lock()
							p.child = child
							p.mu.Unlock()
						}
						if _, err = p.store.Emit(kind, map[string]any{"name": p.name, "details": v}, id+":lifecycle"); err != nil {
							p.fail(err)
							return
						}
					}
				}
				if !matched {
					p.fail(fmt.Errorf("%w: unmatched %s line %q", ErrProcess, channel, string(line)))
					return
				}
			}
			line = nil
		}
		if e != nil {
			if !errors.Is(e, io.EOF) {
				p.fail(e)
			}
			return
		}
	}
}
func (p *Process) Prefix(channel string) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return bytes.Clone(p.prefix[channel])
}
func (p *Process) Health() error {
	p.mu.Lock()
	e, waitErr := p.error, p.waitErr
	ended := false
	select {
	case <-p.done:
		ended = true
	default:
	}
	p.mu.Unlock()
	// The failure this process recorded is the reason a caller needs; replacing
	// it with the sentinel hid the line, the id or the exit that caused it.
	if e != nil {
		return fmt.Errorf("%w%s", e, p.exitDetail())
	}
	if ended {
		// The child's last words are the reason a launch failed; report them
		// before the pipes are closed, or the next reader has nothing to see.
		p.drainOutput(2 * time.Second)
		if waitErr != nil {
			return fmt.Errorf("%w: %s exited: %v%s", ErrProcess, p.name, waitErr, p.exitDetail())
		}
		return fmt.Errorf("%w: %s exited%s", ErrProcess, p.name, p.exitDetail())
	}
	return nil
}

// exitDetail is the child's captured output, bounded and single-line, for an
// error that reports the child's exit. No output is itself a fact: a process
// killed before it wrote anything must say so rather than look truncated.
func (p *Process) exitDetail() string {
	p.mu.Lock()
	stdout := bytes.Clone(p.prefix["stdout"])
	stderr := bytes.Clone(p.prefix["stderr"])
	p.mu.Unlock()
	parts := make([]string, 0, 2)
	if text := outputTail(stderr); text != "" {
		parts = append(parts, "stderr: "+text)
	}
	if text := outputTail(stdout); text != "" {
		parts = append(parts, "stdout: "+text)
	}
	if len(parts) == 0 {
		return " (no output captured)"
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

// outputTail bounds one channel's captured output to the most recent bytes and
// flattens newlines so the diagnostic stays one journal line.
func outputTail(raw []byte) string {
	const limit = 2000
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	if len(text) > limit {
		text = text[len(text)-limit:]
	}
	text = strings.ReplaceAll(text, "\r", "")
	return strings.ReplaceAll(text, "\n", " | ")
}

// drainOutput gives the reader goroutines a bounded chance to consume what the
// child wrote before it exited. Without this, Health can report an exit while
// the last stderr lines are still in the pipe.
func (p *Process) drainOutput(timeout time.Duration) {
	done := make(chan struct{})
	go func() { p.readers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}
func (p *Process) Stop(ctx context.Context) error {
	p.stopOnce.Do(func() {
		e := p.signal(syscall.SIGTERM)
		timer := time.NewTimer(15 * time.Second)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			e = errors.Join(e, p.signal(syscall.SIGKILL))
		case <-ctx.Done():
			e = errors.Join(e, ctx.Err(), p.signal(syscall.SIGKILL))
		}
		final := time.NewTimer(5 * time.Second)
		defer final.Stop()
		select {
		case <-p.done:
		case <-final.C:
			e = errors.Join(e, ErrProcess)
		}
		drained := make(chan struct{})
		go func() { p.readers.Wait(); close(drained) }()
		drain := time.NewTimer(5 * time.Second)
		defer drain.Stop()
		select {
		case <-drained:
		case <-drain.C:
			p.stdout.Close()
			p.stderr.Close()
			p.control.Close()
			finalDrain := time.NewTimer(5 * time.Second)
			select {
			case <-drained:
			case <-finalDrain.C:
			}
			finalDrain.Stop()
			e = errors.Join(e, ErrProcess)
		}
		p.stdout.Close()
		p.stderr.Close()
		p.control.Close()
		p.mu.Lock()
		captureErr := p.error
		p.mu.Unlock()
		code := -1
		select {
		case <-p.done:
			if p.cmd.ProcessState != nil {
				code = p.cmd.ProcessState.ExitCode()
			}
		default:
		}
		v, encodeErr := value(map[string]any{"name": p.name, "guardian": p.identity, "guardianExitCode": code})
		var emitErr error
		if encodeErr == nil {
			_, emitErr = p.store.Emit("process.stopped", v, "process-stop:"+p.name+":"+strconv.Itoa(p.identity.PID))
		}
		p.stopErr = errors.Join(e, captureErr, encodeErr, emitErr)
	})
	return p.stopErr
}

func (p *Process) Child() owned.Identity { p.mu.Lock(); defer p.mu.Unlock(); return p.child }
