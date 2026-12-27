// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/ayode-institute/klipspringer/owned"
)

const (
	controlStateRunning         = "running"
	controlStatePauseRequested  = "pause-requested"
	controlStatePauseEffective  = "pause-effective"
	controlStateResumeRequested = "resume-requested"
	controlEventPauseEffective  = "pause-effective"
	controlEventPauseRequested  = "pause-requested"
	controlEventResumeRequested = "resume-requested"
	controlEventRunning         = "running"
	controlEventPauseFailed     = "pause-failed"
	controlEventResumeFailed    = "resume-failed"
	sassabyFUSESuperMagic       = 0x65735546
)

// controlIdentity is the stable address and identity a control event carries.
// It is published in the ready document so the pause/resume commands and the
// supervisor observer write the same ledger and Sassaby @control collection.
type controlIdentity struct {
	Issue     string `json:"issue"`
	Run       string `json:"run"`
	Host      string `json:"host"`
	Step      string `json:"step"`
	Instance  string `json:"instance"`
	Agent     string `json:"agent"`
	Leaf      string `json:"leaf"`
	AuditPath string `json:"auditPath"`
}

// ControlEvent is one append-only control-state transition or refusal. The
// newest row for an instance is its current control state; the same row is
// written to the Sassaby @control collection and the flat audit JSONL file.
type ControlEvent struct {
	V               int              `json:"v"`
	EventID         string           `json:"eventId"`
	TS              string           `json:"ts"`
	Issue           string           `json:"issue"`
	Run             string           `json:"run"`
	Host            string           `json:"host"`
	Step            string           `json:"step"`
	Instance        string           `json:"instance"`
	Agent           string           `json:"agent"`
	Event           string           `json:"event"`
	State           string           `json:"state"`
	PreviousState   string           `json:"previousState,omitempty"`
	PendingOn       []string         `json:"pendingOn,omitempty"`
	ActiveRequests  int              `json:"activeRequests"`
	ActiveToolCalls []ActiveToolCall `json:"activeToolCalls,omitempty"`
	RequestID       string           `json:"requestId,omitempty"`
	Source          string           `json:"source,omitempty"`
	Reason          string           `json:"reason,omitempty"`
}

type controlJournal struct {
	identity       controlIdentity
	lockPath       string
	appendRegistry func(controlIdentity, ControlEvent) error
	now            func() time.Time
}

func newControlJournal(identity controlIdentity, lockPath string) *controlJournal {
	return &controlJournal{
		identity: identity, lockPath: lockPath,
		appendRegistry: appendControlRegistry,
		now:            time.Now,
	}
}

func (j *controlJournal) validate() error {
	id := j.identity
	if strings.TrimSpace(id.Issue) == "" || strings.TrimSpace(id.Run) == "" ||
		strings.TrimSpace(id.Host) == "" || strings.TrimSpace(id.Step) == "" ||
		strings.TrimSpace(id.Instance) == "" || strings.TrimSpace(id.Agent) == "" ||
		strings.TrimSpace(id.Leaf) == "" || strings.TrimSpace(id.AuditPath) == "" {
		return fmt.Errorf("%w: control identity is incomplete", ErrOperation)
	}
	if !filepath.IsAbs(id.Leaf) || filepath.Clean(id.Leaf) != id.Leaf {
		return fmt.Errorf("%w: control leaf must be a clean absolute path", ErrOperation)
	}
	if !filepath.IsAbs(id.AuditPath) || filepath.Clean(id.AuditPath) != id.AuditPath {
		return fmt.Errorf("%w: control audit path must be a clean absolute path", ErrOperation)
	}
	return nil
}

// withLock serialises state transitions between the supervisor observer and
// the separate pause/resume command processes.
func (j *controlJournal) withLock(fn func() error) error {
	file, err := acquireControlLock(j.lockPath)
	if err != nil {
		return err
	}
	defer func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}()
	return fn()
}

func acquireControlLock(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrOperation
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return nil, fmt.Errorf("%w: control lock: %v", ErrOperation, err)
		}
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return file, nil
		}
		_ = file.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("%w: control lock: %v", ErrOperation, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: control lock busy", ErrOperation)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// emitLocked appends one event to Sassaby @control first (the authoritative
// current state) and then to the flat audit file. The caller holds the lock.
// A Sassaby refusal is returned to the caller; there is no local fallback.
func (j *controlJournal) emitLocked(event ControlEvent) error {
	if err := j.validate(); err != nil {
		return err
	}
	if event.V == 0 {
		event.V = 1
	}
	if event.EventID == "" {
		id, err := owned.RandomID()
		if err != nil {
			return fmt.Errorf("%w: control event id: %v", ErrOperation, err)
		}
		event.EventID = id
	}
	if event.TS == "" {
		now := time.Now
		if j.now != nil {
			now = j.now
		}
		event.TS = now().UTC().Format(time.RFC3339Nano)
	}
	event.Issue = j.identity.Issue
	event.Run = j.identity.Run
	event.Host = j.identity.Host
	event.Step = j.identity.Step
	event.Instance = j.identity.Instance
	event.Agent = j.identity.Agent
	if err := j.appendRegistry(j.identity, event); err != nil {
		return err
	}
	if err := appendControlAudit(j.identity.AuditPath, event); err != nil {
		return err
	}
	return nil
}

func appendControlAudit(path string, event ControlEvent) error {
	encoded, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("%w: control audit encode: %v", ErrOperation, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("%w: control audit directory: %v", ErrOperation, err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("%w: control audit open: %v", ErrOperation, err)
	}
	line := append(encoded, '\n')
	_, writeErr := file.Write(line)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return fmt.Errorf("%w: control audit append: %v", ErrOperation, err)
	}
	return nil
}

// isSassabyFUSE identifies the append-selector filesystem. A plain directory is
// used by tests and legacy fixtures, where O_APPEND is the normal append.
func isSassabyFUSE(path string) bool {
	var stat syscall.Statfs_t
	return syscall.Statfs(path, &stat) == nil && int64(stat.Type) == sassabyFUSESuperMagic
}

func appendControlRegistry(identity controlIdentity, event ControlEvent) error {
	info, err := os.Stat(identity.Leaf)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%w: control registry leaf %q is unavailable", ErrOperation, identity.Leaf)
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("%w: control registry encode: %v", ErrOperation, err)
	}
	path := filepath.Join(identity.Leaf, "@control")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND | syscall.O_NOFOLLOW
	if isSassabyFUSE(identity.Leaf) {
		path += "[_count]"
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC | syscall.O_NOFOLLOW
	}
	file, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return fmt.Errorf("%w: control registry open: %v", ErrOperation, err)
	}
	line := append(encoded, '\n')
	_, writeErr := file.Write(line)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return fmt.Errorf("%w: control registry append: %v", ErrOperation, err)
	}
	return nil
}

// readLatestControl reads the newest @control row for one instance. A missing
// collection in an existing leaf is an empty history, not an unavailable
// registry; an unreadable leaf or collection is an error.
func readLatestControl(leaf, instance string) (*ControlEvent, bool, error) {
	info, err := os.Stat(leaf)
	if err != nil || !info.IsDir() {
		return nil, false, fmt.Errorf("%w: control registry leaf %q is unavailable", ErrOperation, leaf)
	}
	file, err := os.Open(filepath.Join(leaf, "@control"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("%w: control registry read: %v", ErrOperation, err)
	}
	defer file.Close()
	var newest *ControlEvent
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row ControlEvent
		if json.Unmarshal([]byte(line), &row) != nil || row.State == "" {
			continue
		}
		if instance != "" && row.Instance != "" && row.Instance != instance {
			continue
		}
		copy := row
		newest = &copy
	}
	if err := scanner.Err(); err != nil {
		return nil, false, fmt.Errorf("%w: control registry read: %v", ErrOperation, err)
	}
	return newest, newest != nil, nil
}

// queryAgentControls reads Blesbok's live status through the control endpoint.
func queryAgentControls(ctx context.Context, gatewayAddress, token string) (map[string]any, error) {
	if strings.TrimSpace(gatewayAddress) == "" || strings.TrimSpace(token) == "" {
		return nil, ErrOperation
	}
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	value, err := api(queryCtx, gatewayAddress, agentStatusPath, "Bearer "+token, nil)
	if err != nil {
		return nil, err
	}
	document, ok := value.(map[string]any)
	if !ok {
		return nil, ErrOperation
	}
	return document, nil
}

func agentPaused(status map[string]any) (bool, bool) {
	value, present := status["paused"]
	if !present {
		return false, false
	}
	paused, ok := value.(bool)
	return paused, ok
}

// initializeControl seeds the Sassaby @control history with the instance's
// initial running state. A Sassaby refusal halts the launch before ready.
func initializeControl(journal *controlJournal) error {
	return journal.withLock(func() error {
		latest, found, err := readLatestControl(journal.identity.Leaf, journal.identity.Instance)
		if err != nil {
			return err
		}
		if found && latest != nil {
			return nil
		}
		return journal.emitLocked(ControlEvent{
			Event: controlEventRunning, State: controlStateRunning,
			ActiveRequests: 0, Source: "observer",
		})
	})
}

// observeControlTick performs one transition check. It queries components
// outside the lock, then re-reads Sassaby @control under the lock so a command
// that changed the state meanwhile is never overridden.
func observeControlTick(ctx context.Context, journal *controlJournal, tools *toolsLog, pauseFile, gatewayAddress, token string) error {
	latest, found, err := readLatestControl(journal.identity.Leaf, journal.identity.Instance)
	if err != nil || !found || latest == nil {
		return err
	}
	state := latest.State
	if state != controlStatePauseRequested && state != controlStateResumeRequested {
		return nil
	}
	activeTools := tools.ActiveCalls()
	status, statusErr := queryAgentControls(ctx, gatewayAddress, token)
	paused, pausedKnown := false, false
	activeRequests, requestsKnown := 0, false
	if statusErr == nil {
		activeRequests, requestsKnown = activeRequestCount(status)
		paused, pausedKnown = agentPaused(status)
	}
	return journal.withLock(func() error {
		current, stillFound, err := readLatestControl(journal.identity.Leaf, journal.identity.Instance)
		if err != nil {
			return err
		}
		if !stillFound || current == nil || current.State != state {
			return nil
		}
		switch state {
		case controlStatePauseRequested:
			if statusErr != nil || !requestsKnown || activeRequests > 0 || len(activeTools) > 0 {
				return nil
			}
			return journal.emitLocked(ControlEvent{
				Event: controlEventPauseEffective, State: controlStatePauseEffective,
				PreviousState: controlStatePauseRequested, ActiveRequests: 0, Source: "observer",
			})
		case controlStateResumeRequested:
			if statusErr != nil || !pausedKnown || paused || pauseGateExists(pauseFile) {
				return nil
			}
			return journal.emitLocked(ControlEvent{
				Event: controlEventRunning, State: controlStateRunning,
				PreviousState: controlStateResumeRequested, ActiveRequests: activeRequests,
				ActiveToolCalls: activeTools, Source: "observer",
			})
		}
		return nil
	})
}

var controlEvery = 500 * time.Millisecond

// watchControl runs the observer until the instance ends, sending any failure
// to halt the run. Sassaby is authoritative: no transition is retried outside
// the registry or logged to a backup path.
func watchControl(ctx context.Context, journal *controlJournal, tools *toolsLog, pauseFile, gatewayAddress, token string, failures chan<- error) {
	ticker := time.NewTicker(controlEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := observeControlTick(ctx, journal, tools, pauseFile, gatewayAddress, token); err != nil {
				select {
				case failures <- err:
				default:
				}
				return
			}
		}
	}
}

func sortedActiveCalls(calls []ActiveToolCall) []ActiveToolCall {
	sort.Slice(calls, func(left, right int) bool { return calls[left].CallID < calls[right].CallID })
	return calls
}
